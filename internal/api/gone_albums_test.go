package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"

	"kaikku/internal/deezer"
)

type goneAlbumTest struct {
	t      *testing.T
	db     *sql.DB
	router http.Handler
	token  string
	srv    *Server
	me     string
	dead   string
}

func newGoneAlbumTest(t *testing.T) *goneAlbumTest {
	t.Helper()
	db, router, token, srv, cdn := reissueServer(t)
	return &goneAlbumTest{
		t: t, db: db, router: router, token: token, srv: srv, me: userIDOf(t, router, token),
		dead: cdn + "/cover/dead",
	}
}

func (g *goneAlbumTest) exec(query string, args ...any) {
	g.t.Helper()
	if _, err := g.db.Exec(query, args...); err != nil {
		g.t.Fatal(err)
	}
}

func (g *goneAlbumTest) song(id, album, trackNo int, isrc string) string {
	return strings.Replace(savedSong(id, album, isrc, g.dead), "{", fmt.Sprintf(`{"track_no":%d,`, trackNo), 1)
}

func (g *goneAlbumTest) like(id, album, trackNo int, isrc string) {
	g.t.Helper()
	like(g.t, g.db, g.me, id, g.song(id, album, trackNo, isrc))
}

func (g *goneAlbumTest) played(id, album, trackNo, hoursAgo int) {
	g.t.Helper()
	g.exec(`INSERT INTO plays (user_id, deezer_id, meta, context_kind, context_id, played_at) VALUES ($1, $2, $3, 'album', $4, now() - $5 * interval '1 hour')`,
		g.me, fmt.Sprint(id), g.song(id, album, trackNo, "MOVED"), fmt.Sprint(album), hoursAgo)
}

func (g *goneAlbumTest) downloaded(id, album, trackNo int) {
	g.t.Helper()
	g.exec(`INSERT INTO ingest_jobs (source_ref, title, artist_name, artist_deezer_id, album_artist_name, album_artist_deezer_id,
			album_title, album_deezer_id, album_record_type, release_date, cover_url, track_no, duration_ms, status)
		VALUES ($1, $2, 'Test Artist', '1', 'Test Artist', '1', $3, $4, 'ep', '2020-02-03', $5, $6, 100000, 'done')`,
		fmt.Sprintf("deezer:%d", id), fmt.Sprintf("Job %d", id), fmt.Sprintf("Release %d", album), fmt.Sprint(album), g.dead, trackNo)
}

func (g *goneAlbumTest) inPlaylist(id, album, trackNo int) {
	g.t.Helper()
	var playlist struct{ ID string }
	json.Unmarshal(call(g.t, g.router, "POST", "/api/playlists", g.token, `{"title":"Mine"}`, http.StatusCreated), &playlist)
	g.exec(`INSERT INTO playlist_items (playlist_id, position, deezer_id, meta) VALUES ($1, 1, $2, $3)`,
		playlist.ID, fmt.Sprint(id), g.song(id, album, trackNo, ""))
}

type albumPageView struct {
	Album  deezer.Album
	Tracks []deezer.Track
	Gone   bool
}

func (p albumPageView) String() string {
	songs := make([]string, len(p.Tracks))
	for i, tr := range p.Tracks {
		songs[i] = tr.ID + " " + tr.Title
	}
	return fmt.Sprintf("%s %q by %s, gone %t: %s", p.Album.ID, p.Album.Title, p.Album.ArtistName, p.Gone, strings.Join(songs, ", "))
}

func (g *goneAlbumTest) page(id int) (p albumPageView) {
	g.t.Helper()
	json.Unmarshal(call(g.t, g.router, "GET", fmt.Sprintf("/api/discover/albums/%d", id), g.token, "", http.StatusOK), &p)
	return p
}

func TestAlbumDeletedFromDeezerOpensWithKnownSongs(t *testing.T) {
	g := newGoneAlbumTest(t)
	call(t, g.router, "GET", "/api/discover/albums/63", g.token, "", http.StatusNotFound)

	g.like(603, 63, 3, "DELETED")
	g.inPlaylist(607, 63, 2)
	g.downloaded(610, 63, 1)
	g.played(611, 63, 4, 1)
	g.like(604, 64, 1, "FINE")
	const want = `63 "Release 63" by Test Artist, gone true: 610 Job 610, 607 Song 607, 603 Song 603, 611 Song 611`
	page := g.page(63)
	if page.String() != want {
		t.Errorf("got  %s\nwant %s", page, want)
	}
	if page.Album.RecordType != "ep" || page.Album.ReleaseDate != "2020-02-03" || page.Tracks[2].TrackNo != 3 {
		t.Errorf("album %+v, third song %+v", page.Album, page.Tracks[2])
	}
	editor := httptest.NewRequest("GET", "/api/discover/albums/63?edit=1", nil)
	editor.Header.Set("Authorization", "Bearer "+g.token)
	editor.Header.Set("X-Admin-Mode", "1")
	rec := httptest.NewRecorder()
	if g.router.ServeHTTP(rec, editor); rec.Code != http.StatusNotFound {
		t.Errorf("the release editor needs the whole release: %d", rec.Code)
	}

	g.srv.reissueBatch(context.Background())
	if page := g.page(63); page.String() != want || page.Album.CoverURL != "" || page.Tracks[0].CoverURL != "" {
		t.Errorf("the dead cover must go: %s, covers %q and %q", page, page.Album.CoverURL, page.Tracks[0].CoverURL)
	}
}

func TestAlbumKnownOnlyFromHistoryOpens(t *testing.T) {
	g := newGoneAlbumTest(t)
	g.played(611, 63, 4, 1)
	if got, want := g.page(63).String(), `63 "Release 63" by Test Artist, gone true: 611 Song 611`; got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

func TestAlbumDeletedFromDeezerKeepsTheAdminsTracklist(t *testing.T) {
	g := newGoneAlbumTest(t)
	for i, id := range []int{603, 607, 610} {
		g.downloaded(id, 63, i+1)
	}
	g.like(609, 68, 1, "")
	g.exec(`WITH ar AS (INSERT INTO artists (name, deezer_id) VALUES ('Test Artist', '1') RETURNING id),
		al AS (INSERT INTO albums (artist_id, title, deezer_id, edited, tracklist, tracklist_from)
			SELECT id, 'My title', '63', true, '{610,609,k5,603}', '{603,607,610}' FROM ar RETURNING id)
		INSERT INTO tracks (deezer_id, album_id, title, duration_ms, storage_key, edited) SELECT 'k5', id, 'Bonus', 90000, 'bonus.m4a', true FROM al`)
	page := g.page(63)
	if got, want := page.String(), `63 "My title" by Test Artist, gone true: 610 Job 610, 609 Song 609, k5 Bonus, 603 Job 603`; got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
	for _, tr := range page.Tracks {
		if tr.Artist != "Test Artist" {
			t.Errorf("%s has artist %q", tr.ID, tr.Artist)
		}
	}
}

func TestSubsonicAlbumDeletedFromDeezer(t *testing.T) {
	g := newGoneAlbumTest(t)
	c := newSubClient(t, g.router, g.token)
	if code := subErrorCode(t, c.raw("getAlbum", url.Values{"f": {"json"}, "id": {"al63"}})); code != subErrNotFound {
		t.Errorf("an album nobody knows: code %d", code)
	}
	g.like(603, 63, 2, "DELETED")
	g.downloaded(610, 63, 1)

	album := c.get("getAlbum", url.Values{"id": {"al63"}})["album"].(map[string]any)
	if got := ids(jsonList(t, album, "song")); album["name"] != "Release 63" || !slices.Equal(got, []string{"t610", "t603"}) {
		t.Errorf("album %v with songs %v", album["name"], got)
	}
	everythingTheAppAsks := func() {
		t.Helper()
		for _, ask := range [][2]string{
			{"getAlbum", "al63"}, {"getAlbumInfo2", "al63"}, {"getMusicDirectory", "al63"}, {"getSimilarSongs2", "al63"},
			{"star", "al63"},
		} {
			c.get(ask[0], url.Values{"id": {ask[1]}})
		}
	}
	everythingTheAppAsks()
	g.srv.reissueBatch(context.Background())
	everythingTheAppAsks()
	if rec := c.raw("getCoverArt", url.Values{"id": {"al63"}}); rec.Code != http.StatusOK || !strings.HasPrefix(rec.Header().Get("Content-Type"), "image/") {
		t.Errorf("cover: %d %s", rec.Code, rec.Header().Get("Content-Type"))
	}
}
