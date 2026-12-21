package api

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"time"

	"kaikku/internal/deezer"
	"kaikku/internal/spotify"
)

const (
	relatedLimit        = 20
	relatedBatch        = 40
	relatedPasses       = 10
	relatedRetryMiss    = 30 * 24 * time.Hour
	relatedISRCSearches = 2
)

type ownership int

const (
	ownershipUnknown ownership = iota
	ownershipConfirmed
	ownershipNamesake
)

func (s *Server) relatedArtists(id string) ([]deezer.Artist, error) {
	fromDeezer, err := s.deezerRelated(id)
	fromSpotify := s.spotifyRelated(id)
	if len(fromSpotify) == 0 {
		return fromDeezer, err
	}
	if err != nil {
		log.Printf("related of %s: deezer: %v", id, err)
	}
	out := make([]deezer.Artist, 0, relatedLimit)
	seen := map[string]bool{id: true}
	for _, list := range [][]deezer.Artist{fromSpotify, fromDeezer} {
		for _, a := range list {
			if len(out) < relatedLimit && !seen[a.ID] {
				seen[a.ID] = true
				out = append(out, a)
			}
		}
	}
	return out, nil
}

func (s *Server) deezerRelated(id string) ([]deezer.Artist, error) {
	return storedCached(s, "related:"+id, relatedTTL, func() ([]deezer.Artist, error) {
		return s.Deezer.GetArtistRelated(id, relatedLimit)
	})
}

func (s *Server) spotifyRelated(id string) []deezer.Artist {
	if s.Spotify == nil || !validDeezerID(id) {
		return nil
	}
	rows, err := s.DB.Query(`
		SELECT d.deezer_id, d.deezer_name, COALESCE(NULLIF(r.item->>'avatar', ''), d.deezer_pic)
		  FROM spotify_artists s
		 CROSS JOIN LATERAL jsonb_array_elements(s.related) WITH ORDINALITY AS r(item, n)
		  JOIN spotify_deezer d ON d.spotify_id = r.item->>'id'
		 WHERE s.deezer_id = $1 AND s.spotify_id IS NOT NULL AND d.deezer_id IS NOT NULL
		 ORDER BY r.n`, id)
	if err != nil {
		log.Printf("related of %s: spotify: %v", id, err)
		return nil
	}
	defer closeRows("spotify related", rows)
	var out []deezer.Artist
	for rows.Next() {
		var a deezer.Artist
		if rows.Scan(&a.ID, &a.Name, &a.PictureURL) == nil {
			out = append(out, a)
		}
	}
	return out
}

func (s *Server) resolveRelatedArtists(ctx context.Context) {
	for range relatedPasses {
		if full := s.relatedBatch(ctx); !full {
			return
		}
	}
}

func (s *Server) relatedBatch(ctx context.Context) bool {
	rows, err := s.DB.Query(`
		SELECT r.item->>'id', min(r.item->>'name')
		  FROM spotify_artists s
		 CROSS JOIN LATERAL jsonb_array_elements(s.related) AS r(item)
		 WHERE s.spotify_id IS NOT NULL
		   AND NOT EXISTS (
		       SELECT 1 FROM spotify_deezer d WHERE d.spotify_id = r.item->>'id'
		          AND (d.deezer_id IS NOT NULL OR d.checked_at > now() - $2 * interval '1 second'))
		 GROUP BY 1
		 ORDER BY random()
		 LIMIT $1`, relatedBatch, int(relatedRetryMiss.Seconds()))
	if err != nil {
		log.Printf("spotify related: %v", err)
		return false
	}
	var todo []spotify.Related
	for rows.Next() {
		var r spotify.Related
		if rows.Scan(&r.ID, &r.Name) == nil && spotify.ValidID(r.ID) {
			todo = append(todo, r)
		}
	}
	closeRows("spotify related", rows)
	done := workThrough(ctx, "spotify related", todo, s.resolveRelated)
	return done && len(todo) == relatedBatch
}

func (s *Server) forgetRelated(deezerID, spotifyID string) error {
	_, err := s.DB.Exec(`DELETE FROM spotify_deezer WHERE deezer_id = $1 OR spotify_id = $2`, deezerID, spotifyID)
	return err
}

func (s *Server) resolveRelated(ctx context.Context, r spotify.Related) error {
	a, err := s.resolveSpotifyArtist(ctx, r)
	if err != nil {
		return fmt.Errorf("%s (%s): %w", r.ID, r.Name, err)
	}
	_, err = s.DB.Exec(
		`INSERT INTO spotify_deezer (spotify_id, deezer_id, deezer_name, deezer_pic) VALUES ($1, NULLIF($2, ''), $3, $4)
		 ON CONFLICT (spotify_id) DO UPDATE SET deezer_id = EXCLUDED.deezer_id, deezer_name = EXCLUDED.deezer_name,
		        deezer_pic = EXCLUDED.deezer_pic, checked_at = now()`,
		r.ID, a.ID, a.Name, a.PictureURL)
	return err
}

func (s *Server) resolveSpotifyArtist(ctx context.Context, r spotify.Related) (deezer.Artist, error) {
	var known string
	err := s.DB.QueryRow(
		`SELECT deezer_id FROM spotify_artists WHERE spotify_id = $1 ORDER BY matched_by = $2 DESC, deezer_id LIMIT 1`, r.ID, spotifyByHand,
	).Scan(&known)
	switch {
	case err == nil:
		a, err := s.artistInfo(known)
		if goneFromDeezer(err) {
			return deezer.Artist{}, nil
		}
		return a, err
	case !errors.Is(err, sql.ErrNoRows):
		return deezer.Artist{}, err
	}
	want := matchKey(r.Name)
	if want == "" {
		return deezer.Artist{}, nil
	}
	found, err := s.Deezer.SearchArtists(r.Name, nameSearchLimit)
	if err != nil {
		return deezer.Artist{}, err
	}
	var named, unknown []deezer.Artist
	for _, a := range found {
		if len(named) == nameCandidates || !validDeezerID(a.ID) || matchKey(a.Name) != want {
			continue
		}
		row, err := s.spotifyRowOf(a.ID)
		if err != nil {
			return deezer.Artist{}, err
		}
		if row == nil || row.matchedBy != spotifyByHand {
			named = append(named, a)
		}
	}
	for _, a := range named {
		owner, err := s.ownsOnSpotify(ctx, a.ID, r.ID, want)
		if goneFromDeezer(err) {
			continue
		}
		if err != nil {
			return deezer.Artist{}, err
		}
		switch owner {
		case ownershipConfirmed:
			return a, nil
		case ownershipUnknown:
			unknown = append(unknown, a)
		}
	}
	if len(named) == 1 && len(unknown) == 1 {
		return unknown[0], nil
	}
	return deezer.Artist{}, nil
}

func (s *Server) ownsOnSpotify(ctx context.Context, deezerID, spotifyID, want string) (ownership, error) {
	owner, searches := ownershipUnknown, 0
	err := s.eachArtistISRC(deezerID, func(isrc string) (bool, error) {
		refs, err := s.Spotify.ArtistsOfISRC(ctx, isrc)
		if err != nil {
			return false, err
		}
		searches++
		for _, r := range refs {
			if r.ID == spotifyID {
				owner = ownershipConfirmed
				return true, nil
			}
			if matchKey(r.Name) == want {
				owner = ownershipNamesake
			}
		}
		return searches == relatedISRCSearches, nil
	})
	return owner, err
}
