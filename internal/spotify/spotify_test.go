package spotify

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const (
	artistHash = "1111111111111111111111111111111111111111111111111111111111111111"
	tracksHash = "2222222222222222222222222222222222222222222222222222222222222222"
	dekma      = "4Kdoc0XdqBQaa3vgHj7mX9"
	takizava   = "3jiFQ3NPFm9VvzDragD4av"
	sameAsMe   = "0E7xNso7gGrycyteYDICZ9"
	undated    = "0UndatedUndatedUndated"
)

type fakeSpotify struct {
	srv         *httptest.Server
	tokens      atomic.Int32
	playerPages atomic.Int32
	queries     atomic.Int32
	staleHash   atomic.Int32
	expired     atomic.Int32
	overview    atomic.Int32
	metadata    atomic.Int32
	noEmbed     atomic.Bool
	noTrackPart atomic.Int32
	reply       func(op string, vars map[string]any) string
}

func newFake(t *testing.T) *fakeSpotify {
	t.Helper()
	f := &fakeSpotify{}
	f.overview.Store(http.StatusOK)
	mux := http.NewServeMux()
	mux.HandleFunc("/embed/artist/"+knownArtist, func(w http.ResponseWriter, r *http.Request) {
		if f.noEmbed.Load() {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		n := f.tokens.Add(1)
		until := time.Now().Add(time.Hour).UnixMilli()
		fmt.Fprintf(w, `<script id="__NEXT_DATA__">{"accessToken":"tok%d","accessTokenExpirationTimestampMs":%d,"isAnonymous":true}</script>`, n, until)
	})
	mux.HandleFunc("/artist/", func(w http.ResponseWriter, r *http.Request) {
		id := strings.TrimPrefix(r.URL.Path, "/artist/")
		if r.UserAgent() == browserAgent && id == knownArtist {
			f.playerPages.Add(1)
			fmt.Fprintf(w, `<script src="%s/cdn/vendor~web-player.0a0a0a0a.js"></script><script src="%s/cdn/web-player.c304fcbe.js"></script>`, f.srv.URL, f.srv.URL)
			return
		}
		if r.UserAgent() != plainAgent || id != dekma {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		state := fmt.Sprintf(`{"entities":{"items":{"spotify:artist:%s":{"__typename":"Artist","profile":{"name":"dekma"},"stats":{"followers":27962,"monthlyListeners":20477}}}}}`, dekma)
		fmt.Fprintf(w, `<html><script id="initialState" type="text/plain">%s</script></html>`, base64.StdEncoding.EncodeToString([]byte(state)))
	})
	mux.HandleFunc("/cdn/web-player.c304fcbe.js", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `let u=new l.l("queryArtistOverview","query","%s",null);new l.l("getAlbum","query","%s",null);`, artistHash, strings.Repeat("5", 64))
		w.Write([]byte(`r.u=e=>({4374:"home-v2-section",4406:"xpui-routes-search"})[e]+"."+{4374:"83aec3ef",4406:"3b73b3ec"}[e]+".css";`))
		w.Write([]byte(`r.miniCssF=e=>({4406:"xpui-routes-search",4500:"xpui-routes-track-v2",4600:"xpui-routes-album-prerelease"})[e]+"."+{421:"93b34e10",4406:"a31b96aa",4500:"77777777",4600:"88888888"}[e]+".js";`))
	})
	mux.HandleFunc("/cdn/xpui-routes-search.a31b96aa.js", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `new s.l("searchTracks","query","%s",null);new s.l("searchArtists","query","%s",null);new s.l("searchAlbums","query","%s",null)`,
			tracksHash, strings.Repeat("3", 64), strings.Repeat("4", 64))
	})
	mux.HandleFunc("/cdn/xpui-routes-track-v2.77777777.js", func(w http.ResponseWriter, r *http.Request) {
		if code := f.noTrackPart.Swap(0); code != 0 {
			w.WriteHeader(int(code))
			return
		}
		fmt.Fprintf(w, `let l=new i.l("queryTrackCreditsGroupedModal","query","%s",null);`, strings.Repeat("6", 64))
	})
	mux.HandleFunc("/cdn/xpui-routes-album-prerelease.88888888.js", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `let Y=new Z.l("albumPreRelease","query","%s",null);`, strings.Repeat("7", 64))
	})
	mux.HandleFunc("POST /query", func(w http.ResponseWriter, r *http.Request) {
		f.queries.Add(1)
		var req struct {
			OperationName string         `json:"operationName"`
			Variables     map[string]any `json:"variables"`
			Extensions    struct {
				PersistedQuery struct{ Sha256Hash string } `json:"persistedQuery"`
			} `json:"extensions"`
		}
		body, _ := io.ReadAll(r.Body)
		json.Unmarshal(body, &req)
		if f.expired.Load() > 0 {
			f.expired.Add(-1)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if f.staleHash.Load() > 0 {
			f.staleHash.Add(-1)
			w.WriteHeader(http.StatusPreconditionFailed)
			return
		}
		if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer tok") {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		want := map[string]string{
			opArtist: artistHash, opTracks: tracksHash, opArtists: strings.Repeat("3", 64), opAlbums: strings.Repeat("4", 64), opAlbum: strings.Repeat("5", 64),
			opCredits: strings.Repeat("6", 64), opUpcoming: strings.Repeat("7", 64),
		}[req.OperationName]
		if want == "" || req.Extensions.PersistedQuery.Sha256Hash != want {
			w.WriteHeader(http.StatusPreconditionFailed)
			return
		}
		if req.OperationName == opArtist {
			if code := int(f.overview.Load()); code != http.StatusOK {
				if code == http.StatusTooManyRequests {
					w.Header().Set("Retry-After", "1")
				}
				w.WriteHeader(code)
				return
			}
		}
		w.Write([]byte(f.reply(req.OperationName, req.Variables)))
	})
	mux.HandleFunc("/metadata/4/album/4a92a47b13cf44e4a164c903a98e0817", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"name":"SAME AS ME","external_id":[{"type":"upc","id":"708208765638"}]}`))
	})
	mux.HandleFunc("/metadata/4/track/", func(w http.ResponseWriter, r *http.Request) {
		f.metadata.Add(1)
		if f.expired.Load() > 0 {
			f.expired.Add(-1)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch strings.TrimPrefix(r.URL.Path, "/metadata/4/track/") {
		case "8d7a9f6ce5504beea04d1aa1d4c9beb6":
			w.Write([]byte(`{"name":"the VISIM OST","external_id":[{"type":"upc","id":"1"},{"type":"isrc","id":"qzwv32628843"}]}`))
		case "00000000000000000000000000000001":
			w.Write([]byte(`{"name":"No ISRC","external_id":[{"type":"isrc","id":"nope"}]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	f.reply = func(op string, vars map[string]any) string {
		switch {
		case op == opArtist && vars["uri"] == "spotify:artist:"+dekma:
			return `{"data":{"artistUnion":{"__typename":"Artist","profile":{"name":"dekma","externalLinks":{"items":[
					{"name":"INSTAGRAM","url":"https://instagram.com/dekmavulf/?hl=en"},{"name":"bad","url":"javascript:alert(1)"},{"name":"WIKIPEDIA","url":"https://en.wikipedia.org/wiki/Dekma#Career"},
					{"name":"FACEBOOK","url":"https://www.facebook.com/profile.php?id=100063&ref=page_internal"}]}},
				"headerImage":{"data":{"sources":[
					{"url":"https://evil.example/image/ab67618600001016aaaaaaaaaaaaaaaaaaaaaaaa","maxWidth":9000},
					{"url":"https://image-cdn-ak.spotifycdn.com/image/ab67618600000194deddc352191e57cc38400906","maxWidth":1494},
					{"url":"https://i2o.scdn.co/image/ab67618600001667deddc352191e57cc38400906","maxWidth":1920}]}},"stats":{"followers":27962,"monthlyListeners":20477,"worldRank":0},
				"preRelease":{"uri":"spotify:prerelease:0E7xNso7gGrycyteYDICZ9","releaseDate":{"isoString":"2026-12-24T21:00:00Z"},"preReleaseContent":{"name":"SAME AS ME","type":"ALBUM"}},
				"discography":{"albums":{"items":[{"releases":{"items":[{"name":"RED LEATHER SKIN"}]}}]},"singles":{"items":[{"releases":{"items":[{"name":"1000"}]}}]},
				"popularReleasesAlbums":{"items":[{"name":"MIR"}]},
				"topTracks":{"items":[
					{"track":{"id":"4iXXkaKSvO0A6gu9pC5I2O","name":"the VISIM OST","playcount":"19433","duration":{"totalMilliseconds":142784}}},
					{"track":{"id":"bad","name":"Broken"}},
					{"track":{"id":"5iXXkaKSvO0A6gu9pC5I2O","name":"","playcount":"1"}}]}},
				"relatedContent":{"relatedArtists":{"items":[
					{"uri":"spotify:artist:3jiFQ3NPFm9VvzDragD4av","profile":{"name":"takizava"},"visuals":{"avatarImage":{"sources":[{"url":"https://i.scdn.co/image/ab6761610000e5eb03c0d3f733825f91893bf2b5","width":640}]}}},
					{"uri":"spotify:artist:bad","profile":{"name":"Bad"}},
					{"uri":"spotify:artist:6ldkZSWt8TAnVCvFaT444G","profile":{"name":"ВУЛЬФ"},"visuals":{"avatarImage":null}}]}}}}}`
		case op == opArtist:
			return `{"data":{"artistUnion":{"__typename":"NotFound"}}}`
		case op == opUpcoming && vars["uri"] == "spotify:prerelease:"+sameAsMe:
			return fmt.Sprintf(`{"data":{"lookup":[{"data":{"__typename":"PreRelease","uri":"spotify:prerelease:%s","releaseDate":{"isoString":"2026-12-24T21:00:00Z"},"timezone":"Asia/Hong_Kong",
				"preReleaseContent":{"uri":"spotify:album:2gIrM8TCFoW03qJZUSCYC3","name":"SAME AS ME","type":"ALBUM","copyright":"© ℗ 2026 AGONY",
					"coverArt":{"sources":[{"url":"https://evil.example/image/ab67616d00001e02fa54f144aaaa31359fca2e1e"},{"url":"https://i.scdn.co/image/ab67616d00001e02fa54f144aaaa31359fca2e1e"}]},
					"tracks":{"items":[
						{"name":"SLEDS","duration":{"totalMilliseconds":165210},"contentRating":{"label":"EXPLICIT"},"artists":{"items":[
							{"data":{"uri":"spotify:artist:%s","profile":{"name":"dekma"}}},{"data":{"uri":"spotify:artist:bad","profile":{"name":"UMSY"}}}]}},
						{"name":"Track 2","duration":null,"contentRating":{"label":"NONE"},"artists":{"items":[]}}]}}}}]}}`, sameAsMe, dekma)
		case op == opUpcoming && vars["uri"] == "spotify:prerelease:"+undated:
			return fmt.Sprintf(`{"data":{"lookup":[{"data":{"__typename":"PreRelease","uri":"spotify:prerelease:%s","releaseDate":null,"preReleaseContent":{"name":"Someday"}}}]}}`, undated)
		case op == opUpcoming:
			return `{"data":{"lookup":[{"data":{"__typename":"NotFound"}}]}}`
		case op == opArtists && vars["searchTerm"] == "dekma":
			return fmt.Sprintf(`{"data":{"searchV2":{"artists":{"items":[
				{"data":{"uri":"spotify:artist:%s","profile":{"name":"dekma"}}},{"data":{"uri":"spotify:artist:bad","profile":{"name":"Bad"}}},
				{"data":{"uri":"spotify:artist:%s","profile":{"name":"takizava"}}}]}}}}`, dekma, takizava)
		case op == opArtists:
			return `{"data":{"searchV2":{"artists":{"items":[]}}}}`
		case op == opCredits && vars["trackUri"] == "spotify:track:4iXXkaKSvO0A6gu9pC5I2O":
			if vars["contributorsLimit"] != float64(creditsMax) {
				return `{"data":{"trackUnion":{"__typename":"Track","creditsTrait":{"contributors":{"items":[]},"sources":{"items":[]}}}}}`
			}
			return `{"data":{"trackUnion":{"__typename":"Track","creditsTrait":{
				"contributors":{"items":[
					{"name":"dekma","role":"Main Artist","roleGroup":{"name":"Artist"},"uri":"spotify:artist:4Kdoc0XdqBQaa3vgHj7mX9"},
					{"name":"Данила Синяткин","role":"Composer","roleGroup":{"name":"Composition & Lyrics"},"uri":"spotify:artist:bad"},
					{"name":" ","role":"Lyricist","roleGroup":{"name":"Composition & Lyrics"}}]},
				"sources":{"items":[{"name":"AGONY"},{"name":"AGONY"},{"name":""}]}}}}}`
		case op == opCredits:
			return `{"data":{"trackUnion":{"__typename":"NotFound"}}}`
		case op == opAlbums && vars["searchTerm"] == "upc:5057827808383":
			return `{"data":{"searchV2":{"albumsV2":{"items":[{"data":{"uri":"spotify:album:25J1dMgvMYX3hdxo5YSAey","name":"KILL YOUR FAMILY"}}]}}}}`
		case op == opAlbums:
			return `{"data":{"searchV2":{"albumsV2":{"items":[]}}}}`
		case op == opAlbum && vars["uri"] == "spotify:album:25J1dMgvMYX3hdxo5YSAey":
			offset, _ := vars["offset"].(float64)
			if offset > 0 {
				return `{"data":{"albumUnion":{"__typename":"Album","name":"KILL YOUR FAMILY","tracksV2":{"totalCount":51,"items":[
					{"track":{"uri":"spotify:track:5iXXkaKSvO0A6gu9pC5I2O","name":"Last","playcount":"7","discNumber":1,"trackNumber":51,"duration":{"totalMilliseconds":1000}}}]}}}}`
			}
			var items []string
			for i := 1; i <= 50; i++ {
				items = append(items, fmt.Sprintf(`{"track":{"uri":"spotify:track:4iXXkaKSvO0A6gu9pC5I2O","name":"Song %d","playcount":"%d","discNumber":1,"trackNumber":%d,"duration":{"totalMilliseconds":345000}}}`, i, 1000+i, i))
			}
			return `{"data":{"albumUnion":{"__typename":"Album","name":"KILL YOUR FAMILY","label":" AGONY ","date":{"isoString":"2021-10-29T00:00:00Z","precision":"DAY"},
				"copyright":{"items":[{"text":"2021 AGONY","type":"C"},{"text":"℗ 2021 AGONY","type":"P"}]},
				"tracksV2":{"totalCount":51,"items":[` + strings.Join(items, ",") + `]}}}}`
		case op == opAlbum:
			return `{"data":{"albumUnion":{"__typename":"NotFound"}}}`
		case vars["searchTerm"] == "isrc:RUA1D2134078":
			return fmt.Sprintf(`{"data":{"searchV2":{"tracksV2":{"items":[
				{"item":{"data":{"uri":"spotify:track:4iXXkaKSvO0A6gu9pC5I2O","name":"KILL YOUR FAMILY","albumOfTrack":{"uri":"spotify:album:25J1dMgvMYX3hdxo5YSAey","name":"KILL YOUR FAMILY"},"artists":{"items":[{"uri":"spotify:artist:%s","profile":{"name":"dekma"}},{"uri":"spotify:artist:%s","profile":{"name":"takizava"}}]}}}},
				{"item":{"data":{"name":"KILL YOUR FAMILY","artists":{"items":[{"uri":"spotify:artist:%s","profile":{"name":"dekma"}}]}}}}]}}}}`, dekma, takizava, dekma)
		}
		return `{"data":{"searchV2":{"tracksV2":{"items":[]}}}}`
	}
	return f
}

func (f *fakeSpotify) client() *Client {
	return NewWithBaseURLs(f.srv.URL, f.srv.URL+"/query", f.srv.URL+"/metadata/4/", 0)
}

func TestArtist_FromWebPlayerQuery(t *testing.T) {
	f := newFake(t)
	c := f.client()
	for range 2 {
		a, err := c.Artist(context.Background(), dekma)
		if err != nil {
			t.Fatal(err)
		}
		if a.ID != dekma || a.Name != "dekma" || a.Followers != 27962 || a.MonthlyListeners != 20477 ||
			!slices.Equal(a.Releases, []string{"RED LEATHER SKIN", "1000", "MIR"}) ||
			!slices.Equal(a.Related, []Related{
				{ID: takizava, Name: "takizava", AvatarURL: "https://i.scdn.co/image/ab6761610000e5eb03c0d3f733825f91893bf2b5"},
				{ID: "6ldkZSWt8TAnVCvFaT444G", Name: "ВУЛЬФ"},
			}) ||
			!slices.Equal(a.Top, []Track{{ID: "4iXXkaKSvO0A6gu9pC5I2O", Name: "the VISIM OST", Plays: 19433, Duration: 142784}}) ||
			a.HeaderURL != "https://i2o.scdn.co/image/ab67618600001016deddc352191e57cc38400906" ||
			!slices.Equal(a.Links, []Link{{Name: "INSTAGRAM", URL: "https://instagram.com/dekmavulf/"}, {Name: "WIKIPEDIA", URL: "https://en.wikipedia.org/wiki/Dekma"},
				{Name: "FACEBOOK", URL: "https://www.facebook.com/profile.php?id=100063"}}) {
			t.Fatalf("artist = %+v", a)
		}
	}
	if f.tokens.Load() != 1 || f.playerPages.Load() != 1 {
		t.Fatalf("%d tokens and %d player loads for two lookups, want one each", f.tokens.Load(), f.playerPages.Load())
	}
}

func TestArtist_NotOnSpotify(t *testing.T) {
	c := newFake(t).client()
	if _, err := c.Artist(context.Background(), takizava); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v", err)
	}
	if _, err := c.Artist(context.Background(), "not-an-id"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("bad id: %v", err)
	}
}

func TestArtist_ReloadsChangedQueryHashes(t *testing.T) {
	f := newFake(t)
	c := f.client()
	if _, err := c.Artist(context.Background(), dekma); err != nil {
		t.Fatal(err)
	}
	f.staleHash.Store(1)
	if _, err := c.Artist(context.Background(), dekma); err != nil {
		t.Fatal(err)
	}
	if f.playerPages.Load() != 2 {
		t.Fatalf("web player read %d times, want again after a stale hash", f.playerPages.Load())
	}
}

func TestArtist_RenewsExpiredToken(t *testing.T) {
	f := newFake(t)
	c := f.client()
	f.expired.Store(1)
	if _, err := c.Artist(context.Background(), dekma); err != nil {
		t.Fatal(err)
	}
	if f.tokens.Load() != 2 {
		t.Fatalf("%d tokens, want a new one after 401", f.tokens.Load())
	}
}

func TestArtist_FallsBackToArtistPage(t *testing.T) {
	f := newFake(t)
	f.overview.Store(http.StatusInternalServerError)
	a, err := f.client().Artist(context.Background(), dekma)
	if err != nil {
		t.Fatal(err)
	}
	if a.Followers != 27962 || a.MonthlyListeners != 20477 || a.Name != "dekma" || !hasStatus(a.QueryError, http.StatusInternalServerError) {
		t.Fatalf("artist = %+v", a)
	}
}

func TestArtist_RateLimitedIsAnError(t *testing.T) {
	f := newFake(t)
	f.overview.Store(http.StatusTooManyRequests)
	c := f.client()
	var se *StatusError
	if _, err := c.Artist(context.Background(), dekma); !errors.As(err, &se) || se.Code != http.StatusTooManyRequests {
		t.Fatalf("err = %v", err)
	}
	c.mu.Lock()
	paused := time.Until(c.next)
	c.mu.Unlock()
	if paused < 500*time.Millisecond {
		t.Fatalf("no pause after 429: %v", paused)
	}
}

func TestArtistsOfISRC(t *testing.T) {
	f := newFake(t)
	c := f.client()
	refs, err := c.ArtistsOfISRC(context.Background(), "RUA1D2134078")
	if err != nil {
		t.Fatal(err)
	}
	if len(refs) != 2 || refs[0] != (Ref{ID: dekma, Name: "dekma"}) || refs[1] != (Ref{ID: takizava, Name: "takizava"}) {
		t.Fatalf("refs = %+v", refs)
	}
	if refs, err := c.ArtistsOfISRC(context.Background(), "GBAYE0000001"); err != nil || len(refs) != 0 {
		t.Fatalf("unknown ISRC: %v %v", refs, err)
	}
	before := f.queries.Load()
	if refs, err := c.ArtistsOfISRC(context.Background(), `x" OR 1`); err != nil || refs != nil || f.queries.Load() != before {
		t.Fatalf("a malformed ISRC was searched: %v %v", refs, err)
	}
}

func TestISRC(t *testing.T) {
	f := newFake(t)
	c := f.client()
	f.expired.Store(1)
	if isrc, err := c.ISRC(context.Background(), "4iXXkaKSvO0A6gu9pC5I2O"); err != nil || isrc != "QZWV32628843" {
		t.Fatalf("ISRC = %q, %v", isrc, err)
	}
	if f.tokens.Load() != 2 {
		t.Fatalf("%d tokens, want a new one after 401", f.tokens.Load())
	}
	if isrc, err := c.ISRC(context.Background(), "0000000000000000000001"); err != nil || isrc != "" {
		t.Fatalf("malformed ISRC = %q, %v", isrc, err)
	}
	if _, err := c.ISRC(context.Background(), "9iXXkaKSvO0A6gu9pC5I2O"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing track: %v", err)
	}
	before := f.metadata.Load()
	if _, err := c.ISRC(context.Background(), "../x"); !errors.Is(err, ErrNotFound) || f.metadata.Load() != before {
		t.Fatalf("an invalid ID was requested: %v", err)
	}
}

func TestAlbumsByUPCAndISRC(t *testing.T) {
	c := newFake(t).client()
	ctx := context.Background()
	want := []Ref{{ID: "25J1dMgvMYX3hdxo5YSAey", Name: "KILL YOUR FAMILY"}}
	if refs, err := c.AlbumsOfUPC(ctx, "5057827808383"); err != nil || !slices.Equal(refs, want) {
		t.Fatalf("by UPC: %v %v", refs, err)
	}
	if refs, err := c.AlbumsOfUPC(ctx, "5063287424582"); err != nil || len(refs) != 0 {
		t.Fatalf("unknown UPC: %v %v", refs, err)
	}
	if refs, err := c.AlbumsOfUPC(ctx, "upc OR 1"); err != nil || refs != nil {
		t.Fatalf("a malformed UPC was searched: %v %v", refs, err)
	}
	if refs, err := c.AlbumsOfISRC(ctx, "RUA1D2134078"); err != nil || !slices.Equal(refs, want) {
		t.Fatalf("by ISRC: %v %v", refs, err)
	}
}

func TestAlbum(t *testing.T) {
	c := newFake(t).client()
	a, err := c.Album(context.Background(), "25J1dMgvMYX3hdxo5YSAey")
	if err != nil {
		t.Fatal(err)
	}
	if a.Name != "KILL YOUR FAMILY" || a.Label != "AGONY" || a.Day != "2021-10-29" || !slices.Equal(a.Copyright, []string{"© 2021 AGONY", "℗ 2021 AGONY"}) || len(a.Tracks) != 51 {
		t.Fatalf("album = %+v (%d tracks)", a.Copyright, len(a.Tracks))
	}
	if first, last := a.Tracks[0], a.Tracks[50]; first.Plays != 1001 || first.Number != 1 || first.Duration != 345000 || last.Number != 51 || last.Plays != 7 {
		t.Fatalf("tracks: %+v %+v", first, last)
	}
	if _, err := c.Album(context.Background(), "0000000000000000000000"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing album: %v", err)
	}
}

func TestCredits(t *testing.T) {
	c := newFake(t).client()
	ctx := context.Background()
	if id, err := c.TrackOfISRC(ctx, "RUA1D2134078"); err != nil || id != "4iXXkaKSvO0A6gu9pC5I2O" {
		t.Fatalf("track of ISRC = %q, %v", id, err)
	}
	got, err := c.Credits(ctx, "4iXXkaKSvO0A6gu9pC5I2O")
	if err != nil {
		t.Fatal(err)
	}
	want := Credits{Sources: []string{"AGONY"}, People: []Credit{
		{Name: "dekma", Role: "Main Artist", Group: "Artist", Artist: dekma},
		{Name: "Данила Синяткин", Role: "Composer", Group: "Composition & Lyrics"},
	}}
	if !slices.Equal(got.Sources, want.Sources) || !slices.Equal(got.People, want.People) {
		t.Fatalf("credits = %+v", got)
	}
	if _, err := c.Credits(ctx, "0000000000000000000000"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing track: %v", err)
	}
}

func TestCredits_WorkAgainAfterAFailedLoad(t *testing.T) {
	f := newFake(t)
	c := f.client()
	ctx := context.Background()
	song := "4iXXkaKSvO0A6gu9pC5I2O"
	f.noTrackPart.Store(http.StatusServiceUnavailable)
	if _, err := c.Credits(ctx, song); !hasStatus(err, http.StatusServiceUnavailable) {
		t.Fatalf("while the player's script is down: %v", err)
	}
	if _, err := c.Credits(ctx, song); err != nil || f.playerPages.Load() != 1 {
		t.Fatalf("once it is back: %v, the player was read %d times", err, f.playerPages.Load())
	}
}

func TestCredits_OldPlayerIsReadAgain(t *testing.T) {
	f := newFake(t)
	c := f.client()
	ctx := context.Background()
	song := "4iXXkaKSvO0A6gu9pC5I2O"
	if _, err := c.Artist(ctx, dekma); err != nil {
		t.Fatal(err)
	}
	f.noTrackPart.Store(http.StatusNotFound)
	if _, err := c.Credits(ctx, song); !errors.Is(err, errNoQuery) || f.playerPages.Load() != 1 {
		t.Fatalf("a player read just now: %v, read %d times", err, f.playerPages.Load())
	}
	c.player.loaded = time.Now().Add(-2 * playerStale)
	f.noTrackPart.Store(http.StatusNotFound)
	if _, err := c.Credits(ctx, song); err != nil || f.playerPages.Load() != 2 {
		t.Fatalf("a player from hours ago: %v, read %d times, want a second one", err, f.playerPages.Load())
	}
}

func TestFailuresAreNotMisses(t *testing.T) {
	f := newFake(t)
	c := f.client()
	ctx := context.Background()
	ask := map[string]func() error{
		"album":         func() error { _, err := c.Album(ctx, "25J1dMgvMYX3hdxo5YSAey"); return err },
		"credits":       func() error { _, err := c.Credits(ctx, "4iXXkaKSvO0A6gu9pC5I2O"); return err },
		"album search":  func() error { _, err := c.AlbumsOfUPC(ctx, "5057827808383"); return err },
		"track search":  func() error { _, err := c.ArtistsOfISRC(ctx, "RUA1D2134078"); return err },
		"artist search": func() error { _, err := c.SearchArtists(ctx, "dekma", 5); return err },
	}
	check := func(what string) {
		t.Helper()
		for name, try := range ask {
			if err := try(); err == nil || errors.Is(err, ErrNotFound) {
				t.Errorf("%s, %s: %v", what, name, err)
			}
		}
	}
	answer := f.reply
	f.reply = func(op string, _ map[string]any) string {
		return fmt.Sprintf(`{"data":null,"errors":[{"message":"Exception while fetching data (/%s) : timed out","path":[%q]}]}`, rootOf[op], rootOf[op])
	}
	check("failed query")
	f.reply = func(op string, _ map[string]any) string { return fmt.Sprintf(`{"data":{%q:null}}`, rootOf[op]) }
	check("empty reply")

	f.reply = func(op string, vars map[string]any) string {
		return strings.Replace(answer(op, vars), `{"data":{`, `{"errors":[{"message":"no session","path":["meV2"]}],"data":{"meV2":null,`, 1)
	}
	for name, try := range ask {
		if err := try(); err != nil {
			t.Errorf("an error about something else failed the %s: %v", name, err)
		}
	}

	f.reply = answer
	f.noEmbed.Store(true)
	c.forgetToken()
	check("token page gone")
}

func TestInteractiveRequestsSkipTheQueue(t *testing.T) {
	c := NewWithBaseURLs("http://x", "http://x/query", "http://x/meta/", 400*time.Millisecond)
	bg := context.Background()
	for range 3 {
		go c.wait(bg)
	}
	time.Sleep(20 * time.Millisecond)
	start := time.Now()
	if err := c.wait(Interactive(bg)); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(start); took > 100*time.Millisecond {
		t.Fatalf("an interactive request waited %v behind the background", took)
	}
	start = time.Now()
	if err := c.wait(Interactive(bg)); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(start); took < 150*time.Millisecond {
		t.Fatalf("two interactive requests only %v apart", took)
	}

	c.mu.Lock()
	c.pauseUntil = time.Now().Add(300 * time.Millisecond)
	c.mu.Unlock()
	start = time.Now()
	c.wait(Interactive(bg))
	if took := time.Since(start); took < 250*time.Millisecond {
		t.Fatalf("an interactive request ignored Spotify's pause: %v", took)
	}
}

func TestAPauseLongerThanTheDeadlineFailsAtOnce(t *testing.T) {
	c := NewWithBaseURLs("http://x", "http://x/query", "http://x/meta/", time.Second)
	c.pauseUntil = time.Now().Add(time.Hour)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	for name, ctx := range map[string]context.Context{"background": ctx, "interactive": Interactive(ctx)} {
		start := time.Now()
		if err := c.wait(ctx); !RateLimited(err) || time.Since(start) > time.Second {
			t.Errorf("%s: %v after %v", name, err, time.Since(start))
		}
	}
	if !c.next.IsZero() || !c.lastQuick.IsZero() {
		t.Error("a request that was never sent took a place in the queue")
	}
}

func TestSearchArtists(t *testing.T) {
	c := newFake(t).client()
	refs, err := c.SearchArtists(context.Background(), "dekma", 10)
	if err != nil || len(refs) != 2 || refs[0] != (Ref{ID: dekma, Name: "dekma"}) || refs[1].ID != takizava {
		t.Fatalf("refs = %+v, %v", refs, err)
	}
	if refs, err := c.SearchArtists(context.Background(), "  ", 10); err != nil || refs != nil {
		t.Fatalf("blank name: %+v, %v", refs, err)
	}
}

func TestArtistIDFrom(t *testing.T) {
	for link, want := range map[string]string{
		dekma: dekma,
		" https://open.spotify.com/artist/" + dekma + "?si=abc ":   dekma,
		"https://open.spotify.com/intl-ru/artist/" + dekma:         dekma,
		"spotify:artist:" + dekma:                                  dekma,
		"https://open.spotify.com/track/" + dekma:                  "",
		"https://open.spotify.com/artist/" + dekma + "x":           "",
		"https://evil.example/?u=open.spotify.com/artist/" + dekma: dekma,
		"": "",
	} {
		got, ok := ArtistIDFrom(link)
		if got != want || ok != (want != "") {
			t.Errorf("%q: %q %v, want %q", link, got, ok, want)
		}
	}
}

func TestSearchChunkNames(t *testing.T) {
	main := []byte(`({4406:"xpui-routes-search"})[e]+"."+{4374:"83aec3ef",4406:"3b73b3ec"}[e]+".css";({4406:"xpui-routes-search"})[e]+"."+{14406:"deadbeef",4406:"a31b96aa"}[e]+".js"`)
	got := chunkNames(main, searchChunk)
	if strings.Join(got, ",") != "xpui-routes-search.3b73b3ec.js,xpui-routes-search.a31b96aa.js" {
		t.Fatalf("names = %v", got)
	}
}

func TestUpcoming(t *testing.T) {
	c := newFake(t).client()
	ctx := context.Background()
	out := time.Date(2026, 12, 24, 21, 0, 0, 0, time.UTC)

	a, err := c.Artist(ctx, dekma)
	if err != nil {
		t.Fatal(err)
	}
	if u := a.Upcoming; u == nil || u.ID != sameAsMe || u.Title != "SAME AS ME" || u.Type != "album" || !u.ReleaseAt.Equal(out) {
		t.Fatalf("announcement on the artist = %+v", a.Upcoming)
	}

	u, err := c.Upcoming(ctx, sameAsMe)
	if err != nil {
		t.Fatal(err)
	}
	if u.CoverURL != "https://i.scdn.co/image/ab67616d0000b273fa54f144aaaa31359fca2e1e" || !slices.Equal(u.Copyright, []string{"© ℗ 2026 AGONY"}) || u.AlbumID != "2gIrM8TCFoW03qJZUSCYC3" || !u.ReleaseAt.Equal(out) || u.LocalDay != "" {
		t.Errorf("album = %+v", u)
	}
	want := []UpcomingTrack{
		{Name: "SLEDS", Duration: 165210, Explicit: true, Artists: []UpcomingArtist{{ID: dekma, Name: "dekma"}, {Name: "UMSY"}}},
		{Name: "Track 2"},
	}
	if !reflect.DeepEqual(u.Tracks, want) {
		t.Errorf("songs = %+v", u.Tracks)
	}

	for _, id := range []string{"0GoneGoneGoneGoneGone0", "bad"} {
		if _, err := c.Upcoming(ctx, id); !errors.Is(err, ErrNotFound) {
			t.Errorf("%s: %v", id, err)
		}
	}
	if _, err := c.Upcoming(ctx, undated); err == nil || errors.Is(err, ErrNotFound) {
		t.Errorf("an announcement without a date: %v", err)
	}
}

func TestDayOfLocalMidnight(t *testing.T) {
	for _, c := range []struct{ at, zone, want string }{
		{"2027-01-21T16:00:00Z", "Asia/Hong_Kong", "2027-01-22"},
		{"2027-01-21T23:00:00Z", "Europe/Stockholm", "2027-01-22"},
		{"2026-12-24T21:00:00Z", "Asia/Hong_Kong", ""},
		{"2026-12-24T21:00:00Z", "Europe/Stockholm", ""},
		{"2026-12-24T00:00:00Z", "", ""},
		{"2026-12-24T00:00:00Z", "Nowhere/Land", ""},
	} {
		at, err := time.Parse(time.RFC3339, c.at)
		if err != nil {
			t.Fatal(err)
		}
		if got := dayOfLocalMidnight(at, c.zone); got != c.want {
			t.Errorf("%s in %q = %q, want %q", c.at, c.zone, got, c.want)
		}
	}
}

func TestUPC(t *testing.T) {
	c := newFake(t).client()
	if upc, err := c.UPC(context.Background(), "2gIrM8TCFoW03qJZUSCYC3"); err != nil || upc != "708208765638" {
		t.Errorf("UPC = %q, %v", upc, err)
	}
	for _, id := range []string{"0000000000000000000000", "bad"} {
		if _, err := c.UPC(context.Background(), id); !errors.Is(err, ErrNotFound) {
			t.Errorf("%s: %v", id, err)
		}
	}
}
