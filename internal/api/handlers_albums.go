package api

import (
	"database/sql"
	"log"
	"net/http"

	"kaikku/internal/deezer"
	"kaikku/internal/models"
)

func (s *Server) handleGetAlbum(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var a models.Album
	var credited bool
	err := s.DB.QueryRow(
		`SELECT id, artist_id, title, cover_key, to_char(released_at, 'YYYY-MM-DD'), deezer_id, record_type, edited, cover_custom,
		        hidden, artist_ids IS NOT NULL OR tracklist IS NOT NULL, version_of
		   FROM albums WHERE id = $1`, id,
	).Scan(&a.ID, &a.ArtistID, &a.Title, &a.CoverKey, &a.ReleasedAt, &a.DeezerID, &a.RecordType, &a.Edited, &a.CoverCustom,
		&a.Hidden, &credited, &a.VersionOf)
	if err == sql.ErrNoRows {
		writeError(w, http.StatusNotFound, "album not found")
		return
	} else if err != nil {
		serverError(w, r, "query failed", err)
		return
	}
	a.Edited = a.Edited || credited
	a.Artists = []deezer.ArtistRef{}
	if a.CoverCustom && a.CoverKey != nil {
		a.ImageURL = "/media/" + *a.CoverKey
	}
	if al, err := s.albumAsSeen(a.DeezerID); err != nil {
		log.Printf("album %s: artists: %v", id, err)
	} else {
		a.Artists = albumRefs(al)
		a.Title = al.Title
		if nullableDate(al.ReleaseDate) != nil {
			a.ReleasedAt = &al.ReleaseDate
		}
		if al.RecordType != "" {
			a.RecordType = &al.RecordType
		}
		if a.ImageURL == "" {
			a.ImageURL = al.CoverURL
		}
	}
	writeJSON(w, http.StatusOK, a)
}

func (s *Server) handleDeleteAlbum(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")

	tx, err := s.DB.Begin()
	if err != nil {
		serverError(w, r, "delete failed", err)
		return
	}
	defer tx.Rollback()

	var keys, audio []string
	var coverKey sql.NullString
	err = tx.QueryRow(`SELECT cover_key FROM albums WHERE id = $1 FOR UPDATE`, id).Scan(&coverKey)
	if err == sql.ErrNoRows {
		writeError(w, http.StatusNotFound, "album not found")
		return
	} else if err != nil {
		serverError(w, r, "query failed", err)
		return
	}
	if coverKey.Valid {
		keys = append(keys, coverKey.String)
	}
	rows, err := tx.Query(`DELETE FROM tracks WHERE album_id = $1 RETURNING storage_key`, id)
	if err != nil {
		serverError(w, r, "delete failed", err)
		return
	}
	for rows.Next() {
		var k string
		if rows.Scan(&k) == nil {
			audio = append(audio, k)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		serverError(w, r, "delete failed", err)
		return
	}

	if _, err := tx.Exec(`DELETE FROM albums WHERE id = $1`, id); err != nil {
		serverError(w, r, "delete failed", err)
		return
	}
	if err := tx.Commit(); err != nil {
		serverError(w, r, "delete failed", err)
		return
	}
	s.removeStorageFiles(append(keys, s.unreferencedAudio(audio...)...)...)
	w.WriteHeader(http.StatusNoContent)
}
