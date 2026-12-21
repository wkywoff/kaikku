package spotify

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math/big"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	siteRoot     = "https://open.spotify.com"
	queryURL     = "https://api-partner.spotify.com/pathfinder/v2/query"
	metadataURL  = "https://spclient.wg.spotify.com/metadata/4/track/"
	browserAgent = "Mozilla/5.0 (X11; Linux x86_64; rv:140.0) Gecko/20100101 Firefox/140.0"
	plainAgent   = "curl/8.5.0"
	knownArtist  = "4Z8W4fKeB5YxbusRsdQVPb"
	requestGap   = time.Second
	quickGap     = 200 * time.Millisecond
	tokenMargin  = time.Minute
	tokenDefault = 30 * time.Minute
	busyPause    = 30 * time.Second
	playerStale  = time.Hour
	maxPage      = 8 << 20
	maxBundle    = 16 << 20
	maxReply     = 4 << 20

	opArtist    = "queryArtistOverview"
	opTracks    = "searchTracks"
	opArtists   = "searchArtists"
	opAlbums    = "searchAlbums"
	opAlbum     = "getAlbum"
	albumPage   = 50
	albumPages  = 6
	searchChunk = "xpui-routes-search"
	trackChunk  = "xpui-routes-track-v2"
	opCredits   = "queryTrackCreditsGroupedModal"
	creditsMax  = 100
	isrcResults = 5
)

var ErrNotFound = errors.New("spotify: not found")

type StatusError struct{ Code int }

func (e *StatusError) Error() string { return fmt.Sprintf("spotify: HTTP %d", e.Code) }

func hasStatus(err error, code int) bool {
	var se *StatusError
	return errors.As(err, &se) && se.Code == code
}

func RateLimited(err error) bool { return hasStatus(err, http.StatusTooManyRequests) }

type Client struct {
	site     string
	query    string
	metadata string
	gap      time.Duration
	http     *http.Client

	mu         sync.Mutex
	next       time.Time
	lastQuick  time.Time
	pauseUntil time.Time

	authMu     sync.Mutex
	token      string
	tokenUntil time.Time

	playerMu sync.Mutex
	player   *webPlayer
}

func New() *Client {
	return NewWithBaseURLs(siteRoot, queryURL, metadataURL, requestGap)
}

func NewWithBaseURLs(site, query, metadata string, gap time.Duration) *Client {
	return &Client{
		site:     strings.TrimRight(site, "/"),
		query:    query,
		metadata: metadata,
		gap:      gap,
		http:     &http.Client{Timeout: 20 * time.Second},
	}
}

func (c *Client) WithProxy(proxy *url.URL) *Client {
	c.http = &http.Client{Timeout: 20 * time.Second, Transport: &http.Transport{Proxy: http.ProxyURL(proxy)}}
	return c
}

var (
	idPattern   = regexp.MustCompile(`^[0-9A-Za-z]{22}$`)
	isrcPattern = regexp.MustCompile(`^[A-Z]{2}[A-Z0-9]{3}[0-9]{7}$`)
)

func ValidID(id string) bool { return idPattern.MatchString(id) }

var artistLinkPattern = regexp.MustCompile(`(?:open\.spotify\.com/(?:intl-[a-zA-Z-]+/)?artist/|spotify:artist:)([0-9A-Za-z]{22})(?:[/?#]|$)`)

func ArtistIDFrom(link string) (string, bool) {
	link = strings.TrimSpace(link)
	if ValidID(link) {
		return link, true
	}
	if m := artistLinkPattern.FindStringSubmatch(link); m != nil {
		return m[1], true
	}
	return "", false
}

var albumLinkPattern = regexp.MustCompile(`(?:open\.spotify\.com/(?:intl-[a-zA-Z-]+/)?album/|spotify:album:)([0-9A-Za-z]{22})(?:[/?#]|$)`)

func AlbumIDFrom(link string) (string, bool) {
	link = strings.TrimSpace(link)
	if ValidID(link) {
		return link, true
	}
	if m := albumLinkPattern.FindStringSubmatch(link); m != nil {
		return m[1], true
	}
	return "", false
}

type Artist struct {
	ID               string
	Name             string
	Followers        int64
	MonthlyListeners int64
	Releases         []string
	AvatarURL        string
	HeaderURL        string
	Biography        string
	Related          []Related
	Top              []Track
	Links            []Link
	QueryError       error
}

type Link struct {
	Name string `json:"name"`
	URL  string `json:"url"`
}

const maxLinks = 8

func cleanLink(raw string) (string, bool) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil {
		return "", false
	}
	query := url.Values{}
	if id := u.Query().Get("id"); id != "" && strings.HasSuffix(u.Path, "/profile.php") {
		query.Set("id", id)
	}
	u.Scheme, u.RawQuery, u.Fragment = "https", query.Encode(), ""
	return u.String(), true
}

type Track struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Plays    int64  `json:"plays,omitempty"`
	Duration int64  `json:"ms,omitempty"`
}

type Related struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	AvatarURL string `json:"avatar,omitempty"`
}

type Ref struct {
	ID   string
	Name string
}

type interactiveKey struct{}

func Interactive(ctx context.Context) context.Context {
	return context.WithValue(ctx, interactiveKey{}, true)
}

func isInteractive(ctx context.Context) bool {
	v, _ := ctx.Value(interactiveKey{}).(bool)
	return v
}

func latest(times ...time.Time) time.Time {
	out := times[0]
	for _, t := range times[1:] {
		if t.After(out) {
			out = t
		}
	}
	return out
}

func (c *Client) wait(ctx context.Context) error {
	c.mu.Lock()
	if deadline, ok := ctx.Deadline(); ok && c.pauseUntil.After(deadline) {
		c.mu.Unlock()
		return &StatusError{Code: http.StatusTooManyRequests}
	}
	now := time.Now()
	var at time.Time
	if isInteractive(ctx) {
		at = latest(now, c.lastQuick.Add(min(c.gap, quickGap)), c.pauseUntil)
		c.lastQuick = at
		c.next = latest(c.next, at.Add(c.gap))
	} else {
		at = latest(now, c.next, c.pauseUntil)
		c.next = at.Add(c.gap)
	}
	c.mu.Unlock()
	if at.Equal(now) {
		return nil
	}
	t := time.NewTimer(at.Sub(now))
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func (c *Client) backOff(resp *http.Response) {
	pause := busyPause
	if s, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil && s > 0 {
		pause = time.Duration(s) * time.Second
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	until := time.Now().Add(pause)
	c.pauseUntil = latest(c.pauseUntil, until)
	c.next = latest(c.next, until)
}

func (c *Client) do(ctx context.Context, req *http.Request, limit int64) (int, []byte, error) {
	if err := c.wait(ctx); err != nil {
		return 0, nil, err
	}
	resp, err := c.http.Do(req.WithContext(ctx))
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusTooManyRequests {
		c.backOff(resp)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, limit))
	return resp.StatusCode, body, err
}

func (c *Client) get(ctx context.Context, target, agent string, limit int64) ([]byte, error) {
	req, err := http.NewRequest(http.MethodGet, target, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", agent)
	req.Header.Set("Accept-Language", "en")
	code, body, err := c.do(ctx, req, limit)
	if err != nil {
		return nil, err
	}
	if code != http.StatusOK {
		return nil, &StatusError{Code: code}
	}
	return body, nil
}

var (
	tokenPattern   = regexp.MustCompile(`"accessToken":"([^"]+)"`)
	expiresPattern = regexp.MustCompile(`"accessTokenExpirationTimestampMs":(\d+)`)
)

func (c *Client) accessToken(ctx context.Context) (string, error) {
	c.authMu.Lock()
	defer c.authMu.Unlock()
	if c.token != "" && time.Now().Before(c.tokenUntil) {
		return c.token, nil
	}
	page, err := c.get(ctx, c.site+"/embed/artist/"+knownArtist, browserAgent, maxPage)
	if err != nil {
		return "", fmt.Errorf("spotify token: %w", err)
	}
	m := tokenPattern.FindSubmatch(page)
	if m == nil {
		return "", errors.New("spotify token: no access token in the embed page")
	}
	c.token, c.tokenUntil = string(m[1]), time.Now().Add(tokenDefault)
	if e := expiresPattern.FindSubmatch(page); e != nil {
		if ms, err := strconv.ParseInt(string(e[1]), 10, 64); err == nil {
			c.tokenUntil = time.UnixMilli(ms).Add(-tokenMargin)
		}
	}
	return c.token, nil
}

func (c *Client) forgetToken() {
	c.authMu.Lock()
	c.token = ""
	c.authMu.Unlock()
}

var (
	bundlePattern    = regexp.MustCompile(`src="([^"]+/web-player\.[0-9a-f]+\.js)"`)
	operationPattern = regexp.MustCompile(`"(\w+)","(?:query|mutation)","([0-9a-f]{64})"`)
)

type webPlayer struct {
	hashes map[string]string
	base   string
	chunks map[string][]string
	loaded time.Time
}

var chunkOf = map[string]string{opTracks: searchChunk, opArtists: searchChunk, opAlbums: searchChunk, opCredits: trackChunk}

var errNoQuery = errors.New("no such query")

func (c *Client) operationHash(ctx context.Context, op string) (string, error) {
	c.playerMu.Lock()
	defer c.playerMu.Unlock()
	hash, err := c.findHash(ctx, op)
	if errors.Is(err, errNoQuery) && time.Since(c.player.loaded) > playerStale {
		c.player = nil
		hash, err = c.findHash(ctx, op)
	}
	if err != nil {
		return "", fmt.Errorf("spotify web player: %s: %w", op, err)
	}
	return hash, nil
}

func (c *Client) findHash(ctx context.Context, op string) (string, error) {
	if c.player == nil {
		p, err := c.loadPlayer(ctx)
		if err != nil {
			return "", err
		}
		c.player = p
	}
	if hash, ok := c.player.hashes[op]; ok {
		return hash, nil
	}
	for _, name := range c.player.chunks[chunkOf[op]] {
		js, err := c.get(ctx, c.player.base+name, browserAgent, maxBundle)
		if hasStatus(err, http.StatusNotFound) {
			continue
		}
		if err != nil {
			return "", err
		}
		found := operations(js)
		if hash, ok := found[op]; ok {
			maps.Copy(c.player.hashes, found)
			return hash, nil
		}
	}
	return "", errNoQuery
}

func (c *Client) forgetPlayer() {
	c.playerMu.Lock()
	c.player = nil
	c.playerMu.Unlock()
}

func (c *Client) loadPlayer(ctx context.Context) (*webPlayer, error) {
	page, err := c.get(ctx, c.site+"/artist/"+knownArtist, browserAgent, maxPage)
	if err != nil {
		return nil, err
	}
	m := bundlePattern.FindSubmatch(page)
	if m == nil {
		return nil, errors.New("no web-player script in the page")
	}
	main := string(m[1])
	bundle, err := c.get(ctx, main, browserAgent, maxBundle)
	if err != nil {
		return nil, err
	}
	return &webPlayer{
		hashes: operations(bundle),
		base:   main[:strings.LastIndex(main, "/")+1],
		chunks: map[string][]string{searchChunk: chunkNames(bundle, searchChunk), trackChunk: chunkNames(bundle, trackChunk)},
		loaded: time.Now(),
	}, nil
}

func chunkNames(main []byte, chunk string) []string {
	var names []string
	seen := map[string]bool{}
	idPattern := regexp.MustCompile(`(\d+):"` + regexp.QuoteMeta(chunk) + `"`)
	for _, id := range idPattern.FindAllSubmatch(main, -1) {
		hashOf := regexp.MustCompile(`[{,]` + string(id[1]) + `:"([0-9a-f]{8})"`)
		for _, h := range hashOf.FindAllSubmatch(main, -1) {
			name := chunk + "." + string(h[1]) + ".js"
			if !seen[name] {
				seen[name] = true
				names = append(names, name)
			}
		}
	}
	return names
}

func operations(js []byte) map[string]string {
	out := map[string]string{}
	for _, m := range operationPattern.FindAllSubmatch(js, -1) {
		out[string(m[1])] = string(m[2])
	}
	return out
}

func (c *Client) run(ctx context.Context, op string, vars any, out any) error {
	for attempt := 0; ; attempt++ {
		hash, err := c.operationHash(ctx, op)
		if err != nil {
			return err
		}
		token, err := c.accessToken(ctx)
		if err != nil {
			return err
		}
		code, body, err := c.post(ctx, op, hash, token, vars)
		if err != nil {
			return err
		}
		switch {
		case code == http.StatusOK:
			if err := checkReply(op, body); err != nil {
				return err
			}
			return json.Unmarshal(body, out)
		case code == http.StatusUnauthorized && attempt == 0:
			c.forgetToken()
		case code == http.StatusPreconditionFailed && attempt == 0:
			c.forgetPlayer()
		default:
			return &StatusError{Code: code}
		}
	}
}

var rootOf = map[string]string{
	opArtist: "artistUnion", opAlbum: "albumUnion", opCredits: "trackUnion",
	opTracks: "searchV2", opArtists: "searchV2", opAlbums: "searchV2",
}

func checkReply(op string, body []byte) error {
	var r struct {
		Data   map[string]json.RawMessage `json:"data"`
		Errors []struct {
			Message string `json:"message"`
			Path    []any  `json:"path"`
		} `json:"errors"`
	}
	if err := json.Unmarshal(body, &r); err != nil {
		return err
	}
	for _, e := range r.Errors {
		if len(e.Path) == 0 || e.Path[0] == rootOf[op] {
			return fmt.Errorf("spotify %s: %s", op, e.Message)
		}
	}
	if root := r.Data[rootOf[op]]; len(root) == 0 || string(root) == "null" {
		return fmt.Errorf("spotify %s: empty reply", op)
	}
	return nil
}

func (c *Client) post(ctx context.Context, op, hash, token string, vars any) (int, []byte, error) {
	payload, err := json.Marshal(map[string]any{
		"operationName": op,
		"variables":     vars,
		"extensions":    map[string]any{"persistedQuery": map[string]any{"version": 1, "sha256Hash": hash}},
	})
	if err != nil {
		return 0, nil, err
	}
	req, err := http.NewRequest(http.MethodPost, c.query, bytes.NewReader(payload))
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("User-Agent", browserAgent)
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("App-Platform", "WebPlayer")
	return c.do(ctx, req, maxReply)
}

type artistStats struct {
	Followers        int64 `json:"followers"`
	MonthlyListeners int64 `json:"monthlyListeners"`
}

type releaseGroup struct {
	Items []struct {
		Name     string `json:"name"`
		Releases struct {
			Items []struct {
				Name string `json:"name"`
			} `json:"items"`
		} `json:"releases"`
	} `json:"items"`
}

func (g releaseGroup) names() []string {
	var out []string
	for _, it := range g.Items {
		if it.Name != "" {
			out = append(out, it.Name)
		}
		for _, r := range it.Releases.Items {
			if r.Name != "" {
				out = append(out, r.Name)
			}
		}
	}
	return out
}

type artistEntity struct {
	Typename string `json:"__typename"`
	Profile  struct {
		Name      string `json:"name"`
		Biography struct {
			Text string `json:"text"`
		} `json:"biography"`
		ExternalLinks struct {
			Items []Link `json:"items"`
		} `json:"externalLinks"`
	} `json:"profile"`
	Visuals     visuals `json:"visuals"`
	HeaderImage struct {
		Data struct {
			Sources []struct {
				URL      string `json:"url"`
				MaxWidth int    `json:"maxWidth"`
			} `json:"sources"`
		} `json:"data"`
	} `json:"headerImage"`
	Stats          *artistStats `json:"stats"`
	RelatedContent struct {
		RelatedArtists struct {
			Items []struct {
				URI     string `json:"uri"`
				Profile struct {
					Name string `json:"name"`
				} `json:"profile"`
				Visuals visuals `json:"visuals"`
			} `json:"items"`
		} `json:"relatedArtists"`
	} `json:"relatedContent"`
	Discography struct {
		Albums                releaseGroup `json:"albums"`
		Singles               releaseGroup `json:"singles"`
		Compilations          releaseGroup `json:"compilations"`
		PopularReleasesAlbums releaseGroup `json:"popularReleasesAlbums"`
		TopTracks             struct {
			Items []struct {
				Track struct {
					ID        string `json:"id"`
					Name      string `json:"name"`
					Playcount string `json:"playcount"`
					Duration  struct {
						TotalMilliseconds int64 `json:"totalMilliseconds"`
					} `json:"duration"`
				} `json:"track"`
			} `json:"items"`
		} `json:"topTracks"`
	} `json:"discography"`
}

var (
	avatarPattern = regexp.MustCompile(`^https://i\.scdn\.co/image/ab6761610000(?:e5eb|5174|f178)[0-9a-f]{24}$`)
	headerPattern = regexp.MustCompile(`^https://(?:i2o\.scdn\.co|image-cdn-[a-z]+\.spotifycdn\.com)/image/ab6761860000[0-9a-f]{4}([0-9a-f]{24})$`)
)

const widestHeader = "https://i2o.scdn.co/image/ab67618600001016"

func (e *artistEntity) header() string {
	for _, s := range e.HeaderImage.Data.Sources {
		if m := headerPattern.FindStringSubmatch(s.URL); m != nil {
			return widestHeader + m[1]
		}
	}
	return ""
}

type visuals struct {
	AvatarImage struct {
		Sources []struct {
			URL   string `json:"url"`
			Width int    `json:"width"`
		} `json:"sources"`
	} `json:"avatarImage"`
}

func (v visuals) avatar() string {
	best, width := "", 0
	for _, s := range v.AvatarImage.Sources {
		if avatarPattern.MatchString(s.URL) && s.Width > width {
			best, width = s.URL, s.Width
		}
	}
	return best
}

func (e *artistEntity) artist(id string) (*Artist, error) {
	switch {
	case e == nil:
		return nil, errors.New("spotify: no artist in the reply")
	case e.Typename == "NotFound":
		return nil, ErrNotFound
	case e.Profile.Name == "":
		return nil, errors.New("spotify: artist without a name")
	}
	d := e.Discography
	a := &Artist{
		ID: id, Name: e.Profile.Name, Biography: strings.TrimSpace(e.Profile.Biography.Text), AvatarURL: e.Visuals.avatar(), HeaderURL: e.header(),
		Releases: slices.Concat(d.Albums.names(), d.Singles.names(), d.Compilations.names(), d.PopularReleasesAlbums.names()),
	}
	if e.Stats != nil {
		a.Followers, a.MonthlyListeners = e.Stats.Followers, e.Stats.MonthlyListeners
	}
	for _, r := range e.RelatedContent.RelatedArtists.Items {
		rid := strings.TrimPrefix(r.URI, "spotify:artist:")
		if ValidID(rid) && rid != id && r.Profile.Name != "" {
			a.Related = append(a.Related, Related{ID: rid, Name: r.Profile.Name, AvatarURL: r.Visuals.avatar()})
		}
	}
	for _, l := range e.Profile.ExternalLinks.Items {
		name := strings.ToUpper(strings.TrimSpace(l.Name))
		if link, ok := cleanLink(l.URL); ok && name != "" && len(a.Links) < maxLinks {
			a.Links = append(a.Links, Link{Name: name, URL: link})
		}
	}
	for _, it := range d.TopTracks.Items {
		t := it.Track
		if ValidID(t.ID) && t.Name != "" {
			plays, _ := strconv.ParseInt(t.Playcount, 10, 64)
			a.Top = append(a.Top, Track{ID: t.ID, Name: t.Name, Plays: plays, Duration: t.Duration.TotalMilliseconds})
		}
	}
	return a, nil
}

func (c *Client) Artist(ctx context.Context, id string) (*Artist, error) {
	if !ValidID(id) {
		return nil, ErrNotFound
	}
	a, err := c.artistOverview(ctx, id)
	if err == nil || errors.Is(err, ErrNotFound) || ctx.Err() != nil || RateLimited(err) {
		return a, err
	}
	a, pageErr := c.artistPage(ctx, id)
	if pageErr != nil {
		return nil, fmt.Errorf("%w; artist page: %v", err, pageErr)
	}
	a.QueryError = err
	return a, nil
}

func (c *Client) artistOverview(ctx context.Context, id string) (*Artist, error) {
	var r struct {
		Data struct {
			ArtistUnion *artistEntity `json:"artistUnion"`
		} `json:"data"`
	}
	if err := c.run(ctx, opArtist, map[string]any{"uri": "spotify:artist:" + id, "locale": ""}, &r); err != nil {
		return nil, err
	}
	return r.Data.ArtistUnion.artist(id)
}

var initialStatePattern = regexp.MustCompile(`<script id="initialState"[^>]*>([^<]+)</script>`)

func (c *Client) artistPage(ctx context.Context, id string) (*Artist, error) {
	page, err := c.get(ctx, c.site+"/artist/"+id, plainAgent, maxPage)
	if err != nil {
		return nil, err
	}
	m := initialStatePattern.FindSubmatch(page)
	if m == nil {
		return nil, errors.New("no initialState in the page")
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(m[1])))
	if err != nil {
		return nil, err
	}
	var state struct {
		Entities struct {
			Items map[string]*artistEntity `json:"items"`
		} `json:"entities"`
	}
	if err := json.Unmarshal(raw, &state); err != nil {
		return nil, err
	}
	return state.Entities.Items["spotify:artist:"+id].artist(id)
}

type uriName struct {
	URI     string `json:"uri"`
	Name    string `json:"name"`
	Profile struct {
		Name string `json:"name"`
	} `json:"profile"`
}

type isrcTrack struct {
	URI     string `json:"uri"`
	Artists struct {
		Items []uriName `json:"items"`
	} `json:"artists"`
	AlbumOfTrack uriName `json:"albumOfTrack"`
}

func (c *Client) tracksOfISRC(ctx context.Context, isrc string) ([]isrcTrack, error) {
	if !isrcPattern.MatchString(isrc) {
		return nil, nil
	}
	var r struct {
		Data struct {
			SearchV2 struct {
				TracksV2 struct {
					Items []struct {
						Item struct {
							Data isrcTrack `json:"data"`
						} `json:"item"`
					} `json:"items"`
				} `json:"tracksV2"`
			} `json:"searchV2"`
		} `json:"data"`
	}
	vars := map[string]any{
		"searchTerm": "isrc:" + isrc, "offset": 0, "limit": isrcResults, "numberOfTopResults": isrcResults,
		"includeAudiobooks": false, "includePreReleases": false,
	}
	if err := c.run(ctx, opTracks, vars, &r); err != nil {
		return nil, err
	}
	out := make([]isrcTrack, 0, len(r.Data.SearchV2.TracksV2.Items))
	for _, t := range r.Data.SearchV2.TracksV2.Items {
		out = append(out, t.Item.Data)
	}
	return out, nil
}

func addRef(refs []Ref, seen map[string]bool, kind string, x uriName, name string) []Ref {
	id := strings.TrimPrefix(x.URI, "spotify:"+kind+":")
	if !ValidID(id) || seen[id] {
		return refs
	}
	seen[id] = true
	return append(refs, Ref{ID: id, Name: name})
}

func (c *Client) ArtistsOfISRC(ctx context.Context, isrc string) ([]Ref, error) {
	tracks, err := c.tracksOfISRC(ctx, isrc)
	var refs []Ref
	seen := map[string]bool{}
	for _, t := range tracks {
		for _, a := range t.Artists.Items {
			refs = addRef(refs, seen, "artist", a, a.Profile.Name)
		}
	}
	return refs, err
}

func (c *Client) AlbumsOfISRC(ctx context.Context, isrc string) ([]Ref, error) {
	tracks, err := c.tracksOfISRC(ctx, isrc)
	var refs []Ref
	seen := map[string]bool{}
	for _, t := range tracks {
		refs = addRef(refs, seen, "album", t.AlbumOfTrack, t.AlbumOfTrack.Name)
	}
	return refs, err
}

var upcPattern = regexp.MustCompile(`^[0-9]{12,14}$`)

func (c *Client) AlbumsOfUPC(ctx context.Context, upc string) ([]Ref, error) {
	if !upcPattern.MatchString(upc) {
		return nil, nil
	}
	var r struct {
		Data struct {
			SearchV2 struct {
				AlbumsV2 struct {
					Items []struct {
						Data uriName `json:"data"`
					} `json:"items"`
				} `json:"albumsV2"`
			} `json:"searchV2"`
		} `json:"data"`
	}
	vars := map[string]any{
		"searchTerm": "upc:" + upc, "offset": 0, "limit": isrcResults, "numberOfTopResults": isrcResults,
		"includeAudiobooks": false, "includePreReleases": false,
	}
	if err := c.run(ctx, opAlbums, vars, &r); err != nil {
		return nil, err
	}
	var refs []Ref
	seen := map[string]bool{}
	for _, it := range r.Data.SearchV2.AlbumsV2.Items {
		refs = addRef(refs, seen, "album", it.Data, it.Data.Name)
	}
	return refs, nil
}

type Album struct {
	ID        string
	Name      string
	Label     string
	Copyright []string
	Tracks    []AlbumTrack
}

type AlbumTrack struct {
	ID       string
	Name     string
	Plays    int64
	Duration int64
	Disc     int
	Number   int
}

var copyrightMarks = map[string]string{"C": "©", "P": "℗"}

func copyrightLine(kind, text string) string {
	text = strings.TrimSpace(text)
	mark := copyrightMarks[kind]
	if text == "" || mark == "" || strings.HasPrefix(text, mark) || strings.HasPrefix(text, "(") {
		return text
	}
	return mark + " " + text
}

func (c *Client) Album(ctx context.Context, id string) (*Album, error) {
	if !ValidID(id) {
		return nil, ErrNotFound
	}
	a := &Album{ID: id}
	for page := range albumPages {
		var r struct {
			Data struct {
				AlbumUnion struct {
					Typename  string `json:"__typename"`
					Name      string `json:"name"`
					Label     string `json:"label"`
					Copyright struct {
						Items []struct {
							Text string `json:"text"`
							Type string `json:"type"`
						} `json:"items"`
					} `json:"copyright"`
					TracksV2 struct {
						TotalCount int `json:"totalCount"`
						Items      []struct {
							Track struct {
								URI         string `json:"uri"`
								Name        string `json:"name"`
								Playcount   string `json:"playcount"`
								DiscNumber  int    `json:"discNumber"`
								TrackNumber int    `json:"trackNumber"`
								Duration    struct {
									TotalMilliseconds int64 `json:"totalMilliseconds"`
								} `json:"duration"`
							} `json:"track"`
						} `json:"items"`
					} `json:"tracksV2"`
				} `json:"albumUnion"`
			} `json:"data"`
		}
		vars := map[string]any{"uri": "spotify:album:" + id, "locale": "", "offset": page * albumPage, "limit": albumPage}
		if err := c.run(ctx, opAlbum, vars, &r); err != nil {
			return nil, err
		}
		u := r.Data.AlbumUnion
		if u.Typename == "NotFound" {
			return nil, ErrNotFound
		}
		if u.Name == "" {
			return nil, errors.New("spotify: album without a name")
		}
		if page == 0 {
			a.Name, a.Label = u.Name, strings.TrimSpace(u.Label)
			for _, line := range u.Copyright.Items {
				if text := copyrightLine(line.Type, line.Text); text != "" {
					a.Copyright = append(a.Copyright, text)
				}
			}
		}
		for _, it := range u.TracksV2.Items {
			t := it.Track
			plays, _ := strconv.ParseInt(t.Playcount, 10, 64)
			a.Tracks = append(a.Tracks, AlbumTrack{
				ID: strings.TrimPrefix(t.URI, "spotify:track:"), Name: t.Name, Plays: plays,
				Duration: t.Duration.TotalMilliseconds, Disc: t.DiscNumber, Number: t.TrackNumber,
			})
		}
		if len(a.Tracks) >= u.TracksV2.TotalCount || len(u.TracksV2.Items) < albumPage {
			break
		}
	}
	return a, nil
}

func (c *Client) SearchArtists(ctx context.Context, name string, limit int) ([]Ref, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, nil
	}
	var r struct {
		Data struct {
			SearchV2 struct {
				Artists struct {
					Items []struct {
						Data struct {
							URI     string `json:"uri"`
							Profile struct {
								Name string `json:"name"`
							} `json:"profile"`
						} `json:"data"`
					} `json:"items"`
				} `json:"artists"`
			} `json:"searchV2"`
		} `json:"data"`
	}
	vars := map[string]any{
		"searchTerm": name, "offset": 0, "limit": limit, "numberOfTopResults": limit,
		"includeAudiobooks": false, "includePreReleases": false,
	}
	if err := c.run(ctx, opArtists, vars, &r); err != nil {
		return nil, err
	}
	var refs []Ref
	for _, it := range r.Data.SearchV2.Artists.Items {
		id := strings.TrimPrefix(it.Data.URI, "spotify:artist:")
		if ValidID(id) {
			refs = append(refs, Ref{ID: id, Name: it.Data.Profile.Name})
		}
	}
	return refs, nil
}

const base62 = "0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ"

func gid(id string) string {
	n, sixtyTwo := new(big.Int), big.NewInt(62)
	for _, ch := range id {
		n.Mul(n, sixtyTwo).Add(n, big.NewInt(int64(strings.IndexRune(base62, ch))))
	}
	return fmt.Sprintf("%032x", n)
}

func (c *Client) ISRC(ctx context.Context, trackID string) (string, error) {
	if !ValidID(trackID) {
		return "", ErrNotFound
	}
	for attempt := 0; ; attempt++ {
		token, err := c.accessToken(ctx)
		if err != nil {
			return "", err
		}
		req, err := http.NewRequest(http.MethodGet, c.metadata+gid(trackID)+"?market=from_token", nil)
		if err != nil {
			return "", err
		}
		req.Header.Set("User-Agent", browserAgent)
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Accept", "application/json")
		req.Header.Set("App-Platform", "WebPlayer")
		code, body, err := c.do(ctx, req, maxReply)
		switch {
		case err != nil:
			return "", err
		case code == http.StatusUnauthorized && attempt == 0:
			c.forgetToken()
			continue
		case code == http.StatusNotFound:
			return "", ErrNotFound
		case code != http.StatusOK:
			return "", &StatusError{Code: code}
		}
		var meta struct {
			ExternalID []struct {
				Type string `json:"type"`
				ID   string `json:"id"`
			} `json:"external_id"`
		}
		if err := json.Unmarshal(body, &meta); err != nil {
			return "", err
		}
		for _, x := range meta.ExternalID {
			if isrc := strings.ToUpper(x.ID); x.Type == "isrc" && isrcPattern.MatchString(isrc) {
				return isrc, nil
			}
		}
		return "", nil
	}
}

type Credit struct {
	Name   string `json:"name"`
	Role   string `json:"role"`
	Group  string `json:"group"`
	Artist string `json:"artist,omitempty"`
}

type Credits struct {
	Sources []string `json:"sources"`
	People  []Credit `json:"people"`
}

func (c *Client) TrackOfISRC(ctx context.Context, isrc string) (string, error) {
	tracks, err := c.tracksOfISRC(ctx, isrc)
	for _, t := range tracks {
		if id := strings.TrimPrefix(t.URI, "spotify:track:"); ValidID(id) {
			return id, err
		}
	}
	return "", err
}

func (c *Client) Credits(ctx context.Context, trackID string) (*Credits, error) {
	if !ValidID(trackID) {
		return nil, ErrNotFound
	}
	var r struct {
		Data struct {
			TrackUnion struct {
				Typename     string `json:"__typename"`
				CreditsTrait struct {
					Contributors struct {
						Items []struct {
							Name      string `json:"name"`
							Role      string `json:"role"`
							URI       string `json:"uri"`
							RoleGroup struct {
								Name string `json:"name"`
							} `json:"roleGroup"`
						} `json:"items"`
					} `json:"contributors"`
					Sources struct {
						Items []struct {
							Name string `json:"name"`
						} `json:"items"`
					} `json:"sources"`
				} `json:"creditsTrait"`
			} `json:"trackUnion"`
		} `json:"data"`
	}
	vars := map[string]any{"trackUri": "spotify:track:" + trackID, "contributorsLimit": creditsMax, "contributorsOffset": 0, "enableAiDisclosure": false}
	if err := c.run(ctx, opCredits, vars, &r); err != nil {
		return nil, err
	}
	u := r.Data.TrackUnion
	if u.Typename == "NotFound" {
		return nil, ErrNotFound
	}
	out := &Credits{Sources: []string{}, People: []Credit{}}
	for _, s := range u.CreditsTrait.Sources.Items {
		if name := strings.TrimSpace(s.Name); name != "" && !slices.Contains(out.Sources, name) {
			out.Sources = append(out.Sources, name)
		}
	}
	for _, p := range u.CreditsTrait.Contributors.Items {
		name := strings.TrimSpace(p.Name)
		if name == "" {
			continue
		}
		artist := strings.TrimPrefix(p.URI, "spotify:artist:")
		if !ValidID(artist) {
			artist = ""
		}
		out.People = append(out.People, Credit{Name: name, Role: strings.TrimSpace(p.Role), Group: strings.TrimSpace(p.RoleGroup.Name), Artist: artist})
	}
	return out, nil
}
