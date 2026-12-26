package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/lib/pq"

	"kaikku/internal/deezer"
	"kaikku/internal/ingest"
)

type tracklistTrack struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	Album   string `json:"album"`
	TrackNo int    `json:"track_no"`
	DiscNo  int    `json:"disc_no"`
}

func albumTracklist(t *testing.T, router http.Handler, token string) []tracklistTrack {
	t.Helper()
	var page struct{ Tracks []tracklistTrack }
	getJSON(t, router, "/api/discover/albums/77", token, false, &page)
	return page.Tracks
}

func trackIDs(tracks []tracklistTrack) string {
	s := ""
	for _, t := range tracks {
		s += t.ID + " "
	}
	return s
}

func TestAlbumTracklist_ReorderAndReplace(t *testing.T) {
	db, router, token := newTestRouter(t)
	var id string
	if err := json.Unmarshal(postJSON(router, "/api/albums/deezer/77/claim", "", token).Body.Bytes(), &struct{ ID *string }{&id}); err != nil || id == "" {
		t.Fatalf("claim: %v", err)
	}

	put(t, router, "/api/albums/"+id, token, `{"title":"Compilation","tracklist":["502","501"]}`, http.StatusOK)
	if got := trackIDs(albumTracklist(t, router, token)); got != "502 501 " {
		t.Fatalf("reordered: %s", got)
	}

	replace := func(body string, want int) {
		t.Helper()
		if rec := postJSON(router, "/api/albums/deezer/77/tracklist/replace", body, token); rec.Code != want {
			t.Fatalf("replace %s: %d %s, want %d", body, rec.Code, rec.Body.String(), want)
		}
	}
	replace(`{"track":"501","with":"12345"}`, http.StatusOK)
	tracks := albumTracklist(t, router, token)
	if trackIDs(tracks) != "502 12345 " {
		t.Fatalf("replaced: %s", trackIDs(tracks))
	}
	if got := tracks[1]; got.Album != "Compilation" || got.DiscNo != 2 || got.TrackNo != 2 {
		t.Errorf("track from another release: %+v", got)
	}
	replace(`{"track":"502","with":"404"}`, http.StatusBadRequest)
	replace(`{"track":"502","with":"12345"}`, http.StatusBadRequest)
	replace(`{"track":"501","with":"888"}`, http.StatusBadRequest)

	var edited struct{ Edited bool }
	getJSON(t, router, "/api/albums/"+id, token, false, &edited)
	if !edited.Edited {
		t.Error("an album with its own tracklist must be marked edited")
	}

	put(t, router, "/api/albums/"+id, token, `{"title":"Compilation","tracklist":["501","502"]}`, http.StatusOK)
	var n int
	db.QueryRow(`SELECT count(*) FROM albums WHERE id = $1 AND tracklist IS NULL`, id).Scan(&n)
	if n != 1 {
		t.Error("tracklist equal to Deezer's must clear the edit")
	}
	put(t, router, "/api/albums/"+id, token, `{"title":"Compilation","tracklist":["501","501"]}`, http.StatusBadRequest)

	put(t, router, "/api/albums/"+id, token, `{"title":"Compilation","tracklist":["502"]}`, http.StatusOK)
	if rec := postJSON(router, "/api/albums/"+id+"/reset", "", token); rec.Code != http.StatusOK {
		t.Fatalf("reset: %d %s", rec.Code, rec.Body.String())
	}
	if got := trackIDs(albumTracklist(t, router, token)); got != "501 502 " {
		t.Errorf("after reset: %s", got)
	}
}

func TestArrangeTracks_DeezerAddedTracksGoLast(t *testing.T) {
	_, _, _, srv := newTestServer(t)
	own := []deezer.Track{{ID: "501"}, {ID: "502"}, {ID: "503"}}
	got, err := srv.arrangeTracks(viewer{}, own, []string{"502", "501"}, []string{"501", "502"})
	if err != nil {
		t.Fatal(err)
	}
	ids := ""
	for _, t := range got {
		ids += t.ID + " "
	}
	if ids != "502 501 503 " {
		t.Errorf("got %s", ids)
	}
}

func TestReplacedDiscs_SwappedSongTakesTheDiscOfTheOneItReplaced(t *testing.T) {
	album := []deezer.Track{{ID: "1", DiscNo: 1}, {ID: "2", DiscNo: 1}, {ID: "3", DiscNo: 2}, {ID: "4", DiscNo: 2}}
	from := []string{"1", "2", "3", "4"}
	cases := []struct {
		list []string
		want string
	}{
		{[]string{"1", "2", "x", "4"}, "map[x:2]"},
		{[]string{"1", "x", "y", "4"}, "map[x:1 y:2]"},
		{[]string{"1", "2", "3", "4", "z"}, "map[]"},
		{[]string{"x", "1", "2", "4"}, "map[]"},
	}
	for _, c := range cases {
		if got := fmt.Sprint(replacedDiscs(album, c.list, from)); got != c.want {
			t.Errorf("%v: %s, want %s", c.list, got, c.want)
		}
	}

	tracks := []deezer.Track{
		{ID: "1", AlbumID: "9", DiscNo: 1}, {ID: "2", AlbumID: "9", DiscNo: 1},
		{ID: "x", AlbumID: "8", DiscNo: 1}, {ID: "4", AlbumID: "9", DiscNo: 2},
	}
	renumber(tracks, "9", map[string]int{"x": 2})
	got := ""
	for _, t := range tracks {
		got += fmt.Sprintf("%s:%d.%d ", t.ID, t.DiscNo, t.TrackNo)
	}
	if got != "1:1.1 2:1.2 x:2.1 4:2.2 " {
		t.Errorf("renumbered: %s", got)
	}
}

func TestTracklistPlayCountsForTheAlbum(t *testing.T) {
	db, router, token := newTestRouter(t)
	var id string
	if err := json.Unmarshal(postJSON(router, "/api/albums/deezer/77/claim", "", token).Body.Bytes(), &struct{ ID *string }{&id}); err != nil || id == "" {
		t.Fatalf("claim: %v", err)
	}
	put(t, router, "/api/albums/"+id, token, `{"title":"Compilation","tracklist":["12345","502"]}`, http.StatusOK)
	call(t, router, "POST", "/api/me/plays", token, `{"deezer_id":"12345","context":{"kind":"album","id":"77"}}`, http.StatusOK)

	var albumID, album string
	db.QueryRow(`SELECT meta->>'album_id', meta->>'album' FROM plays WHERE deezer_id = '12345'`).Scan(&albumID, &album)
	if albumID != "77" || album != "Compilation" {
		t.Errorf("play snapshot: album %s %q, want 77 Compilation", albumID, album)
	}

	db.Exec(`UPDATE plays SET meta = meta || '{"album_id":"9","album":"Test Album","cover_url":"http://example.com/cover.jpg"}'`)
	var recent struct {
		Items []struct {
			Album *struct {
				ID       string `json:"id"`
				Title    string `json:"title"`
				CoverURL string `json:"cover_url"`
			}
		}
	}
	json.Unmarshal(call(t, router, "GET", "/api/me/recent", token, "", http.StatusOK), &recent)
	if len(recent.Items) != 1 || recent.Items[0].Album == nil || recent.Items[0].Album.Title != "Compilation" ||
		!strings.Contains(recent.Items[0].Album.CoverURL, "comp") {
		t.Errorf("recent: %+v", recent.Items)
	}
}

func TestAlbumTracklist_TakesKaikkuTracks(t *testing.T) {
	db, router, token := newTestRouter(t)
	listener := invitedUser(t, router, token, "listener")
	var id string
	if err := json.Unmarshal(postJSON(router, "/api/albums/deezer/77/claim", "", token).Body.Bytes(), &struct{ ID *string }{&id}); err != nil || id == "" {
		t.Fatalf("claim: %v", err)
	}
	admin := userIDOf(t, router, token)
	rel := seedOwnRelease(t, db, admin, false)
	draft := seedOwnRelease(t, db, admin, true)

	put(t, router, "/api/albums/"+id, token, `{"title":"Compilation","tracklist":["501","502","`+rel.tracks[0]+`","`+draft.tracks[0]+`"]}`, http.StatusOK)
	tracks := albumTracklist(t, router, token)
	if got, want := trackIDs(tracks), "501 502 "+rel.tracks[0]+" "+draft.tracks[0]+" "; got != want {
		t.Fatalf("with kaikku tracks: %s, want %s", got, want)
	}
	if tracks[2].Album != "Compilation" {
		t.Errorf("kaikku track shows album %q, want the Deezer release", tracks[2].Album)
	}
	if got, want := trackIDs(albumTracklist(t, router, listener)), "501 502 "+rel.tracks[0]+" "; got != want {
		t.Errorf("listener sees %s, want %s without the draft", got, want)
	}

	if rec := postJSON(router, "/api/albums/deezer/77/tracklist/replace", `{"track":"`+rel.tracks[0]+`","with":"`+rel.tracks[1]+`"}`, token); rec.Code != http.StatusOK {
		t.Fatalf("replace with a kaikku track: %d %s", rec.Code, rec.Body.String())
	}
	if got, want := trackIDs(albumTracklist(t, router, token)), "501 502 "+rel.tracks[1]+" "+draft.tracks[0]+" "; got != want {
		t.Errorf("after replace: %s, want %s", got, want)
	}

	put(t, router, "/api/albums/"+id, token, `{"title":"Compilation","tracklist":["501","k999999"]}`, http.StatusBadRequest)
}

func fakeAudioProcessing(t *testing.T) {
	t.Helper()
	freeSpace = func(string) (uint64, error) { return 50 << 30, nil }
	probeUpload = func(context.Context, string) (*ingest.UploadInfo, error) {
		return &ingest.UploadInfo{Duration: 2}, nil
	}
	prepareUpload = func(_ context.Context, _, dst string, _ *ingest.UploadInfo) (float64, float64, int, error) {
		return -14, 0, 2000, os.WriteFile(dst, []byte("audio"), 0o644)
	}
	t.Cleanup(func() {
		freeSpace, probeUpload, prepareUpload = statFree, ingest.ProbeUpload, ingest.PrepareUpload
	})
}

func TestAlbumTracklist_UploadedBonusTrack(t *testing.T) {
	db, router, token, srv := newTestServer(t)
	srv.StorageDir = t.TempDir()
	fakeAudioProcessing(t)
	listener := invitedUser(t, router, token, "listener")
	var id string
	if err := json.Unmarshal(postJSON(router, "/api/albums/deezer/77/claim", "", token).Body.Bytes(), &struct{ ID *string }{&id}); err != nil || id == "" {
		t.Fatalf("claim: %v", err)
	}
	db.Exec(`INSERT INTO tracks (deezer_id, album_id, title, duration_ms, storage_key) VALUES ('501', $1, 'Album Track One', 180000, 'a.m4a')`, id)
	if rec := adminRequest(router, "PUT", "/api/me/liked/501", listener, nil, ""); rec.Code >= 300 {
		t.Fatalf("like: %d %s", rec.Code, rec.Body.String())
	}
	var likedBefore string
	db.QueryRow(`SELECT meta::text FROM liked_tracks WHERE deezer_id = '501'`).Scan(&likedBefore)

	path := "/api/albums/deezer/77/tracklist/audio?name=03%20-%20Bonus.wav"
	if rec := uploadAudio(router, listener, path, []byte("RIFF")); rec.Code != http.StatusForbidden {
		t.Fatalf("listener upload: %d", rec.Code)
	}
	rec := uploadAudio(router, token, path, []byte("RIFF"))
	if rec.Code != http.StatusCreated {
		t.Fatalf("upload: %d %s", rec.Code, rec.Body.String())
	}
	var added struct{ Track deezer.Track }
	json.Unmarshal(rec.Body.Bytes(), &added)
	bonus := added.Track
	if !isLocalID(bonus.ID) || bonus.Title != "Bonus" || bonus.AlbumID != "77" || bonus.ArtistID != "5080" ||
		bonus.DurationMs != 2000 || !strings.Contains(bonus.CoverURL, "comp") {
		t.Fatalf("uploaded track = %+v", bonus)
	}

	for _, who := range []string{token, listener} {
		tracks := albumTracklist(t, router, who)
		if got, want := trackIDs(tracks), "501 502 "+bonus.ID+" "; got != want {
			t.Fatalf("tracklist: %s, want %s", got, want)
		}
		if tracks[2].Album != "Compilation" || tracks[2].DiscNo != 2 || tracks[2].TrackNo != 2 {
			t.Errorf("bonus track in the release: %+v", tracks[2])
		}
	}

	put(t, router, "/api/albums/"+id, token, `{"title":"Compilation","tracklist":["`+bonus.ID+`","501","502"]}`, http.StatusOK)
	if got, want := trackIDs(albumTracklist(t, router, listener)), bonus.ID+" 501 502 "; got != want {
		t.Errorf("dragged: %s, want %s", got, want)
	}

	trackPath := "/api/uploads/tracks/" + bonus.ID
	call(t, router, "PUT", trackPath, listener, `{"title":"Mine now"}`, http.StatusForbidden)
	var st struct {
		Title          string
		Artists        []struct{ ID string }
		AlbumID        string                `json:"album_id"`
		ReleaseArtists []struct{ ID string } `json:"release_artists"`
	}
	json.Unmarshal(call(t, router, "PUT", trackPath, token, `{"title":"Renamed Bonus","artists":null}`, http.StatusOK), &st)
	if st.Title != "Renamed Bonus" || st.Artists != nil || st.AlbumID != "77" || len(st.ReleaseArtists) != 1 || st.ReleaseArtists[0].ID != "5080" {
		t.Errorf("renamed = %+v", st)
	}
	if tracks := albumTracklist(t, router, listener); tracks[0].ID != bonus.ID || tracks[0].Title != "Renamed Bonus" {
		t.Errorf("listener sees %+v", tracks[0])
	}
	var likedAfter string
	db.QueryRow(`SELECT meta::text FROM liked_tracks WHERE deezer_id = '501'`).Scan(&likedAfter)
	if likedAfter != likedBefore {
		t.Errorf("a Deezer track's snapshot changed with the bonus track: %s, was %s", likedAfter, likedBefore)
	}

	found, err := srv.searchLocal(viewer{}, "Renamed Bonus", 10)
	if err != nil || len(found.tracks) != 1 {
		t.Errorf("search finds %+v, %v", found.tracks, err)
	}

	call(t, router, "DELETE", trackPath, listener, "", http.StatusForbidden)
	call(t, router, "DELETE", trackPath, token, "", http.StatusNoContent)
	if got := trackIDs(albumTracklist(t, router, listener)); got != "501 502 " {
		t.Errorf("after delete: %s", got)
	}
	var n int
	db.QueryRow(`SELECT count(*) FROM tracks WHERE deezer_id = $1`, bonus.ID).Scan(&n)
	if n != 0 {
		t.Error("the deleted bonus track is still stored")
	}
}

func TestAlbumTracklist_SongUploadedDuringASaveStays(t *testing.T) {
	db, router, token, srv := newTestServer(t)
	srv.StorageDir = t.TempDir()
	fakeAudioProcessing(t)
	draft := seedOwnRelease(t, db, userIDOf(t, router, token), true).tracks[0]
	upload := func(name string) string {
		t.Helper()
		rec := uploadAudio(router, token, "/api/albums/deezer/77/tracklist/audio?name="+name+".wav", []byte("RIFF"))
		var added struct{ Track struct{ ID string } }
		json.Unmarshal(rec.Body.Bytes(), &added)
		if rec.Code != http.StatusCreated || added.Track.ID == "" {
			t.Fatalf("upload: %d %s", rec.Code, rec.Body.String())
		}
		return added.Track.ID
	}
	first := upload("First")
	var id string
	if err := db.QueryRow(`SELECT id FROM albums WHERE deezer_id = '77'`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	save := func(want string, songs ...string) {
		t.Helper()
		put(t, router, "/api/albums/"+id, token, `{"title":"Compilation","tracklist":["`+strings.Join(songs, `","`)+`"]}`, http.StatusOK)
		if got := strings.Join(mustIDs(db, `SELECT unnest(coalesce(tracklist, tracklist_from)) FROM albums WHERE id = $1`, id), " "); got != want {
			t.Errorf("saved %v: the release has %q, want %q", songs, got, want)
		}
	}
	save("502 888 "+draft+" 501 "+first, "502", "888", draft, "501", first)
	second := upload("Second")
	save("501 "+first+" 502 "+second, "501", first, "502")
	save("502 501 "+first+" "+second, "502", "501")

	call(t, router, "DELETE", "/api/uploads/tracks/"+first, token, "", http.StatusNoContent)
	save("501 888 "+second, "501", "888")
	if rec := postJSON(router, "/api/albums/"+id+"/reset", "", token); rec.Code != http.StatusOK {
		t.Fatalf("reset: %d %s", rec.Code, rec.Body.String())
	}
	save("502 501", "502", "501")
	put(t, router, "/api/albums/"+id, token, `{"title":"Compilation","tracklist":[]}`, http.StatusBadRequest)
}

func TestAlbumTracklist_UploadAndSaveAtTheSameMoment(t *testing.T) {
	db, router, token, srv := newTestServer(t)
	srv.StorageDir = t.TempDir()
	fakeAudioProcessing(t)
	if rec := uploadAudio(router, token, "/api/albums/deezer/77/tracklist/audio?name=First.wav", []byte("RIFF")); rec.Code != http.StatusCreated {
		t.Fatalf("upload: %d %s", rec.Code, rec.Body.String())
	}
	var id string
	if err := db.QueryRow(`SELECT id FROM albums WHERE deezer_id = '77'`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	first := mustIDs(db, `SELECT deezer_id FROM tracks WHERE album_id = $1`, id)[0]
	arrive := func(q interface {
		QueryRow(string, ...any) *sql.Row
	}) (added string) {
		t.Helper()
		if err := q.QueryRow(`INSERT INTO tracks (deezer_id, album_id, title, duration_ms, storage_key, isrc, edited)
			SELECT 'k' || nextval('kaikku_ids'), $1, 'Bonus', 1000, md5(random()::text), '', true RETURNING deezer_id`, id).Scan(&added); err != nil {
			t.Fatal(err)
		}
		return added
	}
	expect := func(what string, want ...string) {
		t.Helper()
		if got := mustIDs(db, `SELECT unnest(tracklist) FROM albums WHERE id = $1`, id); !slices.Equal(got, want) {
			t.Errorf("%s: %v, want %v", what, got, want)
		}
	}

	var second string
	var saved *httptest.ResponseRecorder
	whileAlbumIsLocked(t, db, "77", func() {
		saved = adminRequest(router, "PUT", "/api/albums/"+id, token, []byte(`{"title":"Compilation","tracklist":["502","501","`+first+`"]}`), "application/json")
	}, func(tx *sql.Tx) {
		second = arrive(tx)
		if _, err := tx.Exec(`UPDATE albums SET tracklist = tracklist || $2::text WHERE id = $1`, id, second); err != nil {
			t.Fatal(err)
		}
	})
	if saved.Code != http.StatusOK {
		t.Fatalf("save: %d %s", saved.Code, saved.Body.String())
	}
	expect("a song that arrived while the order was being saved", "502", "501", first, second)

	third := arrive(db)
	album, err := srv.Deezer.GetAlbum("77")
	if err != nil {
		t.Fatal(err)
	}
	whileAlbumIsLocked(t, db, "77", func() { err = srv.appendToTracklist(viewer{admin: true}, album, third) }, func(tx *sql.Tx) {
		if _, err := tx.Exec(`UPDATE albums SET tracklist = $2 WHERE id = $1`, id, pq.Array([]string{second, first, "501", "502"})); err != nil {
			t.Fatal(err)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	expect("an order saved while a song was arriving", second, first, "501", "502", third)
}

func TestAlbumTracklist_SongThatFailedToLoadStays(t *testing.T) {
	db, router, token, srv := newTestServer(t)
	srv.StorageDir = t.TempDir()
	fakeAudioProcessing(t)
	author := invitedUser(t, router, token, "draft-author")
	draft := seedOwnRelease(t, db, userIDOf(t, router, author), true).tracks[0]
	var id string
	if err := json.Unmarshal(postJSON(router, "/api/albums/deezer/77/claim", "", token).Body.Bytes(), &struct{ ID *string }{&id}); err != nil || id == "" {
		t.Fatalf("claim: %v", err)
	}
	if _, err := db.Exec(`UPDATE albums SET tracklist = $2, tracklist_from = '{501,502}' WHERE id = $1`, id, "{501,999999,404,"+draft+",502}"); err != nil {
		t.Fatal(err)
	}
	expect := func(after string, want ...string) {
		t.Helper()
		if got := mustIDs(db, `SELECT unnest(tracklist) FROM albums WHERE id = $1`, id); !slices.Equal(got, want) {
			t.Fatalf("saved after %s: %v, want %v", after, got, want)
		}
	}
	replace := func(track, with string) {
		t.Helper()
		if rec := postJSON(router, "/api/albums/deezer/77/tracklist/replace", `{"track":"`+track+`","with":"`+with+`"}`, token); rec.Code != http.StatusOK {
			t.Fatalf("replace %s: %d %s", track, rec.Code, rec.Body.String())
		}
	}

	replace("501", "888")
	expect("a replaced song", "888", "999999", "404", draft, "502")

	rec := uploadAudio(router, token, "/api/albums/deezer/77/tracklist/audio?name=Bonus.wav", []byte("RIFF"))
	var added struct{ Track struct{ ID string } }
	json.Unmarshal(rec.Body.Bytes(), &added)
	bonus := added.Track.ID
	if rec.Code != http.StatusCreated || bonus == "" {
		t.Fatalf("upload: %d %s", rec.Code, rec.Body.String())
	}
	expect("an uploaded song", "888", "999999", "404", draft, "502", bonus)

	var editor struct{ Tracks []tracklistTrack }
	getJSON(t, router, "/api/discover/albums/77?edit=1", token, true, &editor)
	if got, want := trackIDs(editor.Tracks), "888 999999 404 "+draft+" 502 "+bonus+" "; got != want || editor.Tracks[1].Title != "999999" {
		t.Errorf("the editor gets %+v, want %s", editor.Tracks, want)
	}
	for who, get := range map[string]struct {
		path, token string
		adminMode   bool
	}{
		"admin mode": {"/api/discover/albums/77", token, true},
		"a listener": {"/api/discover/albums/77?edit=1", author, false},
	} {
		var page struct{ Tracks []tracklistTrack }
		getJSON(t, router, get.path, get.token, get.adminMode, &page)
		if got, want := trackIDs(page.Tracks), "888 "+draft+" 502 "+bonus+" "; got != want {
			t.Errorf("%s: the page has %s, want %s", who, got, want)
		}
	}

	put(t, router, "/api/albums/"+id, token, `{"title":"Compilation","tracklist":["502","404","999999","`+draft+`","888","`+bonus+`"]}`, http.StatusOK)
	expect("a new order", "502", "404", "999999", draft, "888", bonus)
	put(t, router, "/api/albums/"+id, token, `{"title":"Compilation","tracklist":["502","999998"]}`, http.StatusBadRequest)

	replace("999999", "501")
	expect("the unloaded song replaced", "502", "404", "501", draft, "888", bonus)
}

func TestAlbumTracklist_BonusTrackOutsideTheTracklistIsNotFound(t *testing.T) {
	db, router, token, srv := newTestServer(t)
	srv.StorageDir = t.TempDir()
	fakeAudioProcessing(t)
	rec := uploadAudio(router, token, "/api/albums/deezer/77/tracklist/audio?name=Hidden%20Gem.wav", []byte("RIFF"))
	if rec.Code != http.StatusCreated {
		t.Fatalf("upload: %d %s", rec.Code, rec.Body.String())
	}
	var id string
	db.QueryRow(`SELECT id FROM albums WHERE deezer_id = '77'`).Scan(&id)
	if rec := postJSON(router, "/api/albums/"+id+"/reset", "", token); rec.Code != http.StatusOK {
		t.Fatalf("reset: %d %s", rec.Code, rec.Body.String())
	}
	if got := trackIDs(albumTracklist(t, router, token)); got != "501 502 " {
		t.Errorf("after reset: %s", got)
	}
	if found, err := srv.searchLocal(viewer{}, "Hidden Gem", 10); err != nil || len(found.tracks) != 0 {
		t.Errorf("search finds %+v, %v", found.tracks, err)
	}
}

func TestAlbumTracklist_DeletedOnlySongLeavesTheReleaseEditable(t *testing.T) {
	db, router, token, srv := newTestServer(t)
	srv.StorageDir = t.TempDir()
	fakeAudioProcessing(t)
	if rec := postJSON(router, "/api/albums/deezer/77/claim", "", token); rec.Code != http.StatusOK {
		t.Fatalf("claim: %d %s", rec.Code, rec.Body.String())
	}
	leftByADeletedUpload := func() {
		t.Helper()
		if _, err := db.Exec(`UPDATE albums SET tracklist = NULL, tracklist_from = '{501,502}' WHERE deezer_id = '77'`); err != nil {
			t.Fatal(err)
		}
	}
	saved := func() string {
		return strings.Join(mustIDs(db, `SELECT unnest(tracklist) FROM albums WHERE deezer_id = '77'`), " ")
	}

	leftByADeletedUpload()
	if rec := postJSON(router, "/api/albums/deezer/77/tracklist/replace", `{"track":"501","with":"888"}`, token); rec.Code != http.StatusOK {
		t.Errorf("replace: %d %s", rec.Code, rec.Body.String())
	}
	if got := saved(); got != "888 502" {
		t.Errorf("after a replaced song: %s", got)
	}

	leftByADeletedUpload()
	rec := uploadAudio(router, token, "/api/albums/deezer/77/tracklist/audio?name=Bonus.wav", []byte("RIFF"))
	var added struct{ Track struct{ ID string } }
	json.Unmarshal(rec.Body.Bytes(), &added)
	if got, want := saved(), "501 502 "+added.Track.ID; rec.Code != http.StatusCreated || got != want {
		t.Errorf("after an upload: %d, %s, want %s", rec.Code, got, want)
	}
}
