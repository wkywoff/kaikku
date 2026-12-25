package api

import (
	"database/sql"
	"errors"
	"log"
	"net/http"

	"kaikku/internal/deezer"
	"kaikku/internal/lyrics"
)

func (s *Server) EnableLyrics(lrcred *lyrics.LRCRed) {
	providers := []lyrics.Provider{&lyrics.Deezer{}, lyrics.LRCLIB{}}
	if lrcred != nil {
		providers = append([]lyrics.Provider{*lrcred}, providers...)
	}
	s.Lyrics = &lyrics.Service{DB: s.DB, Providers: providers}
}

func (s *Server) handleLyrics(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !validCatalogID(id) {
		writeError(w, http.StatusBadRequest, "bad track id")
		return
	}
	if s.Lyrics == nil {
		writeJSON(w, http.StatusOK, map[string]any{"lyrics": nil})
		return
	}
	if isLocalID(id) {
		s.ownLyrics(w, r, id)
		return
	}
	tr, err := s.deezerOrSavedTrack(id)
	if err != nil {
		writeDeezerError(w, "track", err)
		return
	}
	l, err := s.Lyrics.Get(r.Context(), lyrics.Track{
		DeezerID: id,
		ISRC:     tr.ISRC,
		Artist:   tr.Artist,
		Title:    tr.Title,
		Album:    tr.Album,
		Duration: float64(tr.DurationMs) / 1000,
		Fresh:    deezer.FreshRelease(s.releaseDateOf(tr)),
	})
	if err != nil {
		writeError(w, http.StatusBadGateway, "lyrics sources unavailable")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"lyrics": l})
}

func (s *Server) releaseDateOf(t *deezer.Track) string {
	if a, ok := s.Deezer.CachedAlbum(t.AlbumID); ok {
		return a.ReleaseDate
	}
	var date string
	err := s.DB.QueryRow(`SELECT coalesce(to_char(release_date, 'YYYY-MM-DD'), '') FROM ingest_jobs WHERE source_ref = $1`, "deezer:"+t.ID).Scan(&date)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		log.Printf("release date of %s: %v", t.ID, err)
	}
	return date
}

func (s *Server) ownLyrics(w http.ResponseWriter, r *http.Request, id string) {
	if tracks, err := s.localTracks(viewerOf(r), []string{id}); err != nil {
		serverError(w, r, "query failed", err)
		return
	} else if len(tracks) == 0 {
		writeError(w, http.StatusNotFound, "track not found")
		return
	}
	l, err := s.Lyrics.Stored(r.Context(), id)
	if err != nil {
		serverError(w, r, "query failed", err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"lyrics": l})
}
