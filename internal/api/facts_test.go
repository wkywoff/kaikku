package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"kaikku/internal/deezer"
	"kaikku/internal/musicbrainz"
)

const (
	mbTestArtist = "11111111-1111-4111-8111-111111111111"
	mbNamesake   = "22222222-2222-4222-8222-222222222222"
	mbBand       = "33333333-3333-4333-8333-333333333333"
	mbGuest      = "44444444-4444-4444-8444-444444444444"
	mbSydney     = "55555555-5555-4555-8555-555555555555"
)

type fakeMusicBrainz struct {
	url      string
	lookups  atomic.Int32
	requests atomic.Int32
	busy     atomic.Bool
}

func newFakeMusicBrainz(t *testing.T) *fakeMusicBrainz {
	t.Helper()
	f := &fakeMusicBrainz{}
	mux := http.NewServeMux()
	mux.HandleFunc("/artist", func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Query().Get("query"), `"Test Artist"`) {
			fmt.Fprintf(w, `{"artists":[{"id":%q,"name":"Test Artist","score":100},{"id":%q,"name":"TEST ARTIST","score":95},{"id":"x","name":"Test Artistry","score":90}]}`, mbNamesake, mbTestArtist)
			return
		}
		w.Write([]byte(`{"artists":[]}`))
	})
	mux.HandleFunc("/release-group", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("artist") == mbTestArtist {
			w.Write([]byte(`{"release-groups":[{"title":"Test Album (Deluxe Edition)"},{"title":"Other"}]}`))
			return
		}
		w.Write([]byte(`{"release-groups":[{"title":"Unrelated"}]}`))
	})
	mux.HandleFunc("/artist/"+mbTestArtist, func(w http.ResponseWriter, r *http.Request) {
		f.lookups.Add(1)
		fmt.Fprintf(w, `{"id":%q,"name":"Test Artist","type":"Person","country":"AU",
			"area":{"id":%q,"name":"Sydney"},"begin-area":null,"life-span":{"begin":"2000-05-16","end":null},
			"genres":[{"name":"breakcore","count":8},{"name":"Drum and Bass","count":13},{"name":"hip hop","count":3},{"name":"jazz","count":2}]}`, mbTestArtist, mbSydney)
	})
	mux.HandleFunc("/artist/"+mbBand, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"id":%q,"name":"Test Band","type":"Group","country":"GB",
			"area":{"id":"gb","name":"United Kingdom","iso-3166-1-codes":["GB"]},"begin-area":{"id":"gb","name":"United Kingdom","iso-3166-1-codes":["GB"]},
			"life-span":{"begin":"1991","end":"2010-03"},"genres":[]}`, mbBand)
	})
	mux.HandleFunc("/area/"+mbSydney, func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"name":"Sydney","aliases":[{"name":"Сиднею","locale":"ru","primary":false},{"name":"Сидней","locale":"ru","primary":true},{"name":"Sydney","locale":"en","primary":true}]}`))
	})
	mux.HandleFunc("/isrc/", func(w http.ResponseWriter, r *http.Request) {
		switch strings.TrimPrefix(r.URL.Path, "/isrc/") {
		case "ISRC0000001":
			fmt.Fprintf(w, `{"recordings":[{"artist-credit":[{"artist":{"id":%q,"name":"Test Band"}},{"artist":{"id":%q,"name":"Guest"}}]}]}`, mbBand, mbGuest)
		case "ISRC0000002":
			fmt.Fprintf(w, `{"recordings":[{"artist-credit":[{"artist":{"id":%q,"name":"Guest"}}]},{"artist-credit":[{"artist":{"id":%q,"name":"Test Band"}}]}]}`, mbGuest, mbBand)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.requests.Add(1)
		if f.busy.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		mux.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	f.url = srv.URL
	return f
}

func (f *fakeMusicBrainz) client() *musicbrainz.Client {
	return musicbrainz.NewWithBaseURL(f.url, 0)
}

func TestArtistFacts_FromMusicBrainz(t *testing.T) {
	router, token, f := newBioTestServer(t)
	b := getBio(t, router, token, "1", "en")
	if strings.Join(b.Tags, ",") != "drum and bass,breakcore,hip-hop" {
		t.Fatalf("tags = %v", b.Tags)
	}
	want := artistFacts{Kind: "person", Country: "AU", Place: "Sydney", Began: "2000-05-16"}
	if b.Facts == nil || *b.Facts != want || b.FactsPending {
		t.Fatalf("facts = %+v pending %v", b.Facts, b.FactsPending)
	}
	if b := getBio(t, router, token, "1", "ru"); b.Facts == nil || b.Facts.Place != "Сидней" {
		t.Fatalf("ru facts = %+v", b.Facts)
	}
	if f.mb.lookups.Load() != 1 {
		t.Fatalf("MusicBrainz asked %d times", f.mb.lookups.Load())
	}

	if b := getBio(t, router, token, "2", "en"); b.Facts != nil || len(b.Tags) != 0 || b.FactsPending {
		t.Fatalf("not on MusicBrainz: %+v", b)
	}
	if b := getBio(t, router, token, "k1", "en"); b.Tags == nil || len(b.Tags) != 0 || b.Facts != nil || b.FactsPending {
		t.Fatalf("own artist: %+v", b)
	}
}

func TestArtistFacts_NewGenresReachTheMixes(t *testing.T) {
	db, router, token, srv := newTestServer(t)
	clean := func() { db.Exec(`TRUNCATE plays, artist_tags, artist_facts`) }
	clean()
	t.Cleanup(clean)
	srv.MusicBrainz = newFakeMusicBrainz(t).client()
	kept := func() bool { return srv.cache.has(mixesKey(userIDOf(t, router, token)) + "false") }
	open := func() { call(t, router, "GET", "/api/me/mixes", token, "", http.StatusOK) }
	open()
	if err := srv.fetchFacts(context.Background(), "1", "Test Artist"); err != nil {
		t.Fatal(err)
	}
	if kept() {
		t.Error("the artist has genres now, but the mixes made without them are kept")
	}
	open()
	if err := srv.fetchFacts(context.Background(), "1", "Test Artist"); err != nil {
		t.Fatal(err)
	}
	if !kept() {
		t.Error("nothing has changed, but everyone's mixes are gone")
	}
}

func TestArtistFacts_PendingWhileLoading(t *testing.T) {
	router, token, f := newBioTestServer(t)
	var queued []func()
	f.srv.Background = func(fn func()) { queued = append(queued, fn) }
	if b := getBio(t, router, token, "1", "en"); !b.FactsPending || b.Facts != nil {
		t.Fatalf("first view: %+v", b)
	}
	getBio(t, router, token, "1", "en")
	if len(queued) != 1 {
		t.Fatalf("%d loads queued, want 1", len(queued))
	}
	queued[0]()
	if b := getBio(t, router, token, "1", "en"); b.FactsPending || b.Facts == nil {
		t.Fatalf("after load: %+v", b)
	}
}

func TestArtistTags_Custom(t *testing.T) {
	router, admin, f := newBioTestServer(t)
	user := invitedUser(t, router, admin, "tagsplain")
	getBio(t, router, admin, "1", "en")

	call(t, router, "PUT", "/api/discover/artists/1/tags", user, `{"tags":["rock"]}`, http.StatusForbidden)
	call(t, router, "PUT", "/api/discover/artists/1/tags", admin, `{"tags":[" Hip Hop ","Drill","drill",""]}`, http.StatusOK)
	if b := getBio(t, router, user, "1", "en"); strings.Join(b.Tags, ",") != "hip-hop,drill" || !b.TagsCustom {
		t.Fatalf("custom tags: %+v", b)
	}
	if err := f.srv.fetchFacts(context.Background(), "1", "Test Artist"); err != nil {
		t.Fatal(err)
	}
	if b := getBio(t, router, user, "1", "en"); strings.Join(b.Tags, ",") != "hip-hop,drill" {
		t.Fatalf("MusicBrainz overwrote custom tags: %v", b.Tags)
	}
	call(t, router, "GET", "/api/genres/drill", user, "", http.StatusOK)

	call(t, router, "PUT", "/api/discover/artists/1/tags", admin, `{"tags":["a","b","c","d","e","f"]}`, http.StatusBadRequest)
	call(t, router, "PUT", "/api/discover/artists/1/tags", admin, fmt.Sprintf(`{"tags":[%q]}`, strings.Repeat("x", 41)), http.StatusBadRequest)

	before := f.mb.lookups.Load()
	call(t, router, "DELETE", "/api/discover/artists/1/tags", admin, "", http.StatusOK)
	if b := getBio(t, router, user, "1", "en"); strings.Join(b.Tags, ",") != "drum and bass,breakcore,hip-hop" || b.TagsCustom {
		t.Fatalf("reset: %+v", b)
	}
	if f.mb.lookups.Load() != before+1 {
		t.Error("reset did not ask MusicBrainz again")
	}

	var own struct{ ID string }
	if err := json.Unmarshal(call(t, router, "POST", "/api/uploads/artists", user, `{"name":"Mine"}`, http.StatusCreated), &own); err != nil {
		t.Fatal(err)
	}
	call(t, router, "PUT", "/api/discover/artists/"+own.ID+"/tags", user, `{"tags":["shoegaze"]}`, http.StatusOK)
	if b := getBio(t, router, user, own.ID, "en"); strings.Join(b.Tags, ",") != "shoegaze" {
		t.Fatalf("own artist: %+v", b)
	}
}

func TestArtistFacts_BatchReplacesOldTags(t *testing.T) {
	_, _, f := newBioTestServer(t)
	db := f.srv.DB
	db.Exec(`INSERT INTO artist_tags (deezer_id, tags, name) VALUES ('2', '[{"name":"seen live","count":100}]', 'Other Artist'),
	                                                            ('1', '[{"name":"phonk","count":100}]', 'Test Artist')`)
	db.Exec(`INSERT INTO artist_tags (deezer_id, tags, name, custom) VALUES ('3', '[{"name":"mine","count":100}]', 'Feat Artist', true)`)
	if full := f.srv.factsBatch(context.Background()); full {
		t.Fatal("a short batch is not full")
	}
	tags := func(id string) string {
		var s string
		db.QueryRow(`SELECT tags::text FROM artist_tags WHERE deezer_id = $1`, id).Scan(&s)
		return s
	}
	if got := tags("2"); got != "[]" {
		t.Errorf("artist missing on MusicBrainz kept old tags: %s", got)
	}
	if got := tags("1"); !strings.Contains(got, "breakcore") || strings.Contains(got, "phonk") {
		t.Errorf("artist on MusicBrainz: %s", got)
	}
	if got := tags("3"); !strings.Contains(got, "mine") {
		t.Errorf("custom tags changed: %s", got)
	}
	var checked int
	db.QueryRow(`SELECT count(*) FROM artist_facts`).Scan(&checked)
	if checked != 2 {
		t.Errorf("%d artists checked, want 2", checked)
	}
	lookups := f.mb.lookups.Load()
	f.srv.factsBatch(context.Background())
	if f.mb.lookups.Load() != lookups {
		t.Error("fresh facts were looked up again")
	}
}

func TestArtistFacts_BusyMusicBrainzSavesNothing(t *testing.T) {
	_, _, f := newBioTestServer(t)
	f.mb.busy.Store(true)
	var se *musicbrainz.StatusError
	if err := f.srv.fetchFacts(context.Background(), "1", "Test Artist"); !errors.As(err, &se) || se.Code != http.StatusServiceUnavailable {
		t.Fatalf("err = %v", err)
	}
	var n int
	f.srv.DB.QueryRow(`SELECT count(*) FROM artist_facts`).Scan(&n)
	if n != 0 {
		t.Fatal("a failed lookup is not remembered")
	}
}

func TestArtistFacts_BatchStopsWhenMusicBrainzIsDown(t *testing.T) {
	_, _, f := newBioTestServer(t)
	db := f.srv.DB
	db.Exec(`INSERT INTO artist_tags (deezer_id, tags, name) VALUES ('1', '[]', 'Test Artist'), ('2', '[]', 'Other Artist')`)
	f.mb.busy.Store(true)
	if full := f.srv.factsBatch(context.Background()); full {
		t.Fatal("a stopped batch is not full")
	}
	if n := f.mb.requests.Load(); n != 4 {
		t.Fatalf("%d requests, want one lookup tried 4 times and nothing after it", n)
	}
	var n int
	db.QueryRow(`SELECT count(*) FROM artist_facts`).Scan(&n)
	if n != 0 {
		t.Fatalf("%d artists remembered during an outage", n)
	}
}

func TestArtistFacts_ArtistGoneFromDeezer(t *testing.T) {
	_, _, f := newBioTestServer(t)
	db := f.srv.DB
	dz := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"error":{"type":"DataException","message":"no data","code":800}}`))
	}))
	t.Cleanup(dz.Close)
	f.srv.Deezer = deezer.NewClientWithBaseURL(dz.URL)
	db.Exec(`INSERT INTO artist_tags (deezer_id, tags, name) VALUES ('404404', '[]', 'Gone')`)
	f.srv.factsBatch(context.Background())
	var mbid sql.NullString
	if err := db.QueryRow(`SELECT mbid FROM artist_facts WHERE deezer_id = '404404'`).Scan(&mbid); err != nil || mbid.Valid {
		t.Fatalf("gone artist: %v %v", mbid, err)
	}
}

func TestMatchByISRC(t *testing.T) {
	_, _, f := newBioTestServer(t)
	dz := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/artist/50/top":
			w.Write([]byte(`{"data":[{"id":4,"title":"Deleted","artist":{"id":50,"name":"Test Band"}},
				{"id":1,"title":"A","isrc":"ISRC0000001","artist":{"id":50,"name":"Test Band"}},
				{"id":2,"title":"B","isrc":"ISRC0000009","artist":{"id":50,"name":"Test Band"}},
				{"id":3,"title":"C","isrc":"ISRC0000002","artist":{"id":50,"name":"Test Band"}}]}`))
		case "/artist/50":
			w.Write([]byte(`{"id":50,"name":"Test Band"}`))
		case "/track/4":
			w.Write([]byte(`{"error":{"type":"DataException","message":"no data","code":800}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(dz.Close)
	f.srv.Deezer = deezer.NewClientWithBaseURL(dz.URL)
	mbid, err := f.srv.matchArtist(context.Background(), "50", "Test Band")
	if err != nil || mbid != mbBand {
		t.Fatalf("match = %q, %v", mbid, err)
	}
	if err := f.srv.fetchFacts(context.Background(), "50", "Test Band"); err != nil {
		t.Fatal(err)
	}
	facts, known := f.srv.storedFacts("50", "en")
	want := artistFacts{Kind: "group", Country: "GB", Began: "1991", Ended: "2010-03"}
	if !known || facts == nil || *facts != want {
		t.Fatalf("facts = %+v", facts)
	}
}

func TestFactsOf_PlaceKeepsItsOwnCountry(t *testing.T) {
	areas := map[string]string{
		"spb":      `{"id":"spb","name":"Sankt-Peterburg","aliases":[{"name":"Saint Petersburg","locale":"en","primary":true},{"name":"Санкт-Петербург","locale":"ru","primary":true}],"relations":[{"type":"part of","direction":"backward","area":{"id":"district","name":"Northwestern"}}]}`,
		"district": `{"id":"district","name":"Northwestern","relations":[{"type":"part of","direction":"backward","area":{"id":"ru","name":"Russia","iso-3166-1-codes":["RU"]}}]}`,
		"village":  `{"id":"village","name":"Nowhere"}`,
		"sydney":   `{"id":"sydney","name":"Sydney"}`,
	}
	var asked atomic.Int32
	mb := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		w.Write([]byte(areas[strings.TrimPrefix(r.URL.Path, "/area/")]))
	}))
	t.Cleanup(mb.Close)
	s := &Server{MusicBrainz: musicbrainz.NewWithBaseURL(mb.URL, 0)}
	uk := &musicbrainz.Area{ID: "gb", Name: "United Kingdom", Countries: []string{"GB"}}
	for _, tc := range []struct {
		name   string
		artist musicbrainz.Artist
		want   factsRow
	}{
		{"born abroad", musicbrainz.Artist{Country: "GB", Area: uk, BeginArea: &musicbrainz.Area{ID: "spb", Name: "Sankt-Peterburg"}},
			factsRow{country: "RU", placeEN: "Saint Petersburg", placeRU: "Санкт-Петербург"}},
		{"birth country unknown", musicbrainz.Artist{Country: "GB", Area: uk, BeginArea: &musicbrainz.Area{ID: "village", Name: "Nowhere"}},
			factsRow{placeEN: "Nowhere"}},
		{"based in a city", musicbrainz.Artist{Country: "AU", Area: &musicbrainz.Area{ID: "sydney", Name: "Sydney"}},
			factsRow{country: "AU", placeEN: "Sydney"}},
		{"born in a country", musicbrainz.Artist{Area: uk, BeginArea: uk},
			factsRow{country: "GB"}},
	} {
		got, err := s.factsOf(context.Background(), &tc.artist)
		if err != nil || got != tc.want {
			t.Errorf("%s: %+v %v, want %+v", tc.name, got, err, tc.want)
		}
	}
	before := asked.Load()
	s.factsOf(context.Background(), &musicbrainz.Artist{BeginArea: &musicbrainz.Area{ID: "spb"}})
	if asked.Load() != before {
		t.Error("a known place was looked up again")
	}
}

func TestLeader(t *testing.T) {
	if id, n := leader(map[string]int{"a": 2, "b": 1}); id != "a" || n != 2 {
		t.Errorf("leader = %q %d", id, n)
	}
	if id, n := leader(map[string]int{"a": 1, "b": 1}); id != "" || n != 0 {
		t.Errorf("a tie has no leader: %q %d", id, n)
	}
}

func TestMatchKeysAndTitles(t *testing.T) {
	if matchKey("JAY‐Z") != matchKey("Jay-Z") || matchKey("Ёлка") != matchKey("елка") || matchKey("!!!") != "" {
		t.Error("matchKey")
	}
	if matchKey("JAŸ-Z") != matchKey("JAY Z") || matchKey("Tomáš Dvořák") != matchKey("Tomas Dvorak") || matchKey("Mirèle") != matchKey("Mirele") {
		t.Error("matchKey keeps accents")
	}
	if matchKey("Björk") == matchKey("Bjork Bjork") || matchKey("Йорш") == matchKey("Иорш") {
		t.Error("matchKey folds too much")
	}
	keys := titleKeys("Blue (Deluxe Edition) [Remastered]")
	if len(keys) != 2 || keys[1] != "blue" {
		t.Errorf("titleKeys = %v", keys)
	}
	if keys := titleKeys("Song - Single"); len(keys) != 2 || keys[1] != "song" {
		t.Errorf("titleKeys = %v", keys)
	}
}

func TestGenreTagsAndFacts(t *testing.T) {
	tags := genreTags([]musicbrainz.Genre{{Name: "rock", Count: 1}, {Name: "Hip Hop", Count: 10}, {Name: "hip-hop", Count: 9}, {Name: "pop", Count: 2}})
	if len(tags) != 2 || tags[0] != (artistTag{Name: "hip-hop", Count: 100}) || tags[1] != (artistTag{Name: "pop", Count: 20}) {
		t.Errorf("genreTags = %+v", tags)
	}
	if len(genreTags(nil)) != 0 {
		t.Error("no genres")
	}
	if countryCode("XW") != "" || countryCode("ru") != "" || countryCode("EE") != "EE" {
		t.Error("countryCode")
	}
	if lifeDate("1990-05") != "1990-05" || lifeDate("199") != "" || lifeDate("") != "" {
		t.Error("lifeDate")
	}
	if artistKind("Choir") != "group" || artistKind("Character") != "person" || artistKind("Other") != "" {
		t.Error("artistKind")
	}
}
