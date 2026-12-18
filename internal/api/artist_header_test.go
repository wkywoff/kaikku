package api

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/jpeg"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func jpegSized(t *testing.T, w, h int) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, image.NewRGBA(image.Rect(0, 0, w, h)), nil); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestArtistHeader(t *testing.T) {
	f := newSpotifyTestServer(t)
	dir := t.TempDir()
	f.srv.StorageDir = dir
	if err := f.srv.refreshSpotify(context.Background(), "50", "Test Band"); err != nil {
		t.Fatal(err)
	}
	var id string
	f.db.QueryRow(`INSERT INTO artists (name, deezer_id) VALUES ('Test Band', '50') RETURNING id`).Scan(&id)
	edit := func(method string, body []byte, query string, want int) (out struct {
		HeaderURL     string `json:"header_url"`
		HeaderCustom  bool   `json:"header_custom"`
		HeaderHidden  bool   `json:"header_hidden"`
		SpotifyHeader string `json:"spotify_header_url"`
	}) {
		t.Helper()
		rec := adminRequest(f.router, method, "/api/artists/"+id+"/header"+query, f.token, body, "image/jpeg")
		if rec.Code != want {
			t.Fatalf("%s header: %d %s, want %d", method, rec.Code, rec.Body.String(), want)
		}
		json.Unmarshal(rec.Body.Bytes(), &out)
		return out
	}

	if a := f.artistPage(t, "50"); a.HeaderURL != spBandHeader {
		t.Fatalf("Spotify header = %q", a.HeaderURL)
	}
	for _, size := range [][2]int{{300, 120}, {3000, 1200}} {
		edit("PUT", jpegSized(t, size[0], size[1]), "", http.StatusBadRequest)
	}

	got := edit("PUT", jpegSized(t, 1500, 640), "", http.StatusOK)
	if !got.HeaderCustom || !strings.HasPrefix(got.HeaderURL, "/media/covers/headers/") || got.SpotifyHeader != spBandHeader {
		t.Fatalf("after upload: %+v", got)
	}
	file := filepath.Join(dir, strings.TrimPrefix(got.HeaderURL, "/media/"))
	if _, err := os.Stat(file); err != nil {
		t.Fatalf("uploaded header not on disk: %v", err)
	}
	if a := f.artistPage(t, "50"); a.HeaderURL != got.HeaderURL {
		t.Fatalf("page header = %q, want the uploaded one", a.HeaderURL)
	}

	if got := edit("DELETE", nil, "?hide=1", http.StatusOK); got.HeaderURL != "" || !got.HeaderHidden {
		t.Fatalf("after hiding: %+v", got)
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Errorf("replaced header left on disk: %v", err)
	}
	if a := f.artistPage(t, "50"); a.HeaderURL != "" {
		t.Fatalf("a hidden header is still shown: %q", a.HeaderURL)
	}

	if got := edit("DELETE", nil, "", http.StatusOK); got.HeaderHidden || got.HeaderCustom {
		t.Fatalf("after reset: %+v", got)
	}
	if a := f.artistPage(t, "50"); a.HeaderURL != spBandHeader {
		t.Fatalf("Spotify header did not come back: %q", a.HeaderURL)
	}
}
