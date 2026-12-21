package spotify

import (
	"context"
	"regexp"
	"strings"
)

const isrcResults = 5

type Ref struct {
	ID   string
	Name string
}

var isrcPattern = regexp.MustCompile(`^[A-Z]{2}[A-Z0-9]{3}[0-9]{7}$`)

var upcPattern = regexp.MustCompile(`^[0-9]{12,14}$`)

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

func (c *Client) TrackOfISRC(ctx context.Context, isrc string) (string, error) {
	tracks, err := c.tracksOfISRC(ctx, isrc)
	for _, t := range tracks {
		if id := strings.TrimPrefix(t.URI, "spotify:track:"); ValidID(id) {
			return id, err
		}
	}
	return "", err
}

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
