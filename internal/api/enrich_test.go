package api

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"kaikku/internal/deezer"
)

func init() { namesLimit = deezer.NewLimiter(10000, time.Second) }

type slowSongs struct {
	db     *sql.DB
	router http.Handler
	token  string
	srv    *Server
	asked  atomic.Int32
	let    chan struct{}
	answer func()
}

func newSlowSongs(t *testing.T) *slowSongs {
	t.Helper()
	f := &slowSongs{let: make(chan struct{})}
	f.answer = sync.OnceFunc(func() { close(f.let) })
	f.db, f.router, f.token, f.srv = newTestServer(t)
	const artist, other = `{"id":1,"name":"Test Artist","role":"Main"}`, `{"id":2,"name":"Other Artist","role":"Main"}`
	mux := http.NewServeMux()
	mux.HandleFunc("/album/{id}", func(w http.ResponseWriter, r *http.Request) {
		main := artist
		if r.PathValue("id") == "81" {
			main += "," + other
		}
		fmt.Fprintf(w, `{"id":%s,"title":"Album","release_date":"2020-01-02","nb_tracks":3,"artist":%s,"contributors":[%s]}`, r.PathValue("id"), artist, main)
	})
	mux.HandleFunc("/album/{id}/tracks", func(w http.ResponseWriter, r *http.Request) {
		var rows []string
		for i := 1; i <= 3; i++ {
			rows = append(rows, fmt.Sprintf(`{"id":%s%d,"title":"Song %d","duration":100,"track_position":%d,"artist":%s}`, r.PathValue("id"), i, i, i, artist))
		}
		fmt.Fprintf(w, `{"data":[%s],"total":3}`, strings.Join(rows, ","))
	})
	mux.HandleFunc("/track/{id}", func(w http.ResponseWriter, r *http.Request) {
		f.asked.Add(1)
		<-f.let
		switch id := r.PathValue("id"); id {
		case "803":
			w.WriteHeader(http.StatusServiceUnavailable)
		case "811":
			fmt.Fprintf(w, `{"id":%s,"title":"Song","artist":%s,"contributors":[%s]}`, id, artist, artist)
		default:
			fmt.Fprintf(w, `{"id":%s,"title":"Song","artist":%s,"contributors":[%s,{"id":7,"name":"Guest","role":"Featured"}]}`, id, artist, artist)
		}
	})
	mux.HandleFunc("/artist/{id}/albums", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(`{"data":[],"total":0}`)) })
	dz := httptest.NewServer(mux)
	t.Cleanup(dz.Close)
	t.Cleanup(f.answer)
	f.srv.Deezer = deezer.NewClientWithBaseURL(dz.URL)
	f.srv.Background = nil
	return f
}

type albumAnswer struct {
	Tracks       []deezer.Track
	NamesPending bool `json:"names_pending"`
}

func namesIn(tracks []deezer.Track) string {
	var out []string
	for _, tr := range tracks {
		out = append(out, tr.ID+":"+joinRefNames(tr.Contributors))
	}
	return strings.Join(out, "; ")
}

func (f *slowSongs) album(t *testing.T, path string) (a albumAnswer, took time.Duration) {
	t.Helper()
	start := time.Now()
	json.Unmarshal(call(t, f.router, "GET", "/api/discover/albums/"+path, f.token, "", http.StatusOK), &a)
	return a, time.Since(start)
}

func (f *slowSongs) late(t *testing.T, id string) albumSpotifyReply {
	t.Helper()
	var reply albumSpotifyReply
	json.Unmarshal(call(t, f.router, "GET", "/api/discover/albums/"+id+"/spotify?names=1", f.token, "", http.StatusOK), &reply)
	return reply
}

func (f *slowSongs) allLate(t *testing.T, id string) string {
	t.Helper()
	for range 100 {
		if reply := f.late(t, id); !reply.NamesPending {
			var tracks []deezer.Track
			for i := 1; i <= 3; i++ {
				if refs := reply.Names[id+fmt.Sprint(i)]; refs != nil {
					tracks = append(tracks, deezer.Track{ID: id + fmt.Sprint(i), Contributors: refs})
				}
			}
			return namesIn(tracks)
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("the names never arrived")
	return ""
}

func TestAlbumOpensWithoutWaitingForGuests(t *testing.T) {
	f := newSlowSongs(t)
	if _, err := f.db.Exec(`INSERT INTO artists (deezer_id, name, edited) VALUES ('7', 'Guest by Admin', true)`); err != nil {
		t.Fatal(err)
	}
	a, took := f.album(t, "82")
	if !a.NamesPending || len(a.Tracks) != 3 || took > 5*namesPatience {
		t.Fatalf("opened in %s, pending %v, %d songs", took, a.NamesPending, len(a.Tracks))
	}
	if reply := f.late(t, "82"); !reply.NamesPending || reply.Pending {
		t.Errorf("while the songs load: %+v", reply)
	}
	if _, took := f.album(t, "82"); took > 5*namesPatience {
		t.Errorf("opened again in %s", took)
	}
	f.answer()
	const all = "821:Test Artist, Guest by Admin; 822:Test Artist, Guest by Admin; 823:Test Artist, Guest by Admin"
	if got := f.allLate(t, "82"); got != all {
		t.Errorf("late names: %s", got)
	}
	if n := f.asked.Load(); n != 3 {
		t.Errorf("%d songs were asked for, want 3: both visits share one load", n)
	}
	if a, _ := f.album(t, "82"); a.NamesPending || namesIn(a.Tracks) != all {
		t.Errorf("opened later: pending %v, %s", a.NamesPending, namesIn(a.Tracks))
	}
}

func TestAlbumWaitsForGuestsWhenTheyAreQuick(t *testing.T) {
	old := namesPatience
	namesPatience = 10 * time.Second
	t.Cleanup(func() { namesPatience = old })
	f := newSlowSongs(t)
	f.answer()
	if a, _ := f.album(t, "82"); a.NamesPending || namesIn(a.Tracks) != "821:Test Artist, Guest; 822:Test Artist, Guest; 823:Test Artist, Guest" {
		t.Errorf("pending %v, %s", a.NamesPending, namesIn(a.Tracks))
	}
}

func TestAlbumByTwoArtistsNamesBothUntilTheSongsAreKnown(t *testing.T) {
	f := newSlowSongs(t)
	if a, _ := f.album(t, "81"); namesIn(a.Tracks) != "811:Test Artist, Other Artist; 812:Test Artist, Other Artist; 813:Test Artist, Other Artist" {
		t.Errorf("at first: %s", namesIn(a.Tracks))
	}
	f.answer()
	if got := f.allLate(t, "81"); got != "811:Test Artist; 812:Test Artist, Guest; 813:Test Artist, Guest" {
		t.Errorf("then: %s", got)
	}
}

func TestOneFailedSongDoesNotKeepTheAlbumWaiting(t *testing.T) {
	f := newSlowSongs(t)
	f.album(t, "80")
	f.answer()
	if got := f.allLate(t, "80"); got != "801:Test Artist, Guest; 802:Test Artist, Guest" {
		t.Errorf("names: %s", got)
	}
}

func TestReleaseEditorWaitsForAllNames(t *testing.T) {
	f := newSlowSongs(t)
	time.AfterFunc(2*namesPatience, f.answer)
	req := httptest.NewRequest("GET", "/api/discover/albums/82?edit=1", nil)
	req.Header.Set("Authorization", "Bearer "+f.token)
	req.Header.Set("X-Admin-Mode", "1")
	rec := httptest.NewRecorder()
	f.router.ServeHTTP(rec, req)
	var a albumAnswer
	json.Unmarshal(rec.Body.Bytes(), &a)
	if a.NamesPending || !strings.Contains(namesIn(a.Tracks), "823:Test Artist, Guest") {
		t.Errorf("pending %v, %s", a.NamesPending, namesIn(a.Tracks))
	}
}
