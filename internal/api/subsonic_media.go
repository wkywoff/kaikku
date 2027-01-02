package api

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"log"
	"net/http"
	"net/url"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"kaikku/internal/deezer"
	"kaikku/internal/lyrics"
	"kaikku/internal/media"
)

func init() {
	subsonicRoute("stream", subsonicStream)
	subsonicRoute("download", subsonicStream)
	subsonicRoute("getCoverArt", subsonicCoverArt)
	subsonicEdit("scrobble", subsonicScrobble)
	subsonicRoute("getLyricsBySongId", subsonicLyricsBySongID)
	subsonicRoute("getLyrics", subsonicLyrics)
}

func subsonicStream(c *subCtx) error {
	id, err := c.catalogParam("id", subTrack)
	if err != nil {
		return err
	}
	var link struct {
		URL string `json:"url"`
	}
	if err := c.call(c.s.handleDeezerStreamURL, "GET", "/", map[string]string{"id": id}, nil, &link); err != nil {
		return err
	}
	if link.URL == "" {
		return subFail(subErrGeneric, "no audio")
	}
	http.Redirect(c.w, c.r, c.s.appLink(link.URL), http.StatusFound)
	return nil
}

const appFileLinkTTL = 24 * time.Hour

func (s *Server) appLink(link string) string {
	path, _, _ := strings.Cut(link, "?")
	if !strings.HasPrefix(path, "/media/") {
		return link
	}
	signer := media.Signer{Secret: s.MediaSigner.Secret, TTL: max(appFileLinkTTL, s.MediaSigner.TTL)}
	link, _ = signer.PathURL(path)
	return link
}

func subsonicCoverArt(c *subCtx) error {
	id := c.param("id")
	if id == "" {
		return subMissing("id")
	}
	u, direct := coverFromID(id)
	if !direct {
		var err error
		if u, err = c.coverURL(id); err != nil {
			return err
		}
	}
	if u == "" {
		placeholder(c.w, strings.HasPrefix(id, subArtist))
		return nil
	}
	size := c.intParam("size", 0, 4000)
	if kind, hash, file, ok := deezerImageAt(u, size); ok {
		r := c.r.Clone(c.r.Context())
		r.SetPathValue("kind", kind)
		r.SetPathValue("hash", hash)
		r.SetPathValue("file", file)
		c.s.handleDeezerImage(c.w, r)
		return nil
	}
	if spotifyID, ok := spotifyAvatarID(u); ok {
		r := c.r.Clone(c.r.Context())
		r.SetPathValue("id", spotifyAvatarAt(spotifyID, size))
		c.s.handleSpotifyImage(c.w, r)
		return nil
	}
	if key, ok := strings.CutPrefix(u, "/media/"); ok && coverKeyRe.MatchString(key) && c.s.StorageDir != "" {
		if px := fitSize(size, []int{64, 200, 300, 320, 640}); px > 0 {
			r := c.r.Clone(c.r.Context())
			r.SetPathValue("px", strconv.Itoa(px))
			r.SetPathValue("key", key)
			c.s.handleSizedCover(c.w, r)
			return nil
		}
		c.w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		http.ServeFile(c.w, c.r, filepath.Join(c.s.StorageDir, key))
		return nil
	}
	http.Redirect(c.w, c.r, u, http.StatusFound)
	return nil
}

func (c *subCtx) albumCard(id string) *deezer.Album {
	if !c.s.albumVisibleTo(viewerOf(c.r), id) {
		return nil
	}
	return c.s.albumCard(id)
}

func (c *subCtx) coverURL(id string) (string, error) {
	kind, raw := parseSubID(id)
	switch {
	case kind == subAlbum && validCatalogID(raw):
		if a := c.albumCard(raw); a != nil {
			return a.CoverURL, nil
		}
	case kind == subTrack && validCatalogID(raw):
		t, err := c.s.playedTrack(viewerOf(c.r), raw)
		if err != nil {
			return "", subFail(subErrNotFound, "song not found")
		}
		if t.AlbumID != "" {
			if a := c.albumCard(t.AlbumID); a != nil {
				return a.CoverURL, nil
			}
		}
		return t.CoverURL, nil
	case kind == subArtist && validCatalogID(raw):
		return c.artistPicture(raw)
	case kind == subPlaylist:
		p, err := c.s.visiblePlaylist(c.userID, raw)
		if err != nil {
			return "", subFail(subErrNotFound, "playlist not found")
		}
		if len(p.Covers) > 0 {
			return p.Covers[0], nil
		}
		return "", nil
	}
	return "", subFail(subErrNotFound, "no such item: "+id)
}

func (c *subCtx) artistPicture(id string) (string, error) {
	cost := 0
	if !isLocalID(id) {
		cost = c.s.requestsFor("artist:" + id)
	}
	if cost > 0 {
		if u := c.s.storedArtistPicture(id); u != "" {
			return u, nil
		}
	}
	release, err := c.deezerShare(cost)
	if err != nil {
		return "", err
	}
	defer release()
	a, err := c.s.catalogArtist(id)
	if errors.Is(err, errNotFound) {
		return "", subFail(subErrNotFound, "artist not found")
	}
	if err != nil {
		return "", err
	}
	return a.PictureURL, nil
}

var deezerImageRe = regexp.MustCompile(`^https://(?:cdn-images|e-cdns-images)\.dzcdn\.net/images/([a-z]+)/([0-9a-f]{32})/[0-9]+x[0-9]+-(.+)$`)

func deezerImageAt(u string, size int) (kind, hash, file string, ok bool) {
	m := deezerImageRe.FindStringSubmatch(u)
	if m == nil {
		return "", "", "", false
	}
	px := fitSize(size, []int{56, 64, 200, 250, 300, 320, 500, 640, 1000})
	if px == 0 {
		px = 1000
	}
	return m[1], m[2], fmt.Sprintf("%dx%d-%s", px, px, m[3]), true
}

func fitSize(size int, sizes []int) int {
	if size <= 0 {
		return 0
	}
	for _, px := range sizes {
		if px >= size {
			return px
		}
	}
	return 0
}

func subsonicScrobble(c *subCtx) error {
	ids := c.params("id")
	if len(ids) == 0 {
		return subMissing("id")
	}
	times := c.params("time")
	submission := c.param("submission") != "false"
	var failed error
	for i, id := range ids {
		kind, raw := parseSubID(id)
		if kind != subTrack || !validCatalogID(raw) {
			failed = cmp.Or(failed, subFail(subErrNotFound, "no such song: "+id))
			continue
		}
		if !submission {
			if err := c.call(c.s.handleNowPlaying, "POST", "/", nil, map[string]string{"deezer_id": raw}, nil); err != nil {
				return err
			}
			continue
		}
		var ms int64
		if i < len(times) {
			ms, _ = strconv.ParseInt(times[i], 10, 64)
		}
		failed = cmp.Or(failed, c.submitPlay(raw, playedAt(ms)))
	}
	if failed != nil {
		return failed
	}
	return c.ok("", nil)
}

func (c *subCtx) submitPlay(songID string, at time.Time) error {
	var play recordedPlay
	if err := c.call(c.s.handleRecordPlay, "POST", "/", nil, map[string]any{"deezer_id": songID, "played_at": at.UnixMilli()}, &play); err != nil {
		return err
	}
	if play.Known || time.Since(at) > lastfmMaxAge {
		return nil
	}
	if err := c.call(c.s.handleScrobble, "POST", "/", nil, map[string]any{"deezer_id": songID, "started_at": at.Unix()}, nil); err != nil {
		log.Printf("subsonic scrobble %s: %v", songID, err)
	}
	return nil
}

type subLyricsLine struct {
	Start *int64 `xml:"start,attr,omitempty" json:"start,omitempty"`
	Value string `xml:",chardata" json:"value"`
}

type subStructuredLyrics struct {
	DisplayArtist string          `xml:"displayArtist,attr,omitempty" json:"displayArtist,omitempty"`
	DisplayTitle  string          `xml:"displayTitle,attr,omitempty" json:"displayTitle,omitempty"`
	Lang          string          `xml:"lang,attr" json:"lang"`
	Synced        bool            `xml:"synced,attr" json:"synced"`
	Lines         []subLyricsLine `xml:"line" json:"line"`
}

func (c *subCtx) lyricsOf(id string) (*lyrics.Lyrics, error) {
	var out struct {
		Lyrics *lyrics.Lyrics `json:"lyrics"`
	}
	err := c.call(c.s.handleLyrics, "GET", "/", map[string]string{"id": id}, nil, &out)
	return out.Lyrics, err
}

func subsonicLyricsBySongID(c *subCtx) error {
	id, err := c.catalogParam("id", subTrack)
	if err != nil {
		return err
	}
	l, err := c.lyricsOf(id)
	if err != nil {
		log.Printf("subsonic lyrics %s: %v", id, err)
		l = nil
	}
	type list struct {
		Lyrics []subStructuredLyrics `xml:"structuredLyrics" json:"structuredLyrics,omitempty"`
	}
	if l == nil || len(l.Lines) == 0 {
		return c.ok("lyricsList", list{})
	}
	song, _ := c.track(id)
	out := subStructuredLyrics{Lang: "xxx", Synced: l.Sync != lyrics.SyncNone}
	if song != nil {
		out.DisplayArtist, out.DisplayTitle = song.Artist, song.Title
	}
	for _, line := range l.Lines {
		sl := subLyricsLine{Value: line.Text}
		if out.Synced {
			ms := int64(line.Start * 1000)
			sl.Start = &ms
		}
		out.Lines = append(out.Lines, sl)
	}
	return c.ok("lyricsList", list{[]subStructuredLyrics{out}})
}

func subsonicLyrics(c *subCtx) error {
	type plain struct {
		Artist string `xml:"artist,attr,omitempty" json:"artist,omitempty"`
		Title  string `xml:"title,attr,omitempty" json:"title,omitempty"`
		Value  string `xml:",chardata" json:"value,omitempty"`
	}
	artist, title := c.param("artist"), c.param("title")
	q := strings.TrimSpace(artist + " " + title)
	if q == "" {
		return c.ok("lyrics", plain{})
	}
	var found struct {
		Tracks []deezer.Track `json:"tracks"`
	}
	if err := c.call(c.s.handleSearch, "GET", "/?q="+url.QueryEscape(q), nil, nil, &found); err != nil || len(found.Tracks) == 0 {
		return c.ok("lyrics", plain{Artist: artist, Title: title})
	}
	t := found.Tracks[0]
	l, err := c.lyricsOf(t.ID)
	if err != nil || l == nil {
		return c.ok("lyrics", plain{Artist: t.Artist, Title: t.Title})
	}
	lines := make([]string, len(l.Lines))
	for i, line := range l.Lines {
		lines[i] = line.Text
	}
	return c.ok("lyrics", plain{Artist: t.Artist, Title: t.Title, Value: strings.Join(lines, "\n")})
}

func placeholder(w http.ResponseWriter, artist bool) {
	img := placeholderDisc
	if artist {
		img = placeholderArtist
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "public, max-age=86400")
	w.Write(img())
}

var (
	placeholderArtist = sync.OnceValue(func() []byte {
		return drawPlaceholder(func(x, y float64) bool {
			head := (x-0.5)*(x-0.5)+(y-0.4)*(y-0.4) <= 0.15*0.15
			body := y <= 0.82 && ((x-0.5)/0.27)*((x-0.5)/0.27)+((y-0.84)/0.24)*((y-0.84)/0.24) <= 1
			return head || body
		})
	})
	placeholderDisc = sync.OnceValue(func() []byte {
		return drawPlaceholder(func(x, y float64) bool {
			d := (x-0.5)*(x-0.5) + (y-0.5)*(y-0.5)
			return d <= 0.3*0.3 && d >= 0.07*0.07
		})
	})
)

func drawPlaceholder(inside func(x, y float64) bool) []byte {
	const side = 600
	bg, fg := color.RGBA{0x28, 0x28, 0x28, 0xff}, color.RGBA{0x7f, 0x7f, 0x7f, 0xff}
	img := image.NewRGBA(image.Rect(0, 0, side, side))
	for y := range side {
		for x := range side {
			c := bg
			if inside((float64(x)+0.5)/side, (float64(y)+0.5)/side) {
				c = fg
			}
			img.SetRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	png.Encode(&buf, img)
	return buf.Bytes()
}
