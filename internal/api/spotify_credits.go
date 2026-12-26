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

	"kaikku/internal/deezer"
	"kaikku/internal/spotify"
)

const (
	creditsTTL   = 30 * 24 * time.Hour
	noCreditsTTL = 24 * time.Hour
)

func creditsKeptFor(c *spotify.Credits) time.Duration {
	if len(c.People) == 0 {
		return noCreditsTTL
	}
	return creditsTTL
}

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
	var performers []deezer.ArtistRef
	if t, err := s.deezerOrSavedTrack(id); err == nil {
		tracks := []deezer.Track{*t}
		s.overlayFor(nil, nil, tracks)
		performers = trackArtists(tracks[0])
	}
	writeJSON(w, http.StatusOK, s.linkCredits(credits, performers))
}

func (s *Server) trackCredits(ctx context.Context, id string) (*spotify.Credits, error) {
	spotifyID, err := s.knownSpotifyTrack(id)
	if err != nil {
		return nil, err
	}
	var raw []byte
	var savedFor string
	var checked time.Time
	err = s.DB.QueryRow(`SELECT coalesce(spotify_id, ''), credits, checked_at FROM spotify_credits WHERE deezer_id = $1`, id).
		Scan(&savedFor, &raw, &checked)
	switch {
	case err == nil && (spotifyID == "" || spotifyID == savedFor):
		var c spotify.Credits
		if err := json.Unmarshal(raw, &c); err != nil {
			return nil, err
		}
		if time.Since(checked) < creditsKeptFor(&c) {
			return &c, nil
		}
	case err != nil && !errors.Is(err, sql.ErrNoRows):
		return nil, err
	}
	if spotifyID == "" {
		if spotifyID, err = s.spotifyTrackByISRC(ctx, id); err != nil {
			return nil, err
		}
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

func (s *Server) forgetAlbumCredits(albumID string) error {
	_, err := s.DB.Exec(
		`DELETE FROM spotify_credits WHERE deezer_id IN (SELECT jsonb_object_keys(tracks) FROM spotify_albums WHERE deezer_id = $1)`, albumID)
	return err
}

func (s *Server) knownSpotifyTrack(id string) (string, error) {
	var known string
	err := s.DB.QueryRow(`
		SELECT spotify_id FROM (
			SELECT 1 AS rank, spotify_id FROM spotify_tracks WHERE deezer_id = $1
			UNION ALL
			SELECT CASE WHEN matched_by = $2 THEN 0 ELSE 2 END, tracks->>$1 FROM spotify_albums
			 WHERE tracks ? $1 AND spotify_id IS NOT NULL) x
		 ORDER BY rank, spotify_id
		 LIMIT 1`, id, spotifyByHand).Scan(&known)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return known, err
}

func (s *Server) spotifyTrackByISRC(ctx context.Context, id string) (string, error) {
	t, err := s.deezerOrSavedTrack(id)
	if err != nil {
		return "", err
	}
	if t.ISRC == "" {
		return "", nil
	}
	return s.Spotify.TrackOfISRC(ctx, t.ISRC)
}

func trackArtists(t deezer.Track) []deezer.ArtistRef {
	if len(t.Contributors) > 0 {
		return t.Contributors
	}
	return []deezer.ArtistRef{{ID: t.ArtistID, Name: t.Artist}}
}

func (s *Server) deezerArtistsOf(spotifyIDs []string) map[string]string {
	out := map[string]string{}
	if len(spotifyIDs) == 0 {
		return out
	}
	rows, err := s.DB.Query(`
		SELECT spotify_id, deezer_id FROM (
			SELECT CASE WHEN matched_by = $2 THEN 0 ELSE 1 END AS rank, spotify_id, deezer_id FROM spotify_artists WHERE spotify_id = ANY($1)
			UNION ALL
			SELECT 2, spotify_id, deezer_id FROM spotify_deezer WHERE spotify_id = ANY($1) AND deezer_id IS NOT NULL) x
		 ORDER BY rank, deezer_id`, pq.Array(spotifyIDs), spotifyByHand)
	if err != nil {
		log.Printf("deezer artists of spotify ones: %v", err)
		return out
	}
	defer closeRows("deezer artists of spotify ones", rows)
	for rows.Next() {
		var sp, dz string
		if rows.Scan(&sp, &dz) == nil && out[sp] == "" {
			out[sp] = dz
		}
	}
	return out
}

func (s *Server) linkCredits(c *spotify.Credits, performers []deezer.ArtistRef) creditsReply {
	out := creditsReply{Sources: c.Sources, People: make([]creditPerson, 0, len(c.People))}
	var ids []string
	for _, p := range c.People {
		if p.Artist != "" {
			ids = append(ids, p.Artist)
		}
	}
	deezerOf := s.deezerArtistsOf(ids)
	for _, p := range c.People {
		person := creditPerson{Credit: p, DeezerID: deezerOf[p.Artist]}
		for _, a := range performers {
			if a.ID == "" || a.Name == "" {
				continue
			}
			if a.ID == person.DeezerID || matchKey(a.Name) == matchKey(p.Name) {
				person.DeezerID, person.Name = a.ID, a.Name
				break
			}
		}
		out.People = append(out.People, person)
	}
	return out
}
