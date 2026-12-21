package spotify

import (
	"context"
	"regexp"
	"slices"
	"strings"
)

const isrcResults = 5

type Ref struct {
	ID   string
	Name string
}

var (
	isrcPattern = regexp.MustCompile(`^[A-Z]{2}[A-Z0-9]{3}[0-9]{7}$`)
	upcPattern  = regexp.MustCompile(`^[0-9]{12,14}$`)
)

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

type foundByName struct {
	Items []struct {
		Data uriName `json:"data"`
	} `json:"items"`
}

type searchResults struct {
	Tracks struct {
		Items []struct {
			Item struct {
				Data isrcTrack `json:"data"`
			} `json:"item"`
		} `json:"items"`
	} `json:"tracksV2"`
	Albums  foundByName `json:"albumsV2"`
	Artists foundByName `json:"artists"`
}

func (c *Client) search(ctx context.Context, op, term string, limit int) (searchResults, error) {
	vars := map[string]any{
		"searchTerm": term, "offset": 0, "limit": limit, "numberOfTopResults": limit,
		"includeAudiobooks": false, "includePreReleases": false,
	}
	var r struct {
		Data struct {
			SearchV2 searchResults `json:"searchV2"`
		} `json:"data"`
	}
	if err := c.run(ctx, op, vars, &r); err != nil {
		return searchResults{}, err
	}
	return r.Data.SearchV2, nil
}

func addRef(refs []Ref, kind, uri, name string) []Ref {
	id := idOf(kind, uri)
	if id == "" || slices.ContainsFunc(refs, func(r Ref) bool { return r.ID == id }) {
		return refs
	}
	return append(refs, Ref{ID: id, Name: name})
}

func (c *Client) tracksOfISRC(ctx context.Context, isrc string) ([]isrcTrack, error) {
	if !isrcPattern.MatchString(isrc) {
		return nil, nil
	}
	found, err := c.search(ctx, opTracks, "isrc:"+isrc, isrcResults)
	var tracks []isrcTrack
	for _, it := range found.Tracks.Items {
		tracks = append(tracks, it.Item.Data)
	}
	return tracks, err
}

func (c *Client) ArtistsOfISRC(ctx context.Context, isrc string) ([]Ref, error) {
	tracks, err := c.tracksOfISRC(ctx, isrc)
	var refs []Ref
	for _, t := range tracks {
		for _, a := range t.Artists.Items {
			refs = addRef(refs, "artist", a.URI, a.Profile.Name)
		}
	}
	return refs, err
}

func (c *Client) AlbumsOfISRC(ctx context.Context, isrc string) ([]Ref, error) {
	tracks, err := c.tracksOfISRC(ctx, isrc)
	var refs []Ref
	for _, t := range tracks {
		refs = addRef(refs, "album", t.AlbumOfTrack.URI, t.AlbumOfTrack.Name)
	}
	return refs, err
}

func (c *Client) TrackOfISRC(ctx context.Context, isrc string) (string, error) {
	tracks, err := c.tracksOfISRC(ctx, isrc)
	for _, t := range tracks {
		if id := idOf("track", t.URI); id != "" {
			return id, err
		}
	}
	return "", err
}

func (c *Client) AlbumsOfUPC(ctx context.Context, upc string) ([]Ref, error) {
	if !upcPattern.MatchString(upc) {
		return nil, nil
	}
	found, err := c.search(ctx, opAlbums, "upc:"+upc, isrcResults)
	var refs []Ref
	for _, it := range found.Albums.Items {
		refs = addRef(refs, "album", it.Data.URI, it.Data.Name)
	}
	return refs, err
}

func (c *Client) SearchArtists(ctx context.Context, name string, limit int) ([]Ref, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, nil
	}
	found, err := c.search(ctx, opArtists, name, limit)
	var refs []Ref
	for _, it := range found.Artists.Items {
		refs = addRef(refs, "artist", it.Data.URI, it.Data.Profile.Name)
	}
	return refs, err
}
