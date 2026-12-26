package api

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"kaikku/internal/deezer"
	"kaikku/internal/spotify"
)

const (
	spBand     = "5BandBandBandBandBand5"
	spNamesake = "6NamesakeNamesakeName6"
	spGuest    = "7GuestGuestGuestGuest7"
	spGone     = "8GoneGoneGoneGoneGone8"
	spSmall    = "9SmallSmallSmallSmall9"
	spSlava    = "1SlavaSlavaSlavaSlava1"
	spLeft     = "2LeftLeftLeftLeftLeft2"
	spRight    = "3RightRightRightRight3"
	spKermin   = "4KerminKerminKerminKe4"
	spKermin2  = "5KerminTwoKerminTwoKe5"
	spLeftToo  = "6LeftTooLeftTooLeftTo6"
	spAlbum    = "7AlbumAlbumAlbumAlbumA"
	spAlbum2   = "8SecondSecondSecondSec"
	spFour     = "9FourSongsFourSongsFou"
	spSoon     = "1SoonSoonSoonSoonSoon1"
	spSoonPre  = "2PrePrePrePrePrePreP22"
	spSoonAlb  = "3SoonAlbumSoonAlbumSo3"
)

type fakeSpotifyArtist struct {
	name                 string
	followers, listeners int64
	releases             []string
	avatar, bio, header  string
	related              []string
	top                  []string
	links                string
}

const (
	spBandAvatar = "https://i.scdn.co/image/ab6761610000e5eb8e05f88421fa634445ec5cfc"
	spBandHeader = "https://i2o.scdn.co/image/ab67618600001016deddc352191e57cc38400906"
)

type fakeSpotify struct {
	url            string
	searches       atomic.Int32
	nameSearches   atomic.Int32
	albumSearches  atomic.Int32
	albumLookups   atomic.Int32
	credits        atomic.Int32
	lookups        atomic.Int32
	metadata       atomic.Int32
	announced      string
	announcedSongs string
	noSoonAlbum    bool
	soonUPC        string
	upcLookups     atomic.Int32
	down           atomic.Bool
	failing        atomic.Bool
	beforeNotFound func()
}

func (f *fakeSpotify) notFound(w http.ResponseWriter, root string) {
	if f.beforeNotFound != nil {
		f.beforeNotFound()
	}
	fmt.Fprintf(w, `{"data":{%q:{"__typename":"NotFound"}}}`, root)
}

func newFakeSpotify(t *testing.T) *fakeSpotify {
	t.Helper()
	f := &fakeSpotify{}
	artists := map[string]fakeSpotifyArtist{
		spBand: {name: "Test Band", followers: 27962, listeners: 20477, avatar: spBandAvatar, header: spBandHeader, links: `[{"name":"INSTAGRAM","url":"https://instagram.com/testband?hl=en"}]`, bio: "A band from <b>Tallinn</b>.\nmail &#64;band",
			related: []string{spGuest, spSlava, spSmall, spKermin, spLeft},
			top:     []string{"0000000000000000000001", "0000000000000000000002", "0000000000000000000003", "0000000000000000000004", "0000000000000000000005"}},
		spNamesake: {name: "Test Band"},
		spGuest:    {name: "Guest"},
		spSmall:    {name: "Small Artist", followers: 12, listeners: 345},
		spSlava:    {name: "Slava KPSS", followers: 600000, listeners: 900000},
		spLeft:     {name: "Left"},
		spSoon:     {name: "Soon Band"},
		spLeftToo:  {name: "Left"},
		spRight:    {name: "Right"},
		spKermin:   {name: "kermin", listeners: 77, releases: []string{"Cold Room - Single", "Other"}},
		spKermin2:  {name: "Kermin", listeners: 5, releases: []string{"Unrelated"}},
	}
	tracks := map[string][]string{
		"USRC10000001": {spBand, spGuest},
		"USRC10000002": {spGuest, spBand},
		"USRC10000003": {spNamesake},
		"USRC10000004": {spSmall},
		"USRC10000005": {spSmall},
		"USRC10000006": {spSlava, spGuest},
		"USRC10000007": {spSlava},
		"USRC10000008": {spLeft, spRight},
		"USRC10000010": {spRight, spLeft},
		"USRC10000011": {spLeftToo},
	}
	byName := map[string][]string{"kermin": {spKermin2, spKermin}}
	isrcOf := map[string]string{
		"00000000000000000000000000000001": `[{"type":"isrc","id":"USRC10000001"}]`,
		"00000000000000000000000000000002": `[{"type":"isrc","id":"USRC10000020"}]`,
		"00000000000000000000000000000003": `[]`,
		"00000000000000000000000000000004": `[{"type":"isrc","id":"USRC10000022"}]`,
		"00000000000000000000000000000005": `[{"type":"isrc","id":"USRC10000021"}]`,
	}
	ref := func(id string) string {
		return fmt.Sprintf(`{"uri":"spotify:artist:%s","profile":{"name":%q}}`, id, artists[id].name)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/embed/artist/", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"accessToken":"tok","accessTokenExpirationTimestampMs":%d}`, time.Now().Add(time.Hour).UnixMilli())
	})
	mux.HandleFunc("/artist/", func(w http.ResponseWriter, r *http.Request) {
		if id := strings.TrimPrefix(r.URL.Path, "/artist/"); strings.HasPrefix(r.UserAgent(), "curl/") {
			state := fmt.Sprintf(`{"entities":{"items":{"spotify:artist:%s":{"__typename":"Artist","profile":{"name":"Test Band","biography":{"text":"From the page."}},
				"stats":{"followers":30000,"monthlyListeners":25000},"relatedContent":{"relatedArtists":{"items":[%s]}}}}}}`, id, ref(spGuest))
			fmt.Fprintf(w, `<script id="initialState" type="text/plain">%s</script>`, base64.StdEncoding.EncodeToString([]byte(state)))
			return
		}
		fmt.Fprintf(w, `<script src="%s/web-player.abcdef12.js"></script>`, f.url)
	})
	mux.HandleFunc("/web-player.abcdef12.js", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `"queryArtistOverview","query","%s";"searchTracks","query","%s";"searchArtists","query","%s";"searchAlbums","query","%s";"getAlbum","query","%s";"queryTrackCreditsGroupedModal","query","%s";"albumPreRelease","query","%s"`,
			strings.Repeat("a", 64), strings.Repeat("b", 64), strings.Repeat("c", 64), strings.Repeat("d", 64), strings.Repeat("e", 64), strings.Repeat("f", 64), strings.Repeat("0", 64))
	})
	mux.HandleFunc("/metadata/4/album/", func(w http.ResponseWriter, r *http.Request) {
		f.upcLookups.Add(1)
		if f.soonUPC == "" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		fmt.Fprintf(w, `{"external_id":[{"type":"upc","id":%q}]}`, f.soonUPC)
	})
	mux.HandleFunc("/metadata/4/track/", func(w http.ResponseWriter, r *http.Request) {
		f.metadata.Add(1)
		if strings.HasSuffix(r.URL.Path, "9") {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		ids, ok := isrcOf[strings.TrimPrefix(r.URL.Path, "/metadata/4/track/")]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		fmt.Fprintf(w, `{"external_id":%s}`, ids)
	})
	mux.HandleFunc("POST /query", func(w http.ResponseWriter, r *http.Request) {
		if f.down.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		if f.failing.Load() {
			w.Write([]byte(`{"data":null,"errors":[{"message":"timed out","path":[]}]}`))
			return
		}
		var req struct {
			OperationName string
			Variables     map[string]any
		}
		body, _ := io.ReadAll(r.Body)
		json.Unmarshal(body, &req)
		switch req.OperationName {
		case "searchAlbums":
			f.albumSearches.Add(1)
			items := ""
			switch req.Variables["searchTerm"] {
			case "upc:5057827808383":
				items = fmt.Sprintf(`{"data":{"uri":"spotify:album:%s","name":"Cold Room"}}`, spAlbum)
			case "upc:5063287479780":
				items = `{"data":{"uri":"spotify:album:9FixedFixedFixedFixed9","name":"Fixed"}}`
			}
			fmt.Fprintf(w, `{"data":{"searchV2":{"albumsV2":{"items":[%s]}}}}`, items)
		case "queryTrackCreditsGroupedModal":
			f.credits.Add(1)
			if req.Variables["trackUri"] == "spotify:track:4OnlyOnlyOnlyOnlyOnly4" {
				w.Write([]byte(`{"data":{"trackUnion":{"__typename":"Track","creditsTrait":{"sources":{"items":[{"name":"Second Label"}]}}}}}`))
				return
			}
			if req.Variables["trackUri"] != "spotify:track:5TrackTrackTrackTrack5" {
				w.Write([]byte(`{"data":{"trackUnion":{"__typename":"NotFound"}}}`))
				return
			}
			fmt.Fprintf(w, `{"data":{"trackUnion":{"__typename":"Track","creditsTrait":{"contributors":{"items":[
				{"name":"Test Band","role":"Main Artist","roleGroup":{"name":"Artist"},"uri":"spotify:artist:%s"},
				{"name":"Guest","role":"Composer","roleGroup":{"name":"Composition & Lyrics"},"uri":"spotify:artist:%s"},
				{"name":"Nobody","role":"Producer","roleGroup":{"name":"Production & Engineering"},"uri":"spotify:artist:%s"},
				{"name":"Guest Star","role":"Main Artist","roleGroup":{"name":"Artist"},"uri":"spotify:artist:9DupeDupeDupeDupeDupe9"}]},
				"sources":{"items":[{"name":"Label"}]}}}}}`, spBand, spGuest, spSmall)
		case "albumPreRelease":
			if f.announcedSongs == "" {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			fmt.Fprintf(w, `{"data":{"lookup":[{"data":%s}]}}`, strings.Replace(f.announced, `"type":"ALBUM"`, `"type":"ALBUM","copyright":"© 2027 Label","tracks":{"items":`+f.announcedSongs+`}`, 1))
		case "getAlbum":
			f.albumLookups.Add(1)
			switch req.Variables["uri"] {
			case "spotify:album:" + spAlbum:
				w.Write([]byte(`{"data":{"albumUnion":{"__typename":"Album","name":"Cold Room","label":"АГОНИЯ","copyright":{"items":[{"text":"2021 Label","type":"C"}]},
					"tracksV2":{"totalCount":3,"items":[
					{"track":{"uri":"spotify:track:1","name":"Intro","playcount":"500","discNumber":1,"trackNumber":1,"duration":{"totalMilliseconds":180000}}},
					{"track":{"uri":"spotify:track:2","name":"Something Else","playcount":"5","discNumber":1,"trackNumber":2,"duration":{"totalMilliseconds":300000}}},
					{"track":{"uri":"spotify:track:3","name":"Main Theme","playcount":"900","discNumber":1,"trackNumber":3,"duration":{"totalMilliseconds":201500}}}]}}}}`))
			case "spotify:album:9FixedFixedFixedFixed9":
				w.Write([]byte(`{"data":{"albumUnion":{"__typename":"Album","name":"Fixed","tracksV2":{"totalCount":1,"items":[
					{"track":{"uri":"spotify:track:9","name":"Right Song","playcount":"77","discNumber":1,"trackNumber":1,"duration":{"totalMilliseconds":150000}}}]}}}}`))
			case "spotify:album:" + spSoonAlb:
				if f.noSoonAlbum {
					w.WriteHeader(http.StatusInternalServerError)
					return
				}
				w.Write([]byte(`{"data":{"albumUnion":{"__typename":"Album","name":"Big Album","label":"Big Label","date":{"isoString":"2027-01-22T00:00:00Z","precision":"DAY"},"copyright":{"items":[{"text":"2027 Label","type":"C"},{"text":"2027 Studio","type":"P"}]},
					"tracksV2":{"totalCount":0,"items":[]}}}}`))
			case "spotify:album:" + spAlbum2:
				w.Write([]byte(`{"data":{"albumUnion":{"__typename":"Album","name":"Second Album","tracksV2":{"totalCount":1,"items":[
					{"track":{"uri":"spotify:track:4OnlyOnlyOnlyOnlyOnly4","name":"Only","playcount":"42","discNumber":1,"trackNumber":1,"duration":{"totalMilliseconds":120000}}}]}}}}`))
			case "spotify:album:" + spFour:
				w.Write([]byte(`{"data":{"albumUnion":{"__typename":"Album","name":"Four Songs","tracksV2":{"totalCount":4,"items":[
					{"track":{"uri":"spotify:track:1OneOneOneOneOneOneOne","name":"One","playcount":"1000","discNumber":1,"trackNumber":1,"duration":{"totalMilliseconds":180000}}},
					{"track":{"uri":"spotify:track:2TwoTwoTwoTwoTwoTwoTwo","name":"Two","playcount":"2000","discNumber":1,"trackNumber":2,"duration":{"totalMilliseconds":200000}}},
					{"track":{"uri":"spotify:track:3ThreeThreeThreeThreeT","name":"Three","playcount":"3000","discNumber":1,"trackNumber":3,"duration":{"totalMilliseconds":201000}}},
					{"track":{"uri":"spotify:track:4FourFourFourFourFourF","name":"Four","playcount":"4000","discNumber":1,"trackNumber":4,"duration":{"totalMilliseconds":240000}}}]}}}}`))
			default:
				f.notFound(w, "albumUnion")
			}
		case "searchTracks":
			f.searches.Add(1)
			isrc, _ := strings.CutPrefix(fmt.Sprint(req.Variables["searchTerm"]), "isrc:")
			if isrc == "USRC10000030" {
				fmt.Fprintf(w, `{"data":{"searchV2":{"tracksV2":{"items":[{"item":{"data":{"albumOfTrack":{"uri":"spotify:album:%s","name":"Second Album (Deluxe)"},"artists":{"items":[]}}}},
					{"item":{"data":{"uri":"spotify:track:6OnlyOnlyOnlyOnlyOnly6","albumOfTrack":{"uri":"spotify:album:%s","name":"Second Album"},"artists":{"items":[]}}}}]}}}}`, spLeft, spAlbum2)
				return
			}
			var refs []string
			for _, id := range tracks[isrc] {
				refs = append(refs, ref(id))
			}
			items := ""
			if len(refs) > 0 {
				items = fmt.Sprintf(`{"item":{"data":{"artists":{"items":[%s]}}}}`, strings.Join(refs, ","))
			}
			fmt.Fprintf(w, `{"data":{"searchV2":{"tracksV2":{"items":[%s]}}}}`, items)
		case "searchArtists":
			f.nameSearches.Add(1)
			var items []string
			for _, id := range byName[strings.ToLower(fmt.Sprint(req.Variables["searchTerm"]))] {
				items = append(items, `{"data":`+ref(id)+`}`)
			}
			fmt.Fprintf(w, `{"data":{"searchV2":{"artists":{"items":[%s]}}}}`, strings.Join(items, ","))
		default:
			f.lookups.Add(1)
			id, _ := strings.CutPrefix(fmt.Sprint(req.Variables["uri"]), "spotify:artist:")
			a, ok := artists[id]
			if !ok {
				f.notFound(w, "artistUnion")
				return
			}
			var releases []string
			for _, name := range a.releases {
				releases = append(releases, fmt.Sprintf(`{"releases":{"items":[{"name":%q}]}}`, name))
			}
			visuals := `{"avatarImage":null}`
			if a.avatar != "" {
				small := strings.Replace(a.avatar, "e5eb", "f178", 1)
				visuals = fmt.Sprintf(`{"avatarImage":{"sources":[{"url":%q,"width":160},{"url":%q,"width":640}]}}`, small, a.avatar)
			}
			var related []string
			for _, rid := range a.related {
				related = append(related, ref(rid))
			}
			header := `null`
			if a.header != "" {
				header = fmt.Sprintf(`{"data":{"sources":[{"url":%q,"maxWidth":2660}]}}`, strings.Replace(a.header, "ab67618600001016", "ab6761860000eab1", 1))
			}
			var top []string
			for i, tid := range a.top {
				top = append(top, fmt.Sprintf(`{"track":{"id":%q,"name":"Song %d","playcount":"%d","duration":{"totalMilliseconds":180000}}}`, tid, i+1, 1000-i))
			}
			announced := "null"
			if id == spSoon && f.announced != "" {
				announced = f.announced
			}
			fmt.Fprintf(w, `{"data":{"artistUnion":{"__typename":"Artist","preRelease":%s,"profile":{"name":%q,"biography":{"text":%q},"externalLinks":{"items":%s}},"stats":{"followers":%d,"monthlyListeners":%d},
				"visuals":%s,"headerImage":%s,"discography":{"singles":{"items":[%s]},"topTracks":{"items":[%s]}},"relatedContent":{"relatedArtists":{"items":[%s]}}}}}`,
				announced, a.name, a.bio, cmp.Or(a.links, "[]"), a.followers, a.listeners, visuals, header, strings.Join(releases, ","), strings.Join(top, ","), strings.Join(related, ","))
		}
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	f.url = srv.URL
	return f
}

func (f *fakeSpotify) client() *spotify.Client {
	return spotify.NewWithBaseURLs(f.url, f.url+"/query", f.url+"/metadata/4/", 0)
}

type spotifyFixture struct {
	db             *sql.DB
	router         http.Handler
	token          string
	srv            *Server
	sp             *fakeSpotify
	deezerSearches atomic.Int32
	soonAlbums     string
	soonByUPC      bool
}

func newSpotifyTestServer(t *testing.T) *spotifyFixture {
	t.Helper()
	f := &spotifyFixture{}
	db, router, token, srv := newTestServer(t)
	db.Exec(`TRUNCATE spotify_artists, spotify_deezer, spotify_tracks, spotify_albums, spotify_credits, discography_extras`)
	t.Cleanup(func() {
		db.Exec(`TRUNCATE spotify_artists, spotify_deezer, spotify_tracks, spotify_albums, spotify_credits, discography_extras`)
	})
	dz := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/artist/50":
			w.Write([]byte(`{"id":50,"name":"Test Band","nb_fan":618}`))
		case "/artist/50/top":
			w.Write([]byte(`{"data":[{"id":1,"title":"A","isrc":"USRC10000001","artist":{"id":50,"name":"Test Band"}},
				{"id":2,"title":"B","isrc":"USRC10000009","album":{"id":20},"artist":{"id":50,"name":"Test Band"}},
				{"id":3,"title":"C","artist":{"id":50,"name":"Test Band"}}]}`))
		case "/track/isrc:USRC10000001":
			w.Write([]byte(`{"id":1,"title":"A","isrc":"USRC10000001","artist":{"id":50,"name":"Test Band"}}`))
		case "/track/isrc:USRC10000020", "/track/isrc:USRC10000021":
			w.Write([]byte(`{"id":30,"title":"Hit","isrc":"USRC10000020","artist":{"id":51,"name":"Feature Host"},"contributors":[{"id":51,"name":"Feature Host"},{"id":50,"name":"Test Band"}]}`))
		case "/track/isrc:USRC10000022", "/track/351", "/album/88/tracks":
			w.Write([]byte(`{"error":{"type":"DataException","message":"no data","code":800}}`))
		case "/album/300":
			w.Write([]byte(`{"id":300,"title":"Cold Room","upc":"5057827808383","label":"AGONIYa","artist":{"id":50,"name":"Test Band"}}`))
		case "/album/300/tracks":
			w.Write([]byte(`{"data":[{"id":301,"title":"Intro","duration":180,"track_position":1,"disk_number":1,"artist":{"id":50,"name":"Test Band"}},
				{"id":302,"title":"Main Theme","duration":200,"track_position":2,"disk_number":1,"artist":{"id":50,"name":"Test Band"}},
				{"id":303,"title":"Bonus","duration":100,"track_position":3,"disk_number":1,"artist":{"id":50,"name":"Test Band"}}],"total":3}`))
		case "/album/310":
			w.Write([]byte(`{"id":310,"title":"Second Album","artist":{"id":50,"name":"Test Band"}}`))
		case "/album/310/tracks":
			w.Write([]byte(`{"data":[{"id":311,"title":"Only","duration":121,"track_position":1,"disk_number":1,"isrc":"USRC10000030","artist":{"id":50,"name":"Test Band"}}],"total":1}`))
		case "/track/1":
			w.Write([]byte(`{"id":1,"title":"A","isrc":"USRC10000001","artist":{"id":50,"name":"Test Band"},"contributors":[{"id":50,"name":"Test Band"},{"id":77,"name":"GUEST STAR"}]}`))
		case "/album/330":
			w.Write([]byte(`{"id":330,"title":"Fixed","upc":"5063287479780","artist":{"id":50,"name":"Test Band"}}`))
		case "/album/330/tracks":
			w.Write([]byte(`{"data":[{"id":331,"title":"Wrong Song","duration":100,"track_position":1,"disk_number":1,"artist":{"id":50,"name":"Test Band"}}],"total":1}`))
		case "/track/332":
			w.Write([]byte(`{"id":332,"title":"Right Song","duration":150,"track_position":4,"disk_number":1,"album":{"id":339},"artist":{"id":50,"name":"Test Band"}}`))
		case "/track/311":
			w.Write([]byte(`{"id":311,"title":"Only","duration":121,"isrc":"USRC10000030","album":{"id":310},"artist":{"id":50,"name":"Test Band"}}`))
		case "/track/321":
			w.Write([]byte(`{"id":321,"title":"Only","duration":120,"isrc":"USRC10000031","artist":{"id":50,"name":"Test Band"}}`))
		case "/album/320":
			w.Write([]byte(`{"id":320,"title":"Nowhere","artist":{"id":50,"name":"Test Band"}}`))
		case "/album/320/tracks":
			w.Write([]byte(`{"data":[{"id":321,"title":"Only","duration":120,"track_position":1,"disk_number":1,"isrc":"USRC10000031","artist":{"id":50,"name":"Test Band"}}],"total":1}`))
		case "/album/340":
			w.Write([]byte(`{"id":340,"title":"Four Songs","artist":{"id":50,"name":"Test Band"}}`))
		case "/album/340/tracks":
			w.Write([]byte(`{"data":[{"id":341,"title":"One","duration":180,"track_position":1,"disk_number":1,"artist":{"id":50,"name":"Test Band"}},
				{"id":342,"title":"Two","duration":200,"track_position":2,"disk_number":1,"artist":{"id":50,"name":"Test Band"}},
				{"id":343,"title":"Three","duration":201,"track_position":3,"disk_number":1,"artist":{"id":50,"name":"Test Band"}},
				{"id":344,"title":"Four","duration":240,"track_position":4,"disk_number":1,"artist":{"id":50,"name":"Test Band"}}],"total":4}`))
		case "/album/350":
			w.Write([]byte(`{"id":350,"title":"Second Album","artist":{"id":50,"name":"Test Band"}}`))
		case "/album/350/tracks":
			w.Write([]byte(`{"data":[{"id":351,"title":"Deleted","duration":90,"track_position":1,"disk_number":1,"artist":{"id":50,"name":"Test Band"}},
				{"id":352,"title":"Only","duration":121,"track_position":2,"disk_number":1,"isrc":"USRC10000030","artist":{"id":50,"name":"Test Band"}}],"total":2}`))
		case "/album/360":
			fmt.Fprintf(w, `{"id":360,"title":"Out Today","release_date":%q,"artist":{"id":50,"name":"Test Band"}}`, time.Now().Format(time.DateOnly))
		case "/album/360/tracks":
			w.Write([]byte(`{"data":[{"id":361,"title":"Nowhere Yet","duration":120,"track_position":1,"disk_number":1,"isrc":"USRC10000031","artist":{"id":50,"name":"Test Band"}}],"total":1}`))
		case "/track/3":
			w.Write([]byte(`{"id":3,"title":"C","isrc":"USRC10000002","artist":{"id":50,"name":"Test Band"}}`))
		case "/artist/60":
			w.Write([]byte(`{"id":60,"name":"Unknown Band","nb_fan":3}`))
		case "/artist/60/top":
			w.Write([]byte(`{"data":[{"id":4,"title":"D","isrc":"USRC10000003","artist":{"id":60,"name":"Unknown Band"}}]}`))
		case "/artist/50/albums", "/artist/60/albums", "/artist/90/albums", "/artist/91/albums":
			w.Write([]byte(`{"data":[],"total":0}`))
		case "/artist/80/top", "/artist/95/top":
			w.Write([]byte(`{"data":[],"total":0}`))
		case "/artist/80/albums":
			w.Write([]byte(`{"data":[{"id":81,"title":"First","artist":{"id":80,"name":"Small Artist"}},{"id":83,"title":"Second","artist":{"id":80,"name":"Small Artist"}}],"total":2}`))
		case "/album/81/tracks":
			w.Write([]byte(`{"data":[{"id":82,"title":"One","isrc":"USRC10000004","artist":{"id":80,"name":"Small Artist"}}],"total":1}`))
		case "/album/83/tracks":
			w.Write([]byte(`{"data":[{"id":84,"title":"Two","isrc":"USRC10000005","artist":{"id":80,"name":"Small Artist"}}],"total":1}`))
		case "/artist/85/top":
			w.Write([]byte(`{"data":[{"id":351,"title":"Deleted","artist":{"id":85,"name":"Small Artist"}}]}`))
		case "/artist/85/albums":
			w.Write([]byte(`{"data":[{"id":88,"title":"Deleted","artist":{"id":85,"name":"Small Artist"}},{"id":81,"title":"First","artist":{"id":85,"name":"Small Artist"}},{"id":83,"title":"Second","artist":{"id":85,"name":"Small Artist"}}],"total":3}`))
		case "/artist/90/top":
			w.Write([]byte(`{"data":[{"id":91,"title":"E","isrc":"USRC10000006"},{"id":92,"title":"F","isrc":"USRC10000007"}]}`))
		case "/artist/91/top":
			w.Write([]byte(`{"data":[{"id":93,"title":"G","isrc":"USRC10000008"},{"id":94,"title":"H","isrc":"USRC10000010"}]}`))
		case "/search/artist":
			f.deezerSearches.Add(1)
			switch r.URL.Query().Get("q") {
			case "Small Artist":
				w.Write([]byte(`{"data":[{"id":80,"name":"Small Artist"},{"id":81,"name":"Small Artists"}]}`))
			case "Guest":
				w.Write([]byte(`{"data":[{"id":70,"name":"Guest"},{"id":71,"name":"GUEST"}]}`))
			case "kermin":
				w.Write([]byte(`{"data":[{"id":95,"name":"kermin","picture_xl":"https://cdn-images.dzcdn.net/images/artist/638e69b9caaf9f9f3f8826febea7b543/1000x1000-000000-80-0-0.jpg"}]}`))
			case "Left":
				w.Write([]byte(`{"data":[{"id":72,"name":"Left"}]}`))
			default:
				w.Write([]byte(`{"data":[]}`))
			}
		case "/artist/100":
			w.Write([]byte(`{"id":100,"name":"Soon Band"}`))
		case "/album/upc:5099999999999", "/album/130":
			if !f.soonByUPC {
				w.Write([]byte(`{"error":{"type":"DataException","message":"no data","code":800}}`))
				return
			}
			w.Write([]byte(`{"id":130,"title":"Big Album","upc":"5099999999999","release_date":"2026-12-25","record_type":"album","artist":{"id":100,"name":"Soon Band"}}`))
		case "/artist/100/top":
			w.Write([]byte(`{"data":[{"id":101,"title":"First Single","duration":150,"album":{"id":110,"title":"First Single"},"artist":{"id":100,"name":"Soon Band"}},
				{"id":102,"title":"Old Song","duration":90,"artist":{"id":100,"name":"Soon Band"}}]}`))
		case "/artist/100/albums":
			fmt.Fprintf(w, `{"data":[{"id":111,"title":"Second Single","release_date":"2026-12-01","record_type":"single"}%s]}`, f.soonAlbums)
		case "/album/111/tracks":
			w.Write([]byte(`{"data":[{"id":103,"title":"Second Single","duration":200,"track_position":1,"disk_number":1,"artist":{"id":100,"name":"Soon Band"}}],"total":1}`))
		case "/artist/80":
			w.Write([]byte(`{"id":80,"name":"Small Artist"}`))
		case "/artist/90":
			w.Write([]byte(`{"id":90,"name":"Слава КПСС"}`))
		case "/artist/70/top":
			w.Write([]byte(`{"data":[{"id":71,"title":"With Band","isrc":"USRC10000001"}]}`))
		case "/artist/72/top":
			w.Write([]byte(`{"data":[{"id":73,"title":"L","isrc":"USRC10000011"},{"id":74,"title":"M","isrc":"USRC10000011"}]}`))
		case "/artist/72/albums":
			w.Write([]byte(`{"data":[],"total":0}`))
		case "/artist/50/related":
			w.Write([]byte(`{"data":[{"id":2,"name":"Other Artist"},{"id":70,"name":"Guest"}]}`))
		case "/artist/95/albums":
			w.Write([]byte(`{"data":[{"id":96,"title":"Cold Room","artist":{"id":95,"name":"kermin"}}],"total":1}`))
		case "/album/96/tracks":
			w.Write([]byte(`{"data":[{"id":97,"title":"Cold","isrc":"QZES72100001","artist":{"id":95,"name":"kermin"}}],"total":1}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(dz.Close)
	srv.Deezer = deezer.NewClientWithBaseURL(dz.URL)
	f.db, f.router, f.token, f.srv, f.sp = db, router, token, srv, newFakeSpotify(t)
	srv.Spotify = f.sp.client()
	return f
}

func (f *spotifyFixture) artistPage(t *testing.T, id string) deezer.Artist {
	t.Helper()
	var page struct{ Artist deezer.Artist }
	json.Unmarshal(call(t, f.router, "GET", "/api/discover/artists/"+id, f.token, "", http.StatusOK), &page)
	return page.Artist
}

func TestSpotify_ListenersOnArtistPage(t *testing.T) {
	f := newSpotifyTestServer(t)
	var queued []func()
	f.srv.Background = func(fn func()) { queued = append(queued, fn) }
	if a := f.artistPage(t, "50"); a.Listeners != 0 || a.Fans != 618 {
		t.Fatalf("before Spotify is asked: %+v", a)
	}
	loads := len(queued)
	if loads == 0 {
		t.Fatal("nothing was queued for Spotify")
	}
	for _, load := range queued {
		load()
	}
	if a := f.artistPage(t, "50"); a.Listeners != 20477 || a.Fans != 618 {
		t.Fatalf("after: %+v", a)
	}
	lookups := f.sp.lookups.Load()
	for _, load := range queued[loads:] {
		load()
	}
	if f.sp.lookups.Load() != lookups {
		t.Fatal("fresh numbers were loaded again")
	}
	var info deezer.Artist
	json.Unmarshal(call(t, f.router, "GET", "/api/discover/artists/50/info", f.token, "", http.StatusOK), &info)
	if info.Listeners != 20477 {
		t.Fatalf("info: %+v", info)
	}
	var bio struct{ Followers int64 }
	json.Unmarshal(call(t, f.router, "GET", "/api/discover/artists/50/bio?lang=en", f.token, "", http.StatusOK), &bio)
	if bio.Followers != 27962 {
		t.Fatalf("followers = %d", bio.Followers)
	}
	var spotifyID, by string
	f.db.QueryRow(`SELECT spotify_id, matched_by FROM spotify_artists WHERE deezer_id = '50'`).Scan(&spotifyID, &by)
	if spotifyID != spBand || by != spotifyByISRC {
		t.Fatalf("matched %q by %q", spotifyID, by)
	}
}

func TestSpotify_MatchNeedsTheSameName(t *testing.T) {
	f := newSpotifyTestServer(t)
	got, err := f.srv.matchSpotify(context.Background(), "50", "Test Band")
	if err != nil || got != (spotifyMatch{spBand, spotifyByISRC}) {
		t.Fatalf("match = %+v, %v", got, err)
	}
	if n := f.sp.searches.Load(); n != 3 {
		t.Fatalf("%d ISRC searches, want to stop after two agree", n)
	}
	if got, err := f.srv.matchSpotify(context.Background(), "50", "Guest"); err != nil || got.id != spGuest {
		t.Fatalf("guest = %+v, %v", got, err)
	}
}

func TestSpotify_NoMatchIsRemembered(t *testing.T) {
	f := newSpotifyTestServer(t)
	ctx := context.Background()
	f.sp.searches.Store(0)
	if err := f.srv.refreshSpotify(ctx, "60", "Unknown Band"); err != nil {
		t.Fatal(err)
	}
	var spotifyID sql.NullString
	if err := f.db.QueryRow(`SELECT spotify_id FROM spotify_artists WHERE deezer_id = '60'`).Scan(&spotifyID); err != nil || spotifyID.Valid {
		t.Fatalf("unmatched artist: %v %v", spotifyID, err)
	}
	searches := f.sp.searches.Load()
	if err := f.srv.refreshSpotify(ctx, "60", "Unknown Band"); err != nil {
		t.Fatal(err)
	}
	if f.sp.searches.Load() != searches || f.sp.lookups.Load() != 0 {
		t.Fatal("a fresh miss was searched again")
	}
	if a := f.artistPage(t, "60"); a.Listeners != 0 || a.Fans != 3 {
		t.Fatalf("unmatched artist page: %+v", a)
	}
}

func TestSpotify_ArtistGoneFromSpotify(t *testing.T) {
	f := newSpotifyTestServer(t)
	f.db.Exec(`INSERT INTO spotify_artists (deezer_id, spotify_id, matched_by, followers, monthly_listeners, stats_at)
	           VALUES ('50', $1, 'isrc', 10, 20, now() - interval '2 days'),
	                  ('70', $1, 'manual', 10, 20, now() - interval '2 days')`, spGone)
	ctx := context.Background()
	if err := f.srv.refreshSpotify(ctx, "70", "Hand Picked"); err != nil {
		t.Fatal(err)
	}
	var spotifyID sql.NullString
	var listeners sql.NullInt64
	f.db.QueryRow(`SELECT spotify_id, monthly_listeners FROM spotify_artists WHERE deezer_id = '70'`).Scan(&spotifyID, &listeners)
	if spotifyID.String != spGone || listeners.Valid {
		t.Fatalf("hand-picked link: %v %v", spotifyID, listeners)
	}
	if err := f.srv.refreshSpotify(ctx, "50", "Test Band"); err != nil {
		t.Fatal(err)
	}
	if a := f.artistPage(t, "50"); a.Listeners != 0 {
		t.Fatalf("stale numbers after the artist left Spotify: %+v", a)
	}
	var by string
	f.db.QueryRow(`SELECT spotify_id, matched_by FROM spotify_artists WHERE deezer_id = '50'`).Scan(&spotifyID, &by)
	if spotifyID.Valid || by != "" {
		t.Fatalf("gone artist still linked: %v %q", spotifyID, by)
	}
}

func TestSpotify_LateNotFoundKeepsTheLinkSetMeanwhile(t *testing.T) {
	f := newSpotifyTestServer(t)
	ctx := context.Background()
	f.db.Exec(`INSERT INTO spotify_artists (deezer_id, spotify_id, matched_by) VALUES ('50', $1, 'isrc')`, spGone)
	f.sp.beforeNotFound = func() {
		if err := f.srv.saveSpotifyByHand(ctx, "50", &spotify.Artist{ID: spBand, MonthlyListeners: 20477, HeaderURL: spBandHeader}); err != nil {
			t.Error(err)
		}
	}
	if err := f.srv.refreshSpotify(ctx, "50", "Test Band"); err != nil {
		t.Fatal(err)
	}
	if a := f.artistPage(t, "50"); a.Listeners != 20477 || a.HeaderURL != spBandHeader {
		t.Errorf("the artist linked by hand meanwhile was wiped: %+v", a)
	}

	f.db.Exec(`INSERT INTO spotify_albums (deezer_id, spotify_id, matched_by) VALUES ('340', $1, 'manual')`, spGone)
	f.sp.beforeNotFound = func() {
		if _, err := f.db.Exec(`UPDATE spotify_albums SET spotify_id = $1 WHERE deezer_id = '340'`, spFour); err != nil {
			t.Error(err)
		}
	}
	if err := f.srv.refreshSpotifyAlbum(ctx, "340"); err != nil {
		t.Fatal(err)
	}
	f.albumPage(t, "340")
	if _, plays := f.albumPage(t, "340"); fmt.Sprint(plays) != "map[341:1000 342:2000 343:3000 344:4000]" {
		t.Errorf("the album linked by hand meanwhile never loaded: plays %v", plays)
	}
}

func TestSpotify_BatchAndOutage(t *testing.T) {
	f := newSpotifyTestServer(t)
	f.db.Exec(`INSERT INTO followed_artists (user_id, deezer_id, meta)
	           SELECT id, '50', '{"name":"Test Band"}' FROM users LIMIT 1`)
	f.sp.down.Store(true)
	if full := f.srv.spotifyBatch(context.Background()); full {
		t.Fatal("a stopped batch is not full")
	}
	var n int
	f.db.QueryRow(`SELECT count(*) FROM spotify_artists`).Scan(&n)
	if n != 0 {
		t.Fatalf("%d artists remembered during an outage", n)
	}
	f.sp.down.Store(false)
	f.srv.spotifyBatch(context.Background())
	var listeners int64
	f.db.QueryRow(`SELECT monthly_listeners FROM spotify_artists WHERE deezer_id = '50'`).Scan(&listeners)
	if listeners != 20477 {
		t.Fatalf("listeners = %d", listeners)
	}
	lookups := f.sp.lookups.Load()
	f.srv.spotifyBatch(context.Background())
	if f.sp.lookups.Load() != lookups {
		t.Error("fresh numbers were looked up again")
	}
}

func TestSpotify_FailedArtistQueryKeepsTheHeader(t *testing.T) {
	f := newSpotifyTestServer(t)
	ctx := context.Background()
	f.artistPage(t, "50")
	f.db.Exec(`UPDATE spotify_artists SET stats_at = now() - interval '2 days'`)
	f.sp.failing.Store(true)
	if err := f.srv.refreshSpotify(ctx, "50", "Test Band"); err != nil {
		t.Fatal(err)
	}
	if a := f.artistPage(t, "50"); a.Listeners != 25000 || a.HeaderURL != spBandHeader || a.PictureURL != spBandAvatar {
		t.Errorf("one failed query changed more than the numbers: %+v", a)
	}
	var top, related, links int
	f.db.QueryRow(`SELECT jsonb_array_length(top), jsonb_array_length(related), jsonb_array_length(links) FROM spotify_artists WHERE deezer_id = '50'`).
		Scan(&top, &related, &links)
	if top != 5 || related != 5 || links != 1 {
		t.Errorf("kept %d top songs, %d related, %d links; want 5, 5, 1", top, related, links)
	}

	f.db.Exec(`INSERT INTO spotify_artists (deezer_id, spotify_id, matched_by) VALUES ('60', $1, 'isrc')`, spSmall)
	if err := f.srv.refreshSpotify(ctx, "60", "Unknown Band"); err != nil {
		t.Fatal(err)
	}
	var bio string
	f.db.QueryRow(`SELECT biography, jsonb_array_length(related) FROM spotify_artists WHERE deezer_id = '60'`).Scan(&bio, &related)
	if bio != "From the page." || related != 1 {
		t.Errorf("a new artist took nothing from the page: %q, %d related", bio, related)
	}

	call(t, f.router, "PUT", "/api/discover/artists/60/spotify", f.token, `{"link":"`+spBand+`"}`, http.StatusOK)
	f.sp.failing.Store(false)
	f.artistPage(t, "60")
	if a := f.artistPage(t, "60"); a.HeaderURL != spBandHeader {
		t.Errorf("an artist linked while the query failed is still without a header: %+v", a)
	}
}

func TestSpotify_Off(t *testing.T) {
	f := newSpotifyTestServer(t)
	f.db.Exec(`INSERT INTO spotify_artists (deezer_id, spotify_id, matched_by, followers, monthly_listeners, stats_at)
	           VALUES ('50', $1, 'isrc', 10, 20, now())`, spBand)
	f.srv.Spotify = nil
	if a := f.artistPage(t, "50"); a.Listeners != 0 {
		t.Fatalf("listeners with Spotify off: %+v", a)
	}
	var bio struct{ Followers int64 }
	json.Unmarshal(call(t, f.router, "GET", "/api/discover/artists/50/bio?lang=en", f.token, "", http.StatusOK), &bio)
	if bio.Followers != 0 {
		t.Fatalf("followers with Spotify off: %d", bio.Followers)
	}
}

func TestSpotify_LinkByHand(t *testing.T) {
	f := newSpotifyTestServer(t)
	user := invitedUser(t, f.router, f.token, "spotifyplain")
	path := "/api/discover/artists/60/spotify"
	call(t, f.router, "PUT", path, user, `{"link":"`+spBand+`"}`, http.StatusForbidden)
	call(t, f.router, "PUT", path, f.token, `{"link":"https://open.spotify.com/track/`+spBand+`"}`, http.StatusBadRequest)
	call(t, f.router, "PUT", path, f.token, `{"link":"spotify:artist:`+spGone+`"}`, http.StatusBadRequest)

	var link spotifyLink
	json.Unmarshal(call(t, f.router, "PUT", path, f.token, `{"link":"https://open.spotify.com/artist/`+spBand+`?si=x"}`, http.StatusOK), &link)
	if link != (spotifyLink{SpotifyID: spBand, MatchedBy: spotifyByHand, Checked: true}) {
		t.Fatalf("link = %+v", link)
	}
	if a := f.artistPage(t, "60"); a.Listeners != 20477 {
		t.Fatalf("hand-picked artist page: %+v", a)
	}
	f.db.Exec(`UPDATE spotify_artists SET stats_at = now() - interval '2 days', monthly_listeners = 1`)
	searches := f.sp.searches.Load()
	if err := f.srv.refreshSpotify(context.Background(), "60", "Unknown Band"); err != nil {
		t.Fatal(err)
	}
	if a := f.artistPage(t, "60"); a.Listeners != 20477 || f.sp.searches.Load() != searches {
		t.Fatalf("refresh of a hand-picked link: %+v, %d searches", a, f.sp.searches.Load()-searches)
	}

	json.Unmarshal(call(t, f.router, "PUT", path, f.token, `{"link":" "}`, http.StatusOK), &link)
	if link != (spotifyLink{MatchedBy: spotifyByHand, Checked: true}) {
		t.Fatalf("unlinked = %+v", link)
	}
	f.db.Exec(`UPDATE spotify_artists SET matched_at = now() - interval '30 days'`)
	if a := f.artistPage(t, "60"); a.Listeners != 0 || f.sp.searches.Load() != searches {
		t.Fatalf("unlinked by hand: %+v, searched again: %v", a, f.sp.searches.Load() != searches)
	}

	json.Unmarshal(call(t, f.router, "DELETE", path, f.token, "", http.StatusOK), &link)
	if link != (spotifyLink{Checked: true}) || f.sp.searches.Load() == searches {
		t.Fatalf("back to automatic: %+v", link)
	}

	f.srv.Spotify = nil
	call(t, f.router, "GET", path, f.token, "", http.StatusNotFound)
}

func TestSpotify_LinkEditorsStartTheSearch(t *testing.T) {
	f := newSpotifyTestServer(t)
	var queued []func()
	f.srv.Background = func(fn func()) { queued = append(queued, fn) }
	for path, want := range map[string]string{
		"/api/discover/artists/50/spotify":      spBand,
		"/api/discover/albums/300/spotify-link": spAlbum,
	} {
		queued = nil
		link := func(method string) spotifyLink {
			t.Helper()
			var l spotifyLink
			json.Unmarshal(call(t, f.router, method, path, f.token, "", http.StatusOK), &l)
			return l
		}
		if l := link("GET"); l.Checked || len(queued) != 1 {
			t.Fatalf("%s: nothing is known yet: %+v, %d searches started", path, l, len(queued))
		}
		if link("GET"); len(queued) != 1 {
			t.Errorf("%s: %d searches at once", path, len(queued))
		}
		if l := link("DELETE"); l.Checked || len(queued) != 1 {
			t.Errorf("%s: reset while a search runs: %+v, %d searches", path, l, len(queued))
		}
		queued[0]()
		if l := link("GET"); !l.Checked || l.SpotifyID != want {
			t.Errorf("%s: after the search: %+v", path, l)
		}
	}
}

func TestSpotify_DailyOnlyForRecentPlays(t *testing.T) {
	f := newSpotifyTestServer(t)
	var userID string
	f.db.QueryRow(`SELECT id FROM users LIMIT 1`).Scan(&userID)
	f.db.Exec(`INSERT INTO followed_artists (user_id, deezer_id, meta) VALUES ($1, '50', '{"name":"Test Band"}'), ($1, '60', '{"name":"Unknown Band"}')`, userID)
	f.db.Exec(`INSERT INTO plays (user_id, deezer_id, meta, context_kind, context_id, played_at)
	           VALUES ($1, '1', '{"artist_id":"50","artist":"Test Band"}', 'album', '9', now() - interval '40 days')`, userID)
	f.db.Exec(`INSERT INTO spotify_artists (deezer_id, spotify_id, matched_by, followers, monthly_listeners, stats_at)
	           VALUES ('50', $1, 'isrc', 10, 20, now() - interval '3 days')`, spBand)

	f.srv.spotifyBatch(context.Background())
	if n := f.sp.lookups.Load(); n != 0 {
		t.Fatalf("%d lookups for an artist nobody played this month", n)
	}
	var unmatched int
	f.db.QueryRow(`SELECT count(*) FROM spotify_artists WHERE deezer_id = '60' AND spotify_id IS NULL`).Scan(&unmatched)
	if unmatched != 1 {
		t.Fatal("a followed artist was never looked up")
	}

	f.db.Exec(`INSERT INTO plays (user_id, deezer_id, meta, context_kind, context_id)
	           VALUES ($1, '1', '{"artist_id":"50","artist":"Test Band"}', 'album', '9')`, userID)
	f.srv.spotifyBatch(context.Background())
	var listeners int64
	f.db.QueryRow(`SELECT monthly_listeners FROM spotify_artists WHERE deezer_id = '50'`).Scan(&listeners)
	if listeners != 20477 {
		t.Fatalf("artist played today kept old numbers: %d", listeners)
	}
}

func TestSpotify_MatchFromAlbumsWhenDeezerHasNoTop(t *testing.T) {
	f := newSpotifyTestServer(t)
	got, err := f.srv.matchSpotify(context.Background(), "80", "Small Artist")
	if err != nil || got != (spotifyMatch{spSmall, spotifyByISRC}) {
		t.Fatalf("match = %+v, %v", got, err)
	}
}

func TestSpotify_MatchSkipsWhatDeezerDeleted(t *testing.T) {
	f := newSpotifyTestServer(t)
	got, err := f.srv.matchSpotify(context.Background(), "85", "Small Artist")
	if err != nil || got != (spotifyMatch{spSmall, spotifyByISRC}) {
		t.Fatalf("match next to a deleted song and a deleted release = %+v, %v", got, err)
	}
}

func TestSpotify_MatchWhenOneArtistIsOnEveryTrack(t *testing.T) {
	f := newSpotifyTestServer(t)
	got, err := f.srv.matchSpotify(context.Background(), "90", "Слава КПСС")
	if err != nil || got != (spotifyMatch{spSlava, spotifyByISRC}) {
		t.Fatalf("other spelling = %+v, %v", got, err)
	}
	got, err = f.srv.matchSpotify(context.Background(), "91", "Left & Right")
	if err != nil || got != (spotifyMatch{}) {
		t.Fatalf("two artists on every track = %+v, %v", got, err)
	}
}

func TestSpotify_MatchByNameAndReleases(t *testing.T) {
	f := newSpotifyTestServer(t)
	got, err := f.srv.matchSpotify(context.Background(), "95", "kermin")
	if err != nil || got != (spotifyMatch{spKermin, spotifyByName}) {
		t.Fatalf("match = %+v, %v", got, err)
	}
	if err := f.srv.refreshSpotify(context.Background(), "95", "kermin"); err != nil {
		t.Fatal(err)
	}
	var by string
	var listeners int64
	f.db.QueryRow(`SELECT matched_by, monthly_listeners FROM spotify_artists WHERE deezer_id = '95'`).Scan(&by, &listeners)
	if by != spotifyByName || listeners != 77 {
		t.Fatalf("saved %q with %d listeners", by, listeners)
	}
}

func TestSpotify_AvatarAndBio(t *testing.T) {
	f := newSpotifyTestServer(t)
	f.db.Exec(`TRUNCATE artist_bios`)
	t.Cleanup(func() { f.db.Exec(`TRUNCATE artist_bios`) })
	f.artistPage(t, "50")
	if a := f.artistPage(t, "50"); a.PictureURL != spBandAvatar || a.HeaderURL != spBandHeader {
		t.Fatalf("picture = %q, header = %q", a.PictureURL, a.HeaderURL)
	}
	var bio struct {
		Text, Source, URL string
		Links             []spotify.Link
	}
	json.Unmarshal(call(t, f.router, "GET", "/api/discover/artists/50/bio?lang=ru", f.token, "", http.StatusOK), &bio)
	if bio.Source != "spotify" || bio.Text != "A band from Tallinn.\nmail @band" || bio.URL != "https://open.spotify.com/artist/"+spBand {
		t.Fatalf("bio = %+v", bio)
	}
	if fmt.Sprint(bio.Links) != "[{INSTAGRAM https://instagram.com/testband}]" {
		t.Fatalf("links = %v", bio.Links)
	}

	f.db.Exec(`INSERT INTO artist_bios (deezer_id, lang, text, source) VALUES ('50', '', 'Written by hand.', 'custom')`)
	json.Unmarshal(call(t, f.router, "GET", "/api/discover/artists/50/bio?lang=ru", f.token, "", http.StatusOK), &bio)
	if bio.Source != "custom" {
		t.Fatalf("a hand-written bio lost to Spotify: %+v", bio)
	}

	if _, err := f.db.Exec(`INSERT INTO artists (deezer_id, name, picture_custom, picture_key) VALUES ('50', 'Test Band', true, 'covers/artists/mine.jpg')`); err != nil {
		t.Fatal(err)
	}
	if a := f.artistPage(t, "50"); a.PictureURL != "/media/covers/artists/mine.jpg" {
		t.Fatalf("an uploaded picture lost to Spotify: %q", a.PictureURL)
	}

	f.srv.Spotify = nil
	f.db.Exec(`DELETE FROM artists WHERE deezer_id = '50'`)
	if a := f.artistPage(t, "50"); a.PictureURL == spBandAvatar || a.HeaderURL != "" {
		t.Fatal("Spotify picture with Spotify off")
	}
}

func TestSpotify_PictureOfAnArtistAddedByHand(t *testing.T) {
	f := newSpotifyTestServer(t)
	f.artistPage(t, "50")
	var other string
	f.db.QueryRow(`INSERT INTO artists (name, deezer_id) VALUES ('Other', '2') RETURNING id`).Scan(&other)
	if _, err := f.db.Exec(`INSERT INTO albums (artist_id, title, deezer_id, artist_ids) VALUES ($1, 'Split', '900', '{2,50}')`, other); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.Exec(`INSERT INTO track_overrides (deezer_id, artist_ids) VALUES ('901', '{2,50}')`); err != nil {
		t.Fatal(err)
	}
	release := deezer.Album{ID: "900", ArtistID: "2", ArtistName: "Other"}
	f.srv.overlayFor(nil, []*deezer.Album{&release}, nil)
	song := []deezer.Track{{ID: "901", ArtistID: "2", Artist: "Other"}}
	f.srv.overlayFor(nil, nil, song)
	for what, refs := range map[string][]deezer.ArtistRef{"release": release.Contributors, "song": song[0].Contributors} {
		if len(refs) != 2 || refs[1].ID != "50" || refs[1].PictureURL != spBandAvatar {
			t.Errorf("%s: %+v, want Test Band with its Spotify picture", what, refs)
		}
	}
}

func TestSpotify_HiddenBioStaysHidden(t *testing.T) {
	f := newSpotifyTestServer(t)
	f.db.Exec(`TRUNCATE artist_bios`)
	t.Cleanup(func() { f.db.Exec(`TRUNCATE artist_bios`) })
	f.artistPage(t, "50")
	path := "/api/discover/artists/50/bio"
	var bio struct{ Text, Source string }
	json.Unmarshal(call(t, f.router, "PUT", path, f.token, `{"text":""}`, http.StatusOK), &bio)
	if bio.Text != "" || bio.Source != "custom" {
		t.Fatalf("a bio the admin hid came back from Spotify: %+v", bio)
	}
	json.Unmarshal(call(t, f.router, "DELETE", path, f.token, "", http.StatusOK), &bio)
	if bio.Source != "spotify" {
		t.Fatalf("back to automatic: %+v", bio)
	}
}

func TestSpotify_RelatedArtists(t *testing.T) {
	f := newSpotifyTestServer(t)
	ctx := context.Background()
	f.db.Exec(`INSERT INTO spotify_artists (deezer_id, spotify_id, matched_by, monthly_listeners, stats_at) VALUES ('90', $1, 'isrc', 5, now())`, spSlava)
	if err := f.srv.refreshSpotify(ctx, "50", "Test Band"); err != nil {
		t.Fatal(err)
	}
	if full := f.srv.relatedBatch(ctx); full {
		t.Fatal("a short batch is not full")
	}
	var related struct{ Artists []deezer.Artist }
	json.Unmarshal(call(t, f.router, "GET", "/api/discover/artists/50/related", f.token, "", http.StatusOK), &related)
	var got []string
	for _, a := range related.Artists {
		got = append(got, a.ID+" "+a.Name)
	}
	want := "70 Guest, 90 Слава КПСС, 80 Small Artist, 95 kermin, 2 Other Artist"
	if strings.Join(got, ", ") != want {
		t.Fatalf("related = %s\nwant      %s", strings.Join(got, ", "), want)
	}
	if pic := related.Artists[3].PictureURL; !strings.Contains(pic, "dzcdn.net") {
		t.Errorf("an artist without a Spotify picture keeps Deezer's: %q", pic)
	}
	var missed int
	f.db.QueryRow(`SELECT count(*) FROM spotify_deezer WHERE spotify_id = $1 AND deezer_id IS NULL`, spLeft).Scan(&missed)
	if missed != 1 {
		t.Error("a namesake on Deezer was taken for the Spotify artist")
	}

	searches := f.deezerSearches.Load()
	f.srv.relatedBatch(ctx)
	if f.deezerSearches.Load() != searches {
		t.Error("resolved artists were looked up again")
	}

	f.srv.Spotify = nil
	json.Unmarshal(call(t, f.router, "GET", "/api/discover/artists/50/related", f.token, "", http.StatusOK), &related)
	if len(related.Artists) != 2 || related.Artists[0].ID != "2" {
		t.Fatalf("related with Spotify off: %+v", related.Artists)
	}
}

func TestSpotify_RelatedFollowLinksSetByHand(t *testing.T) {
	f := newSpotifyTestServer(t)
	related := func() string {
		t.Helper()
		f.srv.relatedBatch(context.Background())
		var ids []string
		for _, a := range f.srv.spotifyRelated("50") {
			ids = append(ids, a.ID)
		}
		return strings.Join(ids, " ")
	}
	link := func(deezerID, body string) {
		t.Helper()
		call(t, f.router, "PUT", "/api/discover/artists/"+deezerID+"/spotify", f.token, body, http.StatusOK)
	}
	f.db.Exec(`INSERT INTO spotify_artists (deezer_id, spotify_id, matched_by, stats_at, related) VALUES ('50', $1, 'isrc', now(), $2)`,
		spBand, `[{"id":"`+spSmall+`","name":"Small Artist"}]`)
	f.db.Exec(`INSERT INTO spotify_deezer (spotify_id, deezer_id, deezer_name) VALUES ($1, '70', 'Wrong namesake')`, spSmall)
	if got := related(); got != "70" {
		t.Fatalf("before anyone fixes it: %s", got)
	}

	link("60", `{"link":"`+spSmall+`"}`)
	if got := related(); got != "60" {
		t.Fatalf("related = %s, want the artist linked by hand", got)
	}

	link("60", `{"link":"`+spKermin+`"}`)
	if got := related(); got != "80" {
		t.Fatalf("related = %s, want the artist found again once 60 is someone else", got)
	}

	link("80", `{"link":""}`)
	if got := related(); got != "" {
		t.Fatalf("related = %s, want nobody: 80 was unlinked by hand", got)
	}

	call(t, f.router, "DELETE", "/api/discover/artists/80/spotify", f.token, "", http.StatusOK)
	if got := related(); got != "80" {
		t.Fatalf("related = %s after going back to automatic", got)
	}
}

func (f *spotifyFixture) topOnPage(t *testing.T, id string) string {
	t.Helper()
	var page struct{ Top []deezer.Track }
	json.Unmarshal(call(t, f.router, "GET", "/api/discover/artists/"+id, f.token, "", http.StatusOK), &page)
	var ids []string
	for _, tr := range page.Top {
		ids = append(ids, tr.ID)
	}
	return strings.Join(ids, " ")
}

func TestSpotify_TopTracks(t *testing.T) {
	f := newSpotifyTestServer(t)
	ctx := context.Background()
	if err := f.srv.refreshSpotify(ctx, "50", "Test Band"); err != nil {
		t.Fatal(err)
	}
	if got := f.topOnPage(t, "50"); got != "1 2 3" {
		t.Fatalf("before the tracks are found on Deezer: %s", got)
	}
	if full := f.srv.topTracksBatch(ctx, ""); full {
		t.Fatal("a short batch is not full")
	}
	if got := f.topOnPage(t, "50"); got != "1 30 2 3" {
		t.Fatalf("top = %s, want Spotify's tracks first and Deezer's after them", got)
	}
	var page struct{ Top []deezer.Track }
	json.Unmarshal(call(t, f.router, "GET", "/api/discover/artists/50", f.token, "", http.StatusOK), &page)
	if page.Top[0].Plays != 1000 || page.Top[1].Plays != 999 || page.Top[2].Plays != 0 {
		t.Fatalf("plays on the artist page: %d %d %d", page.Top[0].Plays, page.Top[1].Plays, page.Top[2].Plays)
	}
	f.db.Exec(`INSERT INTO spotify_albums (deezer_id, spotify_id, matched_by, plays, stats_at) VALUES ('20', '9AlbumOfTwoAlbumOfTwo9', 'upc', '{"2": 321}', now())`)
	json.Unmarshal(call(t, f.router, "GET", "/api/discover/artists/50", f.token, "", http.StatusOK), &page)
	if page.Top[2].ID != "2" || page.Top[2].Plays != 321 {
		t.Fatalf("a popular song outside Spotify's top took no plays from its album: %+v", page.Top[2])
	}
	var missing int
	f.db.QueryRow(`SELECT count(*) FROM spotify_tracks WHERE deezer_id IS NULL`).Scan(&missing)
	if missing != 2 {
		t.Errorf("%d tracks remembered as missing on Deezer, want 2", missing)
	}

	asked := f.sp.metadata.Load()
	f.srv.topTracksBatch(ctx, "")
	f.db.Exec(`UPDATE spotify_tracks SET checked_at = now() - interval '31 days'`)
	f.srv.topTracksBatch(ctx, "")
	if got := f.sp.metadata.Load() - asked; got != 1 {
		t.Errorf("%d ISRC lookups on recheck, want 1: only the track without a known ISRC", got)
	}

	f.srv.Spotify = nil
	if got := f.topOnPage(t, "50"); got != "1 2 3" {
		t.Fatalf("top with Spotify off: %s", got)
	}
}

func TestSpotify_TopTracksShowARecordingOnce(t *testing.T) {
	f := newSpotifyTestServer(t)
	ctx := context.Background()
	if err := f.srv.refreshSpotify(ctx, "50", "Test Band"); err != nil {
		t.Fatal(err)
	}
	f.srv.topTracksBatch(ctx, "")
	if _, err := f.db.Exec(`INSERT INTO plays (user_id, deezer_id, meta, context_kind, context_id)
		SELECT id, '41', '{"id":"41","title":"A (Album Version)","isrc":"USRC10000001","artist_id":"50","artist":"Test Band"}', 'album', '9' FROM users LIMIT 1`); err != nil {
		t.Fatal(err)
	}
	if got := f.topOnPage(t, "50"); got != "41 30 2 3" {
		t.Fatalf("top = %s, want the played copy of the first song and not Spotify's or Deezer's", got)
	}
	var page struct{ Top []deezer.Track }
	json.Unmarshal(call(t, f.router, "GET", "/api/discover/artists/50", f.token, "", http.StatusOK), &page)
	if page.Top[0].Plays != 1000 {
		t.Errorf("the played copy shows %d plays, want the recording's 1000", page.Top[0].Plays)
	}
}

func TestPopularTracks_OneRowPerRecording(t *testing.T) {
	song := deezer.Track{ID: "1", Title: "Song", DurationMs: 200000, ISRC: "USRC10000001"}
	for _, c := range []struct {
		name  string
		other deezer.Track
		rows  int
	}{
		{"same ID", deezer.Track{ID: "1"}, 1},
		{"same ISRC", deezer.Track{ID: "2", Title: "Song (Album Version)", ISRC: "USRC10000001"}, 1},
		{"same title and length", deezer.Track{ID: "2", Title: "SONG", DurationMs: 201000}, 1},
		{"another length", deezer.Track{ID: "2", Title: "Song", DurationMs: 260000}, 2},
		{"another version", deezer.Track{ID: "2", Title: "Song (Live)", DurationMs: 200000}, 2},
		{"unknown length", deezer.Track{ID: "2", Title: "Song"}, 2},
	} {
		if got := popularTracks([]deezer.Track{song}, []deezer.Track{c.other}); len(got) != c.rows || got[0].ID != "1" {
			t.Errorf("%s: %+v, want %d rows", c.name, got, c.rows)
		}
	}
	if got := popularTracks([]deezer.Track{song, {ID: "2", Title: "Song", DurationMs: 200000}}); len(got) != 1 {
		t.Errorf("both copies played: %+v", got)
	}
}

func TestSpotify_FailingItemsDoNotHoldUpTheRest(t *testing.T) {
	f := newSpotifyTestServer(t)
	ctx := context.Background()
	f.db.Exec(`INSERT INTO spotify_artists (deezer_id, spotify_id, matched_by, stats_at, top) VALUES ('50', $1, 'isrc', now(), $2)`, spBand,
		`[{"id":"0000000000000000000009"},{"id":"0000000000000000000001"},{"id":"0000000000000000000002"},{"id":"0000000000000000000004"}]`)
	f.srv.topTracksBatch(ctx, "")
	var songs int
	f.db.QueryRow(`SELECT count(*) FROM spotify_tracks`).Scan(&songs)
	if songs != 3 {
		t.Errorf("%d songs resolved next to one that always fails, want 3", songs)
	}

	for _, album := range []string{"300", "310", "999"} {
		if _, err := f.db.Exec(`INSERT INTO plays (user_id, deezer_id, meta, context_kind, context_id)
			SELECT id, '1', jsonb_build_object('album_id', $1::text), 'album', '9' FROM users LIMIT 1`, album); err != nil {
			t.Fatal(err)
		}
	}
	f.srv.spotifyAlbumBatch(ctx)
	var albums int
	f.db.QueryRow(`SELECT count(*) FROM spotify_albums WHERE plays <> '{}'`).Scan(&albums)
	if albums != 2 {
		t.Errorf("%d albums loaded next to one that always fails, want 2", albums)
	}
}

func TestWorkThrough(t *testing.T) {
	for _, c := range []struct {
		name  string
		fails map[int]error
		asked int
		done  bool
	}{
		{"nothing fails", nil, 6, true},
		{"failures apart are skipped", map[int]error{1: io.EOF, 2: io.EOF, 4: io.EOF, 5: io.EOF}, 6, true},
		{"three in a row are an outage", map[int]error{2: io.EOF, 3: io.EOF, 4: io.EOF}, 4, false},
		{"a rate limit stops at once", map[int]error{2: &spotify.StatusError{Code: http.StatusTooManyRequests}}, 2, false},
	} {
		asked := 0
		done := workThrough(context.Background(), "test", []int{1, 2, 3, 4, 5, 6}, func(_ context.Context, n int) error {
			asked++
			return c.fails[n]
		})
		if asked != c.asked || done != c.done {
			t.Errorf("%s: asked %d, done %v; want %d, %v", c.name, asked, done, c.asked, c.done)
		}
	}
}

func (f *spotifyFixture) albumPage(t *testing.T, id string) (deezer.Album, map[string]int64) {
	t.Helper()
	var page struct {
		Album  deezer.Album
		Tracks []deezer.Track
	}
	json.Unmarshal(call(t, f.router, "GET", "/api/discover/albums/"+id, f.token, "", http.StatusOK), &page)
	plays := map[string]int64{}
	for _, tr := range page.Tracks {
		if tr.Plays > 0 {
			plays[tr.ID] = tr.Plays
		}
	}
	return page.Album, plays
}

func TestSpotify_AlbumPlays(t *testing.T) {
	f := newSpotifyTestServer(t)
	f.albumPage(t, "300")
	album, plays := f.albumPage(t, "300")
	if fmt.Sprint(plays) != "map[301:500 302:900]" || fmt.Sprint(album.Copyright) != "[© 2021 Label]" || album.Label != "АГОНИЯ" {
		t.Fatalf("by UPC: plays %v, copyright %v, label %q", plays, album.Copyright, album.Label)
	}

	var live albumSpotifyReply
	json.Unmarshal(call(t, f.router, "GET", "/api/discover/albums/300/spotify", f.token, "", http.StatusOK), &live)
	if live.Pending || live.Label != "АГОНИЯ" || fmt.Sprint(live.Plays) != "map[301:500 302:900]" || fmt.Sprint(live.Copyright) != "[© 2021 Label]" {
		t.Fatalf("live album data = %+v", live)
	}
	f.srv.spotifyLoading.Store(albumLoadingKey+"300", true)
	json.Unmarshal(call(t, f.router, "GET", "/api/discover/albums/300/spotify", f.token, "", http.StatusOK), &live)
	f.srv.spotifyLoading.Delete(albumLoadingKey + "300")
	if !live.Pending {
		t.Fatal("a load in progress is not reported")
	}

	f.albumPage(t, "310")
	if _, plays := f.albumPage(t, "310"); fmt.Sprint(plays) != "map[311:42]" {
		t.Fatalf("by ISRC: plays %v", plays)
	}

	f.albumPage(t, "320")
	lookups := f.sp.albumLookups.Load()
	if album, plays := f.albumPage(t, "320"); len(plays) != 0 || album.Copyright != nil || f.sp.albumLookups.Load() != lookups {
		t.Fatalf("an album missing on Spotify: %v %v", plays, album.Copyright)
	}
	var missed int
	f.db.QueryRow(`SELECT count(*) FROM spotify_albums WHERE deezer_id = '320' AND spotify_id IS NULL`).Scan(&missed)
	if missed != 1 {
		t.Error("a miss was not remembered")
	}

	searches := f.sp.albumSearches.Load()
	f.albumPage(t, "300")
	if f.sp.albumSearches.Load() != searches {
		t.Error("a fresh album was looked up again")
	}

	f.srv.Spotify = nil
	if album, plays := f.albumPage(t, "300"); len(plays) != 0 || album.Copyright != nil || album.Label != "AGONIYa" {
		t.Fatalf("Spotify off: %v %v %q", plays, album.Copyright, album.Label)
	}
}

func TestSpotify_AlbumsCachedWithoutUPCAreAskedForAgain(t *testing.T) {
	f := newSpotifyTestServer(t)
	migration, err := os.ReadFile("../../migrations/0066_albums_without_upc.sql")
	if err != nil {
		t.Fatal(err)
	}
	clean := func() { f.db.Exec(`TRUNCATE deezer_cache`) }
	clean()
	t.Cleanup(clean)
	if _, err := f.db.Exec(`INSERT INTO deezer_cache (key, data, expires_at)
		SELECT key, data::jsonb, now() + interval '1 day' FROM (VALUES ('album:1', '{"id":"1"}'), ('album:2', '{"id":"2","upc":"5057827808383"}'),
			('api:albums:1', '[]'), ('track:1', '{"id":"1"}')) x(key, data)`); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.Exec(`INSERT INTO spotify_albums (deezer_id, spotify_id, matched_by) VALUES ('1', NULL, ''), ('2', $1, 'upc'), ('3', NULL, 'manual')`, spAlbum); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.Exec(string(migration)); err != nil {
		t.Fatal(err)
	}
	cached := mustIDs(f.db, `SELECT key FROM deezer_cache ORDER BY key`)
	matched := mustIDs(f.db, `SELECT deezer_id FROM spotify_albums ORDER BY deezer_id`)
	if got := strings.Join(cached, " ") + " | " + strings.Join(matched, " "); got != "album:2 api:albums:1 track:1 | 2 3" {
		t.Errorf("left: %s", got)
	}
}

func TestSpotify_NewReleaseIsLookedForAgainTheNextDay(t *testing.T) {
	f := newSpotifyTestServer(t)
	for id, again := range map[string]bool{"360": true, "320": false} {
		if err := f.srv.refreshSpotifyAlbum(context.Background(), id); err != nil {
			t.Fatal(err)
		}
		row, err := f.srv.spotifyAlbumOf(id)
		if err != nil || !row.known() || row.spotifyID != "" {
			t.Fatalf("%s: %+v, %v", id, row, err)
		}
		if row.stale(time.Now().Add(23*time.Hour)) || row.stale(time.Now().Add(25*time.Hour)) != again {
			t.Errorf("%s: looked for again the next day: %t, want %t", id, !again, again)
		}
	}
}

func TestSpotify_AlbumDeletedFromDeezerKeepsItsNumbers(t *testing.T) {
	f := newSpotifyTestServer(t)
	if _, err := f.db.Exec(`INSERT INTO plays (user_id, deezer_id, meta, context_kind, context_id)
		SELECT id, '1', '{"album_id":"130"}', 'album', '130' FROM users LIMIT 1`); err != nil {
		t.Fatal(err)
	}
	state := func() (s string) {
		f.srv.spotifyAlbumBatch(context.Background())
		f.db.QueryRow(`SELECT concat_ws(' ', COALESCE(spotify_id, 'missing'), label, plays, stats_at > now() - interval '1 hour') FROM spotify_albums WHERE deezer_id = '130'`).Scan(&s)
		return s
	}
	if got := state(); got != "missing  {}" {
		t.Errorf("never linked: %q", got)
	}
	f.db.Exec(`UPDATE spotify_albums SET spotify_id = $1, matched_by = 'upc', label = 'Kept', plays = '{"1":5}', stats_at = now() - interval '2 days'`, spAlbum)
	if got, want := state(), spAlbum+` Kept {"1": 5} t`; got != want {
		t.Errorf("linked before: %q, want %q", got, want)
	}
}

func TestSpotify_ReissuedSongShowsThePlaysOfTheNewOne(t *testing.T) {
	f := newSpotifyTestServer(t)
	f.db.Exec(`TRUNCATE track_checks`)
	t.Cleanup(func() { f.db.Exec(`TRUNCATE track_checks`) })
	f.db.Exec(`INSERT INTO spotify_albums (deezer_id, spotify_id, matched_by, plays, stats_at) VALUES ('310', $1, 'isrc', '{"311":42}', now())`, spAlbum2)
	f.db.Exec(`INSERT INTO track_checks (deezer_id, album_id, successor_id, successor) VALUES ('900', '899', '311', '{"id":"311","album_id":"310"}')`)
	tracks := []deezer.Track{{ID: "900", AlbumID: "899"}, {ID: "901", AlbumID: "310"}}
	f.srv.followReissues(tracks)
	f.srv.playsFromAlbums(tracks, func(deezer.Track) bool { return true }, false)
	if tracks[0].Plays != 42 || tracks[1].Plays != 0 {
		t.Errorf("plays %d and %d, want 42 for the reissued song only", tracks[0].Plays, tracks[1].Plays)
	}
}

func TestSpotify_AppsQueueNoAlbumLookups(t *testing.T) {
	f := newSpotifyTestServer(t)
	c := newSubClient(t, f.router, f.token)
	lookups := func() (n int) {
		f.db.QueryRow(`SELECT count(*) FROM spotify_albums`).Scan(&n)
		return n + int(f.sp.albumSearches.Load()+f.sp.albumLookups.Load())
	}
	for _, id := range []string{"al300", "al310", "al320"} {
		c.get("getAlbum", url.Values{"id": {id}})
	}
	if n := lookups(); n != 0 {
		t.Errorf("an app opened three albums and caused %d Spotify lookups", n)
	}
	borrowed := []deezer.Track{{ID: "311", AlbumID: "310"}}
	f.srv.addAlbumPlays("300", spotifyAlbumRow{}, borrowed, false)
	if n := lookups(); n != 0 {
		t.Errorf("a song from another release caused %d Spotify lookups for an app", n)
	}
	f.srv.addAlbumPlays("300", spotifyAlbumRow{}, borrowed, true)
	if lookups() == 0 {
		t.Error("the site must still load the numbers of borrowed songs")
	}
	before := lookups()
	if f.albumPage(t, "300"); lookups() == before {
		t.Error("the site must still load the numbers of an album")
	}
}

func TestSpotify_FailedQueryForgetsNothing(t *testing.T) {
	f := newSpotifyTestServer(t)
	f.albumPage(t, "300")
	f.db.Exec(`UPDATE spotify_albums SET stats_at = now() - interval '2 days'`)
	f.sp.failing.Store(true)
	if err := f.srv.refreshSpotifyAlbum(context.Background(), "300"); err == nil {
		t.Error("a failed refresh reported no error")
	}
	if album, plays := f.albumPage(t, "300"); fmt.Sprint(plays) != "map[301:500 302:900]" || album.Label != "АГОНИЯ" {
		t.Errorf("a failed query cost the album its data: %v %q", plays, album.Label)
	}
	f.albumPage(t, "310")
	call(t, f.router, "GET", "/api/discover/tracks/1/credits", f.token, "", http.StatusBadGateway)
	var saved int
	f.db.QueryRow(`SELECT (SELECT count(*) FROM spotify_albums WHERE deezer_id = '310') + (SELECT count(*) FROM spotify_credits)`).Scan(&saved)
	if saved != 0 {
		t.Errorf("%d failures were saved as misses", saved)
	}
}

func TestSpotify_DeezerOutageIsNotAMissingAlbum(t *testing.T) {
	f := newSpotifyTestServer(t)
	ctx := context.Background()
	if err := f.srv.refreshSpotifyAlbum(ctx, "340"); err == nil {
		t.Error("no error from an album whose songs Deezer did not answer about")
	}
	var saved int
	f.db.QueryRow(`SELECT count(*) FROM spotify_albums`).Scan(&saved)
	if saved != 0 {
		t.Error("a Deezer outage was saved as an album missing on Spotify")
	}

	var artistID, albumID string
	f.db.QueryRow(`INSERT INTO artists (name, deezer_id) VALUES ('Test Band', '50') RETURNING id`).Scan(&artistID)
	if err := f.db.QueryRow(`INSERT INTO albums (artist_id, title, deezer_id, tracklist, tracklist_from)
		VALUES ($1, 'Second Album', '350', '{k7,351,352}', '{351,352}') RETURNING id`, artistID).Scan(&albumID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.Exec(`INSERT INTO tracks (deezer_id, album_id, title, duration_ms, track_no, disc_no, storage_key, isrc, edited)
		VALUES ('k7', $1, 'Uploaded', 60000, 1, 1, 'uploads/k7.m4a', '', true)`, albumID); err != nil {
		t.Fatal(err)
	}
	f.albumPage(t, "350")
	if _, plays := f.albumPage(t, "350"); fmt.Sprint(plays) != "map[352:42]" {
		t.Errorf("plays = %v, want the album found by its third song: the first is an upload, the second is gone from Deezer", plays)
	}
}

func TestSpotify_TrackCredits(t *testing.T) {
	f := newSpotifyTestServer(t)
	f.db.Exec(`INSERT INTO spotify_tracks (spotify_id, isrc, deezer_id, meta) VALUES ('5TrackTrackTrackTrack5', 'USRC10000001', '1', '{}')`)
	f.db.Exec(`INSERT INTO spotify_artists (deezer_id, spotify_id, matched_by) VALUES ('50', $1, 'isrc')`, spBand)
	f.db.Exec(`INSERT INTO spotify_deezer (spotify_id, deezer_id, deezer_name) VALUES ($1, '70', 'Guest')`, spGuest)
	credits := func(id string) creditsReply {
		t.Helper()
		var c creditsReply
		json.Unmarshal(call(t, f.router, "GET", "/api/discover/tracks/"+id+"/credits", f.token, "", http.StatusOK), &c)
		return c
	}

	c := credits("1")
	var got []string
	for _, p := range c.People {
		got = append(got, p.Name+"/"+p.Role+"/"+p.Group+"/"+p.DeezerID)
	}
	want := "Test Band/Main Artist/Artist/50, Guest/Composer/Composition & Lyrics/70, Nobody/Producer/Production & Engineering/, GUEST STAR/Main Artist/Artist/77"
	if strings.Join(got, ", ") != want || fmt.Sprint(c.Sources) != "[Label]" {
		t.Fatalf("credits = %s %v\nwant      %s", strings.Join(got, ", "), c.Sources, want)
	}
	asked := f.sp.credits.Load()
	credits("1")
	if f.sp.credits.Load() != asked {
		t.Error("cached credits were fetched again")
	}

	if c := credits("311"); len(c.People) != 0 || len(c.Sources) != 0 {
		t.Fatalf("a track Spotify has no credits for: %+v", c)
	}
	var spotifyID string
	f.db.QueryRow(`SELECT spotify_id FROM spotify_credits WHERE deezer_id = '311'`).Scan(&spotifyID)
	if spotifyID != "6OnlyOnlyOnlyOnlyOnly6" {
		t.Errorf("track found by ISRC = %q", spotifyID)
	}

	f.srv.Spotify = nil
	f.db.Exec(`DELETE FROM spotify_credits`)
	if c := credits("1"); len(c.People) != 0 {
		t.Fatalf("credits with Spotify off: %+v", c)
	}
}

func TestSpotify_CreditsOfADeletedSong(t *testing.T) {
	f := newSpotifyTestServer(t)
	call(t, f.router, "GET", "/api/discover/tracks/351/credits", f.token, "", http.StatusNotFound)
	if _, err := f.db.Exec(`INSERT INTO liked_tracks (user_id, deezer_id, meta)
		SELECT id, '351', '{"title":"Deleted","artist":"Test Band","artist_id":"50","isrc":"USRC10000030"}' FROM users LIMIT 1`); err != nil {
		t.Fatal(err)
	}
	call(t, f.router, "GET", "/api/discover/tracks/351/credits", f.token, "", http.StatusOK)
	var spotifyID string
	f.db.QueryRow(`SELECT spotify_id FROM spotify_credits WHERE deezer_id = '351'`).Scan(&spotifyID)
	if spotifyID != "6OnlyOnlyOnlyOnlyOnly6" {
		t.Errorf("the song on Spotify = %q", spotifyID)
	}
}

func TestSpotify_MissingCreditsAreAskedForAgain(t *testing.T) {
	f := newSpotifyTestServer(t)
	f.db.Exec(`INSERT INTO spotify_tracks (spotify_id, isrc, deezer_id, meta) VALUES ('5TrackTrackTrackTrack5', 'USRC10000001', '1', '{}')`)
	for id, want := range map[string]int32{"1": 0, "311": 1} {
		path := "/api/discover/tracks/" + id + "/credits"
		call(t, f.router, "GET", path, f.token, "", http.StatusOK)
		f.db.Exec(`UPDATE spotify_credits SET checked_at = now() - interval '2 days'`)
		before := f.sp.credits.Load()
		call(t, f.router, "GET", path, f.token, "", http.StatusOK)
		if asked := f.sp.credits.Load() - before; asked != want {
			t.Errorf("song %s: asked %d times two days later, want %d", id, asked, want)
		}
	}
}

func TestSpotify_CreditsLeadToTheArtistOfTheSong(t *testing.T) {
	f := newSpotifyTestServer(t)
	f.db.Exec(`INSERT INTO spotify_artists (deezer_id, spotify_id, matched_by) VALUES ('40', $1, 'isrc'), ('50', $1, 'manual')`, spBand)
	f.db.Exec(`INSERT INTO spotify_deezer (spotify_id, deezer_id, deezer_name) VALUES ($1, '30', 'Test Band')`, spBand)
	if got := f.srv.deezerArtistsOf([]string{spBand})[spBand]; got != "50" {
		t.Errorf("two profiles of one artist: %s, want the one linked by hand", got)
	}
	credits := &spotify.Credits{People: []spotify.Credit{{Name: "Test Band", Artist: spBand}}}
	reply := f.srv.linkCredits(credits, []deezer.ArtistRef{{ID: "77", Name: "TEST BAND"}})
	if reply.People[0].DeezerID != "77" {
		t.Errorf("credits lead to %s, want the profile the song is on", reply.People[0].DeezerID)
	}
}

func TestSpotify_AlbumPlaysFollowTheShownTracklist(t *testing.T) {
	f := newSpotifyTestServer(t)
	var artistID string
	f.db.QueryRow(`INSERT INTO artists (name, deezer_id) VALUES ('Test Band', '50') RETURNING id`).Scan(&artistID)
	if _, err := f.db.Exec(`INSERT INTO albums (artist_id, title, deezer_id, tracklist, tracklist_from) VALUES ($1, 'Fixed', '330', '{332}', '{331}')`, artistID); err != nil {
		t.Fatal(err)
	}
	f.albumPage(t, "330")
	if _, plays := f.albumPage(t, "330"); fmt.Sprint(plays) != "map[332:77]" {
		t.Fatalf("plays = %v, want the same song on this album's Spotify tracklist while its own album has none", plays)
	}
	f.db.Exec(`INSERT INTO spotify_albums (deezer_id, spotify_id, matched_by, plays, stats_at) VALUES ('339', '9FirstFirstFirstFirst9', 'upc', '{"332": 555}', now())`)
	if _, plays := f.albumPage(t, "330"); fmt.Sprint(plays) != "map[332:555]" {
		t.Fatalf("plays = %v, want the swapped-in song's plays from its own album", plays)
	}
	var live albumSpotifyReply
	json.Unmarshal(call(t, f.router, "GET", "/api/discover/albums/330/spotify", f.token, "", http.StatusOK), &live)
	if live.Pending || fmt.Sprint(live.Plays) != "map[332:555]" {
		t.Fatalf("plays = %v once the album has loaded, want the same as on the page", live.Plays)
	}
}

func TestSpotify_BorrowedPlaysAreRetriedAfterABrokenLoad(t *testing.T) {
	f := newSpotifyTestServer(t)
	var artistID string
	f.db.QueryRow(`INSERT INTO artists (name, deezer_id) VALUES ('Test Band', '50') RETURNING id`).Scan(&artistID)
	if _, err := f.db.Exec(`INSERT INTO albums (artist_id, title, deezer_id, tracklist, tracklist_from) VALUES ($1, 'Fixed', '330', '{311}', '{331}')`, artistID); err != nil {
		t.Fatal(err)
	}
	f.db.Exec(`INSERT INTO spotify_albums (deezer_id, spotify_id, matched_by) VALUES ('310', $1, 'isrc')`, spAlbum2)
	f.albumPage(t, "330")
	if _, plays := f.albumPage(t, "330"); fmt.Sprint(plays) != "map[311:42]" {
		t.Fatalf("plays = %v, want the song's album loaded again after its first load broke off", plays)
	}
}

func TestSpotify_RemovedSongDoesNotShiftTheRest(t *testing.T) {
	f := newSpotifyTestServer(t)
	f.db.Exec(`INSERT INTO spotify_albums (deezer_id, spotify_id, matched_by) VALUES ('340', $1, 'upc')`, spFour)
	f.albumPage(t, "340")
	if _, plays := f.albumPage(t, "340"); fmt.Sprint(plays) != "map[341:1000 342:2000 343:3000 344:4000]" {
		t.Fatalf("untouched tracklist: %v", plays)
	}
	var artistID string
	f.db.QueryRow(`INSERT INTO artists (name, deezer_id) VALUES ('Test Band', '50') RETURNING id`).Scan(&artistID)
	if _, err := f.db.Exec(`INSERT INTO albums (artist_id, title, deezer_id, tracklist, tracklist_from) VALUES ($1, 'Four Songs', '340', '{341,343,344}', '{341,342,343,344}')`, artistID); err != nil {
		t.Fatal(err)
	}
	f.db.Exec(`UPDATE spotify_albums SET stats_at = now() - interval '2 days'`)
	f.albumPage(t, "340")
	if _, plays := f.albumPage(t, "340"); fmt.Sprint(plays) != "map[341:1000 343:3000 344:4000]" {
		t.Fatalf("plays = %v, want every song to keep its own after the second one was removed", plays)
	}
	var onSpotify string
	f.db.QueryRow(`SELECT tracks->>'343' FROM spotify_albums WHERE deezer_id = '340'`).Scan(&onSpotify)
	if onSpotify != "3ThreeThreeThreeThreeT" {
		t.Fatalf("credits of the third song would come from %q", onSpotify)
	}
}

func TestSpotify_OwnReleaseTakesPlaysFromCatalogAlbums(t *testing.T) {
	f := newSpotifyTestServer(t)
	own := seedOwnRelease(t, f.db, "", false)
	if _, err := f.db.Exec(`UPDATE albums SET tracklist = $1 WHERE deezer_id = $2`, "{332,"+own.tracks[0]+"}", own.album); err != nil {
		t.Fatal(err)
	}
	f.db.Exec(`INSERT INTO spotify_albums (deezer_id, spotify_id, matched_by, plays, stats_at) VALUES ('339', '9FirstFirstFirstFirst9', 'upc', '{"332": 555}', now())`)
	if _, plays := f.albumPage(t, own.album); fmt.Sprint(plays) != "map[332:555]" {
		t.Fatalf("plays = %v, want the catalog song's plays from its own album", plays)
	}
}

func TestSpotify_AlbumLinkByHand(t *testing.T) {
	f := newSpotifyTestServer(t)
	link := func(method, body string, want int) spotifyLink {
		t.Helper()
		var out spotifyLink
		json.Unmarshal(call(t, f.router, method, "/api/discover/albums/320/spotify-link", f.token, body, want), &out)
		return out
	}
	f.albumPage(t, "320")
	if l := link("GET", "", http.StatusOK); l.SpotifyID != "" || !l.Checked {
		t.Fatalf("before: %+v", l)
	}
	link("PUT", `{"link":"https://open.spotify.com/artist/`+spBand+`"}`, http.StatusBadRequest)
	link("PUT", `{"link":"https://open.spotify.com/album/0000000000000000000000"}`, http.StatusBadRequest)

	l := link("PUT", `{"link":"https://open.spotify.com/intl-de/album/`+spAlbum2+`?si=x"}`, http.StatusOK)
	if l.SpotifyID != spAlbum2 || l.MatchedBy != spotifyByHand {
		t.Fatalf("linked: %+v", l)
	}
	if _, plays := f.albumPage(t, "320"); fmt.Sprint(plays) != "map[321:42]" {
		t.Fatalf("plays from the linked album = %v", plays)
	}
	if id, err := f.srv.knownSpotifyTrack("321"); err != nil || id != "4OnlyOnlyOnlyOnlyOnly4" {
		t.Fatalf("song on Spotify through the linked album = %q, %v", id, err)
	}

	f.db.Exec(`UPDATE spotify_albums SET stats_at = now() - interval '2 days'`)
	searches := f.sp.albumSearches.Load()
	f.srv.refreshSpotifyAlbum(context.Background(), "320")
	if l := link("GET", "", http.StatusOK); l.SpotifyID != spAlbum2 || f.sp.albumSearches.Load() != searches {
		t.Fatalf("the daily refresh searched again or dropped the link: %+v", l)
	}

	if l := link("PUT", `{"link":""}`, http.StatusOK); l.SpotifyID != "" || l.MatchedBy != spotifyByHand {
		t.Fatalf("unlinked: %+v", l)
	}
	lookups := f.sp.albumLookups.Load()
	if _, plays := f.albumPage(t, "320"); len(plays) != 0 || f.sp.albumLookups.Load() != lookups {
		t.Fatalf("an album unlinked by hand: plays %v, looked up again: %v", plays, f.sp.albumLookups.Load() != lookups)
	}

	if l := link("DELETE", "", http.StatusOK); l.MatchedBy == spotifyByHand {
		t.Fatalf("after reset: %+v", l)
	}
}

func TestSpotify_CreditsFollowTheAlbumLink(t *testing.T) {
	f := newSpotifyTestServer(t)
	link := func(body string) {
		t.Helper()
		call(t, f.router, "PUT", "/api/discover/albums/320/spotify-link", f.token, body, http.StatusOK)
	}
	sources := func() string {
		t.Helper()
		var c creditsReply
		json.Unmarshal(call(t, f.router, "GET", "/api/discover/tracks/321/credits", f.token, "", http.StatusOK), &c)
		return fmt.Sprint(c.Sources)
	}
	f.db.Exec(`INSERT INTO spotify_credits (deezer_id, credits) VALUES ('321', '{"sources":["Wrong"],"people":[]}')`)
	if got := sources(); got != "[Wrong]" {
		t.Fatalf("saved credits = %s", got)
	}

	byHand := `{"link":"https://open.spotify.com/album/` + spAlbum2 + `"}`
	link(byHand)
	if got := sources(); got != "[Second Label]" {
		t.Fatalf("after linking the right album: %s", got)
	}
	asked := f.sp.credits.Load()
	if got := sources(); got != "[Second Label]" || f.sp.credits.Load() != asked {
		t.Fatalf("credits of the linked album were not kept: %s", got)
	}

	link(`{"link":""}`)
	if got := sources(); got != "[]" {
		t.Fatalf("after unlinking the album the song still has its credits: %s", got)
	}

	f.db.Exec(`INSERT INTO spotify_tracks (spotify_id, isrc, deezer_id, meta) VALUES ('5TrackTrackTrackTrack5', 'USRC10000031', '321', '{}')`)
	if got := sources(); got != "[Label]" {
		t.Fatalf("once the song is found in an artist's top: %s", got)
	}
	link(byHand)
	if got := sources(); got != "[Second Label]" {
		t.Fatalf("a link set by hand lost to the artist's top: %s", got)
	}
}
