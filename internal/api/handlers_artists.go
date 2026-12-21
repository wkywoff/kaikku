package api

import (
	"database/sql"
	"log"
	"net/http"

	"kaikku/internal/models"
)

func (s *Server) handleGetArtist(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var a models.Artist
	var header sql.NullString
	err := s.DB.QueryRow(`SELECT id, name, deezer_id, picture_key, edited, picture_custom, header_key, header_hidden FROM artists WHERE id = $1`, id).
		Scan(&a.ID, &a.Name, &a.DeezerID, &a.PictureKey, &a.Edited, &a.PictureCustom, &header, &a.HeaderHidden)
	if err == sql.ErrNoRows {
		writeError(w, http.StatusNotFound, "artist not found")
		return
	} else if err != nil {
		serverError(w, r, "query failed", err)
		return
	}
	if a.PictureCustom && a.PictureKey != nil {
		a.ImageURL = "/media/" + *a.PictureKey
	} else if s.Deezer != nil && !isLocalID(a.DeezerID) {
		if dz, err := s.Deezer.GetArtist(a.DeezerID); err != nil {
			log.Printf("artist %s: picture: %v", id, err)
		} else {
			a.ImageURL = dz.PictureURL
		}
	}
	if header.Valid {
		a.HeaderURL, a.HeaderCustom = "/media/"+header.String, true
	}
	a.SpotifyHeader = s.spotifyProfile(a.DeezerID).header
	writeJSON(w, http.StatusOK, a)
}
