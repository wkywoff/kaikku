package api

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"slices"

	"github.com/lib/pq"

	"kaikku/internal/deezer"
)

const (
	maxTracklist     = 300
	albumTracksLimit = 200
)

func (s *Server) albumTracks(v viewer, album *deezer.Album) (tracks []deezer.Track, discs map[string]int, err error) {
	tracks, err = s.Deezer.GetAlbumTracks(album, albumTracksLimit)
	if err != nil {
		return nil, nil, err
	}
	return s.withSavedTracklist(v, album.ID, tracks)
}

func (s *Server) withSavedTracklist(v viewer, albumID string, tracks []deezer.Track) ([]deezer.Track, map[string]int, error) {
	list, from, err := s.savedTracklist(albumID)
	if err != nil || list == nil {
		return tracks, nil, err
	}
	arranged, err := s.arrangeTracks(v, tracks, list, from)
	return arranged, replacedDiscs(tracks, list, from), err
}

func (s *Server) savedTracklist(albumID string) (list, from []string, err error) {
	err = s.DB.QueryRow(`SELECT tracklist, tracklist_from FROM albums WHERE deezer_id = $1 AND tracklist IS NOT NULL`, albumID).
		Scan(pq.Array(&list), pq.Array(&from))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, nil
	}
	return list, from, err
}

func withDeezerAdditions(tracks []deezer.Track, list, from []string) []string {
	ids := slices.Clone(list)
	for _, t := range tracks {
		if !slices.Contains(list, t.ID) && !slices.Contains(from, t.ID) {
			ids = append(ids, t.ID)
		}
	}
	return ids
}

func replacedDiscs(tracks []deezer.Track, list, from []string) map[string]int {
	discOf := make(map[string]int, len(tracks))
	for _, t := range tracks {
		discOf[t.ID] = t.DiscNo
	}
	at := make(map[string]int, len(from))
	for i, id := range from {
		at[id] = i
	}
	out := map[string]int{}
	last := -1
	for i := 0; i < len(list); {
		if k, ok := at[list[i]]; ok {
			last = k
			i++
			continue
		}
		end := i
		for end < len(list) {
			if _, ok := at[list[end]]; ok {
				break
			}
			end++
		}
		next := len(from)
		if end < len(list) {
			next = at[list[end]]
		}
		var gone []string
		for k := last + 1; k < next && k < len(from); k++ {
			if !slices.Contains(list, from[k]) {
				gone = append(gone, from[k])
			}
		}
		for j := i; j < end && j-i < len(gone); j++ {
			if d := discOf[gone[j-i]]; d > 0 {
				out[list[j]] = d
			}
		}
		i = end
	}
	return out
}

func (s *Server) arrangeTracks(v viewer, tracks []deezer.Track, list, from []string) ([]deezer.Track, error) {
	known := make(map[string]deezer.Track, len(tracks)+len(list))
	for _, t := range tracks {
		known[t.ID] = t
	}
	kaikku, err := s.localTracks(v, slices.DeleteFunc(slices.Clone(list), func(id string) bool { return !isLocalID(id) }))
	if err != nil {
		return nil, err
	}
	for _, t := range kaikku {
		known[t.ID] = t
	}
	find := s.deezerOrSavedTrack
	if v.editing {
		find = s.Deezer.GetTrack
	}
	ids := withDeezerAdditions(tracks, list, from)
	out := make([]deezer.Track, 0, len(ids))
	for _, id := range ids {
		if t, ok := known[id]; ok {
			out = append(out, t)
			continue
		}
		if isLocalID(id) {
			continue
		}
		t, err := find(id)
		if err != nil {
			log.Printf("tracklist: track %s: %v", id, err)
			if !v.editing {
				continue
			}
			t = unloadedTrack(id)
		}
		out = append(out, *t)
	}
	return out, nil
}

func renumber(tracks []deezer.Track, albumID string, discs map[string]int) {
	next := map[int]int{}
	disc := 1
	for i := range tracks {
		t := &tracks[i]
		if d := discs[t.ID]; d > 0 {
			disc = d
		} else if t.AlbumID == albumID && t.DiscNo > 0 && !isLocalID(t.ID) {
			disc = t.DiscNo
		}
		t.DiscNo = disc
		next[disc]++
		t.TrackNo = next[disc]
	}
}

func checkTracklist(ids []string) error {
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
	return nil
}

func (s *Server) saveTracklist(v viewer, albumDeezerID string, ids []string) error {
	if err := checkTracklist(ids); err != nil {
		return err
	}
	album, err := s.Deezer.GetAlbum(albumDeezerID)
	if err != nil {
		return err
	}
	tracks, err := s.Deezer.GetAlbumTracks(album, albumTracksLimit)
	if err != nil {
		return err
	}
	return s.editTracklist(v, albumDeezerID, tracks, ids, func(tx *sql.Tx, _ []string) ([]string, error) {
		bonus, err := bonusTracksBesides(tx, albumDeezerID, ids)
		return append(ids, bonus...), err
	})
}

func (s *Server) editTracklist(v viewer, albumDeezerID string, tracks []deezer.Track, added []string,
	edit func(tx *sql.Tx, current []string) ([]string, error)) error {
	from := make([]string, len(tracks))
	for i, t := range tracks {
		from[i] = t.ID
	}
	saved, _, err := s.savedTracklist(albumDeezerID)
	if err != nil {
		return err
	}
	for _, id := range added {
		if slices.Contains(from, id) || slices.Contains(saved, id) {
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

	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var list, listFrom []string
	if err := tx.QueryRow(`SELECT tracklist, tracklist_from FROM albums WHERE deezer_id = $1 FOR UPDATE`, albumDeezerID).
		Scan(pq.Array(&list), pq.Array(&listFrom)); err != nil {
		return err
	}
	if list == nil {
		listFrom = nil
	}
	ids, err := edit(tx, withDeezerAdditions(tracks, list, listFrom))
	if err != nil {
		return err
	}
	if err := checkTracklist(ids); err != nil {
		return err
	}
	if slices.Equal(ids, from) {
		_, err = tx.Exec(`UPDATE albums SET tracklist = NULL, tracklist_from = NULL WHERE deezer_id = $1`, albumDeezerID)
	} else {
		_, err = tx.Exec(`UPDATE albums SET tracklist = $2, tracklist_from = $3 WHERE deezer_id = $1`,
			albumDeezerID, pq.Array(ids), pq.Array(from))
	}
	if err != nil {
		return err
	}
	return tx.Commit()
}

func bonusTracksBesides(q querier, albumDeezerID string, ids []string) ([]string, error) {
	return idsIn(q, `
		SELECT l.id FROM albums a, unnest(a.tracklist) WITH ORDINALITY AS l(id, n)
		 WHERE a.deezer_id = $1 AND l.id LIKE 'k%' AND l.id <> ALL($2)
		   AND EXISTS (SELECT 1 FROM tracks t WHERE t.deezer_id = l.id AND t.album_id = a.id)
		 ORDER BY l.n`, albumDeezerID, pq.Array(ids))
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
	tracks, err := s.Deezer.GetAlbumTracks(album, albumTracksLimit)
	if err != nil {
		writeDeezerError(w, "deezer album tracks lookup failed", err)
		return
	}
	err = s.editTracklist(viewerOf(r), dz, tracks, []string{req.With}, func(_ *sql.Tx, ids []string) ([]string, error) {
		at := slices.Index(ids, req.Track)
		if at < 0 {
			return nil, &badRequest{"the track is not on this release"}
		}
		if req.With != req.Track && slices.Contains(ids, req.With) {
			return nil, &badRequest{"this track is already on the release"}
		}
		ids[at] = req.With
		return ids, nil
	})
	if err != nil {
		writeSaveError(w, r, err)
		return
	}
	s.handleDiscoverAlbum(w, r)
}

func (s *Server) handleAddAlbumAudio(w http.ResponseWriter, r *http.Request) {
	dz := r.PathValue("id")
	if !validDeezerID(dz) {
		writeError(w, http.StatusBadRequest, "numeric deezer id is required")
		return
	}
	libraryID, err := s.claimAlbum(dz)
	if err != nil {
		writeSaveError(w, r, err)
		return
	}
	album, err := s.Deezer.GetAlbum(dz)
	if err != nil {
		writeDeezerError(w, "deezer album lookup failed", err)
		return
	}
	a, ok := s.receiveAudio(w, r)
	if !ok {
		return
	}
	defer os.Remove(a.src)
	defer releaseAudioSlot()
	s.addBonusTrack(w, r, album, libraryID, uploadedTitle(r, a), a)
}

func (s *Server) handleAddAlbumYouTube(w http.ResponseWriter, r *http.Request) {
	dz := r.PathValue("id")
	if !validDeezerID(dz) {
		writeError(w, http.StatusBadRequest, "numeric deezer id is required")
		return
	}
	req, videoID, ok := readYouTubeRequest(w, r)
	if !ok {
		return
	}
	libraryID, err := s.claimAlbum(dz)
	if err != nil {
		writeSaveError(w, r, err)
		return
	}
	album, err := s.Deezer.GetAlbum(dz)
	if err != nil {
		writeDeezerError(w, "deezer album lookup failed", err)
		return
	}
	a, ok := s.receiveYouTube(w, r, videoID)
	if !ok {
		return
	}
	defer os.Remove(a.src)
	defer releaseAudioSlot()
	s.addBonusTrack(w, r, album, libraryID, youtubeTitle(req.Title, a), a)
}

func (s *Server) addBonusTrack(w http.ResponseWriter, r *http.Request, album *deezer.Album, libraryID, title string, a receivedAudio) {
	dz := album.ID
	rel := releaseRow{id: dz, libraryID: libraryID}
	trackID, _, err := s.insertOwnTrack(rel, title, a)
	if err != nil {
		s.removeStorageFiles(a.key)
		serverError(w, r, "could not save the track", err)
		return
	}
	v := viewerOf(r)
	if err := s.appendToTracklist(v, album, trackID); err != nil {
		if keys, derr := s.deleteOwn(dz, libraryID, trackID); derr == nil {
			s.removeStorageFiles(s.unreferencedAudio(keys...)...)
		}
		writeSaveError(w, r, err)
		return
	}
	s.lyricsFromTags(r, trackID, a)
	t, err := s.catalogTrack(v, trackID)
	if err != nil {
		serverError(w, r, "query failed", err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"track": t})
}

func (s *Server) appendToTracklist(v viewer, album *deezer.Album, trackID string) error {
	tracks, err := s.Deezer.GetAlbumTracks(album, albumTracksLimit)
	if err != nil {
		return err
	}
	return s.editTracklist(v, album.ID, tracks, nil, func(_ *sql.Tx, ids []string) ([]string, error) {
		return append(ids, trackID), nil
	})
}

func (s *Server) bonusTrackState(r *http.Request, rel releaseRow, trackID string) (*ownTrackState, error) {
	v := editorViewer(r)
	t, err := s.catalogTrack(v, trackID)
	if err != nil {
		return nil, err
	}
	album, err := s.knownAlbum(rel.id)
	if err != nil {
		return nil, err
	}
	s.overlayFor(nil, []*deezer.Album{album}, nil)
	st := &ownTrackState{
		uploadTrack: uploadTrack{ID: t.ID, Title: t.Title, DurationMs: t.DurationMs, Explicit: t.Explicit, Disc: max(t.DiscNo, 1)},
		AlbumID:     rel.id, AlbumTitle: album.Title, ReleaseArtists: albumRefs(album),
	}
	var own bool
	s.DB.QueryRow(`SELECT artist_ids IS NOT NULL FROM track_overrides WHERE deezer_id = $1`, trackID).Scan(&own)
	if own {
		st.Artists = t.Contributors
	}
	return st, nil
}
