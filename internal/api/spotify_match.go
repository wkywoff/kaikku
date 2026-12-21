package api

import (
	"context"
	"errors"
	"slices"

	"kaikku/internal/spotify"
)

const (
	spotifyByISRC = "isrc"
	spotifyByHand = "manual"
	spotifyByName = "name"
)

type spotifyMatch struct {
	id string
	by string
}

func (s *Server) matchSpotify(ctx context.Context, id, name string) (spotifyMatch, error) {
	want := matchKey(name)
	if want == "" {
		return spotifyMatch{}, nil
	}
	named := map[string]int{}
	onTrack := map[string]int{}
	found := 0
	err := s.eachArtistISRC(id, func(isrc string) (bool, error) {
		refs, err := s.Spotify.ArtistsOfISRC(ctx, isrc)
		if err != nil || len(refs) == 0 {
			return false, err
		}
		found++
		for _, r := range refs {
			onTrack[r.ID]++
			if matchKey(r.Name) == want {
				named[r.ID]++
			}
		}
		_, n := leader(named)
		return n >= isrcVotes, nil
	})
	if err != nil {
		return spotifyMatch{}, err
	}
	if best, _ := leader(named); best != "" {
		return spotifyMatch{best, spotifyByISRC}, nil
	}
	if found >= isrcVotes {
		if only := onEveryTrack(onTrack, found); only != "" {
			return spotifyMatch{only, spotifyByISRC}, nil
		}
	}
	return s.matchSpotifyByName(ctx, id, name, want)
}

func onEveryTrack(onTrack map[string]int, tracks int) string {
	only := ""
	for id, n := range onTrack {
		if n != tracks {
			continue
		}
		if only != "" {
			return ""
		}
		only = id
	}
	return only
}

func (s *Server) matchSpotifyByName(ctx context.Context, id, name, want string) (spotifyMatch, error) {
	refs, err := s.Spotify.SearchArtists(ctx, name, nameSearchLimit)
	if err != nil {
		return spotifyMatch{}, err
	}
	var named []string
	for _, r := range refs {
		if len(named) < nameCandidates && matchKey(r.Name) == want {
			named = append(named, r.ID)
		}
	}
	if len(named) == 0 {
		return spotifyMatch{}, nil
	}
	albums, err := s.artistDiscography(id)
	if err != nil {
		return spotifyMatch{}, err
	}
	titles := map[string]bool{}
	for _, a := range albums {
		for _, k := range titleKeys(a.Title) {
			titles[k] = true
		}
	}
	var hits []string
	for _, candidate := range named {
		a, err := s.Spotify.Artist(ctx, candidate)
		if errors.Is(err, spotify.ErrNotFound) {
			continue
		}
		if err != nil {
			return spotifyMatch{}, err
		}
		if slices.ContainsFunc(a.Releases, func(t string) bool {
			return slices.ContainsFunc(titleKeys(t), func(k string) bool { return titles[k] })
		}) {
			hits = append(hits, candidate)
		}
	}
	if len(hits) == 1 {
		return spotifyMatch{hits[0], spotifyByName}, nil
	}
	return spotifyMatch{}, nil
}

func (s *Server) saveSpotifyMatch(id string, m spotifyMatch) error {
	_, err := s.DB.Exec(
		`INSERT INTO spotify_artists (deezer_id, spotify_id, matched_by) VALUES ($1, NULLIF($2, ''), $3)
		 ON CONFLICT (deezer_id) DO UPDATE SET spotify_id = EXCLUDED.spotify_id, matched_by = EXCLUDED.matched_by,
		        matched_at = now(), stats_at = NULL
		  WHERE spotify_artists.matched_by <> $4`, id, m.id, m.by, spotifyByHand)
	if err != nil {
		return err
	}
	_, err = s.DB.Exec(`DELETE FROM spotify_deezer WHERE spotify_id = $1 AND deezer_id IS NULL`, m.id)
	return err
}
