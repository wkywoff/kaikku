package deezer

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestReissueLookups(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/track/1", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"id":1,"title":"Song","readable":false,"isrc":"X1","duration":100,"album":{"id":10}}`))
	})
	mux.HandleFunc("/track/isrc:X1", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"id":2,"title":"Song","readable":true,"isrc":"X1","duration":100,"album":{"id":20}}`))
	})
	mux.HandleFunc("/album/10", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(`{"id":20}`)) })
	mux.HandleFunc("/album/20", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(`{"id":20}`)) })
	mux.HandleFunc("/album/30", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"error":{"type":"DataException","message":"no data","code":800}}`))
	})
	mux.HandleFunc("/cover/dead", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/cover/"+emptyImageHash+"/1000x1000.jpg", http.StatusFound)
	})
	mux.HandleFunc("/cover/live", func(w http.ResponseWriter, r *http.Request) {})
	mux.HandleFunc("/cover/broken", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusBadGateway) })
	srv := httptest.NewServer(mux)
	defer srv.Close()
	c := NewClientWithBaseURL(srv.URL)

	if tr, playable, err := c.LiveTrack("1"); err != nil || playable || tr.AlbumID != "10" {
		t.Errorf("replaced song: %+v %v %v", tr, playable, err)
	}
	if tr, playable, err := c.LiveTrack("isrc:X1"); err != nil || !playable || tr.ID != "2" {
		t.Errorf("song by ISRC: %+v %v %v", tr, playable, err)
	}
	for id, want := range map[string]bool{"10": true, "20": false, "30": true} {
		if gone, err := c.AlbumGone(id); err != nil || gone != want {
			t.Errorf("album %s: gone %v %v, want %v", id, gone, err, want)
		}
	}
	for path, want := range map[string]bool{"dead": true, "live": false} {
		if gone, err := c.CoverGone(srv.URL + "/cover/" + path); err != nil || gone != want {
			t.Errorf("cover %s: gone %v %v, want %v", path, gone, err, want)
		}
	}
	if _, err := c.CoverGone(srv.URL + "/cover/broken"); err == nil {
		t.Error("a CDN failure must not count as an answer")
	}

	c.egresses[0].setClosed(true, "HK")
	if _, _, err := c.LiveTrack("1"); err == nil {
		t.Error("a closed country must not be asked whether a song is gone")
	}
	if gone, err := c.AlbumGone("30"); err == nil || gone {
		t.Error("a closed country must not be asked whether a release is gone")
	}
}
