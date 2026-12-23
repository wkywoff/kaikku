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

type spotifyLink struct {
	SpotifyID string `json:"spotify_id"`
	MatchedBy string `json:"matched_by"`
	Checked   bool   `json:"checked"`
}

func (s *Server) spotifyEditor(w http.ResponseWriter, r *http.Request) (string, bool) {
	id := r.PathValue("id")
	if !validDeezerID(id) {
		writeError(w, http.StatusBadRequest, "invalid deezer id")
		return "", false
	}
	if s.Spotify == nil {
		writeError(w, http.StatusNotFound, "Spotify is off")
		return "", false
	}
	return id, true
}

func readSpotifyLink(w http.ResponseWriter, r *http.Request, kind string, idFrom func(link string) (string, bool)) (spotifyID string, ok bool) {
	var req struct {
		Link string `json:"link"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid body")
		return "", false
	}
	if strings.TrimSpace(req.Link) == "" {
		return "", true
	}
	if spotifyID, ok = idFrom(req.Link); !ok {
		writeError(w, http.StatusBadRequest, "a Spotify "+kind+" link is required")
	}
	return spotifyID, ok
}

func writeLinkError(w http.ResponseWriter, kind, id string, err error) {
	if errors.Is(err, spotify.ErrNotFound) {
		writeError(w, http.StatusBadRequest, "there is no such "+kind+" on Spotify")
		return
	}
	log.Printf("spotify link of %s %s: %v", kind, id, err)
	writeError(w, http.StatusBadGateway, "could not reach Spotify")
}

func writeSpotifyLink(w http.ResponseWriter, r *http.Request, st spotifyState, err error) {
	if err != nil {
		serverError(w, r, "spotify lookup failed", err)
		return
	}
	writeJSON(w, http.StatusOK, spotifyLink{SpotifyID: st.spotifyID, MatchedBy: st.matchedBy, Checked: st.known()})
}

func (s *Server) writeArtistLink(w http.ResponseWriter, r *http.Request, id string) {
	row, err := s.spotifyRowOf(id)
	writeSpotifyLink(w, r, row.spotifyState, err)
}

func (s *Server) handleArtistSpotify(w http.ResponseWriter, r *http.Request) {
	if id, ok := s.spotifyEditor(w, r); ok {
		s.loadSpotify(spotify.Interactive(context.Background()), id)
		s.writeArtistLink(w, r, id)
	}
}

func (s *Server) handlePutArtistSpotify(w http.ResponseWriter, r *http.Request) {
	id, ok := s.spotifyEditor(w, r)
	if !ok {
		return
	}
	spotifyID, ok := readSpotifyLink(w, r, "artist", spotify.ArtistIDFrom)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(spotify.Interactive(r.Context()), spotifyTimeout)
	defer cancel()
	var a *spotify.Artist
	if spotifyID != "" {
		var err error
		if a, err = s.Spotify.Artist(ctx, spotifyID); err != nil {
			writeLinkError(w, "artist", id, err)
			return
		}
	}
	if err := s.saveSpotifyByHand(ctx, id, a); err != nil {
		serverError(w, r, "could not save", err)
		return
	}
	if a != nil {
		s.inBackground(func() {
			workThrough(context.Background(), "spotify related", []spotify.Related{{ID: a.ID, Name: a.Name}}, s.resolveRelated)
			s.resolveTopOf(id)
		})
	}
	s.writeArtistLink(w, r, id)
}

func (s *Server) handleDeleteArtistSpotify(w http.ResponseWriter, r *http.Request) {
	id, ok := s.spotifyEditor(w, r)
	if !ok {
		return
	}
	if _, err := s.DB.Exec(`DELETE FROM spotify_artists WHERE deezer_id = $1`, id); err != nil {
		serverError(w, r, "could not reset", err)
		return
	}
	if err := s.forgetRelated(id, ""); err != nil {
		serverError(w, r, "could not reset", err)
		return
	}
	s.handleArtistSpotify(w, r)
}

func (s *Server) writeAlbumLink(w http.ResponseWriter, r *http.Request, id string) {
	row, err := s.spotifyAlbumOf(id)
	writeSpotifyLink(w, r, row.spotifyState, err)
}

func (s *Server) handleAlbumSpotifyLink(w http.ResponseWriter, r *http.Request) {
	if id, ok := s.spotifyEditor(w, r); ok {
		s.loadSpotifyAlbum(spotify.Interactive(context.Background()), id)
		s.writeAlbumLink(w, r, id)
	}
}

func (s *Server) handlePutAlbumSpotifyLink(w http.ResponseWriter, r *http.Request) {
	id, ok := s.spotifyEditor(w, r)
	if !ok {
		return
	}
	spotifyID, ok := readSpotifyLink(w, r, "album", spotify.AlbumIDFrom)
	if !ok {
		return
	}
	if spotifyID != "" {
		ctx, cancel := context.WithTimeout(spotify.Interactive(r.Context()), spotifyTimeout)
		defer cancel()
		if _, err := s.Spotify.Album(ctx, spotifyID); err != nil {
			writeLinkError(w, "album", id, err)
			return
		}
	}
	if err := s.forgetAlbumCredits(id); err != nil {
		serverError(w, r, "could not save", err)
		return
	}
	if err := s.saveSpotifyAlbum(id, spotifyMatch{spotifyID, spotifyByHand}); err != nil {
		serverError(w, r, "could not save", err)
		return
	}
	if spotifyID != "" {
		ctx, cancel := context.WithTimeout(spotify.Interactive(context.WithoutCancel(r.Context())), spotifyTimeout)
		defer cancel()
		if err := s.refreshSpotifyAlbum(ctx, id); err != nil {
			log.Printf("spotify album %s: %v", id, err)
		}
	}
	s.writeAlbumLink(w, r, id)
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
	s.handleAlbumSpotifyLink(w, r)
}
