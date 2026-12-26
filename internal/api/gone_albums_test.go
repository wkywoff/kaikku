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
	titles map[int]string
}

func newGoneAlbumTest(t *testing.T) *goneAlbumTest {
	t.Helper()
	db, router, token, srv, cdn := reissueServer(t)
	return &goneAlbumTest{
		t: t, db: db, router: router, token: token, srv: srv, me: userIDOf(t, router, token),
		dead: cdn + "/cover/dead", titles: map[int]string{},
	}
}

func (g *goneAlbumTest) exec(query string, args ...any) {
	g.t.Helper()
	if _, err := g.db.Exec(query, args...); err != nil {
		g.t.Fatal(err)
	}
}

func (g *goneAlbumTest) list(query string, args ...any) string {
	g.t.Helper()
	found, err := g.srv.idList(query, args...)
	if err != nil {
		g.t.Fatal(err)
	}
	return strings.Join(found, ", ")
}

func (g *goneAlbumTest) title(album int) string {
	if title, ok := g.titles[album]; ok {
		return title
	}
	return fmt.Sprintf("Release %d", album)
}

func (g *goneAlbumTest) song(id, album, trackNo int, isrc string) string {
	meta := strings.Replace(savedSong(id, album, isrc, g.dead), "{", fmt.Sprintf(`{"track_no":%d,`, trackNo), 1)
	return strings.Replace(meta, fmt.Sprintf("Release %d", album), g.title(album), 1)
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
		fmt.Sprintf("deezer:%d", id), fmt.Sprintf("Job %d", id), g.title(album), fmt.Sprint(album), g.dead, trackNo)
}

func (g *goneAlbumTest) inPlaylist(id, album, trackNo int) {
	g.t.Helper()
	var playlist struct{ ID string }
	json.Unmarshal(call(g.t, g.router, "POST", "/api/playlists", g.token, `{"title":"Mine"}`, http.StatusCreated), &playlist)
	g.exec(`INSERT INTO playlist_items (playlist_id, position, deezer_id, meta) VALUES ($1, 1, $2, $3)`,
		playlist.ID, fmt.Sprint(id), g.song(id, album, trackNo, ""))
}

func (g *goneAlbumTest) savedAlbum(album int) {
	g.t.Helper()
	g.exec(`INSERT INTO saved_albums (user_id, deezer_id, meta) VALUES ($1, $2, jsonb_build_object('id', $2::text, 'title', $3::text))`,
		g.me, fmt.Sprint(album), g.title(album))
}

type albumPageView struct {
	Album   deezer.Album
	Tracks  []deezer.Track
	Gone    bool
	SavedAs []string `json:"saved_as"`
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
	if _, err := g.srv.enqueueTrack(g.me, "611"); err != nil {
		t.Errorf("its song can't be downloaded: %v", err)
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

func TestBonusSongOfADeletedReleaseCanBeEdited(t *testing.T) {
	g := newGoneAlbumTest(t)
	g.downloaded(603, 63, 1)
	g.exec(`WITH ar AS (INSERT INTO artists (name, deezer_id) VALUES ('Test Artist', '1') RETURNING id),
		al AS (INSERT INTO albums (artist_id, title, deezer_id, edited, tracklist, tracklist_from)
			SELECT id, 'My title', '63', true, '{603,k5}', '{603}' FROM ar RETURNING id)
		INSERT INTO tracks (deezer_id, album_id, title, duration_ms, storage_key, edited) SELECT 'k5', id, 'Bonus', 90000, 'bonus.m4a', true FROM al`)
	var st struct {
		Title      string
		AlbumID    string `json:"album_id"`
		AlbumTitle string `json:"album_title"`
	}
	json.Unmarshal(call(t, g.router, "GET", "/api/uploads/tracks/k5", g.token, "", http.StatusOK), &st)
	if st.Title != "Bonus" || st.AlbumID != "63" || st.AlbumTitle != "My title" {
		t.Errorf("the editor gets %+v", st)
	}
	call(t, g.router, "PUT", "/api/uploads/tracks/k5", g.token, `{"title":"Renamed","artists":null}`, http.StatusOK)
	if got, want := g.page(63).String(), `63 "My title" by Test Artist, gone true: 603 Job 603, k5 Renamed`; got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

func TestOwnReleaseKeepsASongDeletedFromDeezer(t *testing.T) {
	g := newGoneAlbumTest(t)
	rel := seedOwnRelease(t, g.db, g.me, false)
	g.exec(`UPDATE albums SET tracklist = $2 WHERE deezer_id = $1`, rel.album, "{"+rel.tracks[0]+",610,"+rel.tracks[1]+"}")
	g.like(610, 63, 1, "")
	var page albumPageView
	json.Unmarshal(call(t, g.router, "GET", "/api/discover/albums/"+rel.album, g.token, "", http.StatusOK), &page)
	want := fmt.Sprintf(`%s "Own EP" by Own Artist, gone false: %s First, 610 Song 610, %s Second`, rel.album, rel.tracks[0], rel.tracks[1])
	if got := page.String(); got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	if page.Album.NbTracks != 3 || page.Tracks[1].TrackNo != 2 || page.Tracks[1].Album != "Own EP" {
		t.Errorf("%d songs, the deleted one: %+v", page.Album.NbTracks, page.Tracks[1])
	}
	cards, err := g.srv.localAlbumCards([]string{rel.album})
	if err != nil || len(cards) != 1 || cards[0].DurationSec != page.Album.DurationSec {
		t.Errorf("the card is %+v, %v; the page lasts %d s", cards, err, page.Album.DurationSec)
	}
}

func TestDeletedReleaseListsNoUploadsFromHistory(t *testing.T) {
	g := newGoneAlbumTest(t)
	author := userIDOf(t, g.router, invitedUser(t, g.router, g.token, "draft-author"))
	draft := seedOwnRelease(t, g.db, author, true).tracks[0]
	g.downloaded(603, 63, 1)
	g.exec(`INSERT INTO plays (user_id, deezer_id, meta, context_kind, context_id) VALUES ($1, $2, $3, 'album', '63')`,
		author, draft, strings.Replace(g.song(0, 63, 2, ""), `"id":"0"`, `"id":"`+draft+`"`, 1))
	const want = `63 "Release 63" by Test Artist, gone true: 603 Job 603`
	if got := g.page(63).String(); got != want {
		t.Errorf("without a saved tracklist: %s\nwant %s", got, want)
	}
	g.exec(`INSERT INTO albums (title, deezer_id, tracklist, tracklist_from) VALUES ('Release 63', '63', $1, '{603}')`, "{603,"+draft+"}")
	listener := invitedUser(t, g.router, g.token, "listener")
	var page albumPageView
	json.Unmarshal(call(t, g.router, "GET", "/api/discover/albums/63", listener, "", http.StatusOK), &page)
	if got := page.String(); got != want {
		t.Errorf("a listener sees %s\nwant %s", got, want)
	}
}

func TestAlbumPutOutAgainOpensAsTheNewRelease(t *testing.T) {
	g := newGoneAlbumTest(t)
	g.titles[68] = "Release 62 (Deluxe)"
	g.like(609, 68, 1, "MOVED")
	if got, want := g.page(68).String(), `68 "Release 62 (Deluxe)" by Test Artist, gone true: 609 Song 609`; got != want {
		t.Errorf("before the new release is found: %s\nwant %s", got, want)
	}
	g.srv.reissueBatch(context.Background())
	const reissued = `62 "Release 62" by Test Artist, gone false: 602 Song 602`
	if got := g.page(68).String(); got != reissued {
		t.Errorf("put out again: %s\nwant %s", got, reissued)
	}

	for _, album := range []string{"68", "62"} {
		call(t, g.router, "POST", "/api/me/plays", g.token, `{"deezer_id":"602","context":{"kind":"album","id":"`+album+`"}}`, http.StatusOK)
	}
	var recent struct{ Items []recentItem }
	json.Unmarshal(call(t, g.router, "GET", "/api/me/recent", g.token, "", http.StatusOK), &recent)
	if len(recent.Items) != 1 || recent.Items[0].Album.ID != "62" {
		t.Errorf("one release opened by both IDs is listed %d times", len(recent.Items))
	}

	if _, err := g.srv.enqueueTrack(g.me, "609"); err != nil {
		t.Fatal(err)
	}
	if got := g.list(`SELECT album_deezer_id FROM ingest_jobs WHERE source_ref = 'deezer:609'`); got != "68" {
		t.Errorf("a song of the old release is filed under release %s, want 68", got)
	}

	g.downloaded(611, 68, 2)
	page := g.page(68)
	if got, want := page.String(), `68 "Release 62 (Deluxe)" by Test Artist, gone true: 609 Song 609, 611 Job 611`; got != want {
		t.Errorf("a song that is nowhere else must not be hidden: %s\nwant %s", got, want)
	} else if page.Tracks[0].AlbumID != "62" || page.Tracks[1].AlbumID != "68" {
		t.Errorf("releases of the songs: %s and %s, want 62 and 68", page.Tracks[0].AlbumID, page.Tracks[1].AlbumID)
	}
}

func TestSavedAlbumKeepsItsIDWhenPutOutAgain(t *testing.T) {
	g := newGoneAlbumTest(t)
	c := newSubClient(t, g.router, g.token)
	g.titles[68] = "Release 62"
	g.like(609, 68, 1, "MOVED")
	g.savedAlbum(68)
	g.srv.reissueBatch(context.Background())

	saved := func() string { return g.list(`SELECT deezer_id || ' ' || (meta->>'id') FROM saved_albums`) }
	starred := func() []string { return ids(jsonList(t, c.get("getStarred2", nil), "starred2", "album")) }
	opened := func() string {
		album := c.get("getAlbum", url.Values{"id": {"al68"}})["album"].(map[string]any)
		return fmt.Sprintf("%v with %v, starred %t", album["id"], ids(jsonList(t, album, "song")), album["starred"] != nil)
	}
	if got, want := opened(), "al68 with [t602], starred true"; got != want {
		t.Errorf("an album saved before it was deleted: %s, want %s", got, want)
	}
	if c.get("unstar", url.Values{"albumId": {"al68"}}); saved() != "" || len(starred()) != 0 {
		t.Errorf("it can't be removed: %q, %v", saved(), starred())
	}
	if got, want := opened(), "al68 with [t602], starred false"; got != want {
		t.Errorf("after it was removed: %s, want %s", got, want)
	}
	if c.get("star", url.Values{"albumId": {"al68"}}); saved() != "68 68" || !slices.Equal(starred(), []string{"al68"}) {
		t.Errorf("saved by its old ID: %q, %v", saved(), starred())
	}

	savedAs := func(album int) string { return strings.Join(g.page(album).SavedAs, ", ") }
	if got := savedAs(62); got != "68" {
		t.Errorf("the page of the new release doesn't know it is saved as 68: %q", got)
	}
	g.titles[69] = "Release 62"
	g.savedAlbum(69)
	g.like(603, 69, 1, "DELETED")
	g.exec(`INSERT INTO track_checks (deezer_id, album_id, successor_id, successor) VALUES ('612', '69', '602', '{"id":"602","album":"Release 62","album_id":"62"}')`)
	if got := savedAs(62); got != "68" {
		t.Errorf("a saved release with a song that is nowhere else counts as the new one: %q", got)
	}
	g.exec(`DELETE FROM saved_albums WHERE deezer_id = '69'`)

	g.exec(`UPDATE saved_albums SET meta = meta || '{"id":"62"}'`)
	var library struct{ Albums []deezer.Album }
	json.Unmarshal(call(t, g.router, "GET", "/api/me/albums", g.token, "", http.StatusOK), &library)
	if len(library.Albums) != 1 || library.Albums[0].ID != "68" {
		t.Errorf("a row saved with the new release's data must be listed by its own ID: %+v", library.Albums)
	}
}

func TestReleaseDeletedTwiceListsEachSongOnce(t *testing.T) {
	g := newGoneAlbumTest(t)
	put := func(id, successor string) {
		if err := g.srv.storeTrackCheck(id, trackCheck{albumID: "68", successor: &deezer.Track{ID: successor, AlbumID: "63", Album: "Release 63"}}); err != nil {
			t.Fatal(err)
		}
	}
	g.like(609, 68, 1, "")
	put("609", "613")
	if got, want := g.page(63).String(), `63 "Release 68" by Test Artist, gone true: 609 Song 609`; got != want {
		t.Errorf("a release known only as the new home of a song: %s\nwant %s", got, want)
	}
	g.downloaded(613, 63, 1)
	g.like(610, 68, 2, "")
	g.like(611, 68, 2, "")
	put("610", "614")
	put("611", "614")
	if got, want := g.page(63).String(), `63 "Release 63" by Test Artist, gone true: 613 Job 613, 610 Song 610`; got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}

	put("613", "609")
	if got, want := g.page(63).String(), `63 "Release 63" by Test Artist, gone true: 613 Job 613, 610 Song 610`; got != want {
		t.Errorf("versions that point at each other: %s\nwant %s", got, want)
	}
}

func TestSavedAlbumIsCheckedForANewRelease(t *testing.T) {
	g := newGoneAlbumTest(t)
	g.titles[68] = "Release 62"
	g.downloaded(609, 68, 1)
	g.exec(`UPDATE ingest_jobs SET isrc = 'MOVED', duration_ms = 124000`)
	g.downloaded(604, 64, 1)
	g.savedAlbum(68)
	g.srv.reissueBatch(context.Background())
	if got := g.list(`SELECT deezer_id || ' ' || COALESCE(successor_id, '-') FROM track_checks`); got != "609 602" {
		t.Errorf("checked: %q, want only the song of the saved album", got)
	}
	if got, want := g.page(68).String(), `62 "Release 62" by Test Artist, gone false: 602 Song 602`; got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

func TestReissueOf(t *testing.T) {
	for _, c := range []struct {
		name, title string
		nowOn       []string
		want        string
	}{
		{"every song on the new release", "Album", []string{"62", "62"}, "62"},
		{"another edition", "Album (Deluxe)", []string{"62"}, "62"},
		{"one song also came as a single", "Album", []string{"62", "66", "62"}, "62"},
		{"now on a compilation", "Debut", []string{"62", "62"}, ""},
		{"a song that is nowhere else", "Album", []string{"62", ""}, ""},
		{"scattered", "Album", []string{"62", "66"}, ""},
		{"no songs", "Album", nil, ""},
	} {
		checks := map[string]trackCheck{}
		var tracks []deezer.Track
		for i, album := range c.nowOn {
			id := fmt.Sprint(i + 1)
			tracks = append(tracks, deezer.Track{ID: id})
			if album != "" {
				checks[id] = trackCheck{successor: &deezer.Track{AlbumID: album, Album: "Album"}}
			}
		}
		if got := reissueOf(c.title, tracks, checks); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
		for id, check := range checks {
			check.albumKept = true
			checks[id] = check
		}
		if got := reissueOf(c.title, tracks, checks); got != "" {
			t.Errorf("%s, edited by an admin: %q", c.name, got)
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
			{"getSong", "t603"}, {"getSong", "t610"}, {"getSimilarSongs2", "t610"}, {"star", "t610"}, {"star", "al63"},
		} {
			c.get(ask[0], url.Values{"id": {ask[1]}})
		}
	}
	everythingTheAppAsks()
	g.srv.reissueBatch(context.Background())
	everythingTheAppAsks()
	for _, id := range []string{"al63", "t610"} {
		if rec := c.raw("getCoverArt", url.Values{"id": {id}}); rec.Code != http.StatusOK || !strings.HasPrefix(rec.Header().Get("Content-Type"), "image/") {
			t.Errorf("cover of %s: %d %s", id, rec.Code, rec.Header().Get("Content-Type"))
		}
	}
	p := c.get("createPlaylist", url.Values{"name": {"Road"}, "songId": {"t610", "t603", "t610"}})["playlist"].(map[string]any)
	if got := ids(jsonList(t, p, "entry")); !slices.Equal(got, []string{"t610", "t603", "t610"}) {
		t.Errorf("a playlist of deleted songs: %v", got)
	}
	if code := subErrorCode(t, c.raw("getSong", url.Values{"f": {"json"}, "id": {"t609"}})); code != subErrNotFound {
		t.Errorf("a song nobody knows: code %d", code)
	}
}

func TestSubsonicMostPlayedFollowsReissues(t *testing.T) {
	g := newGoneAlbumTest(t)
	c := newSubClient(t, g.router, g.token)
	g.played(609, 68, 1, 1)
	g.played(609, 68, 1, 2)
	g.played(602, 62, 1, 3)
	mostPlayed := func() []string {
		return ids(jsonList(t, c.get("getAlbumList2", url.Values{"type": {"frequent"}}), "albumList2", "album"))
	}
	if got := mostPlayed(); !slices.Equal(got, []string{"al68", "al62"}) {
		t.Errorf("before the new release is found: %v", got)
	}
	g.srv.reissueBatch(context.Background())
	if got := mostPlayed(); !slices.Equal(got, []string{"al62"}) {
		t.Errorf("the old release must become the new one: %v", got)
	}
}

func TestSongDeletedFromDeezerIsDownloadedByItsSavedCopy(t *testing.T) {
	g := newGoneAlbumTest(t)
	if _, err := g.srv.enqueueTrack(g.me, "609"); err == nil {
		t.Error("a song nobody knows was queued")
	}
	g.inPlaylist(611, 63, 4)
	call(t, g.router, "PUT", "/api/me/albums/63", g.token, "", http.StatusNoContent)
	got := g.list(`SELECT concat_ws(' / ', source_ref, title, artist_name, album_title, album_deezer_id, track_no, status) FROM ingest_jobs`)
	if want := "deezer:611 / Song 611 / Test Artist / Release 63 / 63 / 4 / pending"; got != want {
		t.Errorf("after the album was saved: jobs %q, want %q", got, want)
	}
}

func TestSavedCopyIsNotKeptWhileDeezerIsDown(t *testing.T) {
	g := newGoneAlbumTest(t)
	const asked = 699
	g.downloaded(asked, 63, 1)
	call(t, g.router, "PUT", fmt.Sprintf("/api/me/liked/%d", asked), g.token, "", http.StatusBadGateway)
	var playlist struct{ ID string }
	json.Unmarshal(call(t, g.router, "POST", "/api/playlists", g.token, `{"title":"Mine"}`, http.StatusCreated), &playlist)
	call(t, g.router, "POST", "/api/playlists/"+playlist.ID+"/tracks", g.token, fmt.Sprintf(`{"deezer_ids":["%d"]}`, asked), http.StatusBadGateway)
	if got := g.list(`SELECT deezer_id FROM liked_tracks UNION ALL SELECT deezer_id FROM playlist_items`); got != "" {
		t.Errorf("a poorer copy was saved for good: %s", got)
	}
}
