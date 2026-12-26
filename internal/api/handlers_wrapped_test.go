package api

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"

	"kaikku/internal/deezer"
)

func addPlay(t *testing.T, db *sql.DB, token string, router http.Handler, user, track, artistID, album string, sec int, at time.Time) {
	t.Helper()
	meta := fmt.Sprintf(`{"id":%q,"title":"Song %s","artist":"Artist %s","artist_id":%q,"album":"Album %s","album_id":%q,"cover_url":"http://example.com/%s.jpg","duration_ms":%d}`,
		track, track, artistID, artistID, album, album, album, sec*1000)
	if _, err := db.Exec(`INSERT INTO plays (user_id, deezer_id, meta, context_kind, context_id, played_at) VALUES ($1, $2, $3, 'album', $4, $5)`,
		user, track, meta, album, at); err != nil {
		t.Fatal(err)
	}
}

func userIDOf(t *testing.T, router http.Handler, token string) string {
	t.Helper()
	var me struct{ ID string }
	json.Unmarshal(call(t, router, "GET", "/api/me", token, "", http.StatusOK), &me)
	return me.ID
}

func TestWrapped_LastYearStillTakesLatePlays(t *testing.T) {
	_, router, token, srv := newTestServer(t)
	key := "wrapped:" + userIDOf(t, router, token) + ":%d:UTC"
	for back, want := range []time.Duration{wrappedCurrentTTL, wrappedCurrentTTL, wrappedPastTTL} {
		year := time.Now().UTC().Year() - back
		call(t, router, "GET", fmt.Sprintf("/api/me/wrapped?year=%d", year), token, "", http.StatusOK)
		if left := time.Until(srv.cache.m[fmt.Sprintf(key, year)].exp); left > want || left < want-time.Minute {
			t.Errorf("%d is cached for %v, want %v", year, left, want)
		}
	}
}

func TestWrapped(t *testing.T) {
	db, router, token := newTestRouter(t)
	db.Exec(`TRUNCATE plays`)
	t.Cleanup(func() { db.Exec(`TRUNCATE plays`) })
	other := invitedUser(t, router, token, "wrapped-other")
	me, them := userIDOf(t, router, token), userIDOf(t, router, other)

	msk, _ := time.LoadLocation("Europe/Moscow")
	at := func(month time.Month, day, hour int) time.Time {
		return time.Date(2025, month, day, hour, 30, 0, 0, msk)
	}
	addPlay(t, db, token, router, me, "100", "71", "500", 180, at(3, 1, 1))
	addPlay(t, db, token, router, me, "101", "72", "501", 240, at(3, 2, 20))
	addPlay(t, db, token, router, me, "101", "72", "501", 240, at(3, 3, 20))
	addPlay(t, db, token, router, me, "101", "72", "501", 240, at(7, 10, 20))
	addPlay(t, db, token, router, me, "102", "72", "502", 120, at(7, 10, 21))
	addPlay(t, db, token, router, me, "103", "73", "503", 60, time.Date(2024, 12, 31, 23, 30, 0, 0, msk))
	for i := 0; i < 5; i++ {
		addPlay(t, db, other, router, them, "101", "72", "501", 240, at(5, 1+i, 12))
	}

	var w wrappedStats
	json.Unmarshal(call(t, router, "GET", "/api/me/wrapped?year=2025&tz=Europe/Moscow", token, "", http.StatusOK), &w)
	if w.Plays != 5 || w.Minutes != (180+240*3+120)/60 || w.Tracks != 3 || w.Artists != 2 {
		t.Fatalf("totals: %+v", w)
	}
	if len(w.TopTracks) != 3 || w.TopTracks[0].ID != "101" || w.TopTracks[0].Plays != 3 || w.TopTracks[0].Title != "Song 101" {
		t.Errorf("top tracks: %+v", w.TopTracks)
	}
	if len(w.TopArtists) != 2 || w.TopArtists[0].ID != "72" || w.TopArtists[0].Plays != 4 || w.TopArtists[0].Minutes != 14 {
		t.Errorf("top artists: %+v", w.TopArtists)
	}
	if len(w.TopAlbums) != 3 || w.TopAlbums[0].ID != "501" || w.TopAlbums[0].CoverURL != "http://example.com/501.jpg" {
		t.Errorf("top albums: %+v", w.TopAlbums)
	}
	if w.Months[2] != (180+480)/60 || w.Months[6] != 6 || w.Hours[1] != 1 || w.Hours[20] != 3 {
		t.Errorf("months %v, hours %v", w.Months, w.Hours)
	}
	if w.Streak != 3 || w.TopDay == nil || w.TopDay.Date != "2025-07-10" || w.TopDay.Minutes != 6 {
		t.Errorf("streak %d, top day %+v", w.Streak, w.TopDay)
	}
	if w.First == nil || w.First.ID != "100" || w.Since != "2025-03-01" {
		t.Errorf("first: %+v since %s", w.First, w.Since)
	}
	if w.Listeners == nil || w.Listeners.Rank != 2 || w.Listeners.Listeners != 2 {
		t.Errorf("listeners: %+v", w.Listeners)
	}
	if len(w.Years) != 2 || w.Years[0] != 2024 || w.Years[1] != 2025 {
		t.Errorf("years: %v", w.Years)
	}

	var empty wrappedStats
	json.Unmarshal(call(t, router, "GET", "/api/me/wrapped?year=2023", token, "", http.StatusOK), &empty)
	if empty.Plays != 0 || len(empty.TopTracks) != 0 {
		t.Errorf("empty year: %+v", empty)
	}
	call(t, router, "GET", "/api/me/wrapped?year=1999", token, "", http.StatusBadRequest)
	call(t, router, "GET", "/api/me/wrapped?year=abc", token, "", http.StatusBadRequest)
}

func TestWrappedMergesReleasesAndUsesEdits(t *testing.T) {
	db, router, token := newTestRouter(t)
	db.Exec(`TRUNCATE plays`)
	t.Cleanup(func() { db.Exec(`TRUNCATE plays`) })
	me := userIDOf(t, router, token)
	play := func(track, isrc, title, album string, sec int, day int) {
		t.Helper()
		meta := fmt.Sprintf(`{"id":%q,"title":%q,"artist":"Deezer Name","artist_id":"81","album":"Deezer Album %s","album_id":%q,"duration_ms":%d,"isrc":%q}`,
			track, title, album, album, sec*1000, isrc)
		if _, err := db.Exec(`INSERT INTO plays (user_id, deezer_id, meta, context_kind, context_id, played_at) VALUES ($1, $2, $3, 'album', $4, $5)`,
			me, track, meta, album, time.Date(2025, 4, day, 12, 0, 0, 0, time.UTC)); err != nil {
			t.Fatal(err)
		}
	}
	play("201", "ISRC1", "Same Song", "601", 200, 1)
	play("201", "ISRC1", "Same Song", "601", 200, 2)
	play("202", "ISRC1", "Same Song", "602", 200, 3)
	play("301", "", "Old Song", "603", 180, 4)
	play("302", "", "old song ", "604", 181, 5)
	play("302", "", "old song ", "604", 181, 6)
	play("303", "", "Old Song", "605", 260, 7)

	var artistID string
	db.QueryRow(`INSERT INTO artists (name, deezer_id, edited) VALUES ('Edited Artist', '81', true) RETURNING id`).Scan(&artistID)
	db.Exec(`INSERT INTO albums (artist_id, title, deezer_id, edited) VALUES ($1, 'Edited Album', '601', true)`, artistID)

	var w wrappedStats
	json.Unmarshal(call(t, router, "GET", "/api/me/wrapped?year=2025", token, "", http.StatusOK), &w)
	if w.Tracks != 3 || len(w.TopTracks) != 3 {
		t.Fatalf("want 3 songs, got %d: %+v", w.Tracks, w.TopTracks)
	}
	got := map[string]int{}
	for _, tr := range w.TopTracks {
		got[tr.ID] = tr.Plays
	}
	if got["201"] != 3 || got["302"] != 3 || got["303"] != 1 {
		t.Errorf("merged plays: %v", got)
	}
	if len(w.TopArtists) != 1 || w.TopArtists[0].Name != "Edited Artist" {
		t.Errorf("artist edits: %+v", w.TopArtists)
	}
	found := false
	for _, a := range w.TopAlbums {
		if a.ID == "601" {
			found = a.Title == "Edited Album" && a.Artist == "Edited Artist"
		}
	}
	if !found {
		t.Errorf("album edits: %+v", w.TopAlbums)
	}
}

func TestWrappedCountsListenedTime(t *testing.T) {
	db, router, token := newTestRouter(t)
	db.Exec(`TRUNCATE plays`)
	t.Cleanup(func() { db.Exec(`TRUNCATE plays`) })
	other := invitedUser(t, router, token, "listened-other")
	me := userIDOf(t, router, token)

	at := time.Date(2025, 4, 1, 12, 0, 0, 0, time.UTC)
	addPlay(t, db, token, router, me, "110", "81", "510", 240, at)
	addPlay(t, db, token, router, me, "111", "81", "510", 240, at.Add(time.Hour))
	var id int64
	db.QueryRow(`SELECT id FROM plays WHERE deezer_id = '110'`).Scan(&id)
	listened := func(who string, ms int, want int) {
		t.Helper()
		call(t, router, "POST", fmt.Sprintf("/api/me/plays/%d/listened", id), who, fmt.Sprintf(`{"ms":%d}`, ms), want)
	}
	stored := func() int {
		var ms int
		db.QueryRow(`SELECT listened_ms FROM plays WHERE id = $1`, id).Scan(&ms)
		return ms
	}

	listened(token, 30000, http.StatusNoContent)
	listened(token, 20000, http.StatusNoContent)
	if got := stored(); got != 30000 {
		t.Errorf("listened_ms = %d, want 30000", got)
	}
	listened(other, 90000, http.StatusNotFound)
	listened(token, 90000, http.StatusNoContent)
	listened(token, -1, http.StatusBadRequest)

	var w wrappedStats
	json.Unmarshal(call(t, router, "GET", "/api/me/wrapped?year=2025&tz=UTC", token, "", http.StatusOK), &w)
	if w.Plays != 2 || w.Minutes != (90+240)/60 {
		t.Errorf("plays %d, minutes %d; want 2 plays, %d minutes", w.Plays, w.Minutes, (90+240)/60)
	}

	listened(token, 999999, http.StatusNoContent)
	if got := stored(); got != 240000 {
		t.Errorf("listened_ms = %d, want the song length 240000", got)
	}
}

func TestWrappedAlbums(t *testing.T) {
	db, router, token := newTestRouter(t)
	db.Exec(`TRUNCATE plays`)
	t.Cleanup(func() { db.Exec(`TRUNCATE plays`) })
	other := invitedUser(t, router, token, "albums-other")
	me, them := userIDOf(t, router, token), userIDOf(t, router, other)

	const n = wrappedTopAlbums + 2
	at := time.Date(2025, 5, 1, 12, 0, 0, 0, time.UTC)
	for i := 0; i < n; i++ {
		for j := 0; j <= i; j++ {
			addPlay(t, db, token, router, me, fmt.Sprint(1000+i), "91", fmt.Sprint(700+i), 60, at.Add(time.Duration(i*100+j)*time.Minute))
		}
	}
	addPlay(t, db, token, router, me, "1100", "91", "799", 60, at.AddDate(-1, 0, 0))
	addPlay(t, db, other, router, them, "1101", "91", "798", 60, at)

	var w wrappedStats
	json.Unmarshal(call(t, router, "GET", "/api/me/wrapped?year=2025&tz=UTC", token, "", http.StatusOK), &w)
	if w.Albums != n || len(w.TopAlbums) != wrappedTopAlbums || w.TopAlbums[0].ID != fmt.Sprint(700+n-1) {
		t.Errorf("albums %d, top %d: %+v", w.Albums, len(w.TopAlbums), w.TopAlbums)
	}

	var all struct {
		Year   int
		Albums []wrappedAlbum
	}
	json.Unmarshal(call(t, router, "GET", "/api/me/wrapped/albums?year=2025&tz=UTC", token, "", http.StatusOK), &all)
	if all.Year != 2025 || len(all.Albums) != n {
		t.Fatalf("all albums: year %d, %d albums: %+v", all.Year, len(all.Albums), all.Albums)
	}
	for i, a := range all.Albums {
		if want := n - 1 - i; a.ID != fmt.Sprint(700+want) || a.Plays != want+1 || a.Title != "Album "+a.ID || a.Artist != "Artist 91" {
			t.Errorf("album %d: %+v", i, a)
		}
	}

	body := call(t, router, "GET", "/api/me/wrapped/albums?year=2023", token, "", http.StatusOK)
	if string(body) != `{"albums":[],"year":2023}`+"\n" && string(body) != `{"albums":[],"year":2023}` {
		t.Errorf("empty year: %s", body)
	}
	call(t, router, "GET", "/api/me/wrapped/albums?year=abc", token, "", http.StatusBadRequest)
	call(t, router, "GET", "/api/me/wrapped/albums?year=2025", "", "", http.StatusUnauthorized)
}

func TestWrappedAlbumsSkipSingles(t *testing.T) {
	db, router, token := newTestRouter(t)
	db.Exec(`TRUNCATE plays`)
	t.Cleanup(func() { db.Exec(`TRUNCATE plays`) })
	me := userIDOf(t, router, token)

	at := time.Date(2025, 5, 1, 12, 0, 0, 0, time.UTC)
	for i, album := range []string{"801", "801", "801", "802", "802", "803", "804"} {
		addPlay(t, db, token, router, me, "12"+album, "92", album, 60, at.Add(time.Duration(i)*time.Hour))
	}
	for album, kind := range map[string]string{"801": "single", "802": "album", "803": "ep"} {
		if _, err := db.Exec(`INSERT INTO albums (title, deezer_id, record_type) VALUES ($1, $2, $3)`, "Album "+album, album, kind); err != nil {
			t.Fatal(err)
		}
	}

	var w wrappedStats
	json.Unmarshal(call(t, router, "GET", "/api/me/wrapped?year=2025&tz=UTC", token, "", http.StatusOK), &w)
	if w.Albums != 3 || len(w.TopAlbums) != 3 || w.TopAlbums[0].ID != "802" || w.TopAlbums[0].Plays != 2 {
		t.Errorf("albums %d, top: %+v", w.Albums, w.TopAlbums)
	}
	if len(w.TopTracks) != 4 || w.TopTracks[0].ID != "12801" {
		t.Errorf("top tracks: %+v", w.TopTracks)
	}
	var all struct{ Albums []wrappedAlbum }
	json.Unmarshal(call(t, router, "GET", "/api/me/wrapped/albums?year=2025&tz=UTC", token, "", http.StatusOK), &all)
	for _, a := range all.Albums {
		if a.ID == "801" {
			t.Errorf("a single among the albums: %+v", all.Albums)
		}
	}
	if len(all.Albums) != 3 {
		t.Errorf("all albums: %+v", all.Albums)
	}
}

func TestWrappedUsesCurrentCoverWhenThePlayHadNone(t *testing.T) {
	db, router, token := newTestRouter(t)
	db.Exec(`TRUNCATE plays`)
	t.Cleanup(func() { db.Exec(`TRUNCATE plays`) })
	call(t, router, "POST", "/api/me/plays", token, `{"deezer_id":"888"}`, http.StatusOK)

	var w wrappedStats
	json.Unmarshal(call(t, router, "GET", "/api/me/wrapped?tz=UTC", token, "", http.StatusOK), &w)
	if len(w.TopAlbums) != 1 || w.TopAlbums[0].ID != "9" || w.TopAlbums[0].CoverURL != "http://example.com/cover.jpg" {
		t.Errorf("top albums: %+v", w.TopAlbums)
	}
	if len(w.TopTracks) != 1 || w.TopTracks[0].CoverURL != "http://example.com/cover.jpg" {
		t.Errorf("top tracks: %+v", w.TopTracks)
	}
}

func TestWrappedCountsAReissuedAlbumOnce(t *testing.T) {
	db, router, token := newTestRouter(t)
	clean := func() { db.Exec(`TRUNCATE plays, track_checks`) }
	clean()
	t.Cleanup(clean)
	me := userIDOf(t, router, token)
	at := time.Date(2025, 5, 1, 12, 0, 0, 0, time.UTC)
	plays := func(times int, track, albumID, album, cover string) {
		t.Helper()
		for range times {
			at = at.Add(time.Hour)
			meta := fmt.Sprintf(`{"id":%q,"title":"Song %s","artist":"Artist 91","artist_id":"91","album":%q,"album_id":%q,"cover_url":%q,"duration_ms":60000}`,
				track, track, album, albumID, cover)
			if _, err := db.Exec(`INSERT INTO plays (user_id, deezer_id, meta, context_kind, context_id, played_at) VALUES ($1, $2, $3, 'album', $4, $5)`,
				me, track, meta, albumID, at); err != nil {
				t.Fatal(err)
			}
		}
	}
	putOutAgain := func(track, albumID, newTrack, newAlbumID, newAlbum string) {
		t.Helper()
		successor := fmt.Sprintf(`{"id":%q,"album":%q,"album_id":%q,"cover_url":"new-%s"}`, newTrack, newAlbum, newAlbumID, newAlbumID)
		if _, err := db.Exec(`INSERT INTO track_checks (deezer_id, album_id, dead_cover, successor_id, successor) VALUES ($1, $2, $3, $4, $5)`,
			track, albumID, "dead-"+albumID, newTrack, successor); err != nil {
			t.Fatal(err)
		}
	}

	plays(3, "9001", "901", "Twice", "dead-901")
	plays(2, "9002", "901", "Twice", "dead-901")
	plays(4, "9003", "901", "Twice", "dead-901")
	putOutAgain("9001", "901", "9011", "902", "Twice (Deluxe)")
	putOutAgain("9002", "901", "9012", "902", "Twice (Deluxe)")
	putOutAgain("9003", "901", "9013", "903", "A Compilation")
	plays(1, "9001", "902", "Twice (Deluxe)", "new-902")
	plays(6, "9101", "911", "Rival", "fine")
	plays(5, "9201", "921", "Old Single", "dead-921")
	putOutAgain("9201", "921", "9211", "10", "Old Single")
	plays(5, "9201", "10", "Old Single", "new-10")
	putOutAgain("9401", "941", "9411", "9", "Test Album")
	plays(2, "9401", "9", "Test Album", "new-9")
	plays(1, "9301", "931", "Moved", "dead-931")
	putOutAgain("9301", "931", "9311", "932", "Another Title")
	db.Exec(`INSERT INTO albums (title, deezer_id, record_type) VALUES ('Old Single', '921', 'single'), ('Test Album', '941', 'single'), ('Rival', '911', 'album')`)

	var w wrappedStats
	json.Unmarshal(call(t, router, "GET", "/api/me/wrapped?year=2025&tz=UTC", token, "", http.StatusOK), &w)
	got := ""
	for _, a := range w.TopAlbums {
		got += fmt.Sprintf("%s %s %d %s\n", a.ID, a.Title, a.Plays, a.CoverURL)
	}
	const want = "902 Twice (Deluxe) 10 new-902\n911 Rival 6 fine\n9 Test Album 2 new-9\n931 Moved 1 new-932\n"
	if got != want || w.Albums != 4 {
		t.Errorf("%d albums:\n%swant\n%s", w.Albums, got, want)
	}
}

func TestLatestRelease(t *testing.T) {
	to := func(id string) *deezer.Track { return &deezer.Track{AlbumID: id} }
	reissued := map[string]*deezer.Track{"1": to("2"), "2": to("3"), "8": to("9"), "9": to("8")}
	for id, want := range map[string]string{"1": "3", "2": "3"} {
		if got := latestRelease(reissued, id).AlbumID; got != want {
			t.Errorf("%s ends at %s, want %s", id, got, want)
		}
	}
	albums := map[string]*wrappedCounter{"8": {plays: 2}, "9": {plays: 3}}
	joinReissues(albums, reissued)
	total := 0
	for _, a := range albums {
		total += a.plays
	}
	if len(albums) != 1 || total != 5 {
		t.Errorf("two releases that point at each other: %d rows, %d plays", len(albums), total)
	}
}
