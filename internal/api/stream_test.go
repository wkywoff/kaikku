package api

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"kaikku/internal/deezer"
	"kaikku/internal/ingest"
	"kaikku/internal/media"
	"kaikku/internal/ytdlp"
)

func mp4Box(typ string, payload ...[]byte) []byte {
	body := bytes.Join(payload, nil)
	b := binary.BigEndian.AppendUint32(nil, uint32(8+len(body)))
	return append(append(b, typ...), body...)
}

func durationHeader(typ string, durationAt int, duration uint32) []byte {
	p := make([]byte, durationAt+4+20)
	binary.BigEndian.PutUint32(p[durationAt:], duration)
	return mp4Box(typ, p)
}

func youTubeMoov(duration uint32) []byte {
	return mp4Box("moov",
		durationHeader("mvhd", 16, duration),
		mp4Box("mvex", mp4Box("trex", make([]byte, 24))),
		mp4Box("trak", durationHeader("tkhd", 20, duration), mp4Box("mdia", durationHeader("mdhd", 16, duration))))
}

func dashFile(segments ...int) (file []byte, headerLen int) {
	return dashFileWithMoov(mp4Box("moov", make([]byte, 100)), segments...)
}

func dashFileWithMoov(moov []byte, segments ...int) (file []byte, headerLen int) {
	sidx := []byte{0, 0, 0, 0}
	sidx = binary.BigEndian.AppendUint32(sidx, 1)
	sidx = binary.BigEndian.AppendUint32(sidx, 44100)
	sidx = binary.BigEndian.AppendUint64(sidx, 0)
	sidx = binary.BigEndian.AppendUint32(sidx, uint32(len(segments)))
	for _, n := range segments {
		sidx = binary.BigEndian.AppendUint32(sidx, uint32(n))
		sidx = binary.BigEndian.AppendUint64(sidx, 0)
	}
	var f bytes.Buffer
	f.Write(mp4Box("ftyp", []byte("dash\x00\x00\x00\x00iso6mp41")))
	f.Write(moov)
	f.Write(mp4Box("sidx", sidx))
	headerLen = f.Len()
	for i, n := range segments {
		f.Write(mp4Box("moof", make([]byte, 16)))
		f.Write(mp4Box("mdat", bytes.Repeat([]byte{byte('a' + i)}, n-24-8)))
	}
	return f.Bytes(), headerLen
}

type fakeSource struct {
	calls atomic.Int32
	want  chan ytdlp.Want
	pipe  *io.PipeWriter
	err   error
	ready chan struct{}
}

func newFakeSource() *fakeSource {
	return &fakeSource{want: make(chan ytdlp.Want, 10), ready: make(chan struct{})}
}

func (s *fakeSource) open(ctx context.Context, want ytdlp.Want) (string, io.ReadCloser, error) {
	s.calls.Add(1)
	s.want <- want
	if s.err != nil {
		return "", nil, s.err
	}
	r, w := io.Pipe()
	s.pipe = w
	close(s.ready)
	return "vid1", r, nil
}

func newStreamTestServer(t *testing.T) (*Server, *httptest.Server, string, *fakeSource) {
	t.Helper()
	db := openTestDB(t)
	deezerSrv := mockDeezerServer(t)
	t.Cleanup(deezerSrv.Close)
	src := newFakeSource()
	freeSpace = func(string) (uint64, error) { return 50 << 30, nil }
	t.Cleanup(func() { freeSpace = statFree })
	t.Cleanup(func() {
		select {
		case <-src.ready:
			src.pipe.CloseWithError(errors.New("test is over"))
		default:
		}
	})
	staging := t.TempDir()
	hub, err := NewStreamHub(t.TempDir()+"/stream", staging)
	if err != nil {
		t.Fatal(err)
	}
	hub.Source = src.open
	srv := &Server{
		DB:          db,
		JWTSecret:   []byte("test-secret-at-least-32-bytes-long!!"),
		MediaSigner: &media.Signer{Secret: "s3cret", TTL: time.Minute},
		Deezer:      deezer.NewClientWithBaseURL(deezerSrv.URL),
		Streams:     hub,
	}
	router := NewRouter(srv)
	ts := httptest.NewServer(router)
	t.Cleanup(ts.Close)
	return srv, ts, registerTestUser(t, router), src
}

type streamURLResp struct {
	Status  string  `json:"status"`
	JobID   int64   `json:"job_id"`
	TrackID string  `json:"track_id"`
	URL     string  `json:"url"`
	GainDB  float64 `json:"gain_db"`
}

func getStreamURL(t *testing.T, ts *httptest.Server, token, deezerID string) (int, streamURLResp) {
	t.Helper()
	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/stream/deezer/"+deezerID+"/url", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var r streamURLResp
	json.NewDecoder(res.Body).Decode(&r)
	return res.StatusCode, r
}

func getAudio(t *testing.T, url, rangeHeader string) *http.Response {
	t.Helper()
	req, _ := http.NewRequest(http.MethodGet, url, nil)
	if rangeHeader != "" {
		req.Header.Set("Range", rangeHeader)
	}
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { res.Body.Close() })
	return res
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestDeezerStream_PlaysWhileDownloadingThenHandsOffToWorker(t *testing.T) {
	srv, ts, token, src := newStreamTestServer(t)
	file, headerLen := dashFile(5000, 7000, 6000)

	code, link := getStreamURL(t, ts, token, "12345")
	if code != http.StatusAccepted || link.Status != "queued" || link.JobID == 0 || link.TrackID != "" {
		t.Fatalf("stream url: %d %+v", code, link)
	}
	if !strings.HasPrefix(link.URL, "/api/stream/deezer/12345?st=") {
		t.Fatalf("stream url = %q", link.URL)
	}
	var held bool
	srv.DB.QueryRow(`SELECT hold_until > now() FROM ingest_jobs WHERE id = $1`, link.JobID).Scan(&held)
	if !held {
		t.Fatal("job is not held from the worker while the client starts the stream")
	}
	if job, err := ingest.ClaimNextJob(srv.DB); err != nil || job != nil {
		t.Fatalf("ClaimNextJob on a held job = %+v, %v; want nothing", job, err)
	}

	resCh := make(chan *http.Response)
	go func() { resCh <- getAudio(t, ts.URL+link.URL, "") }()
	want := <-src.want
	if want.Title != "Test Song" || want.Artist != "Test Artist" || want.Album != "Test Album" || want.DurationMs != 200000 {
		t.Errorf("matching data = %+v", want)
	}
	<-src.ready
	go src.pipe.Write(file[:headerLen+5000])
	res := <-resCh
	if res.StatusCode != http.StatusOK || res.ContentLength != int64(len(file)) ||
		res.Header.Get("Content-Type") != "audio/mp4" || res.Header.Get("Accept-Ranges") != "bytes" {
		t.Fatalf("response: %d, length %d, headers %v", res.StatusCode, res.ContentLength, res.Header)
	}
	first := make([]byte, headerLen+5000)
	if _, err := io.ReadFull(res.Body, first); err != nil || !bytes.Equal(first, file[:headerLen+5000]) {
		t.Fatalf("first segment before the download finished: %v", err)
	}

	part := getAudio(t, ts.URL+link.URL, "bytes=100-199")
	body, _ := io.ReadAll(part.Body)
	if part.StatusCode != http.StatusPartialContent || !bytes.Equal(body, file[100:200]) ||
		part.Header.Get("Content-Range") != fmt.Sprintf("bytes 100-199/%d", len(file)) {
		t.Fatalf("range: %d %q, %d bytes", part.StatusCode, part.Header.Get("Content-Range"), len(body))
	}

	tailDone := make(chan []byte)
	go func() {
		tail := getAudio(t, ts.URL+link.URL, "bytes=-10")
		b, _ := io.ReadAll(tail.Body)
		tailDone <- b
	}()

	src.pipe.Write(file[headerLen+5000:])
	src.pipe.Close()

	rest, err := io.ReadAll(res.Body)
	if err != nil || !bytes.Equal(append(first, rest...), file) {
		t.Fatalf("full body: %v, %d bytes", err, len(first)+len(rest))
	}
	if tail := <-tailDone; !bytes.Equal(tail, file[len(file)-10:]) {
		t.Errorf("tail range = %q", tail)
	}

	prefetch := ingest.PrefetchPath(srv.Streams.StagingDir, link.JobID)
	waitFor(t, "hand-off to the worker", func() bool {
		var released bool
		srv.DB.QueryRow(`SELECT hold_until IS NULL FROM ingest_jobs WHERE id = $1`, link.JobID).Scan(&released)
		return released
	})
	if got, err := os.ReadFile(prefetch); err != nil || !bytes.Equal(got, file) {
		t.Fatalf("prefetched file: %v, %d bytes", err, len(got))
	}
	var videoID string
	srv.DB.QueryRow(`SELECT video_id FROM ingest_jobs WHERE id = $1`, link.JobID).Scan(&videoID)
	if videoID != "vid1" {
		t.Errorf("video_id = %q, want vid1", videoID)
	}
	if job, err := ingest.ClaimNextJob(srv.DB); err != nil || job == nil || job.ID != link.JobID {
		t.Fatalf("ClaimNextJob after the hand-off = %+v, %v", job, err)
	}

	again := getAudio(t, ts.URL+link.URL, "bytes=0-")
	if b, _ := io.ReadAll(again.Body); again.StatusCode != http.StatusPartialContent || !bytes.Equal(b, file) {
		t.Errorf("request after download: %d, %d bytes", again.StatusCode, len(b))
	}
	if n := src.calls.Load(); n != 1 {
		t.Errorf("source opened %d times, want once", n)
	}
}

func TestDeezerStream_DurationIsInFragmentsOnly(t *testing.T) {
	_, ts, token, src := newStreamTestServer(t)
	moov := youTubeMoov(44100 * 200)
	file, headerLen := dashFileWithMoov(moov, 5000, 7000)
	moovEnd := bytes.Index(file, []byte("sidx")) - 4
	header, cut, ok := media.FixDashHeader(file[:headerLen])
	if !ok || cut != int64(moovEnd) {
		t.Fatalf("FixDashHeader = cut %d, %v; want %d", cut, ok, moovEnd)
	}
	served := append(append([]byte(nil), header...), file[cut:]...)

	_, link := getStreamURL(t, ts, token, "12345")
	resCh := make(chan *http.Response)
	go func() { resCh <- getAudio(t, ts.URL+link.URL, "") }()
	<-src.want
	<-src.ready
	go func() {
		src.pipe.Write(file)
		src.pipe.Close()
	}()
	res := <-resCh
	body, err := io.ReadAll(res.Body)
	if err != nil || res.ContentLength != int64(len(served)) || !bytes.Equal(body, served) {
		t.Fatalf("body: %v, length %d, %d bytes; want the fixed header and %d bytes", err, res.ContentLength, len(body), len(served))
	}

	for _, rng := range [][2]int{{0, 9}, {len(header) - 5, len(header) + 5}, {len(header), len(header) + 99}, {len(served) - 10, len(served) - 1}} {
		part := getAudio(t, ts.URL+link.URL, fmt.Sprintf("bytes=%d-%d", rng[0], rng[1]))
		b, _ := io.ReadAll(part.Body)
		if part.StatusCode != http.StatusPartialContent || !bytes.Equal(b, served[rng[0]:rng[1]+1]) ||
			part.Header.Get("Content-Range") != fmt.Sprintf("bytes %d-%d/%d", rng[0], rng[1], len(served)) {
			t.Errorf("range %v: %d %q, %d bytes", rng, part.StatusCode, part.Header.Get("Content-Range"), len(b))
		}
	}
}

func TestDeezerStream_SignedLinkRequired(t *testing.T) {
	srv, ts, token, _ := newStreamTestServer(t)
	_, link := getStreamURL(t, ts, token, "12345")

	if res := getAudio(t, ts.URL+"/api/stream/deezer/12345", ""); res.StatusCode != http.StatusForbidden {
		t.Errorf("no signature: %d, want 403", res.StatusCode)
	}
	other := strings.Replace(link.URL, "12345", "12346", 1)
	if res := getAudio(t, ts.URL+other, ""); res.StatusCode != http.StatusForbidden {
		t.Errorf("signature of another track: %d, want 403", res.StatusCode)
	}
	expired := &media.Signer{Secret: srv.MediaSigner.Secret, TTL: -time.Minute}
	old, _ := expired.PathURL("/api/stream/deezer/12345")
	if res := getAudio(t, ts.URL+old, ""); res.StatusCode != http.StatusGone {
		t.Errorf("expired link: %d, want 410", res.StatusCode)
	}
	if code, _ := getStreamURL(t, ts, "", "12345"); code != http.StatusUnauthorized {
		t.Errorf("stream url without token: %d, want 401", code)
	}
}

func TestDeezerStream_PlayersOnOtherSitesMayReadEveryAnswer(t *testing.T) {
	srv, ts, token, src := newStreamTestServer(t)
	_, link := getStreamURL(t, ts, token, "12345")
	go func() {
		<-src.ready
		src.pipe.Write([]byte("audio"))
		src.pipe.Close()
	}()
	if _, err := srv.DB.Exec(`INSERT INTO tracks (title, duration_ms, storage_key, deezer_id) VALUES ('Album Track One', 180000, 'b.m4a', '501')`); err != nil {
		t.Fatal(err)
	}
	onDisk, _ := srv.MediaSigner.PathURL(streamPath("501"))
	notQueued, _ := srv.MediaSigner.PathURL(streamPath("888"))
	for _, c := range []struct {
		what, url string
		status    int
	}{
		{"the audio", link.URL, http.StatusOK},
		{"the way to the file on disk", onDisk, http.StatusFound},
		{"a song nobody asked for", notQueued, http.StatusNotFound},
		{"a link that isn't ours", streamPath("12345") + "?st=x&e=1", http.StatusForbidden},
	} {
		res := getAudio(t, ts.URL+c.url, "")
		if got := res.Header.Get("Access-Control-Allow-Origin"); res.StatusCode != c.status || got != "*" {
			t.Errorf("%s: status %d, want %d, allowed origin %q, want *", c.what, res.StatusCode, c.status, got)
		}
	}
}

func TestDeezerStream_LibraryTrackUsesMedia(t *testing.T) {
	srv, ts, token, src := newStreamTestServer(t)
	var artistID, albumID, trackID string
	srv.DB.QueryRow(`INSERT INTO artists (name, deezer_id) VALUES ('A', '1') RETURNING id`).Scan(&artistID)
	srv.DB.QueryRow(`INSERT INTO albums (artist_id, title, deezer_id) VALUES ($1, 'B', '9') RETURNING id`, artistID).Scan(&albumID)
	srv.DB.QueryRow(`INSERT INTO tracks (album_id, title, duration_ms, storage_key, gain_db, deezer_id)
	                 VALUES ($1, 'C', 1, 'abc.m4a', -3.5, '12345') RETURNING id`, albumID).Scan(&trackID)

	code, link := getStreamURL(t, ts, token, "12345")
	if code != http.StatusOK || link.TrackID != trackID || link.GainDB != -3.5 ||
		!strings.HasPrefix(link.URL, "/media/abc.m4a?st=") {
		t.Fatalf("stream url for a library track: %d %+v", code, link)
	}

	streamLink, _ := srv.MediaSigner.PathURL("/api/stream/deezer/12345")
	res := getAudio(t, ts.URL+streamLink, "")
	if res.StatusCode != http.StatusFound || !strings.HasPrefix(res.Header.Get("Location"), "/media/abc.m4a?st=") {
		t.Errorf("stream of a library track: %d → %q, want redirect to /media", res.StatusCode, res.Header.Get("Location"))
	}
	if n := src.calls.Load(); n != 0 {
		t.Errorf("source opened %d times for a library track", n)
	}
}

func TestDeezerStream_FailureReleasesJob(t *testing.T) {
	srv, ts, token, src := newStreamTestServer(t)
	src.err = errors.New("Unable to connect to proxy")
	_, link := getStreamURL(t, ts, token, "12345")

	res := getAudio(t, ts.URL+link.URL, "")
	if res.StatusCode != http.StatusBadGateway {
		t.Errorf("status %d, want 502", res.StatusCode)
	}
	waitFor(t, "job release", func() bool {
		var released bool
		srv.DB.QueryRow(`SELECT hold_until IS NULL FROM ingest_jobs WHERE id = $1`, link.JobID).Scan(&released)
		return released
	})
	if _, err := os.Stat(ingest.PrefetchPath(srv.Streams.StagingDir, link.JobID)); !os.IsNotExist(err) {
		t.Errorf("prefetch file after a failed stream: %v", err)
	}
	if job, err := ingest.ClaimNextJob(srv.DB); err != nil || job == nil || job.ID != link.JobID {
		t.Errorf("ClaimNextJob after a failed stream = %+v, %v; want the worker to try the song", job, err)
	}
}

func TestDeezerStream_MissingSongIsNotSearchedForAgainByTheWorker(t *testing.T) {
	srv, ts, token, src := newStreamTestServer(t)
	src.err = fmt.Errorf("youtube search returned no results: %w", ytdlp.ErrNoMatch)
	_, link := getStreamURL(t, ts, token, "12345")
	getAudio(t, ts.URL+link.URL, "").Body.Close()
	waitFor(t, "job release", func() bool {
		var released bool
		srv.DB.QueryRow(`SELECT hold_until IS NULL FROM ingest_jobs WHERE id = $1`, link.JobID).Scan(&released)
		return released
	})
	if job, err := ingest.ClaimNextJob(srv.DB); err != nil || job != nil {
		t.Errorf("ClaimNextJob = %+v, %v; the worker would repeat the search that has just found nothing", job, err)
	}
	var status, text string
	var attempts int
	if err := srv.DB.QueryRow(`SELECT status, COALESCE(error, ''), attempts FROM ingest_jobs WHERE id = $1`, link.JobID).Scan(&status, &text, &attempts); err != nil {
		t.Fatal(err)
	}
	if status != "failed" || ingest.FailureKind(text) != "not_found" || attempts != 1 {
		t.Errorf("job: %s %q, attempts %d; want it on the Not found page after one attempt", status, text, attempts)
	}
}

func TestDeezerStream_WorkerStillTriesAKnownVideo(t *testing.T) {
	srv, ts, token, src := newStreamTestServer(t)
	if _, err := srv.enqueueTrack(userIDOf(t, ts.Config.Handler, token), "12345"); err != nil {
		t.Fatal(err)
	}
	if _, err := srv.DB.Exec(`UPDATE ingest_jobs SET known_video_id = 'oldVideo' WHERE source_ref = 'deezer:12345'`); err != nil {
		t.Fatal(err)
	}
	src.err = ytdlp.ErrNoMatch
	_, link := getStreamURL(t, ts, token, "12345")
	if want := <-src.want; want.VideoID != "oldVideo" || !want.SearchIfVideoFails {
		t.Fatalf("the stream asked for %+v", want)
	}
	getAudio(t, ts.URL+link.URL, "").Body.Close()
	var job *ingest.Job
	waitFor(t, "the worker's turn", func() bool {
		job, _ = ingest.ClaimNextJob(srv.DB)
		return job != nil
	})
	if job.KnownVideoID.String != "oldVideo" || !srv.Streams.recentlyNotFound("12345") {
		t.Errorf("job %+v, not found = %v; want the worker to try the video and the listener to hear why it skips", job, srv.Streams.recentlyNotFound("12345"))
	}
}

func TestDeezerStream_NotFoundIsRemembered(t *testing.T) {
	srv, ts, token, src := newStreamTestServer(t)
	src.err = ytdlp.ErrNoMatch
	_, link := getStreamURL(t, ts, token, "12345")
	getAudio(t, ts.URL+link.URL, "").Body.Close()
	waitFor(t, "job release", func() bool {
		var released bool
		srv.DB.QueryRow(`SELECT hold_until IS NULL FROM ingest_jobs WHERE id = $1`, link.JobID).Scan(&released)
		return released
	})
	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/stream/deezer/12345/url", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var body struct{ Reason string }
	json.NewDecoder(res.Body).Decode(&body)
	res.Body.Close()
	if res.StatusCode != http.StatusNotFound || body.Reason != "not_found" {
		t.Fatalf("second request: %d %+v", res.StatusCode, body)
	}
	again := getAudio(t, ts.URL+link.URL, "")
	again.Body.Close()
	if again.StatusCode != http.StatusNotFound || src.calls.Load() != 1 {
		t.Errorf("a link prepared earlier: %d after %d searches, want 404 after one", again.StatusCode, src.calls.Load())
	}
	srv.Streams.clearNotFound("12345")
	if srv.Streams.recentlyNotFound("12345") {
		t.Fatal("cleared")
	}
}

func TestStreamURL_TouchesLastPlayed(t *testing.T) {
	db, router, token, srv := newTestServer(t)
	srv.MediaSigner = &media.Signer{Secret: "s3cret", TTL: time.Minute}
	var artistID, albumID, trackID string
	db.QueryRow(`INSERT INTO artists (name, deezer_id) VALUES ('A', '1') RETURNING id`).Scan(&artistID)
	db.QueryRow(`INSERT INTO albums (artist_id, title, deezer_id) VALUES ($1, 'Al', '9') RETURNING id`, artistID).Scan(&albumID)
	db.QueryRow(`INSERT INTO tracks (album_id, artist_id, title, duration_ms, storage_key, deezer_id, last_played_at)
	             VALUES ($1, $2, 'S', 1000, 'a.m4a', '12345', now() - interval '5 days') RETURNING id`, albumID, artistID).Scan(&trackID)
	call(t, router, "GET", "/api/tracks/"+trackID+"/stream-url", token, "", http.StatusOK)
	var fresh bool
	db.QueryRow(`SELECT last_played_at > now() - interval '1 minute' FROM tracks WHERE id = $1`, trackID).Scan(&fresh)
	if !fresh {
		t.Fatal("last_played_at not updated")
	}
}

func TestParseRange(t *testing.T) {
	cases := []struct {
		header     string
		start, end int64
		ok         bool
	}{
		{"bytes=0-", 0, 999, true},
		{"bytes=0-1", 0, 1, true},
		{"bytes=500-2000", 500, 999, true},
		{"bytes=-100", 900, 999, true},
		{"bytes=-5000", 0, 999, true},
		{"bytes=1000-", 0, 0, false},
		{"bytes=5-4", 0, 0, false},
		{"bytes=0-1,5-6", 0, 0, false},
		{"items=0-1", 0, 0, false},
		{"bytes=x-", 0, 0, false},
	}
	for _, c := range cases {
		start, end, ok := parseRange(c.header, 1000)
		if ok != c.ok || (ok && (start != c.start || end != c.end)) {
			t.Errorf("parseRange(%q) = %d, %d, %v; want %d, %d, %v", c.header, start, end, ok, c.start, c.end, c.ok)
		}
	}
}

func TestDeezerStream_SameRecordingPlaysFromLibrary(t *testing.T) {
	srv, ts, token, src := newStreamTestServer(t)
	var artistID, albumID, twinID string
	srv.DB.QueryRow(`INSERT INTO artists (name, deezer_id) VALUES ('Test Artist', '1') RETURNING id`).Scan(&artistID)
	srv.DB.QueryRow(`INSERT INTO albums (artist_id, title, deezer_id) VALUES ($1, 'Single', '8') RETURNING id`, artistID).Scan(&albumID)
	srv.DB.QueryRow(`INSERT INTO tracks (album_id, artist_id, title, duration_ms, storage_key, gain_db, deezer_id, isrc)
	                 VALUES ($1, $2, 'Test Song', 200000, 'single.m4a', -1.5, '999', 'TEST00000001') RETURNING id`, albumID, artistID).Scan(&twinID)

	code, r := getStreamURL(t, ts, token, "12345")
	if code != http.StatusAccepted && code != http.StatusOK {
		t.Fatalf("status %d", code)
	}
	if r.TrackID != twinID || !strings.HasPrefix(r.URL, "/media/single.m4a?") || r.GainDB != -1.5 {
		t.Fatalf("want the library file of the same recording, got %+v", r)
	}
	select {
	case w := <-src.want:
		t.Fatalf("YouTube was asked for %+v", w)
	case <-time.After(200 * time.Millisecond):
	}
	var isrc string
	srv.DB.QueryRow(`SELECT isrc FROM ingest_jobs WHERE source_ref = 'deezer:12345'`).Scan(&isrc)
	if isrc != "TEST00000001" {
		t.Errorf("job isrc = %q", isrc)
	}
}

func TestStreamHub_FreeSlotGoesToTheSongSomeoneListensTo(t *testing.T) {
	started, finish := make(chan string, 1), make(chan struct{})
	hub := &StreamHub{Dir: t.TempDir()}
	hub.Source = func(ctx context.Context, want ytdlp.Want) (string, io.ReadCloser, error) {
		started <- want.Title
		<-finish
		return "vid", io.NopCloser(strings.NewReader("sound")), nil
	}
	downloads := map[string]*streamDownload{}
	for _, song := range []string{"1", "2", "3", "4", "5", "6", "7", "8"} {
		downloads[song] = hub.get(nil, song, streamJob{want: ytdlp.Want{Title: song}})
	}
	for range streamMaxDownloads {
		if song := <-started; song > "3" {
			t.Fatalf("song %s started before the first three", song)
		}
	}

	listen := func(song string) (leave func()) {
		ctx, cancel := context.WithCancel(context.Background())
		left := make(chan struct{})
		go func() {
			defer close(left)
			serveGrowingFile(httptest.NewRecorder(), httptest.NewRequest("GET", "/", nil).WithContext(ctx), downloads[song])
		}()
		waitFor(t, "the listener", func() bool { return downloads[song].readers.Load() == 1 })
		return func() {
			cancel()
			<-left
		}
	}
	listen("4")()
	defer listen("5")()

	var order []string
	for range 5 {
		finish <- struct{}{}
		order = append(order, <-started)
	}
	if want := []string{"5", "8", "7", "6", "4"}; !slices.Equal(order, want) {
		t.Errorf("after the first three came %v, want %v: the song with a listener, then the newest", order, want)
	}
	close(finish)
	for song, d := range downloads {
		if st, _ := d.wait(context.Background(), func(st streamState) bool { return st.done || st.err != nil }); st.err != nil {
			t.Errorf("song %s: %v", song, st.err)
		}
	}
}

func TestStreamHub_SongThatWaitedTooLongLeavesTheLine(t *testing.T) {
	finish := make(chan struct{})
	hub := &StreamHub{Dir: t.TempDir()}
	hub.Source = func(ctx context.Context, want ytdlp.Want) (string, io.ReadCloser, error) {
		<-finish
		return "vid", io.NopCloser(strings.NewReader("sound")), nil
	}
	for i := range streamMaxDownloads {
		hub.get(nil, fmt.Sprint(i), streamJob{})
	}
	late := &streamDownload{turn: make(chan struct{})}
	hub.mu.Lock()
	hub.lineUp(late)
	hub.mu.Unlock()
	expired, cancel := context.WithCancel(context.Background())
	cancel()
	if err := hub.waitTurn(expired, late); !errors.Is(err, context.Canceled) {
		t.Fatalf("waitTurn = %v, want the context's error", err)
	}
	close(finish)
	waitFor(t, "free slots", func() bool {
		hub.mu.Lock()
		defer hub.mu.Unlock()
		return hub.running == 0 && len(hub.waiting) == 0
	})
}

func TestStreamStartLimit(t *testing.T) {
	var l streamStartLimit
	now := time.Now()
	for i := range streamStartsPerWindow {
		if !l.allow("a", now) {
			t.Fatalf("start %d refused", i)
		}
	}
	if l.allow("a", now) {
		t.Error("over the limit: allowed")
	}
	if !l.allow("b", now) {
		t.Error("another user was refused")
	}
	if !l.allow("a", now.Add(streamStartWindow)) {
		t.Error("the next window was refused")
	}
}

func TestDeezerStream_RefusedWhenDiskIsLow(t *testing.T) {
	srv, ts, token, src := newStreamTestServer(t)
	freeSpace = func(string) (uint64, error) { return minFreeSpace - 1, nil }

	code, link := getStreamURL(t, ts, token, "12345")
	if code != http.StatusServiceUnavailable || link.URL != "" {
		t.Fatalf("stream url on a nearly full disk: %d %+v", code, link)
	}
	if n := src.calls.Load(); n != 0 {
		t.Errorf("downloads started: %d", n)
	}
	var status string
	var held bool
	if err := srv.DB.QueryRow(`SELECT status, hold_until IS NOT NULL FROM ingest_jobs WHERE source_ref = 'deezer:12345'`).Scan(&status, &held); err != nil {
		t.Fatal(err)
	}
	if status != "pending" || held {
		t.Errorf("job: status %s, held %v; want pending and free for the worker", status, held)
	}
}

func TestDeezerStream_NewSongsLimitedPerUser(t *testing.T) {
	srv, ts, admin, _ := newStreamTestServer(t)
	user := invitedUser(t, ts.Config.Handler, admin, "stream-heavy")
	var id string
	if err := srv.DB.QueryRow(`SELECT id FROM users WHERE username = 'stream-heavy'`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	for srv.streamStarts.allow(id, time.Now()) {
	}
	if code, _ := getStreamURL(t, ts, user, "12345"); code != http.StatusTooManyRequests {
		t.Errorf("over the limit: status %d, want 429", code)
	}
}
