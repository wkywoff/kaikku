package spotify

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"time"
)

type Upcoming struct {
	ID        string          `json:"id"`
	Title     string          `json:"title"`
	Type      string          `json:"type"`
	CoverURL  string          `json:"cover,omitempty"`
	ReleaseAt time.Time       `json:"release_at"`
	LocalDay  string          `json:"local_day,omitempty"`
	Day       string          `json:"day,omitempty"`
	AlbumID   string          `json:"album_id,omitempty"`
	UPC       string          `json:"upc,omitempty"`
	DeezerID  string          `json:"deezer_id,omitempty"`
	Label     string          `json:"label,omitempty"`
	Copyright []string        `json:"copyright_lines,omitempty"`
	Tracks    []UpcomingTrack `json:"tracks,omitempty"`
}

type UpcomingTrack struct {
	Name     string           `json:"name"`
	Duration int64            `json:"ms,omitempty"`
	Explicit bool             `json:"explicit,omitempty"`
	Artists  []UpcomingArtist `json:"artists,omitempty"`
}

type UpcomingArtist struct {
	ID   string `json:"id,omitempty"`
	Name string `json:"name"`
}

var recordTypes = map[string]string{"ALBUM": "album", "EP": "ep", "SINGLE": "single", "COMPILATION": "compile"}

var coverPattern = regexp.MustCompile(`^https://i\.scdn\.co/image/ab67616d0000(?:b273|1e02|4851)([0-9a-f]{24})$`)

const widestCover = "https://i.scdn.co/image/ab67616d0000b273"

type announcement struct {
	Typename    string `json:"__typename"`
	URI         string `json:"uri"`
	ReleaseDate struct {
		ISOString string `json:"isoString"`
	} `json:"releaseDate"`
	Timezone string `json:"timezone"`
	Content  struct {
		URI       string `json:"uri"`
		Name      string `json:"name"`
		Type      string `json:"type"`
		Copyright string `json:"copyright"`
		CoverArt  struct {
			Sources []struct {
				URL string `json:"url"`
			} `json:"sources"`
		} `json:"coverArt"`
		Tracks struct {
			Items []struct {
				Name     string `json:"name"`
				Duration struct {
					TotalMilliseconds int64 `json:"totalMilliseconds"`
				} `json:"duration"`
				ContentRating struct {
					Label string `json:"label"`
				} `json:"contentRating"`
				Artists struct {
					Items []struct {
						Data uriName `json:"data"`
					} `json:"items"`
				} `json:"artists"`
			} `json:"items"`
		} `json:"tracks"`
	} `json:"preReleaseContent"`
}

func (a *announcement) upcoming() *Upcoming {
	if a == nil {
		return nil
	}
	id := idOf("prerelease", a.URI)
	releaseAt, err := time.Parse(time.RFC3339, a.ReleaseDate.ISOString)
	if id == "" || a.Content.Name == "" || err != nil {
		return nil
	}
	u := &Upcoming{
		ID: id, Title: a.Content.Name, Type: recordTypes[a.Content.Type], CoverURL: a.cover(),
		ReleaseAt: releaseAt, LocalDay: dayOfLocalMidnight(releaseAt, a.Timezone), AlbumID: idOf("album", a.Content.URI),
	}
	if line := strings.TrimSpace(a.Content.Copyright); line != "" {
		u.Copyright = []string{line}
	}
	if u.Type == "" {
		u.Type = "album"
	}
	for _, it := range a.Content.Tracks.Items {
		t := UpcomingTrack{Name: it.Name, Duration: it.Duration.TotalMilliseconds, Explicit: it.ContentRating.Label == "EXPLICIT"}
		for _, x := range it.Artists.Items {
			if x.Data.Profile.Name != "" {
				t.Artists = append(t.Artists, UpcomingArtist{ID: idOf("artist", x.Data.URI), Name: x.Data.Profile.Name})
			}
		}
		u.Tracks = append(u.Tracks, t)
	}
	return u
}

func dayOfLocalMidnight(at time.Time, timezone string) string {
	zone, err := time.LoadLocation(timezone)
	if timezone == "" || err != nil {
		return ""
	}
	local := at.In(zone)
	if local.Hour() != 0 || local.Minute() != 0 {
		return ""
	}
	return local.Format(time.DateOnly)
}

func (a *announcement) cover() string {
	for _, s := range a.Content.CoverArt.Sources {
		if m := coverPattern.FindStringSubmatch(s.URL); m != nil {
			return widestCover + m[1]
		}
	}
	return ""
}

func (c *Client) Upcoming(ctx context.Context, id string) (*Upcoming, error) {
	if !ValidID(id) {
		return nil, ErrNotFound
	}
	var r struct {
		Data struct {
			Lookup []struct {
				Data announcement `json:"data"`
			} `json:"lookup"`
		} `json:"data"`
	}
	if err := c.run(ctx, opUpcoming, map[string]any{"uri": "spotify:prerelease:" + id}, &r); err != nil {
		return nil, err
	}
	if len(r.Data.Lookup) == 0 || r.Data.Lookup[0].Data.Typename == "NotFound" {
		return nil, ErrNotFound
	}
	u := r.Data.Lookup[0].Data.upcoming()
	if u == nil {
		return nil, errors.New("spotify: unreadable announcement")
	}
	return u, nil
}
