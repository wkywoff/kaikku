package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"kaikku/internal/deezer"
	"kaikku/internal/lyrics"
)

func TestLyrics_BadIDAndOff(t *testing.T) {
	_, router := newAuthTestServer(t)
	user := tokenOf(t, register(router, "owner", ""))
	if rec := request(router, "GET", "/api/lyrics/abc", user); rec.Code != http.StatusBadRequest {
		t.Errorf("bad id = %d", rec.Code)
	}
	if rec := request(router, "GET", "/api/lyrics/3135556", user); rec.Code != http.StatusOK || rec.Body.String() != "{\"lyrics\":null}\n" {
		t.Errorf("lyrics off = %d %q", rec.Code, rec.Body.String())
	}
	if rec := request(router, "GET", "/api/lyrics/3135556", ""); rec.Code != http.StatusUnauthorized {
		t.Errorf("anonymous = %d", rec.Code)
	}
}

type countingLyrics struct{ asked atomic.Int32 }

func (c *countingLyrics) Name() string { return "lrclib" }

func (c *countingLyrics) Find(context.Context, lyrics.Track) (*lyrics.Lyrics, error) {
	c.asked.Add(1)
	return nil, nil
}

func TestLyrics_ReleaseDateSaysWhenToAskAgain(t *testing.T) {
	db, router, token, srv := newTestServer(t)
	mux := http.NewServeMux()
	mux.HandleFunc("/track/", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"id":71,"title":"New Song","duration":100,"artist":{"id":1,"name":"A"},"album":{"id":72,"title":"New Album"}}`))
	})
	mux.HandleFunc("/album/72", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"id":72,"title":"New Album","release_date":"` + daysAgo(1) + `","artist":{"id":1,"name":"A"}}`))
	})
	dz := httptest.NewServer(mux)
	t.Cleanup(dz.Close)
	srv.Deezer = deezer.NewClientWithBaseURL(dz.URL)
	source := &countingLyrics{}
	srv.Lyrics = &lyrics.Service{DB: db, Providers: []lyrics.Provider{source}}
	t.Cleanup(func() { db.Exec(`DELETE FROM lyrics WHERE deezer_id = '71'`) })

	searches := func(db *sql.DB) int32 {
		t.Helper()
		if _, err := db.Exec(`INSERT INTO lyrics (deezer_id, source, sync, fetched_at) VALUES ('71', '', '', now() - interval '5 hours')
			ON CONFLICT (deezer_id) DO UPDATE SET fetched_at = EXCLUDED.fetched_at`); err != nil {
			t.Fatal(err)
		}
		before := source.asked.Load()
		call(t, router, "GET", "/api/lyrics/71", token, "", http.StatusOK)
		return source.asked.Load() - before
	}
	if n := searches(db); n != 0 {
		t.Errorf("the date isn't known: searched %d times, want 0", n)
	}
	if _, err := db.Exec(`INSERT INTO ingest_jobs (source_ref, title, artist_name, album_artist_name, album_title, duration_ms, status, release_date)
		VALUES ('deezer:71', 'New Song', 'A', 'A', 'New Album', 100000, 'done', current_date - 1)`); err != nil {
		t.Fatal(err)
	}
	if n := searches(db); n != 1 {
		t.Errorf("the download knows the date: searched %d times, want 1", n)
	}
	db.Exec(`DELETE FROM ingest_jobs`)
	if _, err := srv.Deezer.GetAlbum("72"); err != nil {
		t.Fatal(err)
	}
	if n := searches(db); n != 1 {
		t.Errorf("the cached album knows the date: searched %d times, want 1", n)
	}
}

type titleLyrics struct{}

func (titleLyrics) Name() string { return "lrclib" }

func (titleLyrics) Find(_ context.Context, t lyrics.Track) (*lyrics.Lyrics, error) {
	return &lyrics.Lyrics{Sync: lyrics.SyncLine, Lines: []lyrics.Line{{Text: t.Artist + " - " + t.Title}}}, nil
}

func TestLyrics_SongDeletedFromDeezer(t *testing.T) {
	db, router, token, srv := newTestServer(t)
	srv.Lyrics = &lyrics.Service{DB: db, Providers: []lyrics.Provider{titleLyrics{}}}
	clean := func() { db.Exec(`TRUNCATE lyrics, liked_tracks`) }
	clean()
	t.Cleanup(clean)

	call(t, router, "GET", "/api/lyrics/404", token, "", http.StatusNotFound)
	like(t, db, userIDOf(t, router, token), 404, savedSong(404, 61, "GONE", ""))
	var got struct{ Lyrics *lyrics.Lyrics }
	json.Unmarshal(call(t, router, "GET", "/api/lyrics/404", token, "", http.StatusOK), &got)
	if got.Lyrics == nil || got.Lyrics.Lines[0].Text != "Test Artist - Song 404" {
		t.Errorf("lyrics = %+v", got.Lyrics)
	}
}
