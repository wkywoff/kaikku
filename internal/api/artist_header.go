package api

import (
	"database/sql"
	"errors"
	"log"
	"net/http"
)

var headerRules = imageRules{
	dir: "headers", maxBytes: 2 << 20, minWidth: 640, minHeight: 200, maxWidth: 2660, maxHeight: maxImageSide,
	tooLarge: "header must be at most 2 MB", badSize: "header must be a JPEG from 640×200 to 2660×2048",
}

func (s *Server) spotifyHeaderOf(deezerID string) string {
	if s.Spotify == nil || !validDeezerID(deezerID) {
		return ""
	}
	var header string
	err := s.DB.QueryRow(`SELECT header_url FROM spotify_artists WHERE deezer_id = $1 AND spotify_id IS NOT NULL`, deezerID).Scan(&header)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		log.Printf("spotify header of %s: %v", deezerID, err)
	}
	return header
}

func (s *Server) handleUploadArtistHeader(w http.ResponseWriter, r *http.Request) {
	key, ok := s.saveImage(w, r, headerRules)
	if !ok {
		return
	}
	if !s.replaceArtistHeader(w, r, key, false) {
		s.removeStorageFiles(key)
		return
	}
	s.handleGetArtist(w, r)
}

func (s *Server) handleDeleteArtistHeader(w http.ResponseWriter, r *http.Request) {
	if s.replaceArtistHeader(w, r, "", r.URL.Query().Get("hide") == "1") {
		s.handleGetArtist(w, r)
	}
}

func (s *Server) replaceArtistHeader(w http.ResponseWriter, r *http.Request, key string, hidden bool) bool {
	var old sql.NullString
	err := s.DB.QueryRow(
		`UPDATE artists a SET header_key = NULLIF($1, ''), header_hidden = $2
		   FROM (SELECT header_key FROM artists WHERE id = $3) prev
		  WHERE a.id = $3 RETURNING prev.header_key`, key, hidden, r.PathValue("id"),
	).Scan(&old)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "artist not found")
		return false
	}
	if err != nil {
		serverError(w, r, "update failed", err)
		return false
	}
	if old.Valid {
		s.removeStorageFiles(old.String)
	}
	return true
}
