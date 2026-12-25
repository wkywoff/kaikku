package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"kaikku/internal/deezer"
)

func init() { artistSongsLimit = deezer.NewLimiter(10000, time.Second) }

func TestArtistSongsOnReleaseCostOneRequest(t *testing.T) {
	db, router, token, srv := newTestServer(t)
	if _, err := db.Exec(`INSERT INTO artists (deezer_id, name, edited) VALUES ('7', 'Guest by Admin', true), ('2', 'Other', false)`); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var asked []string
	const me, other, guest = `{"id":1,"name":"Me","role":"Main"}`, `{"id":2,"name":"Other","role":"Main"}`, `{"id":7,"name":"Guest","role":"Featured"}`
	song := func(id, title string, seconds int, artist string, contributors ...string) string {
		credits := ""
		if contributors != nil {
			credits = `,"contributors":[` + strings.Join(contributors, ",") + `]`
		}
		return fmt.Sprintf(`{"id":%s,"title":%q,"duration":%d,"isrc":"ISRC%s","artist":%s%s}`, id, title, seconds, id, artist, credits)
	}
	answers := map[string]string{
		"/artist/1/albums": `{"data":[{"id":71,"title":"Mine","release_date":"2020-01-02","record_type":"album"}],"total":1}`,
		"/album/71/tracks": `{"data":[` + strings.Join([]string{
			song("711", "Popular", 100, me), song("712", "Also a single", 120, me), song("713", "Rare", 130, me),
			song("714", "By another, with me", 140, other), song("715", "By another alone", 150, other),
		}, ",") + `],"total":5}`,
		"/artist/1/top": `{"data":[` + strings.Join([]string{song("711", "Popular", 100, me, me, guest), song("999", "Also a single", 121, me, me, other)}, ",") + `],"total":2}`,
		"/track/714":    song("714", "By another, with me", 140, other, other, me),
		"/track/715":    song("715", "By another alone", 150, other, other),
	}
	dz := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		asked = append(asked, r.URL.Path)
		body, ok := answers[r.URL.Path]
		mu.Unlock()
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Write([]byte(body))
	}))
	t.Cleanup(dz.Close)
	srv.Deezer = deezer.NewClientWithBaseURL(dz.URL)
	queued := 0
	srv.Background = func(func()) { queued++ }

	requests := func() string {
		mu.Lock()
		defer mu.Unlock()
		var out []string
		for _, path := range asked {
			if path != "/track/713" {
				out = append(out, path)
			}
		}
		asked = nil
		return strings.Join(out, " ")
	}
	songs := func() []deezer.Track {
		t.Helper()
		var got struct{ Tracks []deezer.Track }
		json.Unmarshal(call(t, router, "GET", "/api/discover/artists/1/albums/71/songs", token, "", http.StatusOK), &got)
		return got.Tracks
	}

	got := songs()
	if names := namesIn(got); names != "711:Me, Guest by Admin; 712:Me, Other; 713:; 714:Other, Me; 715:Other" {
		t.Errorf("names: %s", names)
	}
	if got[2].Artist != "Me" || got[2].ArtistID != "1" || got[2].ISRC != "ISRC713" {
		t.Errorf("a song without known guests: %+v", got[2])
	}
	if r := requests(); r != "/artist/1/albums /album/71/tracks /artist/1/top /track/714 /track/715" && r != "/artist/1/albums /album/71/tracks /artist/1/top /track/715 /track/714" {
		t.Errorf("requests to Deezer: %s", r)
	}
	if queued != 0 {
		t.Errorf("%d jobs in the background, want none for Spotify", queued)
	}
	songs()
	if r := requests(); r != "" {
		t.Errorf("the second time: %s", r)
	}

	set := func(path, body string) {
		mu.Lock()
		defer mu.Unlock()
		answers[path] = body
	}
	const others = "/api/discover/artists/2/albums/71/songs"
	set("/artist/2/albums", answers["/artist/1/albums"])
	set("/artist/2/top", `{"data":[],"total":0}`)
	set("/track/711", goneAnswer)
	set("/track/713", song("713", "Rare", 130, me, me, guest))
	call(t, router, "GET", others, token, "", http.StatusBadGateway)
	set("/track/712", song("712", "Also a single", 120, me, me, other))
	var rest struct{ Tracks []deezer.Track }
	json.Unmarshal(call(t, router, "GET", others, token, "", http.StatusOK), &rest)
	if names := namesIn(rest.Tracks); names != "711:; 712:Me, Other; 713:Me, Guest by Admin; 714:Other, Me; 715:Other" {
		t.Errorf("a deleted song must not hold up the rest: %s", names)
	}

	if _, err := db.Exec(`INSERT INTO albums (deezer_id, title, artist_ids, credits_from) VALUES ('71', 'Mine', '{2}', '{1}')`); err != nil {
		t.Fatal(err)
	}
	if names := namesIn(songs()[:1]); names != "711:Other, Guest by Admin" {
		t.Errorf("after the release was moved to another artist: %s", names)
	}
	call(t, router, "GET", "/api/discover/artists/1/albums/x/songs", token, "", http.StatusBadRequest)
	call(t, router, "GET", "/api/discover/artists/1/albums/72/songs", token, "", http.StatusBadGateway)
}
