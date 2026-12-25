package api

import (
	"encoding/json"
	"net/http"
	"testing"

	"kaikku/internal/deezer"
)

func TestGenres(t *testing.T) {
	db, router, token, _ := newTestServer(t)
	db.Exec(`TRUNCATE plays, liked_tracks, artist_tags`)
	t.Cleanup(func() { db.Exec(`TRUNCATE plays, liked_tracks, artist_tags`) })
	me := userIDOf(t, router, token)
	db.Exec(`INSERT INTO artist_tags (deezer_id, name, tags) VALUES
	         ('1', 'Test Artist', '[{"name":"phonk","count":100},{"name":"rap","count":40}]'),
	         ('2', 'Other Artist', '[{"name":"phonk","count":70}]'),
	         ('3', 'Feat Artist', '[{"name":"rap","count":90}]')`)
	meta := `{"id":"700","title":"Mine","artist":"Other Artist","artist_id":"2","album":"Al","album_id":"9"}`
	for range 3 {
		db.Exec(`INSERT INTO plays (user_id, deezer_id, meta, context_kind, context_id) VALUES ($1, '700', $2, 'album', '9')`, me, meta)
	}

	var list struct{ Genres []genre }
	json.Unmarshal(call(t, router, "GET", "/api/genres", token, "", http.StatusOK), &list)
	if len(list.Genres) < 2 || list.Genres[0].Slug != "phonk" {
		t.Fatalf("genres: %+v (your genre first, then the popular ones)", list.Genres)
	}

	var page struct {
		Genre   genre
		Own     []deezer.Track
		Artists []deezer.Artist
		Tracks  []deezer.Track
	}
	json.Unmarshal(call(t, router, "GET", "/api/genres/phonk", token, "", http.StatusOK), &page)
	ids := func(ts []deezer.Track) string {
		s := ""
		for _, t := range ts {
			s += t.ID + ","
		}
		return s
	}
	if page.Genre.Name != "phonk" || ids(page.Own) != "700," || len(page.Artists) != 1 || page.Artists[0].ID != "1" || ids(page.Tracks) != "888," {
		t.Fatalf("phonk: %+v own %s tracks %s", page, ids(page.Own), ids(page.Tracks))
	}
	call(t, router, "GET", "/api/genres/jazz", token, "", http.StatusNotFound)
}

func TestGenrePageFollowsAdminEdits(t *testing.T) {
	db, router, token, _ := newTestServer(t)
	clean := func() { db.Exec(`TRUNCATE plays, liked_tracks, artist_tags`) }
	clean()
	t.Cleanup(clean)
	me := userIDOf(t, router, token)
	db.Exec(`INSERT INTO artist_tags (deezer_id, name, tags) VALUES
	         ('1', 'Test Artist', '[{"name":"phonk","count":100}]'), ('2', 'Other Artist', '[{"name":"phonk","count":70}]')`)
	if _, err := db.Exec(`INSERT INTO plays (user_id, deezer_id, meta, context_kind, context_id) VALUES ($1, '700', $2, 'album', '55')`, me,
		`{"id":"700","title":"Mine","artist":"Other Artist","artist_id":"2","album":"Al","album_id":"55"}`); err != nil {
		t.Fatal(err)
	}
	edit := func(fields string) {
		t.Helper()
		if _, err := db.Exec(`INSERT INTO albums (deezer_id, title) VALUES ('9', 'Renamed') ON CONFLICT (deezer_id) DO NOTHING`); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(`UPDATE albums SET ` + fields + ` WHERE deezer_id = '9'`); err != nil {
			t.Fatal(err)
		}
	}
	shown := func() string {
		t.Helper()
		var page struct{ Own, Tracks []deezer.Track }
		json.Unmarshal(call(t, router, "GET", "/api/genres/phonk", token, "", http.StatusOK), &page)
		out := ""
		for _, x := range append(page.Own, page.Tracks...) {
			out += x.ID + ":" + x.Album + " "
		}
		return out
	}
	if got := shown(); got != "700:Al 888:Test Album " {
		t.Fatalf("before the edits: %s", got)
	}
	edit("edited = true")
	if got := shown(); got != "700:Al 888:Renamed " {
		t.Errorf("a renamed release: %s", got)
	}
	edit("hidden = true")
	if got := shown(); got != "700:Al " {
		t.Errorf("a hidden release: %s", got)
	}
}
