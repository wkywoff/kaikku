package api

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strings"

	"kaikku/internal/spotify"
)

func (s *Server) writeAlbumSpotifyLink(w http.ResponseWriter, r *http.Request, id string) {
	row, err := s.spotifyAlbumOf(id)
	if err != nil {
		serverError(w, r, "spotify lookup failed", err)
		return
	}
	out := spotifyLink{Checked: row != nil}
	if row != nil {
		out.SpotifyID, out.MatchedBy = row.spotifyID, row.matchedBy
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleAlbumSpotifyLink(w http.ResponseWriter, r *http.Request) {
	if id, ok := s.spotifyEditor(w, r); ok {
		s.loadSpotifyAlbum(spotify.Interactive(context.Background()), id)
		s.writeAlbumSpotifyLink(w, r, id)
	}
}

func (s *Server) handlePutAlbumSpotifyLink(w http.ResponseWriter, r *http.Request) {
	id, ok := s.spotifyEditor(w, r)
	if !ok {
		return
	}
	var req struct {
		Link string `json:"link"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid body")
		return
	}
	spotifyID := ""
	if strings.TrimSpace(req.Link) != "" {
		var valid bool
		if spotifyID, valid = spotify.AlbumIDFrom(req.Link); !valid {
			writeError(w, http.StatusBadRequest, "a Spotify album link is required")
			return
		}
		ctx, cancel := context.WithTimeout(spotify.Interactive(r.Context()), spotifyTimeout)
		defer cancel()
		if _, err := s.Spotify.Album(ctx, spotifyID); errors.Is(err, spotify.ErrNotFound) {
			writeError(w, http.StatusBadRequest, "there is no such album on Spotify")
			return
		} else if err != nil {
			log.Printf("spotify link of album %s: %v", id, err)
			writeError(w, http.StatusBadGateway, "could not reach Spotify")
			return
		}
	}
	if err := s.forgetAlbumCredits(id); err != nil {
		serverError(w, r, "could not save", err)
		return
	}
	if _, err := s.DB.Exec(
		`INSERT INTO spotify_albums (deezer_id, spotify_id, matched_by) VALUES ($1, NULLIF($2, ''), $3)
		 ON CONFLICT (deezer_id) DO UPDATE SET spotify_id = EXCLUDED.spotify_id, matched_by = EXCLUDED.matched_by,
		        label = '', copyright = '[]', plays = '{}', tracks = '{}', matched_at = now(), stats_at = NULL`,
		id, spotifyID, spotifyByHand); err != nil {
		serverError(w, r, "could not save", err)
		return
	}
	if spotifyID != "" {
		ctx, cancel := context.WithTimeout(spotify.Interactive(context.WithoutCancel(r.Context())), spotifyTimeout)
		if err := s.refreshSpotifyAlbum(ctx, id); err != nil {
			log.Printf("spotify album %s: %v", id, err)
		}
		cancel()
	}
	s.writeAlbumSpotifyLink(w, r, id)
}

func (s *Server) handleDeleteAlbumSpotifyLink(w http.ResponseWriter, r *http.Request) {
	id, ok := s.spotifyEditor(w, r)
	if !ok {
		return
	}
	if err := s.forgetAlbumCredits(id); err != nil {
		serverError(w, r, "could not reset", err)
		return
	}
	if _, err := s.DB.Exec(`DELETE FROM spotify_albums WHERE deezer_id = $1`, id); err != nil {
		serverError(w, r, "could not reset", err)
		return
	}
	s.loadSpotifyAlbum(spotify.Interactive(context.Background()), id)
	s.writeAlbumSpotifyLink(w, r, id)
}
