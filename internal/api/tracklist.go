package api

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"slices"

	"github.com/lib/pq"

	"kaikku/internal/deezer"
)

const maxTracklist = 300

func (s *Server) albumTracks(v viewer, album *deezer.Album) (tracks []deezer.Track, arranged bool, err error) {
	tracks, err = s.Deezer.GetAlbumTracks(album, 200)
	if err != nil {
		return nil, false, err
	}
	var list, from []string
	if s.DB.QueryRow(`SELECT tracklist, tracklist_from FROM albums WHERE deezer_id = $1 AND tracklist IS NOT NULL`, album.ID).
		Scan(pq.Array(&list), pq.Array(&from)) != nil {
		return tracks, false, nil
	}
	return s.arrangeTracks(v, tracks, list, from), true, nil
}

func (s *Server) arrangeTracks(v viewer, tracks []deezer.Track, list, from []string) []deezer.Track {
	known := make(map[string]deezer.Track, len(tracks)+len(list))
	for _, t := range tracks {
		known[t.ID] = t
	}
	kaikku, err := s.localTracks(v, slices.DeleteFunc(slices.Clone(list), func(id string) bool { return !isLocalID(id) }))
	if err != nil {
		log.Printf("tracklist: kaikku tracks: %v", err)
	}
	for _, t := range kaikku {
		known[t.ID] = t
	}
	out := make([]deezer.Track, 0, len(list))
	for _, id := range list {
		if t, ok := known[id]; ok {
			out = append(out, t)
			continue
		}
		if isLocalID(id) {
			continue
		}
		t, err := s.Deezer.GetTrack(id)
		if err != nil {
			log.Printf("tracklist: track %s: %v", id, err)
			continue
		}
		out = append(out, *t)
	}
	for _, t := range tracks {
		if !slices.Contains(list, t.ID) && !slices.Contains(from, t.ID) {
			out = append(out, t)
		}
	}
	return out
}

func renumber(tracks []deezer.Track, albumID string) {
	next := map[int]int{}
	disc := 1
	for i := range tracks {
		t := &tracks[i]
		if t.AlbumID == albumID && t.DiscNo > 0 {
			disc = t.DiscNo
		}
		t.DiscNo = disc
		next[disc]++
		t.TrackNo = next[disc]
	}
}

func (s *Server) saveTracklist(v viewer, albumDeezerID string, ids []string) error {
	if len(ids) == 0 || len(ids) > maxTracklist {
		return &badRequest{fmt.Sprintf("tracklist must have 1 to %d tracks", maxTracklist)}
	}
	seen := map[string]bool{}
	for _, id := range ids {
		if !validCatalogID(id) || seen[id] {
			return &badRequest{"tracklist must be distinct Deezer or kaikku track IDs"}
		}
		seen[id] = true
	}
	album, err := s.Deezer.GetAlbum(albumDeezerID)
	if err != nil {
		return err
	}
	tracks, err := s.Deezer.GetAlbumTracks(album, 200)
	if err != nil {
		return err
	}
	from := make([]string, len(tracks))
	for i, t := range tracks {
		from[i] = t.ID
	}
	for _, id := range ids {
		if slices.Contains(from, id) {
			continue
		}
		if isLocalID(id) {
			if found, err := s.localTracks(v, []string{id}); err != nil {
				return err
			} else if len(found) == 0 {
				return &badRequest{fmt.Sprintf("track %s not found", id)}
			}
			continue
		}
		if _, err := s.Deezer.GetTrack(id); err != nil {
			return &badRequest{fmt.Sprintf("track %s not found on Deezer", id)}
		}
	}
	if slices.Equal(ids, from) {
		_, err = s.DB.Exec(`UPDATE albums SET tracklist = NULL, tracklist_from = NULL WHERE deezer_id = $1`, albumDeezerID)
	} else {
		_, err = s.DB.Exec(`UPDATE albums SET tracklist = $2, tracklist_from = $3 WHERE deezer_id = $1`,
			albumDeezerID, pq.Array(ids), pq.Array(from))
	}
	return err
}

func (s *Server) handleReplaceAlbumTrack(w http.ResponseWriter, r *http.Request) {
	dz := r.PathValue("id")
	var req struct {
		Track string `json:"track"`
		With  string `json:"with"`
	}
	if !validDeezerID(dz) {
		writeError(w, http.StatusBadRequest, "numeric deezer id is required")
		return
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || !validCatalogID(req.Track) || !validCatalogID(req.With) {
		writeError(w, http.StatusBadRequest, "track and with must be Deezer or kaikku track IDs")
		return
	}
	if _, err := s.claimAlbum(dz); err != nil {
		writeSaveError(w, r, err)
		return
	}
	album, err := s.Deezer.GetAlbum(dz)
	if err != nil {
		writeDeezerError(w, "deezer album lookup failed", err)
		return
	}
	v := viewerOf(r)
	tracks, _, err := s.albumTracks(v, album)
	if err != nil {
		writeDeezerError(w, "deezer album tracks lookup failed", err)
		return
	}
	ids := make([]string, len(tracks))
	at := -1
	for i, t := range tracks {
		ids[i] = t.ID
		if t.ID == req.Track {
			at = i
		}
	}
	if at < 0 {
		writeError(w, http.StatusBadRequest, "the track is not on this release")
		return
	}
	if req.With != req.Track && slices.Contains(ids, req.With) {
		writeError(w, http.StatusBadRequest, "this track is already on the release")
		return
	}
	ids[at] = req.With
	if err := s.saveTracklist(v, dz, ids); err != nil {
		writeSaveError(w, r, err)
		return
	}
	s.handleDiscoverAlbum(w, r)
}
