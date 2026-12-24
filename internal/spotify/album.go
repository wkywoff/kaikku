package spotify

import (
	"context"
	"errors"
	"strconv"
	"strings"
)

const (
	albumPage  = 50
	albumPages = 6
)

type Album struct {
	ID        string
	Name      string
	Label     string
	Day       string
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
					Typename string `json:"__typename"`
					Name     string `json:"name"`
					Label    string `json:"label"`
					Date     struct {
						ISOString string `json:"isoString"`
						Precision string `json:"precision"`
					} `json:"date"`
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
			if u.Date.Precision == "DAY" {
				a.Day, _, _ = strings.Cut(u.Date.ISOString, "T")
			}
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
				ID: idOf("track", t.URI), Name: t.Name, Plays: plays,
				Duration: t.Duration.TotalMilliseconds, Disc: t.DiscNumber, Number: t.TrackNumber,
			})
		}
		if len(a.Tracks) >= u.TracksV2.TotalCount || len(u.TracksV2.Items) < albumPage {
			break
		}
	}
	return a, nil
}
