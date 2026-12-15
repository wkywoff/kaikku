package api

import (
	"encoding/json"
	"net/http"
	"slices"
	"testing"
)

func TestDiscography_OpenedReleaseMissingFromDeezerListIsAdded(t *testing.T) {
	db, router, token := newTestRouter(t)

	var albums struct{ Albums []pageAlbum }
	getJSON(t, router, "/api/discover/artists/1/albums", token, false, &albums)
	if slices.Contains(albumIDs(albums.Albums), "11") {
		t.Fatalf("album 11 must not be in Deezer's list: %+v", albums.Albums)
	}

	var page struct{ Album pageAlbum }
	getJSON(t, router, "/api/discover/albums/11", token, false, &page)
	getJSON(t, router, "/api/discover/albums/9", token, false, &page)

	var extras int
	db.QueryRow(`SELECT count(*) FROM discography_extras`).Scan(&extras)
	if extras != 2 {
		t.Errorf("remembered %d rows, want album 11 for artists 1 and 2", extras)
	}
	var coMain, guest struct{ Albums []pageAlbum }
	getJSON(t, router, "/api/discover/artists/2/albums", token, false, &coMain)
	getJSON(t, router, "/api/discover/artists/3/albums", token, false, &guest)
	if got := albumIDs(coMain.Albums); !slices.Equal(got, []string{"11"}) {
		t.Errorf("co-main artist discography = %v, want 11", got)
	}
	if len(guest.Albums) != 0 {
		t.Errorf("featured artist discography = %+v, want empty", guest.Albums)
	}
	getJSON(t, router, "/api/discover/artists/1/albums", token, false, &albums)
	if got := albumIDs(albums.Albums); !slices.Equal(got, []string{"11", "9", "10"}) {
		t.Errorf("discography = %v, want 11 9 10", got)
	}
	var artist struct{ Albums []pageAlbum }
	getJSON(t, router, "/api/discover/artists/1", token, false, &artist)
	if got := albumIDs(artist.Albums); !slices.Contains(got, "11") {
		t.Errorf("artist page albums = %v, want 11 among them", got)
	}
}

func TestDiscography_RememberedIDThatDeezerServesAsListedReleaseIsNotRepeated(t *testing.T) {
	db, router, token := newTestRouter(t)
	if _, err := db.Exec(`INSERT INTO discography_extras (artist_id, album_id) VALUES ('1', '12')`); err != nil {
		t.Fatal(err)
	}

	var albums, artist struct{ Albums []pageAlbum }
	getJSON(t, router, "/api/discover/artists/1/albums", token, false, &albums)
	getJSON(t, router, "/api/discover/artists/1", token, false, &artist)
	for name, got := range map[string][]string{"discography": albumIDs(albums.Albums), "artist page": albumIDs(artist.Albums)} {
		if !slices.Equal(got, []string{"9", "10"}) {
			t.Errorf("%s = %v, want 9 10", name, got)
		}
	}
}

func TestDiscography_RememberedReleaseFollowsCreditEdits(t *testing.T) {
	_, router, token := newTestRouter(t)

	var page struct{ Album pageAlbum }
	getJSON(t, router, "/api/discover/albums/11", token, false, &page)
	var id string
	if err := json.Unmarshal(postJSON(router, "/api/albums/deezer/11/claim", "", token).Body.Bytes(), &struct{ ID *string }{&id}); err != nil || id == "" {
		t.Fatalf("claim: %v", err)
	}
	put(t, router, "/api/albums/"+id, token, `{"title":"Late Album","artists":["2"]}`, http.StatusOK)

	var to, from struct{ Albums []pageAlbum }
	getJSON(t, router, "/api/discover/artists/2/albums", token, false, &to)
	getJSON(t, router, "/api/discover/artists/1/albums", token, false, &from)
	if !slices.Contains(albumIDs(to.Albums), "11") {
		t.Errorf("artist 2 discography: %+v", to.Albums)
	}
	if slices.Contains(albumIDs(from.Albums), "11") {
		t.Errorf("artist 1 discography still has the moved release: %+v", from.Albums)
	}
}
