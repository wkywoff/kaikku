package api

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"kaikku/internal/deezer"
)

func TestBioText(t *testing.T) {
	cases := map[string]string{
		"<p>Schoolmates &amp; friends.</p><p>Second&nbsp;one.</p>": "Schoolmates & friends.\n\nSecond one.",
		"Line one<br/>line two\r\n\r\n\r\n\r\nNext":                "Line one\nline two\n\nNext",
	}
	for in, want := range cases {
		if got := bioText(in); got != want {
			t.Errorf("bioText(%q) = %q, want %q", in, got, want)
		}
	}
}

type bioFakes struct {
	deezerBio map[string]string
	fail      atomic.Bool
	dzCalls   atomic.Int32
	mb        *fakeMusicBrainz
	srv       *Server
}

func newBioTestServer(t *testing.T) (http.Handler, string, *bioFakes) {
	t.Helper()
	db, router, token, srv := newTestServer(t)
	db.Exec(`TRUNCATE artist_bios, artist_tags, artist_facts`)
	t.Cleanup(func() { db.Exec(`TRUNCATE artist_bios, artist_tags, artist_facts`) })
	f := &bioFakes{deezerBio: map[string]string{}}
	dz := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if f.fail.Load() {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		if r.URL.Query().Get("method") == "deezer.getUserData" {
			w.Write([]byte(`{"error":[],"results":{"checkForm":"tok"}}`))
			return
		}
		f.dzCalls.Add(1)
		var req struct{ Lang string }
		body, _ := io.ReadAll(r.Body)
		json.Unmarshal(body, &req)
		bio, _ := json.Marshal(f.deezerBio[req.Lang])
		fmt.Fprintf(w, `{"error":[],"results":{"BIO":{"BIO":%s}}}`, bio)
	}))
	t.Cleanup(dz.Close)
	srv.DeezerSite = deezer.NewSiteWithBaseURL(dz.URL)
	f.mb = newFakeMusicBrainz(t)
	srv.MusicBrainz = f.mb.client()
	f.srv = srv
	return router, token, f
}

type bioReply struct {
	Text, Source, URL string
	Editable          bool
	Tags              []string
	TagsCustom        bool         `json:"tags_custom"`
	Facts             *artistFacts `json:"facts"`
	FactsPending      bool         `json:"facts_pending"`
}

func getBio(t *testing.T, router http.Handler, token, id, lang string) bioReply {
	t.Helper()
	var b bioReply
	json.Unmarshal(call(t, router, "GET", "/api/discover/artists/"+id+"/bio?lang="+lang, token, "", http.StatusOK), &b)
	return b
}

func TestArtistBio_FromDeezerAndKept(t *testing.T) {
	router, token, f := newBioTestServer(t)
	f.deezerBio["en"] = "<p>A test artist.</p>"
	f.deezerBio["ru"] = "<p>Тестовый артист.</p>"

	if b := getBio(t, router, token, "1", "en"); b.Source != "deezer" || b.Text != "A test artist." || b.URL != "https://www.deezer.com/artist/1" {
		t.Fatalf("en: %+v", b)
	}
	if b := getBio(t, router, token, "1", "ru"); b.Source != "deezer" || b.Text != "Тестовый артист." {
		t.Fatalf("ru: %+v", b)
	}
	calls := f.dzCalls.Load()
	getBio(t, router, token, "1", "ru")
	getBio(t, router, token, "1", "en")
	if f.dzCalls.Load() != calls {
		t.Fatal("a found bio is kept, not fetched again")
	}
	f.deezerBio["en"] = ""
	if b := getBio(t, router, token, "2", "en"); b.Source != "none" || b.Text != "" {
		t.Fatalf("no bio: %+v", b)
	}
}

func TestArtistBio_FailureIsNotRememberedAsEmpty(t *testing.T) {
	router, token, f := newBioTestServer(t)
	f.fail.Store(true)
	if b := getBio(t, router, token, "1", "en"); b.Text != "" {
		t.Fatalf("down: %+v", b)
	}
	f.fail.Store(false)
	f.deezerBio["en"] = "Back."
	if b := getBio(t, router, token, "1", "en"); b.Text != "Back." {
		t.Fatalf("after recovery: %+v", b)
	}
}

func TestArtistBio_CustomText(t *testing.T) {
	router, admin, f := newBioTestServer(t)
	f.deezerBio["en"] = "From Deezer."
	user := invitedUser(t, router, admin, "bioplain")

	call(t, router, "PUT", "/api/discover/artists/1/bio", user, `{"text":"mine"}`, http.StatusForbidden)
	call(t, router, "PUT", "/api/discover/artists/1/bio", admin, `{"text":"  Own words.\r\n\r\n\r\nSecond.  "}`, http.StatusOK)
	for _, lang := range []string{"en", "ru"} {
		if b := getBio(t, router, user, "1", lang); b.Source != "custom" || b.Text != "Own words.\n\nSecond." || b.Editable {
			t.Fatalf("custom (%s): %+v", lang, b)
		}
	}
	call(t, router, "PUT", "/api/discover/artists/1/bio", admin, `{"text":""}`, http.StatusOK)
	if b := getBio(t, router, user, "1", "en"); b.Text != "" || b.Source != "custom" {
		t.Fatalf("hidden: %+v", b)
	}
	call(t, router, "DELETE", "/api/discover/artists/1/bio", admin, "", http.StatusOK)
	if b := getBio(t, router, user, "1", "en"); b.Source != "deezer" {
		t.Fatalf("reset: %+v", b)
	}
	call(t, router, "PUT", "/api/discover/artists/1/bio", admin, fmt.Sprintf(`{"text":%q}`, strings.Repeat("я", bioMaxRunes+1)), http.StatusBadRequest)

	var own struct{ ID string }
	json.Unmarshal(call(t, router, "POST", "/api/uploads/artists", user, `{"name":"Mine"}`, http.StatusCreated), &own)
	calls := f.dzCalls.Load()
	if b := getBio(t, router, user, own.ID, "ru"); b.Text != "" || !b.Editable {
		t.Fatalf("own artist, no text: %+v", b)
	}
	if f.dzCalls.Load() != calls {
		t.Fatal("an own artist is not looked up on Deezer")
	}
	other := invitedUser(t, router, admin, "bioother")
	call(t, router, "PUT", "/api/discover/artists/"+own.ID+"/bio", other, `{"text":"x"}`, http.StatusForbidden)
	call(t, router, "PUT", "/api/discover/artists/"+own.ID+"/bio", user, `{"text":"Про меня."}`, http.StatusOK)
	if b := getBio(t, router, other, own.ID, "en"); b.Text != "Про меня." || b.Editable {
		t.Fatalf("own artist: %+v", b)
	}
	call(t, router, "PUT", "/api/discover/artists/k999999/bio", admin, `{"text":"x"}`, http.StatusNotFound)
}
