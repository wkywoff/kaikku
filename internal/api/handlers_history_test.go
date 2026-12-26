package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lib/pq"

	"kaikku/internal/deezer"
)

func TestPlayHistoryAndRecent(t *testing.T) {
	db, router, token := newTestRouter(t)

	var pl struct{ ID string }
	json.Unmarshal(call(t, router, "POST", "/api/playlists", token, `{"title":"Mix"}`, http.StatusCreated), &pl)

	play := func(body string) { call(t, router, "POST", "/api/me/plays", token, body, http.StatusOK) }
	play(`{"deezer_id":"12345"}`)
	play(`{"deezer_id":"888","context":{"kind":"artist","id":"1"}}`)
	play(`{"deezer_id":"501","context":{"kind":"playlist","id":"` + pl.ID + `"}}`)
	play(`{"deezer_id":"12345","context":{"kind":"liked"}}`)
	play(`{"deezer_id":"12345","context":{"kind":"playlist","id":"00000000-0000-0000-0000-000000000000"}}`)
	call(t, router, "POST", "/api/me/plays", token, `{"deezer_id":"abc"}`, http.StatusBadRequest)

	var n int
	db.QueryRow(`SELECT count(*) FROM plays`).Scan(&n)
	if n != 5 {
		t.Fatalf("plays recorded: %d, want 5", n)
	}

	var recent struct {
		Items []struct {
			Kind     string
			Album    *struct{ ID, Title string }
			Artist   *struct{ ID, Name string }
			Playlist *struct{ ID, Title string }
		}
	}
	json.Unmarshal(call(t, router, "GET", "/api/me/recent", token, "", http.StatusOK), &recent)
	want := []string{"album", "liked", "playlist", "artist"}
	if len(recent.Items) != len(want) {
		t.Fatalf("recent: %+v", recent.Items)
	}
	for i, k := range want {
		if recent.Items[i].Kind != k {
			t.Fatalf("recent[%d] = %s, want %s (%+v)", i, recent.Items[i].Kind, k, recent.Items)
		}
	}
	if a := recent.Items[0].Album; a == nil || a.ID != "9" || a.Title != "Test Album" {
		t.Errorf("album item: %+v", a)
	}
	if a := recent.Items[3].Artist; a == nil || a.Name != "Test Artist" {
		t.Errorf("artist item: %+v", a)
	}
	if p := recent.Items[2].Playlist; p == nil || p.Title != "Mix" {
		t.Errorf("playlist item: %+v", p)
	}

	other := invitedUser(t, router, token, "history-other")
	json.Unmarshal(call(t, router, "GET", "/api/me/recent", other, "", http.StatusOK), &recent)
	if len(recent.Items) != 0 {
		t.Errorf("someone else's history leaked: %+v", recent.Items)
	}
}

type sentPlay struct {
	ID    int64
	Known bool
}

func sendPlay(t *testing.T, router http.Handler, token string, playedAt, sentAt time.Time) (play sentPlay) {
	t.Helper()
	body := fmt.Sprintf(`{"deezer_id":"12345","played_at":%d,"sent_at":%d}`, playedAt.UnixMilli(), sentAt.UnixMilli())
	json.Unmarshal(postJSON(router, "/api/me/plays", body, token).Body.Bytes(), &play)
	return play
}

func TestPlaySentAgainKeepsItsListeningTime(t *testing.T) {
	db, router, token, srv := newTestServer(t)
	at := time.Now().Add(-time.Minute)
	first, again := sendPlay(t, router, token, at, time.Now()), sendPlay(t, router, token, at, time.Now())
	next := sendPlay(t, router, token, at.Add(time.Millisecond), time.Now())
	srv.cache.forget("play:")
	restarted := sendPlay(t, router, token, at, time.Now())
	if first.ID == 0 || again.ID != first.ID || next.ID == first.ID || restarted.ID != first.ID || first.Known || !restarted.Known {
		t.Fatalf("first %+v, sent again %+v, a later one %+v, sent again after a restart %+v", first, again, next, restarted)
	}
	call(t, router, "POST", fmt.Sprintf("/api/me/plays/%d/listened", again.ID), token, `{"ms":90000}`, http.StatusNoContent)
	var plays, listened int
	db.QueryRow(`SELECT count(*), max(listened_ms) FROM plays`).Scan(&plays, &listened)
	if plays != 2 || listened != 90000 {
		t.Errorf("%d plays, %d ms listened, want 2 plays and 90000 ms", plays, listened)
	}
}

func TestPlaySentTwiceAtOnceIsStoredOnce(t *testing.T) {
	db, router, token := newTestRouter(t)
	clean := func() {
		db.Exec(`DROP TRIGGER IF EXISTS test_slow_play ON plays`)
		db.Exec(`DROP FUNCTION IF EXISTS test_slow_play()`)
	}
	clean()
	t.Cleanup(clean)
	if _, err := db.Exec(`
		CREATE FUNCTION test_slow_play() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN PERFORM pg_sleep(0.2); RETURN NEW; END $$;
		CREATE TRIGGER test_slow_play BEFORE INSERT ON plays FOR EACH ROW EXECUTE FUNCTION test_slow_play()`); err != nil {
		t.Fatal(err)
	}
	at := time.Now()
	sent := make(chan sentPlay, 2)
	for range 2 {
		go func() { sent <- sendPlay(t, router, token, at, at) }()
	}
	a, b := <-sent, <-sent
	var plays int
	db.QueryRow(`SELECT count(*) FROM plays`).Scan(&plays)
	if plays != 1 || a.ID == 0 || a.ID != b.ID {
		t.Errorf("%d plays stored, answers %+v and %+v; want one play and its ID twice", plays, a, b)
	}
}

func TestPlayTimeSurvivesAWrongClock(t *testing.T) {
	db, router, token := newTestRouter(t)
	const heardAgo = 2 * time.Minute
	for name, off := range map[string]time.Duration{"right": 0, "20 s ahead": 20 * time.Second, "3 hours behind": -3 * time.Hour, "3 hours ahead": 3 * time.Hour, "2 years behind": -2 * 365 * 24 * time.Hour} {
		theirNow := time.Now().Add(off)
		play := sendPlay(t, router, token, theirNow.Add(-heardAgo), theirNow)
		var secondsAgo float64
		if err := db.QueryRow(`SELECT extract(epoch FROM now() - played_at) FROM plays WHERE id = $1`, play.ID).Scan(&secondsAgo); err != nil {
			t.Fatal(err)
		}
		if wrong := time.Duration(secondsAgo*float64(time.Second)) - heardAgo; wrong.Abs() > 30*time.Second {
			t.Errorf("a clock that is %s: the play is off by %v", name, wrong)
		}
	}
}

func TestSongDeletedFromDeezerIsStillCounted(t *testing.T) {
	db, router, token, srv, f := newLastfmTestServer(t)
	call(t, router, "POST", "/api/me/lastfm", token, `{"token":"tok"}`, http.StatusOK)
	me := userIDOf(t, router, token)
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.Exec(query, args...); err != nil {
			t.Fatal(err)
		}
	}
	const play = `{"deezer_id":"404","context":{"kind":"album","id":""}}`
	call(t, router, "POST", "/api/me/plays", token, play, http.StatusNotFound)

	started := time.Now().Add(-time.Hour)
	listen := func() (got string) {
		t.Helper()
		started = started.Add(time.Minute)
		exec(`TRUNCATE lastfm_queue`)
		call(t, router, "POST", "/api/me/now-playing", token, `{"deezer_id":"404"}`, http.StatusNoContent)
		v := f.last()
		got = v.Get("method") + ": " + v.Get("track")
		var id struct{ ID int64 }
		json.Unmarshal(call(t, router, "POST", "/api/me/plays", token, play, http.StatusOK), &id)
		call(t, router, "POST", "/api/me/scrobbles", token, fmt.Sprintf(`{"deezer_id":"404","started_at":%d}`, started.Unix()), http.StatusNoContent)
		var title, album, queued string
		if err := db.QueryRow(`SELECT meta->>'title', context_id, (SELECT artist || ' - ' || track FROM lastfm_queue) FROM plays WHERE id = $1`, id.ID).
			Scan(&title, &album, &queued); err != nil {
			t.Fatal(err)
		}
		return fmt.Sprintf("%s; %s on %s; %s", got, title, album, queued)
	}
	clean := func() { exec(`TRUNCATE plays, liked_tracks, track_checks`) }
	t.Cleanup(clean)

	like(t, db, me, 404, savedSong(404, 61, "GONE", ""))
	if got, want := listen(), "track.updateNowPlaying: Song 404; Song 404 on 61; Test Artist - Song 404"; got != want {
		t.Errorf("a liked song: %s\nwant %s", got, want)
	}
	exec(`INSERT INTO track_checks (deezer_id, album_id, successor_id, successor) VALUES ('404', '61', '602', $1)`, savedSong(602, 62, "GONE", ""))
	if got, want := listen(), "track.updateNowPlaying: Song 404; Song 404 on 62; Test Artist - Song 404"; got != want {
		t.Errorf("a reissued song: %s\nwant %s", got, want)
	}
	clean()
	exec(`INSERT INTO ingest_jobs (source_ref, title, artist_name, artist_deezer_id, album_artist_name, album_title, album_deezer_id, duration_ms, status)
		VALUES ('deezer:404', 'From the job', 'Test Artist', '1', 'Test Artist', 'Release 61', '61', 100000, 'done')`)
	if got, want := listen(), "track.updateNowPlaying: From the job; From the job on 61; Test Artist - From the job"; got != want {
		t.Errorf("a downloaded song nobody saved: %s\nwant %s", got, want)
	}
	if _, err := srv.catalogTrack(viewer{}, "404"); err == nil {
		t.Error("the catalog must still say that the song is gone")
	}
}

func TestRecentAlbumWithoutCoverInSnapshot(t *testing.T) {
	_, router, token := newTestRouter(t)
	call(t, router, "POST", "/api/me/plays", token, `{"deezer_id":"888"}`, http.StatusOK)

	var recent struct {
		Items []struct {
			Album *struct {
				ID       string
				CoverURL string `json:"cover_url"`
			}
		}
	}
	json.Unmarshal(call(t, router, "GET", "/api/me/recent", token, "", http.StatusOK), &recent)
	if len(recent.Items) != 1 || recent.Items[0].Album == nil || recent.Items[0].Album.ID != "9" ||
		recent.Items[0].Album.CoverURL != "http://example.com/cover.jpg" {
		t.Errorf("recent: %+v", recent.Items)
	}
}

func TestFollowsSuggestionsAndReleases(t *testing.T) {
	_, router, token := newTestRouter(t)

	var played struct{ ID int64 }
	json.Unmarshal(call(t, router, "POST", "/api/me/plays", token, `{"deezer_id":"12345"}`, http.StatusOK), &played)
	if played.ID == 0 {
		t.Error("a recorded play must return its id (the player reports the listened time by it)")
	}
	call(t, router, "PUT", "/api/me/artists/1", token, "", http.StatusNoContent)

	var ids struct{ Artists []string }
	json.Unmarshal(call(t, router, "GET", "/api/me/collection", token, "", http.StatusOK), &ids)
	if len(ids.Artists) != 1 || ids.Artists[0] != "1" {
		t.Fatalf("followed ids: %+v", ids.Artists)
	}

	var sug struct {
		Artists []struct{ ID string }
		BasedOn []string `json:"based_on"`
	}
	json.Unmarshal(call(t, router, "GET", "/api/me/suggestions", token, "", http.StatusOK), &sug)
	if len(sug.Artists) != 3 || sug.Artists[0].ID != "2" || len(sug.BasedOn) != 1 || sug.BasedOn[0] != "Test Artist" {
		t.Errorf("suggestions: %+v", sug)
	}

	var rel struct {
		Albums []struct {
			ID         string
			ArtistName string `json:"artist_name"`
		}
	}
	json.Unmarshal(call(t, router, "GET", "/api/me/releases", token, "", http.StatusOK), &rel)
	if len(rel.Albums) != 1 || rel.Albums[0].ID != "9" || rel.Albums[0].ArtistName != "Test Artist" {
		t.Errorf("releases: %+v", rel.Albums)
	}

	call(t, router, "DELETE", "/api/me/artists/1", token, "", http.StatusNoContent)
	json.Unmarshal(call(t, router, "GET", "/api/me/releases", token, "", http.StatusOK), &rel)
	if len(rel.Albums) != 0 {
		t.Errorf("releases after unfollow: %+v", rel.Albums)
	}
}

func TestSuggestionsLookPastArtistsWithoutRelated(t *testing.T) {
	db, router, token, srv := newTestServer(t)
	related := map[string]string{
		"101": `[]`,
		"102": `[]`,
		"103": `[]`,
		"104": `[{"id":201,"name":"New One"},{"id":105,"name":"Followed"},{"id":202,"name":"New Two"},{"id":101,"name":"Most Played"}]`,
		"105": `[{"id":203,"name":"New Three"},{"id":202,"name":"New Two"}]`,
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/artist/{id}/related", func(w http.ResponseWriter, r *http.Request) {
		data, ok := related[r.PathValue("id")]
		if !ok {
			w.Write([]byte(`{"error":{"type":"DataException","message":"no data","code":800}}`))
			return
		}
		w.Write([]byte(`{"data":` + data + `}`))
	})
	dz := httptest.NewServer(mux)
	t.Cleanup(dz.Close)
	srv.Deezer = deezer.NewClientWithBaseURL(dz.URL)

	userID := userIDOf(t, router, token)
	for _, p := range []struct {
		id, name string
		plays    int
	}{{"101", "A", 5}, {"102", "B", 4}, {"103", "C", 3}, {"104", "D", 2}, {"106", "F", 1}} {
		for range p.plays {
			if _, err := db.Exec(`INSERT INTO plays (user_id, deezer_id, meta, context_kind, context_id) VALUES ($1, '12345', $2, 'album', '9')`,
				userID, fmt.Sprintf(`{"artist_id":%q,"artist":%q}`, p.id, p.name)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if _, err := db.Exec(`INSERT INTO followed_artists (user_id, deezer_id, meta) VALUES ($1, '105', '{"id":"105","name":"E"}')`, userID); err != nil {
		t.Fatal(err)
	}

	var sug struct {
		Artists []struct{ ID string }
		BasedOn []string `json:"based_on"`
	}
	getJSON(t, router, "/api/me/suggestions", token, false, &sug)
	var ids []string
	for _, a := range sug.Artists {
		ids = append(ids, a.ID)
	}
	if !slices.Equal(ids, []string{"201", "203", "202"}) || !slices.Equal(sug.BasedOn, []string{"D", "E"}) {
		t.Errorf("suggestions = %v based on %v, want [201 203 202] based on [D E]", ids, sug.BasedOn)
	}
}

func TestNewReleases_LastMonth(t *testing.T) {
	_, router, token := newTestRouter(t)
	call(t, router, "PUT", "/api/me/artists/30", token, "", http.StatusNoContent)

	var rel struct{ Albums []pageAlbum }
	json.Unmarshal(call(t, router, "GET", "/api/me/releases", token, "", http.StatusOK), &rel)
	if got := albumIDs(rel.Albums); !slices.Contains(got, "41") || slices.Contains(got, "42") {
		t.Errorf("releases = %v, want 41 and not 42", got)
	}
}

func TestNewReleases_JointReleaseCreditsEveryone(t *testing.T) {
	db, router, token := newTestRouter(t)
	call(t, router, "PUT", "/api/me/artists/30", token, "", http.StatusNoContent)
	call(t, router, "PUT", "/api/me/artists/31", token, "", http.StatusNoContent)
	db.Exec(`UPDATE followed_artists SET added_at = added_at - interval '1 day' WHERE deezer_id = '30'`)

	type album struct {
		ID           string
		ArtistID     string `json:"artist_id"`
		ArtistName   string `json:"artist_name"`
		Contributors []struct{ ID, Name string }
	}
	credits := func(a album) string {
		var names []string
		for _, c := range a.Contributors {
			names = append(names, c.ID+" "+c.Name)
		}
		return a.ArtistID + ": " + strings.Join(names, ", ")
	}
	for range 5 {
		var rel struct{ Albums []album }
		json.Unmarshal(call(t, router, "GET", "/api/me/releases", token, "", http.StatusOK), &rel)
		byID := map[string]album{}
		for _, a := range rel.Albums {
			byID[a.ID] = a
		}
		if len(byID) != len(rel.Albums) {
			t.Fatalf("a release is listed twice: %v", rel.Albums)
		}
		if got := credits(byID["40"]); got != "30: 30 Left Artist, 31 Right Artist" {
			t.Fatalf("joint release = %q", got)
		}
		if got := credits(byID["43"]); got != "31: 31 Right Artist, 30 Left Artist" {
			t.Fatalf("joint release Deezer won't give = %q", got)
		}
		if a := byID["41"]; a.ArtistName != "Left Artist" || len(a.Contributors) != 0 {
			t.Fatalf("one artist's release = %+v", a)
		}
	}

	newest := jsonList(t, newSubClient(t, router, token).get("getAlbumList2", url.Values{"type": {"newest"}}), "albumList2", "album")
	if i := slices.IndexFunc(newest, func(a map[string]any) bool { return a["id"] == "al40" }); i < 0 || newest[i]["displayArtist"] != "Left Artist, Right Artist" {
		t.Errorf("newest albums in apps = %v", newest)
	}
}

func TestDiscoverRelatedRadio(t *testing.T) {
	_, router, token := newTestRouter(t)

	var related struct{ Artists []struct{ ID string } }
	json.Unmarshal(call(t, router, "GET", "/api/discover/artists/1/related", token, "", http.StatusOK), &related)
	if len(related.Artists) != 3 {
		t.Errorf("related: %+v", related)
	}

	var radio struct{ Tracks []struct{ ID string } }
	json.Unmarshal(call(t, router, "GET", "/api/discover/artists/1/radio", token, "", http.StatusOK), &radio)
	if len(radio.Tracks) != 1 || radio.Tracks[0].ID != "501" {
		t.Errorf("radio: %+v", radio)
	}

	var track struct {
		Contributors []struct{ ID, Name string }
	}
	json.Unmarshal(call(t, router, "GET", "/api/discover/tracks/888", token, "", http.StatusOK), &track)
	if len(track.Contributors) != 2 || track.Contributors[1].Name != "Feat Artist" {
		t.Errorf("track contributors: %+v", track)
	}
}

func TestArtistPageIsCachedButShowsEdits(t *testing.T) {
	_, router, token := newTestRouter(t)
	artistCalls.Store(0)

	type page struct {
		Artist struct{ Name string }
		Top    []struct {
			Contributors []struct{ Name string }
		}
	}
	get := func() page {
		var p page
		json.Unmarshal(call(t, router, "GET", "/api/discover/artists/1", token, "", http.StatusOK), &p)
		return p
	}
	if p := get(); p.Artist.Name != "Test Artist" || len(p.Top) != 1 {
		t.Fatalf("artist page: %+v", p)
	}
	get()
	if n := artistCalls.Load(); n != 1 {
		t.Errorf("Deezer asked %d times for the same artist, want 1", n)
	}

	var claimed struct{ ID string }
	json.Unmarshal(call(t, router, "POST", "/api/artists/deezer/1/claim", token, "", http.StatusOK), &claimed)
	call(t, router, "PUT", "/api/artists/"+claimed.ID, token, `{"name":"Renamed"}`, http.StatusOK)
	if p := get(); p.Artist.Name != "Renamed" || p.Top[0].Contributors[0].Name != "Renamed" {
		t.Errorf("the edit must show despite the cache: %+v", p)
	}
	call(t, router, "POST", "/api/artists/"+claimed.ID+"/reset", token, "", http.StatusOK)
	if p := get(); p.Artist.Name != "Test Artist" || p.Top[0].Contributors[0].Name != "Test Artist" {
		t.Errorf("after reset the cached Deezer data must be untouched by the edit: %+v", p)
	}
}

func TestLibraryTimes(t *testing.T) {
	db, router, token, _ := newTestServer(t)
	db.Exec(`TRUNCATE plays`)
	t.Cleanup(func() { db.Exec(`TRUNCATE plays`) })
	me := userIDOf(t, router, token)
	call(t, router, "PUT", "/api/me/albums/9", token, "", http.StatusNoContent)
	db.Exec(`INSERT INTO plays (user_id, deezer_id, meta, context_kind, context_id, played_at)
	         VALUES ($1, '12345', '{}', 'album', '9', now() - interval '1 day'), ($1, '12345', '{}', 'album', '9', now() - interval '3 days')`, me)
	var got struct {
		Added, Played map[string]time.Time
	}
	json.Unmarshal(call(t, router, "GET", "/api/me/library/times", token, "", http.StatusOK), &got)
	if got.Added["album:9"].IsZero() {
		t.Fatalf("added: %v", got.Added)
	}
	if p := got.Played["album:9"]; time.Since(p) > 25*time.Hour || time.Since(p) < 23*time.Hour {
		t.Fatalf("played is the last play: %v", p)
	}
}

func TestPlaysQueriesUseTheirIndexes(t *testing.T) {
	db, router, token := newTestRouter(t)
	db.Exec(`TRUNCATE plays`)
	t.Cleanup(func() { db.Exec(`TRUNCATE plays`) })
	me := userIDOf(t, router, token)
	invitedUser(t, router, token, "another")
	if _, err := db.Exec(`
		INSERT INTO plays (user_id, deezer_id, meta, context_kind, context_id, played_at)
		SELECT u.id, n::text, jsonb_build_object('id', n::text, 'title', repeat('Title ', 40), 'artist_id', (n % 500)::text, 'album_id', (n % 400)::text,
		         'contributors', jsonb_build_array(jsonb_build_object('id', (n % 500)::text), jsonb_build_object('id', (n % 499)::text))),
		       'album', (n % 100)::text, now() - n * interval '5 minutes'
		  FROM users u, generate_series(1, 4000) n`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`VACUUM ANALYZE plays`); err != nil {
		t.Fatal(err)
	}
	for query, want := range map[string]struct {
		args    []any
		indexes []string
	}{
		playedMostByArtist:  {[]any{"7", 20, topWindow}, []string{"idx_plays_artist", "idx_plays_contributors"}},
		lastPlayedByContext: {[]any{me}, []string{"idx_plays_context_time"}},
		keptSongsOfAlbum:    {[]any{"7"}, []string{"idx_plays_album"}},
		savedCopies:         {[]any{pq.Array([]string{"7", "8"}), pq.Array([]string{"deezer:7", "deezer:8"})}, []string{"idx_plays_song"}},
	} {
		rows, err := db.Query(`EXPLAIN `+query, want.args...)
		if err != nil {
			t.Fatal(err)
		}
		plan := ""
		for rows.Next() {
			var line string
			rows.Scan(&line)
			plan += line + "\n"
		}
		rows.Close()
		for _, index := range want.indexes {
			if !strings.Contains(plan, index) {
				t.Errorf("%s isn't used:\n%s", index, plan)
			}
		}
	}
}

func TestHomeKnowsWhenAShelfIsIncomplete(t *testing.T) {
	db, router, token, srv := newTestServer(t)
	me := userIDOf(t, router, token)
	var down atomic.Bool
	working := srv.Deezer
	dz := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if down.Load() {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		w.Write([]byte(`{"data":[],"total":0}`))
	}))
	t.Cleanup(dz.Close)
	srv.Deezer = deezer.NewClientWithBaseURL(dz.URL)
	t.Cleanup(func() { srv.Deezer = working })
	if _, err := db.Exec(`INSERT INTO followed_artists (user_id, deezer_id, meta) VALUES ($1, '95', '{"id":"95","name":"Followed"}')`, me); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/api/me/releases", "/api/me/suggestions"} {
		for _, broken := range []bool{true, false} {
			down.Store(broken)
			var shelf struct{ Incomplete *bool }
			json.Unmarshal(call(t, router, "GET", path, token, "", http.StatusOK), &shelf)
			if shelf.Incomplete == nil || *shelf.Incomplete != broken {
				t.Errorf("%s while Deezer fails is %v: incomplete %v", path, broken, shelf.Incomplete)
			}
		}
	}
}
