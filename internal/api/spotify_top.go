package api

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"slices"
	"time"

	"kaikku/internal/deezer"
	"kaikku/internal/spotify"
)

const (
	topTracksBatch   = 40
	topTracksPasses  = 10
	topTracksRecheck = 30 * 24 * time.Hour
)

func (s *Server) spotifyTop(id string) []deezer.Track {
	if s.Spotify == nil || !validDeezerID(id) {
		return nil
	}
	rows, err := s.DB.Query(`
		SELECT t.meta, coalesce((e.item->>'plays')::bigint, 0)
		  FROM spotify_artists s
		 CROSS JOIN LATERAL jsonb_array_elements(s.top) WITH ORDINALITY AS e(item, n)
		  JOIN spotify_tracks t ON t.spotify_id = e.item->>'id'
		 WHERE s.deezer_id = $1 AND s.spotify_id IS NOT NULL AND t.meta IS NOT NULL
		 ORDER BY e.n`, id)
	if err != nil {
		log.Printf("spotify top of %s: %v", id, err)
		return nil
	}
	defer closeRows("spotify top", rows)
	var out []deezer.Track
	for rows.Next() {
		var meta []byte
		var plays int64
		var t deezer.Track
		if rows.Scan(&meta, &plays) != nil || json.Unmarshal(meta, &t) != nil || t.ID == "" {
			continue
		}
		t.Plays = plays
		if !slices.ContainsFunc(out, func(x deezer.Track) bool { return x.ID == t.ID }) {
			out = append(out, t)
		}
	}
	return out
}

func topJSON(a *spotify.Artist) string {
	if a == nil || len(a.Top) == 0 {
		return "[]"
	}
	b, err := json.Marshal(a.Top)
	if err != nil {
		return "[]"
	}
	return string(b)
}

func (s *Server) resolveTopTracks(ctx context.Context) {
	for range topTracksPasses {
		if full := s.topTracksBatch(ctx, ""); !full {
			return
		}
	}
}

func (s *Server) resolveTopOf(id string) {
	ctx, cancel := context.WithTimeout(context.Background(), topLimit*spotifyTimeout)
	defer cancel()
	s.topTracksBatch(ctx, id)
}

func (s *Server) topTracksBatch(ctx context.Context, artistID string) bool {
	rows, err := s.DB.Query(`
		SELECT DISTINCT ON (e.item->>'id') e.item->>'id', COALESCE(t.isrc, '')
		  FROM spotify_artists s
		 CROSS JOIN LATERAL jsonb_array_elements(s.top) AS e(item)
		  LEFT JOIN spotify_tracks t ON t.spotify_id = e.item->>'id'
		 WHERE s.spotify_id IS NOT NULL AND ($2 = '' OR s.deezer_id = $2)
		   AND (t.spotify_id IS NULL OR t.checked_at < now() - $3 * interval '1 second')
		 LIMIT $1`, topTracksBatch, artistID, int(topTracksRecheck.Seconds()))
	if err != nil {
		log.Printf("spotify top: %v", err)
		return false
	}
	type pending struct{ id, isrc string }
	var todo []pending
	for rows.Next() {
		var p pending
		if rows.Scan(&p.id, &p.isrc) == nil && spotify.ValidID(p.id) {
			todo = append(todo, p)
		}
	}
	closeRows("spotify top", rows)
	for _, p := range todo {
		if ctx.Err() != nil {
			return false
		}
		cctx, cancel := context.WithTimeout(ctx, spotifyTimeout)
		err := s.resolveTopTrack(cctx, p.id, p.isrc)
		cancel()
		if err != nil {
			log.Printf("spotify top: track %s: %v (next pass later)", p.id, err)
			return false
		}
	}
	return len(todo) == topTracksBatch
}

func (s *Server) resolveTopTrack(ctx context.Context, spotifyID, isrc string) error {
	if isrc == "" {
		var err error
		isrc, err = s.Spotify.ISRC(ctx, spotifyID)
		if err != nil && !errors.Is(err, spotify.ErrNotFound) {
			return err
		}
	}
	var deezerID, meta any
	if isrc != "" {
		t, err := s.Deezer.GetTrack("isrc:" + isrc)
		switch {
		case goneFromDeezer(err):
		case err != nil:
			return err
		case validDeezerID(t.ID):
			b, err := json.Marshal(t)
			if err != nil {
				return err
			}
			deezerID, meta = t.ID, string(b)
		}
	}
	_, err := s.DB.Exec(
		`INSERT INTO spotify_tracks (spotify_id, isrc, deezer_id, meta) VALUES ($1, $2, $3, $4)
		 ON CONFLICT (spotify_id) DO UPDATE SET isrc = EXCLUDED.isrc, deezer_id = EXCLUDED.deezer_id,
		        meta = EXCLUDED.meta, checked_at = now()`,
		spotifyID, isrc, deezerID, meta)
	return err
}

func withTopPlays(tracks, spotifyTop []deezer.Track) {
	plays := make(map[string]int64, len(spotifyTop))
	for _, t := range spotifyTop {
		plays[t.ID] = t.Plays
	}
	for i := range tracks {
		if n := plays[tracks[i].ID]; n > 0 {
			tracks[i].Plays = n
		}
	}
}
