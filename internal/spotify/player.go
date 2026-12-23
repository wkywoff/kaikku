package spotify

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	knownArtist   = "4Z8W4fKeB5YxbusRsdQVPb"
	tokenMargin   = time.Minute
	tokenDefault  = 30 * time.Minute
	playerStale   = time.Hour
	maxBundle     = 16 << 20
	searchChunk   = "xpui-routes-search"
	trackChunk    = "xpui-routes-track-v2"
	upcomingChunk = "xpui-routes-album-prerelease"
)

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

var chunkOf = map[string]string{opTracks: searchChunk, opArtists: searchChunk, opAlbums: searchChunk, opCredits: trackChunk, opUpcoming: upcomingChunk}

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
	chunks := map[string][]string{}
	for _, name := range chunkOf {
		if chunks[name] == nil {
			chunks[name] = chunkNames(bundle, name)
		}
	}
	return &webPlayer{
		hashes: operations(bundle),
		base:   main[:strings.LastIndex(main, "/")+1],
		chunks: chunks,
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
