package spotify

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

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
	Upcoming         *Upcoming
	QueryError       error
}

type Link struct {
	Name string `json:"name"`
	URL  string `json:"url"`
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
	Stats          *artistStats  `json:"stats"`
	PreRelease     *announcement `json:"preRelease"`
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
		Upcoming: e.PreRelease.upcoming(),
	}
	if e.Stats != nil {
		a.Followers, a.MonthlyListeners = e.Stats.Followers, e.Stats.MonthlyListeners
	}
	for _, r := range e.RelatedContent.RelatedArtists.Items {
		rid := idOf("artist", r.URI)
		if rid != "" && rid != id && r.Profile.Name != "" {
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
