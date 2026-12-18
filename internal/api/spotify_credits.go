package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"time"

	"github.com/lib/pq"

	"kaikku/internal/spotify"
)

const creditsTTL = 30 * 24 * time.Hour

type creditPerson struct {
	spotify.Credit
	DeezerID string `json:"artist_id,omitempty"`
}

type creditsReply struct {
	Sources []string       `json:"sources"`
	People  []creditPerson `json:"people"`
}

func (s *Server) handleTrackCredits(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !validDeezerID(id) {
		writeError(w, http.StatusBadRequest, "invalid deezer id")
		return
	}
	if s.Spotify == nil {
		writeJSON(w, http.StatusOK, creditsReply{Sources: []string{}, People: []creditPerson{}})
		return
	}
	ctx, cancel := context.WithTimeout(spotify.Interactive(r.Context()), spotifyTimeout)
	defer cancel()
	credits, err := s.trackCredits(ctx, id)
	if goneFromDeezer(err) {
		writeError(w, http.StatusNotFound, "track not found")
		return
	}
	if err != nil {
		log.Printf("credits of %s: %v", id, err)
		writeError(w, http.StatusBadGateway, "could not reach Spotify")
		return
	}
	writeJSON(w, http.StatusOK, s.linkCredits(credits))
}

func (s *Server) trackCredits(ctx context.Context, id string) (*spotify.Credits, error) {
	var raw []byte
	var checked time.Time
	err := s.DB.QueryRow(`SELECT credits, checked_at FROM spotify_credits WHERE deezer_id = $1`, id).Scan(&raw, &checked)
	switch {
	case err == nil && time.Since(checked) < creditsTTL:
		var c spotify.Credits
		if err := json.Unmarshal(raw, &c); err != nil {
			return nil, err
		}
		return &c, nil
	case err != nil && !errors.Is(err, sql.ErrNoRows):
		return nil, err
	}
	spotifyID, err := s.spotifyTrackOf(ctx, id)
	if err != nil {
		return nil, err
	}
	credits := &spotify.Credits{Sources: []string{}, People: []spotify.Credit{}}
	if spotifyID != "" {
		got, err := s.Spotify.Credits(ctx, spotifyID)
		switch {
		case err == nil:
			credits = got
		case !errors.Is(err, spotify.ErrNotFound):
			return nil, err
		}
	}
	b, err := json.Marshal(credits)
	if err != nil {
		return nil, err
	}
	_, err = s.DB.Exec(
		`INSERT INTO spotify_credits (deezer_id, spotify_id, credits) VALUES ($1, NULLIF($2, ''), $3)
		 ON CONFLICT (deezer_id) DO UPDATE SET spotify_id = EXCLUDED.spotify_id, credits = EXCLUDED.credits, checked_at = now()`,
		id, spotifyID, b)
	return credits, err
}

func (s *Server) spotifyTrackOf(ctx context.Context, id string) (string, error) {
	var known string
	err := s.DB.QueryRow(`SELECT spotify_id FROM spotify_tracks WHERE deezer_id = $1 LIMIT 1`, id).Scan(&known)
	if err == nil {
		return known, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	t, err := s.Deezer.GetTrack(id)
	if err != nil {
		return "", err
	}
	if t.ISRC == "" {
		return "", nil
	}
	return s.Spotify.TrackOfISRC(ctx, t.ISRC)
}

func (s *Server) linkCredits(c *spotify.Credits) creditsReply {
	out := creditsReply{Sources: c.Sources, People: make([]creditPerson, 0, len(c.People))}
	var ids []string
	for _, p := range c.People {
		if p.Artist != "" {
			ids = append(ids, p.Artist)
		}
	}
	deezerOf := map[string]string{}
	if len(ids) > 0 {
		rows, err := s.DB.Query(`
			SELECT spotify_id, deezer_id FROM spotify_artists WHERE spotify_id = ANY($1)
			UNION ALL
			SELECT spotify_id, deezer_id FROM spotify_deezer WHERE spotify_id = ANY($1) AND deezer_id IS NOT NULL`, pq.Array(ids))
		if err != nil {
			log.Printf("credits: artists: %v", err)
		} else {
			for rows.Next() {
				var sp, dz string
				if rows.Scan(&sp, &dz) == nil && deezerOf[sp] == "" {
					deezerOf[sp] = dz
				}
			}
			closeRows("credits: artists", rows)
		}
	}
	for _, p := range c.People {
		out.People = append(out.People, creditPerson{Credit: p, DeezerID: deezerOf[p.Artist]})
	}
	return out
}
