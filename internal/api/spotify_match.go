package api

import (
	"context"
	"errors"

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
	named, onTrack := map[string]int{}, map[string]int{}
	found := 0
	for isrc, err := range s.artistISRCs(id) {
		if err != nil {
			return spotifyMatch{}, err
		}
		refs, err := s.Spotify.ArtistsOfISRC(ctx, isrc)
		if err != nil {
			return spotifyMatch{}, err
		}
		if len(refs) == 0 {
			continue
		}
		found++
		for _, r := range refs {
			onTrack[r.ID]++
			if matchKey(r.Name) == want {
				named[r.ID]++
			}
		}
		if _, n := leader(named); n >= isrcVotes {
			break
		}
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
	only, err := s.pickByReleases(id, named, func(candidate string) ([]string, error) {
		a, err := s.Spotify.Artist(ctx, candidate)
		if errors.Is(err, spotify.ErrNotFound) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		return a.Releases, nil
	})
	if err != nil || only == "" {
		return spotifyMatch{}, err
	}
	return spotifyMatch{only, spotifyByName}, nil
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
