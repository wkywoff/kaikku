package ytdlp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

var musicSearchURL = "https://music.youtube.com/youtubei/v1/search?prettyPrint=false"

const (
	musicClientVersion = "1.20241023.01.00"
	musicSongsFilter   = "EgWKAQIIAWoQEAMQBBAJEAoQBRAREBAQFQ%3D%3D"
	musicTimeout       = 5 * time.Second
)

var musicClient = &http.Client{}

func searchMusic(ctx context.Context, query string) ([]candidate, error) {
	body, err := json.Marshal(map[string]any{
		"context": map[string]any{"client": map[string]string{
			"clientName": "WEB_REMIX", "clientVersion": musicClientVersion, "hl": "en", "gl": "US",
		}},
		"query":  query,
		"params": musicSongsFilter,
	})
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, musicTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, musicSearchURL, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", "https://music.youtube.com")
	resp, err := musicClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("youtube music search: HTTP %d", resp.StatusCode)
	}
	return parseMusicSearch(resp.Body)
}

type musicRun struct {
	Text               string `json:"text"`
	NavigationEndpoint struct {
		BrowseEndpoint struct {
			Configs struct {
				Music struct {
					PageType string `json:"pageType"`
				} `json:"browseEndpointContextMusicConfig"`
			} `json:"browseEndpointContextSupportedConfigs"`
		} `json:"browseEndpoint"`
	} `json:"navigationEndpoint"`
}

func (r musicRun) pageType() string {
	return r.NavigationEndpoint.BrowseEndpoint.Configs.Music.PageType
}

type musicItem struct {
	FlexColumns []struct {
		Column struct {
			Text struct {
				Runs []musicRun `json:"runs"`
			} `json:"text"`
		} `json:"musicResponsiveListItemFlexColumnRenderer"`
	} `json:"flexColumns"`
	PlaylistItemData struct {
		VideoID string `json:"videoId"`
	} `json:"playlistItemData"`
	Badges []struct {
		Badge struct {
			Icon struct {
				IconType string `json:"iconType"`
			} `json:"icon"`
		} `json:"musicInlineBadgeRenderer"`
	} `json:"badges"`
	DisplayPolicy string `json:"musicItemRendererDisplayPolicy"`
}

func parseMusicSearch(r io.Reader) ([]candidate, error) {
	var tree any
	if err := json.NewDecoder(r).Decode(&tree); err != nil {
		return nil, fmt.Errorf("youtube music search: %w", err)
	}
	var raw []any
	var collect func(any)
	collect = func(o any) {
		switch v := o.(type) {
		case map[string]any:
			if item, ok := v["musicResponsiveListItemRenderer"]; ok {
				raw = append(raw, item)
				return
			}
			for _, x := range v {
				collect(x)
			}
		case []any:
			for _, x := range v {
				collect(x)
			}
		}
	}
	collect(tree)
	if len(raw) == 0 {
		return nil, noMatch("youtube music: no songs in the response")
	}
	var out []candidate
	for _, x := range raw {
		b, _ := json.Marshal(x)
		var item musicItem
		if json.Unmarshal(b, &item) != nil {
			continue
		}
		if c, ok := item.candidate(); ok {
			out = append(out, c)
		}
	}
	return out, nil
}

func (item musicItem) candidate() (candidate, bool) {
	if item.PlaylistItemData.VideoID == "" || len(item.FlexColumns) < 2 ||
		strings.HasSuffix(item.DisplayPolicy, "GREY_OUT") {
		return candidate{}, false
	}
	var title strings.Builder
	for _, r := range item.FlexColumns[0].Column.Text.Runs {
		title.WriteString(r.Text)
	}
	c := candidate{ID: item.PlaylistItemData.VideoID, Title: title.String(), Music: true}
	part := 0
	for _, r := range item.FlexColumns[1].Column.Text.Runs {
		switch {
		case r.Text == " • ":
			part++
		case part == 0 && r.Text != ", " && r.Text != " & ":
			c.Artists = append(c.Artists, r.Text)
		case r.pageType() == "MUSIC_PAGE_TYPE_ALBUM":
			c.Album = r.Text
		default:
			if ms, ok := parseClock(r.Text); ok {
				c.DurationMs = ms
			}
		}
	}
	c.Channel = strings.Join(c.Artists, ", ")
	for _, b := range item.Badges {
		if b.Badge.Icon.IconType == "MUSIC_EXPLICIT_BADGE" {
			c.Explicit = true
		}
	}
	return c, c.DurationMs > 0
}

func parseClock(s string) (int, bool) {
	parts := strings.Split(s, ":")
	if len(parts) < 2 || len(parts) > 3 {
		return 0, false
	}
	sec := 0
	for _, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return 0, false
		}
		sec = sec*60 + n
	}
	return sec * 1000, true
}

func rankMusic(candidates []candidate, want Want, toleranceMs int) ([]candidate, error) {
	wantTitle := normalize(want.Title)
	wantTokens := strings.Fields(wantTitle)
	coreTokens := strings.Fields(normalize(coreTitle(want.Title)))
	var wantArtists []string
	for _, a := range append([]string{want.Artist}, want.OtherArtists...) {
		if a = normalize(a); a != "" {
			wantArtists = append(wantArtists, a)
		}
	}
	wantAlbum := normalize(want.Album)

	type scored struct {
		c     candidate
		score float64
	}
	var ok []scored
	for _, c := range candidates {
		diffMs := abs(c.DurationMs - want.DurationMs)
		if diffMs > toleranceMs {
			continue
		}
		title := normalize(c.Title)
		if wordShare(title, coreTokens) < 0.5 || wordShare(wantTitle, strings.Fields(normalize(coreTitle(c.Title)))) <= 0.5 {
			continue
		}
		if otherVersionMarker(title, wantTitle) != "" {
			continue
		}
		artists := normalize(c.Channel)
		if !containsAny(artists, wantArtists) {
			continue
		}
		score := 2*wordShare(title, wantTokens) + 2*wordShare(wantTitle, ownTitleWords(title, wantArtists)) - float64(diffMs)/float64(toleranceMs+1)
		if wantAlbum != "" && normalize(c.Album) == wantAlbum {
			score++
		}
		if want.Explicit != nil && c.Explicit != *want.Explicit {
			score -= 10
		}
		ok = append(ok, scored{c, score})
	}
	if len(ok) == 0 {
		return nil, noMatch("youtube music: no song with a matching title, artist and duration within %dms", toleranceMs)
	}
	sort.SliceStable(ok, func(i, j int) bool { return ok[i].score > ok[j].score })
	out := make([]candidate, len(ok))
	for i, s := range ok {
		out[i] = s.c
	}
	return out, nil
}

var creditWords = map[string]bool{"feat": true, "ft": true, "featuring": true, "with": true, "and": true}

func ownTitleWords(title string, artists []string) []string {
	var words []string
	for _, w := range strings.Fields(title) {
		if !creditWords[w] && !slices.ContainsFunc(artists, func(a string) bool { return containsWord(a, w) }) {
			words = append(words, w)
		}
	}
	return words
}

func containsAny(s string, phrases []string) bool {
	for _, p := range phrases {
		if containsWord(s, p) {
			return true
		}
	}
	return false
}

func findOnMusic(ctx context.Context, want Want, toleranceMs int) ([]string, error) {
	if musicSearchURL == "" {
		return nil, errMusicDisabled
	}
	candidates, err := searchMusic(ctx, want.Artist+" "+want.Title)
	if err != nil {
		return nil, err
	}
	ranked, err := rankMusic(candidates, want, toleranceMs)
	if err != nil {
		return nil, err
	}
	ids := make([]string, len(ranked))
	for i, c := range ranked {
		ids[i] = c.ID
	}
	return ids, nil
}

var errMusicDisabled = errors.New("youtube music search is off")
