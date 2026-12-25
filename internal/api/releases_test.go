package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"kaikku/internal/deezer"
)

type releasesDeezer struct {
	mu    sync.Mutex
	album string
	asked []string
}

func (d *releasesDeezer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	d.mu.Lock()
	defer d.mu.Unlock()
	artist := strings.Split(r.URL.Path, "/")[2]
	d.asked = append(d.asked, artist)
	if artist == "93" {
		http.Error(w, "down", http.StatusBadGateway)
		return
	}
	fmt.Fprintf(w, `{"data":[{"id":%s%s,"title":"Release","release_date":%q}],"total":1}`, artist, d.album, daysAgo(2))
}

func (d *releasesDeezer) release(album string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.album = album
}

func (d *releasesDeezer) takeAsked() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	asked := d.asked
	d.asked = nil
	slices.Sort(asked)
	return asked
}

func releasesTestServer(t *testing.T) (*Server, *releasesDeezer, func() ([]string, bool), func(string, string)) {
	t.Helper()
	db, router, token, srv := newTestServer(t)
	dz := &releasesDeezer{album: "1"}
	mock := httptest.NewServer(dz)
	t.Cleanup(mock.Close)
	srv.Deezer = deezer.NewClientWithBaseURL(mock.URL)
	srv.DeezerCache = deezer.NewPGStore(db)
	clean := func() { db.Exec(`DELETE FROM deezer_cache WHERE key LIKE 'api:albums:9%'`) }
	clean()
	t.Cleanup(clean)
	me := userIDOf(t, router, token)
	for _, id := range []string{"91", "92", "93"} {
		if _, err := db.Exec(`INSERT INTO followed_artists (user_id, deezer_id, meta) VALUES ($1, $2, $3)`, me, id, `{"id":"`+id+`","name":"A"}`); err != nil {
			t.Fatal(err)
		}
	}
	shelf := func() ([]string, bool) {
		t.Helper()
		srv.cache.forget("albums:")
		var got struct {
			Albums     []pageAlbum
			Incomplete bool
		}
		json.Unmarshal(call(t, router, "GET", "/api/me/releases", token, "", http.StatusOK), &got)
		ids := albumIDs(got.Albums)
		slices.Sort(ids)
		return ids, got.Incomplete
	}
	age := func(artist, by string) {
		t.Helper()
		if _, err := db.Exec(`UPDATE deezer_cache SET expires_at = expires_at - $2::interval WHERE key = 'api:albums:' || $1`, artist, by); err != nil {
			t.Fatal(err)
		}
	}
	return srv, dz, shelf, age
}

func TestNewReleases_OldListsAreShownAtOnce(t *testing.T) {
	_, dz, shelf, age := releasesTestServer(t)
	if ids, incomplete := shelf(); !slices.Equal(ids, []string{"911", "921"}) || !incomplete {
		t.Fatalf("first time: %v, incomplete %v, want both releases and an artist that failed", ids, incomplete)
	}
	if asked := dz.takeAsked(); !slices.Equal(asked, []string{"91", "92", "93"}) {
		t.Fatalf("first time Deezer was asked for %v", asked)
	}
	dz.release("2")
	age("91", "7 hours")
	age("92", "6 days")
	if ids, incomplete := shelf(); !slices.Equal(ids, []string{"911", "921"}) || !incomplete {
		t.Errorf("hours later: %v, incomplete %v, want the last lists, marked as old", ids, incomplete)
	}
	if asked := dz.takeAsked(); !slices.Equal(asked, []string{"93"}) {
		t.Errorf("hours later the listener waited for %v, want only the artist without a list", asked)
	}
	age("92", "2 days")
	if ids, _ := shelf(); !slices.Equal(ids, []string{"911", "922"}) {
		t.Errorf("a list older than a week: %v, want it asked for again", ids)
	}
}

func TestNewReleases_ListsAreRefreshedBeforeTheyGetOld(t *testing.T) {
	srv, dz, shelf, age := releasesTestServer(t)
	shelf()
	dz.takeAsked()
	dz.release("2")
	age("91", "4 hours 30 minutes")
	age("92", "3 hours 30 minutes")
	srv.refreshReleases(context.Background())
	if asked := dz.takeAsked(); !slices.Equal(asked, []string{"91", "93"}) {
		t.Errorf("the pass asked for %v, want the list that would get old within two passes and the missing one", asked)
	}
	if ids, _ := shelf(); !slices.Equal(ids, []string{"912", "921"}) {
		t.Errorf("after the pass: %v", ids)
	}
	if asked := dz.takeAsked(); !slices.Equal(asked, []string{"93"}) {
		t.Errorf("after the pass the listener waited for %v", asked)
	}
}
