package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"kaikku/internal/deezer"
)

const goneAnswer = `{"error":{"type":"DataException","message":"no data","code":800}}`

func reissueServer(t *testing.T) (*sql.DB, http.Handler, string, *Server, string) {
	t.Helper()
	db, router, token, srv := newTestServer(t)
	clean := func() { db.Exec(`TRUNCATE plays, liked_tracks, artist_tags, track_checks`) }
	clean()
	t.Cleanup(clean)
	old := reissueLimit
	reissueLimit = deezer.NewLimiter(1000, time.Second)
	t.Cleanup(func() { reissueLimit = old })

	mux := http.NewServeMux()
	cdn := httptest.NewServer(mux)
	t.Cleanup(cdn.Close)
	song := func(path string, id int, readable bool, isrc string, seconds, album int, cover string) {
		mux.HandleFunc("/track/"+path, func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprintf(w, `{"id":%d,"title":"Song %d","readable":%t,"isrc":%q,"duration":%d,"artist":{"id":1,"name":"Test Artist"},"album":{"id":%d,"title":"Release %d","cover_xl":"%s/cover/%s"}}`,
				id, id, readable, isrc, seconds, album, album, cdn.URL, cover)
		})
	}
	album := func(id int, answer string) {
		mux.HandleFunc(fmt.Sprintf("/album/%d", id), func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(answer)) })
	}
	song("601", 601, false, "MOVED", 124, 61, "dead")
	song("isrc:MOVED", 602, true, "MOVED", 125, 62, "new")
	song("602", 602, true, "MOVED", 125, 62, "new")
	album(61, `{"id":62,"title":"Release 62"}`)
	album(62, `{"id":62,"title":"Release 62","artist":{"id":1,"name":"Test Artist"}}`)
	song("603", 603, false, "DELETED", 100, 63, "dead")
	song("isrc:DELETED", 603, false, "DELETED", 100, 63, "dead")
	album(63, goneAnswer)
	album(68, goneAnswer)
	mux.HandleFunc("/album/62/tracks", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"data":[{"id":602,"title":"Song 602","duration":125,"track_position":1,"disk_number":1,"artist":{"id":1,"name":"Test Artist"}}],"total":1}`))
	})
	mux.HandleFunc("/artist/1/radio", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(`{"data":[]}`)) })
	song("604", 604, true, "FINE", 100, 64, "fine")
	song("605", 605, false, "REGION", 100, 65, "fine")
	song("isrc:REGION", 606, true, "REGION", 100, 66, "new")
	album(65, `{"id":65,"title":"Release 65"}`)
	song("607", 607, false, "EDIT", 100, 63, "dead")
	song("isrc:EDIT", 608, true, "EDIT", 180, 67, "new")
	for _, id := range []string{"609", "610", "611"} {
		mux.HandleFunc("/track/"+id, func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(goneAnswer)) })
	}
	mux.HandleFunc("/cover/dead", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/cover/d41d8cd98f00b204e9800998ecf8427e/1.jpg", http.StatusFound)
	})
	mux.HandleFunc("/cover/", func(http.ResponseWriter, *http.Request) {})
	srv.Deezer = deezer.NewClientWithBaseURL(cdn.URL)
	return db, router, token, srv, cdn.URL
}

func savedSong(id, album int, isrc, cover string) string {
	return fmt.Sprintf(`{"id":"%d","title":"Song %d","artist":"Test Artist","artist_id":"1","album":"Release %d","album_id":"%d","cover_url":%q,"duration_ms":124000,"isrc":%q}`,
		id, id, album, album, cover, isrc)
}

func like(t *testing.T, db *sql.DB, user string, id int, meta string) {
	t.Helper()
	if _, err := db.Exec(`INSERT INTO liked_tracks (user_id, deezer_id, meta) VALUES ($1, $2, $3)`, user, fmt.Sprint(id), meta); err != nil {
		t.Fatal(err)
	}
}

func TestReissueBatch(t *testing.T) {
	db, router, token, srv, cdn := reissueServer(t)
	me := userIDOf(t, router, token)
	dead := cdn + "/cover/dead"
	for id, album := range map[int]int{601: 61, 603: 63, 604: 64, 605: 65, 607: 63} {
		like(t, db, me, id, savedSong(id, album, "", dead))
	}
	like(t, db, me, 609, savedSong(609, 61, "MOVED", dead))

	if srv.reissueBatch(context.Background()) {
		t.Error("everything fits into one batch")
	}
	got := map[string]string{}
	rows, err := db.Query(`SELECT deezer_id, COALESCE(successor_id, '-') || ' ' || (dead_cover IS NOT NULL)::text FROM track_checks`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var id, state string
		rows.Scan(&id, &state)
		got[id] = state
	}
	rows.Close()
	want := map[string]string{
		"601": "602 true", "603": "- true", "604": "- false", "605": "- false", "607": "- true", "609": "602 true",
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("checks: %v\nwant %v", got, want)
	}

	db.Exec(`UPDATE track_checks SET checked_at = '2020-01-01'`)
	db.Exec(`UPDATE track_checks SET checked_at = now() WHERE deezer_id <> '601'`)
	srv.reissueBatch(context.Background())
	var stale int
	db.QueryRow(`SELECT count(*) FROM track_checks WHERE checked_at < now() - interval '1 day'`).Scan(&stale)
	if stale != 0 {
		t.Errorf("%d old checks were not repeated", stale)
	}
}

func TestReissueIsFoundAgainAfterItWasPlayed(t *testing.T) {
	db, router, token, srv, cdn := reissueServer(t)
	me := userIDOf(t, router, token)
	for _, p := range []struct {
		album   int
		cover   string
		daysAgo int
	}{{62, "/cover/new", 1}, {61, "/cover/dead", 30}} {
		if _, err := db.Exec(`INSERT INTO plays (user_id, deezer_id, meta, context_kind, context_id, played_at) VALUES ($1, '609', $2, 'album', $3, now() - $4 * interval '1 day')`,
			me, savedSong(609, p.album, "MOVED", cdn+p.cover), fmt.Sprint(p.album), p.daysAgo); err != nil {
			t.Fatal(err)
		}
	}
	srv.reissueBatch(context.Background())
	var album, successor string
	db.QueryRow(`SELECT album_id, COALESCE(successor_id, '') FROM track_checks WHERE deezer_id = '609'`).Scan(&album, &successor)
	if album != "61" || successor != "602" {
		t.Errorf("checked against release %q, successor %q; want the release it was first saved from, 61, and song 602", album, successor)
	}
}

func TestReissueIsFoundWhenTheCopyHasACoverOfOurOwn(t *testing.T) {
	db, router, token, srv, _ := reissueServer(t)
	meta := savedSong(609, 63, "MOVED", "/media/covers/custom/00112233445566778899aabbccddeeff.jpg")
	if _, err := db.Exec(`INSERT INTO plays (user_id, deezer_id, meta, context_kind, context_id) VALUES ($1, '609', $2, 'album', '63')`,
		userIDOf(t, router, token), meta); err != nil {
		t.Fatal(err)
	}
	srv.reissueBatch(context.Background())
	var state string
	db.QueryRow(`SELECT COALESCE(successor_id, '-') || ' ' || (dead_cover IS NOT NULL)::text FROM track_checks WHERE deezer_id = '609'`).Scan(&state)
	if state != "602 false" {
		t.Errorf("check: %q, want the new song and no dead cover", state)
	}
}

func TestReissueIsFoundForASongPlayedFromAnotherRelease(t *testing.T) {
	for name, playedOn := range map[string]string{"an own release": "k7", "an edited release": "64", "a deleted release": ""} {
		t.Run(name, func(t *testing.T) {
			g := newGoneAlbumTest(t)
			g.downloaded(609, 63, 1)
			g.exec(`UPDATE ingest_jobs SET isrc = 'MOVED', duration_ms = 124000`)
			g.exec(`INSERT INTO albums (title, deezer_id, tracklist) VALUES ('Played Here', 'k7', '{609}'), ('Edited', '64', '{604,609}')`)
			g.exec(`INSERT INTO plays (user_id, deezer_id, meta, context_kind, context_id) VALUES ($1, '609', $2, 'album', $3)`,
				g.me, strings.Replace(savedSong(609, 1, "MOVED", g.dead), `"album_id":"1"`, `"album_id":"`+playedOn+`"`, 1), playedOn)
			g.srv.reissueBatch(context.Background())
			if got := g.list(`SELECT concat_ws(' ', album_id, COALESCE(successor_id, 'no successor')) FROM track_checks WHERE deezer_id = '609'`); got != "63 602" {
				t.Errorf("check: %q, want the song's own release 63 and its new version 602", got)
			}
		})
	}
}

func TestCopyOfASongFromAnEditedReleaseKeepsItsGuests(t *testing.T) {
	g := newGoneAlbumTest(t)
	g.downloaded(609, 63, 1)
	g.exec(`INSERT INTO albums (title, deezer_id, tracklist, tracklist_from) VALUES ('Edited', '63', '{610,609}', '{609}')`)
	g.exec(`INSERT INTO plays (user_id, deezer_id, meta, context_kind, context_id) VALUES ($1, '609', $2, 'album', '63')`,
		g.me, strings.Replace(savedSong(609, 63, "MOVED", g.dead), "{", `{"contributors":[{"id":"1","name":"Test Artist"},{"id":"2","name":"Guest"}],`, 1))
	if saved, err := g.srv.savedTrack("609"); err != nil || len(saved.Contributors) != 2 {
		t.Errorf("the copy of a song played on its own release: %+v, %v", saved, err)
	}
}

func TestReissuedSongTakesTheNewRelease(t *testing.T) {
	db, router, token, srv, cdn := reissueServer(t)
	me := userIDOf(t, router, token)
	dead, fresh := cdn+"/cover/dead", cdn+"/cover/new"
	like(t, db, me, 601, savedSong(601, 61, "MOVED", dead))
	like(t, db, me, 603, savedSong(603, 63, "DELETED", dead))
	for i, id := range []int{601, 603} {
		if _, err := db.Exec(`INSERT INTO plays (user_id, deezer_id, meta, context_kind, context_id, played_at) VALUES ($1, $2, $3, 'album', $4, now() - $5 * interval '1 hour')`,
			me, fmt.Sprint(id), savedSong(id, id-540, "", dead), fmt.Sprint(id-540), i+1); err != nil {
			t.Fatal(err)
		}
	}
	var playlist struct{ ID string }
	json.Unmarshal(call(t, router, "POST", "/api/playlists", token, `{"title":"Mine"}`, http.StatusCreated), &playlist)
	for i, id := range []int{603, 601} {
		if _, err := db.Exec(`INSERT INTO playlist_items (playlist_id, position, deezer_id, meta) VALUES ($1, $2, $3, $4)`,
			playlist.ID, i, fmt.Sprint(id), savedSong(id, id-540, "", dead)); err != nil {
			t.Fatal(err)
		}
	}
	srv.reissueBatch(context.Background())

	state := func(path string) string {
		var body struct{ Tracks []deezer.Track }
		json.Unmarshal(call(t, router, "GET", path, token, "", http.StatusOK), &body)
		var out []string
		for _, tr := range body.Tracks {
			out = append(out, fmt.Sprintf("%s:%s:%s:%s", tr.ID, tr.AlbumID, tr.Album, strings.TrimPrefix(tr.CoverURL, cdn)))
		}
		return strings.Join(out, " ")
	}
	const moved, deleted = "601:62:Release 62:/cover/new", "603:63:Release 63:"
	if got := state("/api/me/liked"); got != deleted+" "+moved && got != moved+" "+deleted {
		t.Errorf("liked: %s", got)
	}
	if got := state("/api/playlists/" + playlist.ID); got != deleted+" "+moved {
		t.Errorf("playlist: %s", got)
	}
	var lists struct{ Mine []playlistInfo }
	json.Unmarshal(call(t, router, "GET", "/api/playlists", token, "", http.StatusOK), &lists)
	if len(lists.Mine) != 1 || strings.Join(lists.Mine[0].Covers, " ") != fresh {
		t.Errorf("playlist covers: %+v", lists.Mine)
	}
	var recent struct{ Items []recentItem }
	json.Unmarshal(call(t, router, "GET", "/api/me/recent", token, "", http.StatusOK), &recent)
	if len(recent.Items) != 2 || recent.Items[0].Album.ID != "62" || recent.Items[0].Album.CoverURL != fresh ||
		recent.Items[1].Album.ID != "63" || recent.Items[1].Album.CoverURL != "" {
		t.Errorf("recent: %+v", recent.Items)
	}

	if _, err := db.Exec(`WITH a AS (INSERT INTO artists (name, deezer_id) VALUES ('Test Artist', '1') RETURNING id)
		INSERT INTO albums (artist_id, title, deezer_id, edited) SELECT id, 'My title', '61', true FROM a`); err != nil {
		t.Fatal(err)
	}
	if got := state("/api/me/liked"); !strings.Contains(got, "601:61:My title:/cover/new") {
		t.Errorf("an admin's edit of the old release must win: %s", got)
	}
}

func TestSongVersionsShareTheLike(t *testing.T) {
	db, router, token, srv, _ := reissueServer(t)
	me := userIDOf(t, router, token)
	for id, successor := range map[string]string{"601": "602", "600": "602", "700": "701"} {
		if err := srv.storeTrackCheck(id, trackCheck{albumID: "61", successor: &deezer.Track{ID: successor, AlbumID: "62"}}); err != nil {
			t.Fatal(err)
		}
	}
	liked := func() string {
		var ids struct {
			Liked      []string
			Successors map[string]string
		}
		json.Unmarshal(call(t, router, "GET", "/api/me/collection", token, "", http.StatusOK), &ids)
		if len(ids.Successors) != 3 || ids.Successors["601"] != "602" {
			t.Errorf("successors: %v", ids.Successors)
		}
		slices.Sort(ids.Liked)
		return strings.Join(ids.Liked, " ")
	}
	listed := func() int {
		var body struct{ Tracks []deezer.Track }
		json.Unmarshal(call(t, router, "GET", "/api/me/liked", token, "", http.StatusOK), &body)
		return len(body.Tracks)
	}
	rows := func() (n int) {
		db.QueryRow(`SELECT count(*) FROM liked_tracks WHERE user_id = $1`, me).Scan(&n)
		return n
	}

	like(t, db, me, 601, savedSong(601, 61, "", ""))
	if got := liked(); got != "600 601 602" {
		t.Errorf("a like of one version covers all of them: %s", got)
	}
	sub := &subCtx{s: srv, userID: me}
	if got := sub.starredSongs([]string{"600", "602", "701"}); len(got) != 2 {
		t.Errorf("stars in apps: %v", got)
	}
	call(t, router, "PUT", "/api/me/liked/602", token, "", http.StatusNoContent)
	if rows() != 1 {
		t.Errorf("a second version must not add a like: %d", rows())
	}
	like(t, db, me, 602, savedSong(602, 62, "", ""))
	if listed() != 1 {
		t.Errorf("a song liked twice before is listed once, not %d times", listed())
	}
	call(t, router, "DELETE", "/api/me/liked/600", token, "", http.StatusNoContent)
	if rows() != 0 || liked() != "" {
		t.Errorf("after the unlike: %d likes, %s", rows(), liked())
	}
}

func TestSongVersionsCountTogetherInMixes(t *testing.T) {
	db, router, token, srv, _ := reissueServer(t)
	me := userIDOf(t, router, token)
	play := func(id, times int) {
		t.Helper()
		for i := range times {
			if _, err := db.Exec(`INSERT INTO plays (user_id, deezer_id, meta, context_kind, context_id, played_at) VALUES ($1, $2, $3, 'album', '61', now() - $4 * interval '1 hour')`,
				me, fmt.Sprint(id), savedSong(id, 61, "", ""), i+1); err != nil {
				t.Fatal(err)
			}
		}
	}
	play(601, 2)
	play(602, 1)
	play(604, 2)
	like(t, db, me, 601, savedSong(601, 61, "", ""))
	if err := srv.storeTrackCheck("601", trackCheck{albumID: "61", successor: &deezer.Track{ID: "602", AlbumID: "62"}}); err != nil {
		t.Fatal(err)
	}
	taste, err := srv.tasteOf(httptest.NewRequest("GET", "/", nil), me)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]int{}
	for _, tr := range taste {
		got[tr.ID] = tr.plays
	}
	if fmt.Sprint(got) != "map[601:3 604:2]" {
		t.Errorf("plays by song: %v", got)
	}

	plan := mixPlan{artists: []string{"k1"}, own: map[string][]deezer.Track{"k1": {{ID: "601"}, {ID: "602"}, {ID: "604"}}}}
	if tracks := srv.tagMixTracks(plan, dailyRand(me, "x", time.Now())); len(tracks) != 2 {
		t.Errorf("a mix must not play both versions: %+v", tracks)
	}
}
