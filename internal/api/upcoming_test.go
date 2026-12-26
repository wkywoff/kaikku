package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"kaikku/internal/deezer"
)

const soonCover = "https://i.scdn.co/image/ab67616d0000b273fa54f144aaaa31359fca2e1e"

func (f *spotifyFixture) announce(releaseAt time.Time) {
	f.sp.announced = fmt.Sprintf(`{"__typename":"PreRelease","uri":"spotify:prerelease:%s","releaseDate":{"isoString":%q},
		"preReleaseContent":{"uri":"spotify:album:%s","name":"Big Album","type":"ALBUM","coverArt":{"sources":[{"url":%q}]}}}`,
		spSoonPre, releaseAt.UTC().Format(time.RFC3339), spSoonAlb, soonCover)
	song := func(name string, ms int, artists ...string) string {
		var by []string
		for _, id := range artists {
			by = append(by, fmt.Sprintf(`{"data":{"uri":"spotify:artist:%s","profile":{"name":"On Spotify"}}}`, id))
		}
		return fmt.Sprintf(`{"name":%q,"duration":{"totalMilliseconds":%d},"contentRating":{"label":"EXPLICIT"},"artists":{"items":[%s]}}`, name, ms, strings.Join(by, ","))
	}
	f.sp.announcedSongs = "[" + strings.Join([]string{
		song("First Single", 151000, spSoon), song("New One", 180000, spSoon, spGuest, spSlava), song("Second Single", 200000, spSoon),
		song("Old Song", 240000, spSoon), song("Track 5", 0, spSoon),
	}, ",") + "]"
}

func (f *spotifyFixture) refreshSoon(t *testing.T) {
	t.Helper()
	f.db.Exec(`UPDATE spotify_artists SET stats_at = NULL WHERE deezer_id = '100'`)
	if err := f.srv.refreshSpotify(context.Background(), "100", "Soon Band"); err != nil {
		t.Fatal(err)
	}
}

func newUpcomingServer(t *testing.T, releaseAt time.Time) *spotifyFixture {
	t.Helper()
	f := newSpotifyTestServer(t)
	f.db.Exec(`INSERT INTO spotify_artists (deezer_id, spotify_id, matched_by) VALUES ('100', $1, 'isrc'), ('70', $2, 'isrc')`, spSoon, spGuest)
	f.announce(releaseAt)
	f.refreshSoon(t)
	return f
}

type upcomingReply struct {
	Upcoming *upcomingCard
	Artist   deezer.Artist
	Tracks   []deezer.Track
	AlbumID  string `json:"album_id"`
}

func (f *spotifyFixture) card(t *testing.T) *upcomingCard {
	t.Helper()
	var page upcomingReply
	json.Unmarshal(call(t, f.router, "GET", "/api/discover/artists/100", f.token, "", http.StatusOK), &page)
	return page.Upcoming
}

func (f *spotifyFixture) preview(t *testing.T) upcomingReply {
	t.Helper()
	var page upcomingReply
	json.Unmarshal(call(t, f.router, "GET", "/api/discover/artists/100/upcoming", f.token, "", http.StatusOK), &page)
	return page
}

func TestUpcoming_CardAndPreview(t *testing.T) {
	releaseAt := time.Now().Add(48 * time.Hour).Truncate(time.Second)
	f := newUpcomingServer(t, releaseAt)
	c := f.card(t)
	if c == nil || c.Title != "Big Album" || c.RecordType != "album" || c.CoverURL != soonCover || !c.ReleaseAt.Equal(releaseAt) {
		t.Fatalf("card = %+v", c)
	}

	p := f.preview(t)
	if p.Upcoming == nil || p.Upcoming.Label != "Big Label" || p.Upcoming.Day != "2027-01-22" || !slices.Equal(p.Upcoming.Copyright, []string{"© 2027 Label", "℗ 2027 Studio"}) || p.Artist.Name != "Soon Band" || len(p.Tracks) != 5 {
		t.Fatalf("preview = %+v", p)
	}
	var ids, places []string
	for _, tr := range p.Tracks {
		ids = append(ids, tr.ID)
		places = append(places, fmt.Sprintf("%d %s", tr.TrackNo, tr.Title))
	}
	if got := strings.Join(ids, ","); got != "101,,103,," {
		t.Errorf("songs already on Deezer = %q; another song with the same title must stay gray", got)
	}
	if got := strings.Join(places, ","); got != "1 First Single,2 New One,3 Second Single,4 Old Song,5 Track 5" {
		t.Errorf("tracklist = %s", got)
	}
	if tr := p.Tracks[2]; tr.AlbumID != "111" || tr.Album != "Second Single" {
		t.Errorf("a released single lost its own release: %+v", tr)
	}
	if got := fmt.Sprint(p.Tracks[1].Contributors); got != "[{100 Soon Band } {70 On Spotify } { On Spotify }]" {
		t.Errorf("artists of a song not out yet = %s", got)
	}

	if n := f.sp.upcLookups.Load(); n != 0 {
		t.Errorf("%d UPC lookups before the release", n)
	}
	call(t, f.router, "GET", "/api/discover/artists/50/upcoming", f.token, "", http.StatusNotFound)
	call(t, f.router, "GET", "/api/discover/artists/bad/upcoming", f.token, "", http.StatusBadRequest)
}

func TestUpcoming_OneSongIsNotListedTwice(t *testing.T) {
	f := newUpcomingServer(t, time.Now().Add(48*time.Hour))
	f.db.Exec(`UPDATE spotify_artists SET upcoming = jsonb_set(upcoming, '{tracks}', (upcoming->'tracks') || (upcoming->'tracks'->0) || (upcoming->'tracks'->2)) WHERE deezer_id = '100'`)
	var ids []string
	for _, tr := range f.preview(t).Tracks {
		ids = append(ids, tr.ID)
	}
	if got := strings.Join(ids, ","); got != "101,,103,,,," {
		t.Errorf("songs = %q, want each released song once", got)
	}
}

func TestUpcoming_GivesWayToTheReleaseOnDeezer(t *testing.T) {
	releaseAt := time.Now().Add(-3 * time.Hour)
	f := newUpcomingServer(t, releaseAt)
	album := func(id int, title string, date time.Time) string {
		return fmt.Sprintf(`,{"id":%d,"title":%q,"release_date":%q,"record_type":"album"}`, id, title, date.Format(time.DateOnly))
	}
	f.soonAlbums = album(120, "Big Album", releaseAt.AddDate(-2, 0, 0))
	if f.card(t) == nil {
		t.Fatal("an old release with the same title hid the announcement")
	}
	f.srv.cache = ttlCache{}
	f.soonAlbums += album(121, "Big Album (Deluxe)", releaseAt)
	if c := f.card(t); c != nil {
		t.Errorf("the card stayed next to the release: %+v", c)
	}
	if p := f.preview(t); p.AlbumID != "121" || p.Upcoming != nil {
		t.Errorf("preview = %+v", p)
	}
}

func TestUpcoming_DraftDoesNotReplaceTheAnnouncement(t *testing.T) {
	releaseAt := time.Now().Add(24 * time.Hour)
	f := newUpcomingServer(t, releaseAt)
	author := userIDOf(t, f.router, invitedUser(t, f.router, f.token, "early-bird"))
	if _, err := f.db.Exec(`INSERT INTO albums (deezer_id, title, released_at, record_type, edited, artist_ids, owner_id, draft)
		VALUES ('k900', 'Big Album', $1, 'album', true, '{100}', $2, true)`, releaseAt, author); err != nil {
		t.Fatal(err)
	}
	if f.card(t) == nil {
		t.Error("somebody's draft hid the announcement")
	}
	if p := f.preview(t); p.AlbumID != "" {
		t.Errorf("the preview sends people to the draft %s", p.AlbumID)
	}
	f.db.Exec(`UPDATE albums SET draft = false WHERE deezer_id = 'k900'`)
	if c := f.card(t); c != nil {
		t.Errorf("the card stayed next to the published release: %+v", c)
	}
}

func TestUpcoming_StaysUntilDeezerHasIt(t *testing.T) {
	f := newUpcomingServer(t, time.Now().Add(-time.Hour))
	f.sp.announced = ""
	f.refreshSoon(t)
	if f.card(t) == nil || len(f.preview(t).Tracks) != 5 {
		t.Error("the album came out, Deezer doesn't have it yet, and it is gone")
	}
	f.db.Exec(`UPDATE spotify_artists SET upcoming = jsonb_set(upcoming, '{release_at}', to_jsonb($1::text)) WHERE deezer_id = '100'`,
		time.Now().AddDate(0, 0, -31).Format(time.RFC3339))
	if c := f.card(t); c != nil {
		t.Errorf("still waiting for Deezer after a month: %+v", c)
	}
}

func TestUpcoming_Withdrawn(t *testing.T) {
	f := newUpcomingServer(t, time.Now().Add(48*time.Hour))
	f.sp.announced = ""
	f.refreshSoon(t)
	if c := f.card(t); c != nil {
		t.Errorf("an announcement taken back before the date stayed: %+v", c)
	}
}

func TestUpcoming_KeepsTheTracklistWhenItsQueryFails(t *testing.T) {
	f := newUpcomingServer(t, time.Now().Add(48*time.Hour))
	f.announce(time.Now().Add(72 * time.Hour))
	f.sp.announcedSongs = ""
	f.refreshSoon(t)
	if p := f.preview(t); len(p.Tracks) != 5 || time.Until(p.Upcoming.ReleaseAt) < 71*time.Hour {
		t.Errorf("preview = %+v", p)
	}
}

func TestUpcoming_LabelWhenTheAlbumQueryFails(t *testing.T) {
	releaseAt := time.Now().Add(48 * time.Hour)
	f := newUpcomingServer(t, releaseAt)
	f.sp.noSoonAlbum = true
	f.refreshSoon(t)
	if c := f.card(t); c == nil || c.Label != "Big Label" || c.Day != "2027-01-22" || len(c.Copyright) != 2 {
		t.Errorf("a failed query dropped the label known before: %+v", c)
	}
	f.db.Exec(`UPDATE spotify_artists SET upcoming = NULL WHERE deezer_id = '100'`)
	f.refreshSoon(t)
	if c := f.card(t); c == nil || c.Label != "" || !slices.Equal(c.Copyright, []string{"© 2027 Label"}) {
		t.Errorf("without the album, the announcement's own line is enough: %+v", c)
	}
}

func TestUpcoming_FoundByUPCBeforeTheArtistListHasIt(t *testing.T) {
	f := newUpcomingServer(t, time.Now().Add(-time.Hour))
	later := func() { f.srv.upcomingLooks.Delete("100") }
	look := func(what string, wantLookups int32) {
		t.Helper()
		if f.card(t) == nil {
			t.Errorf("%s: the card is gone", what)
		}
		if n := f.sp.upcLookups.Load(); n != wantLookups {
			t.Errorf("%s: %d UPC lookups, want %d", what, n, wantLookups)
		}
	}
	look("Spotify keeps the UPC closed", 1)
	look("opened again at once", 1)
	f.sp.soonUPC = "5099999999999"
	later()
	look("Deezer doesn't have it", 2)

	f.soonByUPC = true
	if p := f.preview(t); p.AlbumID != "" {
		t.Errorf("asked Deezer again within 10 minutes: %+v", p)
	}
	later()
	if p := f.preview(t); p.AlbumID != "130" {
		t.Errorf("preview = %+v, want the album on Deezer", p)
	}
	if n := f.sp.upcLookups.Load(); n != 2 {
		t.Errorf("%d UPC lookups: the UPC known before was asked for again", n)
	}
	f.refreshSoon(t)
	var page struct {
		Upcoming *upcomingCard
		Albums   []deezer.Album
	}
	json.Unmarshal(call(t, f.router, "GET", "/api/discover/artists/100", f.token, "", http.StatusOK), &page)
	if page.Upcoming != nil || !slices.ContainsFunc(page.Albums, func(a deezer.Album) bool { return a.ID == "130" }) {
		t.Errorf("card %+v, albums %+v; want the album in the discography instead of the card", page.Upcoming, page.Albums)
	}
}
