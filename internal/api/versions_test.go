package api

import (
	"encoding/json"
	"net/http"
	"slices"
	"testing"
)

type versionsPage struct {
	Album struct {
		ID        string `json:"id"`
		VersionOf string `json:"version_of"`
	}
	Versions []pageAlbum
}

func TestAlbumVersions(t *testing.T) {
	_, router, token := newTestRouter(t)
	claim := func(dz string) string {
		var id string
		if err := json.Unmarshal(postJSON(router, "/api/albums/deezer/"+dz+"/claim", "", token).Body.Bytes(), &struct{ ID *string }{&id}); err != nil || id == "" {
			t.Fatalf("claim %s: %v", dz, err)
		}
		return id
	}
	single, album := claim("10"), claim("9")
	discography := func() []string {
		var d struct{ Albums []pageAlbum }
		getJSON(t, router, "/api/discover/artists/1/albums", token, true, &d)
		return albumIDs(d.Albums)
	}
	versions := func(dz string) versionsPage {
		var p versionsPage
		getJSON(t, router, "/api/discover/albums/"+dz, token, false, &p)
		return p
	}

	put(t, router, "/api/albums/"+single, token, `{"title":"Old Single","version_of":"10"}`, http.StatusBadRequest)
	put(t, router, "/api/albums/"+single, token, `{"title":"Old Single","version_of":"9"}`, http.StatusOK)
	if got := discography(); !slices.Equal(got, []string{"9"}) {
		t.Errorf("discography with a version: %v", got)
	}
	if p := versions("9"); !slices.Equal(albumIDs(p.Versions), []string{"10"}) {
		t.Errorf("main release versions: %+v", p.Versions)
	}
	if p := versions("10"); p.Album.VersionOf != "9" || !slices.Equal(albumIDs(p.Versions), []string{"9"}) {
		t.Errorf("version page: %+v", p)
	}

	put(t, router, "/api/albums/"+album, token, `{"title":"Test Album","version_of":"10"}`, http.StatusOK)
	if got := discography(); !slices.Equal(got, []string{"10"}) {
		t.Errorf("after swapping the main release: %v", got)
	}

	put(t, router, "/api/albums/"+album, token, `{"title":"Test Album","version_of":""}`, http.StatusOK)
	if got := discography(); len(got) != 2 {
		t.Errorf("after unlinking: %v", got)
	}
}

func TestVersionIsListedWhenDeezerDropsItsMainRelease(t *testing.T) {
	db, router, token := newTestRouter(t)
	listener := invitedUser(t, router, token, "version-listener")
	if _, err := db.Exec(`INSERT INTO albums (title, deezer_id, version_of) VALUES ('Test Album', '9', NULL), ('Old Single', '10', '9')`); err != nil {
		t.Fatal(err)
	}
	expect := func(when string, want ...string) {
		t.Helper()
		for _, path := range []string{"/api/discover/artists/1", "/api/discover/artists/1/albums"} {
			var page struct{ Albums []pageAlbum }
			getJSON(t, router, path, listener, false, &page)
			if got := albumIDs(page.Albums); !slices.Equal(got, want) {
				t.Errorf("%s: %s lists %v, want %v", when, path, got, want)
			}
		}
	}
	expect("the main release is on Deezer", "9")
	db.Exec(`UPDATE albums SET hidden = true WHERE deezer_id = '9'`)
	expect("the main release is hidden by an admin")
	db.Exec(`UPDATE albums SET hidden = false, version_of = '999' WHERE deezer_id IN ('9', '10')`)
	db.Exec(`UPDATE albums SET version_of = NULL WHERE deezer_id = '9'`)
	expect("the main release is gone from Deezer", "9", "10")
}
