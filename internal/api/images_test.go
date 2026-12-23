package api

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestDeezerImageProxy(t *testing.T) {
	const hash = "638e69b9caaf9f9f3f8826febea7b543"
	var gotPath string
	cdn := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		w.Header().Set("Content-Type", "image/jpeg")
		w.Write([]byte("jpeg-bytes"))
	}))
	t.Cleanup(cdn.Close)
	old := deezerImageHost
	deezerImageHost = cdn.URL + "/images/"
	t.Cleanup(func() { deezerImageHost = old })

	router := NewRouter(&Server{})
	get := func(path string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		return rec
	}

	rec := get("/api/img/artist/" + hash + "/1000x1000-000000-80-0-0.jpg")
	if rec.Code != http.StatusOK || rec.Body.String() != "jpeg-bytes" {
		t.Fatalf("status %d, body %q", rec.Code, rec.Body.String())
	}
	if gotPath != "/images/artist/"+hash+"/1000x1000-000000-80-0-0.jpg" {
		t.Errorf("upstream path = %q", gotPath)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "public, max-age=31536000, immutable" {
		t.Errorf("Cache-Control = %q", cc)
	}
	if rec := get("/api/img/cover/" + hash + "/200x200-000000-80-0-0.jpg"); rec.Code != http.StatusOK || gotPath != "/images/cover/"+hash+"/200x200-000000-80-0-0.jpg" {
		t.Errorf("200 px: status %d, upstream %q", rec.Code, gotPath)
	}

	for _, bad := range []string{
		"/api/img/artist/" + hash + "/x.jpg",
		"/api/img/artist/not-a-hash/1000x1000-000000-80-0-0.jpg",
		"/api/img/secret/" + hash + "/1000x1000-000000-80-0-0.jpg",
		"/api/img/artist/" + hash + "/1000x1000-000000-80-0-0.php",
		"/api/img/artist/" + hash + "/9999x9999-000000-80-0-0.jpg",
		"/api/img/artist/" + hash + "/1000x500-000000-80-0-0.jpg",
	} {
		gotPath = ""
		if rec := get(bad); rec.Code != http.StatusNotFound || gotPath != "" {
			t.Errorf("%s: status %d, upstream %q; want 404 without a request", bad, rec.Code, gotPath)
		}
	}
}

func TestSpotifyImageProxy(t *testing.T) {
	const id = "ab6761610000e5eb8e05f88421fa634445ec5cfc"
	var gotPath string
	cdn := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		w.Header().Set("Content-Type", "image/jpeg")
		w.Write([]byte("spotify-jpeg"))
	}))
	t.Cleanup(cdn.Close)
	old := spotifyImageHost
	spotifyImageHost = cdn.URL + "/image/"
	t.Cleanup(func() { spotifyImageHost = old })

	router := NewRouter(&Server{})
	get := func(path string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		return rec
	}
	if rec := get("/api/img/spotify/" + id); rec.Code != http.StatusOK || rec.Body.String() != "spotify-jpeg" || gotPath != "/image/"+id {
		t.Fatalf("status %d, body %q, upstream %q", rec.Code, rec.Body.String(), gotPath)
	}
	if rec := get("/api/img/spotify/ab67616d00001e028e05f88421fa634445ec5cfc"); rec.Code != http.StatusOK {
		t.Errorf("album cover: status %d", rec.Code)
	}
	for _, bad := range []string{"ab67616d000099998e05f88421fa634445ec5cfc", "ab6761610000e5eb8e05f88421fa634445ec5cf", "..%2f..%2fetc"} {
		if rec := get("/api/img/spotify/" + bad); rec.Code != http.StatusNotFound {
			t.Errorf("%s: status %d", bad, rec.Code)
		}
	}
	if got, ok := spotifyAvatarID("https://i.scdn.co/image/" + id); !ok || got != id {
		t.Errorf("spotifyAvatarID = %q %v", got, ok)
	}
	if _, ok := spotifyAvatarID("https://i.scdn.co/image/ab67616d0000b2738e05f88421fa634445ec5cfc"); ok {
		t.Error("an album cover is not an artist picture")
	}
	for px, want := range map[int]string{0: "e5eb", 64: "f178", 160: "f178", 250: "5174", 500: "e5eb", 2000: "e5eb"} {
		if got := spotifyAvatarAt(id, px); got != "ab6761610000"+want+"8e05f88421fa634445ec5cfc" {
			t.Errorf("%d px: %s", px, got)
		}
	}
}

func TestSpotifyHeaderProxy(t *testing.T) {
	const id = "ab67618600001016deddc352191e57cc38400906"
	var gotPath string
	cdn := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		w.Header().Set("Content-Type", "image/jpeg")
		w.Write([]byte("header-jpeg"))
	}))
	t.Cleanup(cdn.Close)
	old := spotifyHeaderHost
	spotifyHeaderHost = cdn.URL + "/image/"
	t.Cleanup(func() { spotifyHeaderHost = old })

	router := NewRouter(&Server{})
	get := func(path string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		return rec
	}
	if rec := get("/api/img/spotify-header/" + id); rec.Code != http.StatusOK || rec.Body.String() != "header-jpeg" || gotPath != "/image/"+id {
		t.Fatalf("status %d, body %q, upstream %q", rec.Code, rec.Body.String(), gotPath)
	}
	for _, bad := range []string{"ab6761610000e5eb8e05f88421fa634445ec5cfc", "ab67618600009999deddc352191e57cc38400906", "..%2f..%2fetc"} {
		if rec := get("/api/img/spotify-header/" + bad); rec.Code != http.StatusNotFound {
			t.Errorf("%s: status %d", bad, rec.Code)
		}
	}
}
