package api

import (
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/lib/pq"

	"kaikku/internal/deezer"
	"kaikku/internal/safe"
)

const maxPlaylistAdd = 200

func (s *Server) inBackground(f func()) {
	if s.Background != nil {
		s.Background(f)
		return
	}
	safe.Go("background", f)
}

var maxQueuedPerUser = 500

func (s *Server) queueFull(userID string) bool {
	var full bool
	err := s.DB.QueryRow(`
		SELECT NOT COALESCE((SELECT is_admin FROM users WHERE id = $1), false)
		   AND (SELECT count(*) FROM ingest_jobs WHERE requested_by = $1 AND status IN ('pending', 'processing')) >= $2`,
		userID, maxQueuedPerUser).Scan(&full)
	if err != nil {
		log.Printf("queue of %s: %v", userID, err)
		return false
	}
	return full
}

func (s *Server) downloadTracks(userID string, deezerIDs ...string) {
	s.inBackground(func() {
		for _, id := range deezerIDs {
			if isLocalID(id) {
				continue
			}
			if s.queueFull(userID) {
				log.Printf("background downloads of %s: queue is full", userID)
				return
			}
			if _, err := s.enqueueTrack(userID, id); err != nil {
				log.Printf("background download deezer:%s: %v", id, err)
			}
		}
	})
}

func (s *Server) downloadAlbum(userID, albumID string) {
	s.inBackground(func() {
		opened, err := s.openAlbum(viewer{}, albumID)
		if err != nil {
			log.Printf("background download album %s: %v", albumID, err)
			return
		}
		album, tracks := opened.album, deezerTracksOnly(opened.tracks)
		if missing := s.Deezer.EnrichContributorsCached(tracks); len(missing) > 0 && !opened.gone {
			<-s.loadNames(album.ID, missing)
			s.Deezer.EnrichContributorsCached(tracks)
		}
		for _, t := range tracks {
			if s.queueFull(userID) {
				log.Printf("background downloads of %s: queue is full", userID)
				return
			}
			var err error
			if t.AlbumID == album.ID {
				_, err = s.enqueueResolved(userID, t, album)
			} else {
				_, err = s.enqueueTrack(userID, t.ID)
			}
			if err != nil {
				log.Printf("background download deezer:%s: %v", t.ID, err)
			}
		}
	})
}

func (s *Server) handleCollectionIDs(w http.ResponseWriter, r *http.Request) {
	userID := currentUser(r)
	liked, err := s.idList(`
		SELECT deezer_id FROM liked_tracks WHERE user_id = $1
		UNION
		SELECT v.version_id FROM liked_tracks l JOIN song_versions v USING (deezer_id) WHERE l.user_id = $1`, userID)
	if err != nil {
		serverError(w, r, "query failed", err)
		return
	}
	successors, err := s.allSuccessors()
	if err != nil {
		serverError(w, r, "query failed", err)
		return
	}
	albums, err := s.idList(`SELECT deezer_id FROM saved_albums WHERE user_id = $1`, userID)
	if err != nil {
		serverError(w, r, "query failed", err)
		return
	}
	artists, err := s.idList(`SELECT deezer_id FROM followed_artists WHERE user_id = $1`, userID)
	if err != nil {
		serverError(w, r, "query failed", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"liked": liked, "successors": successors, "albums": albums, "artists": artists})
}

func (s *Server) idList(query string, args ...any) ([]string, error) {
	rows, err := s.DB.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (s *Server) handleLike(w http.ResponseWriter, r *http.Request) {
	userID := currentUser(r)
	id := r.PathValue("id")
	if !validCatalogID(id) {
		writeError(w, http.StatusBadRequest, "invalid track id")
		return
	}
	var track *deezer.Track
	var err error
	if isLocalID(id) {
		track, err = s.catalogTrack(viewerOf(r), id)
	} else {
		track, err = s.Deezer.GetTrack(id)
	}
	if err != nil {
		writeCatalogError(w, "track lookup failed", err)
		return
	}
	meta, _ := json.Marshal(track)
	if _, err := s.DB.Exec(
		`INSERT INTO liked_tracks (user_id, deezer_id, meta)
		 SELECT $1::uuid, $2::text, $3::jsonb
		  WHERE NOT EXISTS (SELECT 1 FROM liked_tracks l JOIN song_versions v USING (deezer_id)
		                     WHERE l.user_id = $1::uuid AND v.version_id = $2::text)
		 ON CONFLICT DO NOTHING`,
		userID, id, meta,
	); err != nil {
		serverError(w, r, "could not like the song", err)
		return
	}
	s.downloadTracks(userID, id)
	s.lastfmLove(userID, track, true)
	s.forgetMixes(userID)
	s.forgetLibrary(userID)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleUnlike(w http.ResponseWriter, r *http.Request) {
	userID := currentUser(r)
	removed, err := s.idList(`
		DELETE FROM liked_tracks
		 WHERE user_id = $1 AND (deezer_id = $2 OR deezer_id IN (SELECT version_id FROM song_versions WHERE deezer_id = $2))
		RETURNING meta::text`, userID, r.PathValue("id"))
	if err != nil {
		serverError(w, r, "could not remove the like", err)
		return
	}
	for _, meta := range removed {
		var track deezer.Track
		if json.Unmarshal([]byte(meta), &track) == nil {
			s.lastfmLove(userID, &track, false)
		}
	}
	s.forgetMixes(userID)
	s.forgetLibrary(userID)
	w.WriteHeader(http.StatusNoContent)
}

const likedOncePerSong = `NOT EXISTS (
	SELECT 1 FROM liked_tracks o JOIN song_versions v USING (deezer_id)
	 WHERE o.user_id = l.user_id AND v.version_id = l.deezer_id AND (o.added_at, o.deezer_id) < (l.added_at, l.deezer_id))`

type collectionTrack struct {
	deezer.Track
	AddedAt time.Time      `json:"added_at"`
	ItemID  int64          `json:"item_id,omitempty"`
	AddedBy *playlistOwner `json:"added_by,omitempty"`
}

func (s *Server) likedTracks(userID string) ([]collectionTrack, error) {
	return s.collectionTracks(
		`SELECT 0, l.meta, l.added_at FROM liked_tracks l WHERE l.user_id = $1 AND `+likedOncePerSong+` ORDER BY l.added_at DESC`, userID)
}

func (s *Server) handleLikedTracks(w http.ResponseWriter, r *http.Request) {
	tracks, err := s.likedTracks(currentUser(r))
	if err != nil {
		serverError(w, r, "query failed", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"tracks": tracks})
}

func (s *Server) collectionTracks(query string, args ...any) ([]collectionTrack, error) {
	rows, err := s.DB.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []collectionTrack{}
	for rows.Next() {
		var ct collectionTrack
		var meta []byte
		if err := rows.Scan(&ct.ItemID, &meta, &ct.AddedAt); err != nil {
			return nil, err
		}
		if json.Unmarshal(meta, &ct.Track) != nil {
			continue
		}
		out = append(out, ct)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	s.overlayCollection(out)
	return out, nil
}

func (s *Server) overlayCollection(out []collectionTrack) {
	tracks := make([]deezer.Track, len(out))
	for i := range out {
		tracks[i] = out[i].Track
	}
	s.overlayFor(nil, nil, tracks)
	for i := range out {
		out[i].Track = tracks[i]
	}
}

func (s *Server) handleSaveAlbum(w http.ResponseWriter, r *http.Request) {
	userID := currentUser(r)
	id := r.PathValue("id")
	if !validCatalogID(id) {
		writeError(w, http.StatusBadRequest, "invalid album id")
		return
	}
	var album *deezer.Album
	var err error
	if isLocalID(id) {
		album, err = s.catalogAlbum(viewerOf(r), id)
	} else {
		album, _, err = s.albumOrCopy(id)
	}
	if err != nil {
		writeCatalogError(w, "album lookup failed", err)
		return
	}
	album.ID = id
	meta, _ := json.Marshal(album)
	if _, err := s.DB.Exec(
		`INSERT INTO saved_albums (user_id, deezer_id, meta) VALUES ($1, $2, $3) ON CONFLICT DO NOTHING`,
		userID, id, meta,
	); err != nil {
		serverError(w, r, "could not save the album", err)
		return
	}
	s.forgetLibrary(userID)
	if !isLocalID(id) {
		s.downloadAlbum(userID, id)
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleUnsaveAlbum(w http.ResponseWriter, r *http.Request) {
	userID := currentUser(r)
	if _, err := s.DB.Exec(`DELETE FROM saved_albums WHERE user_id = $1 AND deezer_id = $2`, userID, r.PathValue("id")); err != nil {
		serverError(w, r, "could not remove the album", err)
		return
	}
	s.forgetLibrary(userID)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) albumsSavedBy(userID string) ([]deezer.Album, error) {
	return s.savedAlbums(`SELECT meta || jsonb_build_object('id', deezer_id) FROM saved_albums WHERE user_id = $1 ORDER BY added_at DESC`, userID)
}

func (s *Server) handleSavedAlbums(w http.ResponseWriter, r *http.Request) {
	albums, err := s.albumsSavedBy(currentUser(r))
	if err != nil {
		serverError(w, r, "query failed", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"albums": albums})
}

func (s *Server) savedAlbums(query string, args ...any) ([]deezer.Album, error) {
	rows, err := s.DB.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	albums := []deezer.Album{}
	for rows.Next() {
		var meta []byte
		var a deezer.Album
		if rows.Scan(&meta) == nil && json.Unmarshal(meta, &a) == nil {
			albums = append(albums, a)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	s.overlayFor(nil, albumPtrs(albums), nil)
	return albums, nil
}

type playlistOwner struct {
	ID       string `json:"id"`
	Username string `json:"username"`
}

type playlistInfo struct {
	ID            string          `json:"id"`
	Title         string          `json:"title"`
	Description   string          `json:"description"`
	IsPublic      bool            `json:"is_public"`
	Owner         playlistOwner   `json:"owner"`
	Mine          bool            `json:"mine"`
	TrackCount    int             `json:"track_count"`
	DurationMs    int64           `json:"duration_ms"`
	CanEdit       bool            `json:"can_edit"`
	Collaborative bool            `json:"collaborative"`
	Collaborators []playlistOwner `json:"collaborators,omitempty"`
	CreatedAt     time.Time       `json:"created_at"`
	Covers        []string        `json:"covers"`
	Mosaic        []string        `json:"mosaic"`
	CustomCover   bool            `json:"custom_cover"`
	UpdatedAt     time.Time       `json:"updated_at"`
}

const playlistItemCover = `(CASE WHEN i.meta->>'cover_url' = (SELECT dead_cover FROM track_checks WHERE deezer_id = i.deezer_id)
	THEN (SELECT successor->>'cover_url' FROM track_checks WHERE deezer_id = i.deezer_id)
	ELSE i.meta->>'cover_url' END)`

const playlistSelect = `
	SELECT p.id, p.title, p.description, p.is_public, u.id, u.username, p.user_id = $1,
	       (SELECT count(*) FROM playlist_items i WHERE i.playlist_id = p.id),
	       (SELECT COALESCE(sum((i.meta->>'duration_ms')::bigint), 0) FROM playlist_items i WHERE i.playlist_id = p.id),
	       ARRAY(SELECT c FROM (
	             SELECT c, min(position) AS position FROM (
	                    SELECT ` + playlistItemCover + ` AS c, i.position
	                      FROM playlist_items i WHERE i.playlist_id = p.id) y
	              WHERE COALESCE(c, '') <> '' GROUP BY c) x
	             ORDER BY x.position LIMIT 4),
	       p.cover_key, p.updated_at, p.created_at,
	       p.user_id = $1 OR EXISTS (SELECT 1 FROM playlist_collaborators c WHERE c.playlist_id = p.id AND c.user_id = $1),
	       EXISTS (SELECT 1 FROM playlist_collaborators c WHERE c.playlist_id = p.id)
	  FROM playlists p JOIN users u ON u.id = p.user_id`

const playlistVisibleTo = `(p.user_id = $1 OR p.is_public OR EXISTS (SELECT 1 FROM playlist_collaborators c WHERE c.playlist_id = p.id AND c.user_id = $1))`

func scanPlaylist(row interface{ Scan(...any) error }) (playlistInfo, error) {
	var p playlistInfo
	var coverKey sql.NullString
	err := row.Scan(&p.ID, &p.Title, &p.Description, &p.IsPublic, &p.Owner.ID, &p.Owner.Username, &p.Mine,
		&p.TrackCount, &p.DurationMs, pq.Array(&p.Mosaic), &coverKey, &p.UpdatedAt, &p.CreatedAt, &p.CanEdit, &p.Collaborative)
	if p.Mosaic == nil {
		p.Mosaic = []string{}
	}
	p.Covers = p.Mosaic
	if coverKey.Valid {
		p.CustomCover = true
		p.Covers = []string{"/media/" + coverKey.String}
	}
	return p, err
}

const playlistListedFor = `(p.user_id = $1
	OR EXISTS (SELECT 1 FROM playlist_collaborators c WHERE c.playlist_id = p.id AND c.user_id = $1)
	OR (p.is_public
	    AND EXISTS (SELECT 1 FROM user_follows f WHERE f.follower_id = $1 AND f.followee_id = p.user_id)
	    AND EXISTS (SELECT 1 FROM user_follows f WHERE f.follower_id = p.user_id AND f.followee_id = $1)))`

func (s *Server) handlePlaylists(w http.ResponseWriter, r *http.Request) {
	userID := currentUser(r)
	rows, err := s.DB.Query(playlistSelect+` WHERE `+playlistListedFor+` ORDER BY p.updated_at DESC`, userID)
	if err != nil {
		serverError(w, r, "query failed", err)
		return
	}
	defer rows.Close()
	mine, others := []playlistInfo{}, []playlistInfo{}
	for rows.Next() {
		p, err := scanPlaylist(rows)
		if err != nil {
			serverError(w, r, "scan failed", err)
			return
		}
		if p.Mine || p.CanEdit {
			mine = append(mine, p)
		} else {
			others = append(others, p)
		}
	}
	if err := rows.Err(); err != nil {
		serverError(w, r, "query failed", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"mine": mine, "others": others})
}

func (s *Server) visiblePlaylist(userID, id string) (playlistInfo, error) {
	return scanPlaylist(s.DB.QueryRow(playlistSelect+` WHERE p.id::text = $2 AND `+playlistVisibleTo, userID, id))
}

func (s *Server) handleGetPlaylist(w http.ResponseWriter, r *http.Request) {
	userID := currentUser(r)
	p, err := s.visiblePlaylist(userID, r.PathValue("id"))
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "playlist not found")
		return
	} else if err != nil {
		serverError(w, r, "query failed", err)
		return
	}
	tracks, err := s.playlistTracks(p.ID)
	if err != nil {
		serverError(w, r, "query failed", err)
		return
	}
	if p.Collaborators, err = s.playlistCollaborators(p.ID); err != nil {
		serverError(w, r, "query failed", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"playlist": p, "tracks": tracks})
}

type playlistFields struct {
	Title       *string `json:"title"`
	Description *string `json:"description"`
	IsPublic    *bool   `json:"is_public"`
}

func (f playlistFields) valid() bool {
	if f.Title != nil && !validName(*f.Title) {
		return false
	}
	return f.Description == nil || len(*f.Description) <= 1000
}

func (s *Server) handleCreatePlaylist(w http.ResponseWriter, r *http.Request) {
	userID := currentUser(r)
	var f playlistFields
	if err := json.NewDecoder(r.Body).Decode(&f); err != nil || f.Title == nil || !f.valid() {
		writeError(w, http.StatusBadRequest, "a title of 1–300 characters is required")
		return
	}
	desc, public := "", false
	if f.Description != nil {
		desc = strings.TrimSpace(*f.Description)
	}
	if f.IsPublic != nil {
		public = *f.IsPublic
	}
	var id string
	if err := s.DB.QueryRow(
		`INSERT INTO playlists (user_id, title, description, is_public) VALUES ($1, $2, $3, $4) RETURNING id`,
		userID, strings.TrimSpace(*f.Title), desc, public,
	).Scan(&id); err != nil {
		serverError(w, r, "could not create the playlist", err)
		return
	}
	p, _ := s.visiblePlaylist(userID, id)
	writeJSON(w, http.StatusCreated, p)
}

func (s *Server) ownPlaylist(w http.ResponseWriter, r *http.Request, userID, id string) bool {
	return s.playlistAccess(w, r, userID, id, false)
}

func (s *Server) editablePlaylist(w http.ResponseWriter, r *http.Request, userID, id string) bool {
	return s.playlistAccess(w, r, userID, id, true)
}

func (s *Server) playlistAccess(w http.ResponseWriter, r *http.Request, userID, id string, collaboratorOK bool) bool {
	var owner, collaborator bool
	err := s.DB.QueryRow(
		`SELECT p.user_id = $2, EXISTS (SELECT 1 FROM playlist_collaborators c WHERE c.playlist_id = p.id AND c.user_id = $2)
		   FROM playlists p WHERE p.id::text = $1`, id, userID).Scan(&owner, &collaborator)
	switch {
	case errors.Is(err, sql.ErrNoRows) || err == nil && !owner && !collaborator:
		writeError(w, http.StatusNotFound, "playlist not found")
		return false
	case err != nil:
		serverError(w, r, "query failed", err)
		return false
	case !owner && !collaboratorOK:
		writeError(w, http.StatusForbidden, "only the owner can change this")
		return false
	}
	return true
}

func (s *Server) handleUpdatePlaylist(w http.ResponseWriter, r *http.Request) {
	userID := currentUser(r)
	id := r.PathValue("id")
	var f playlistFields
	if err := json.NewDecoder(r.Body).Decode(&f); err != nil || !f.valid() {
		writeError(w, http.StatusBadRequest, "invalid playlist fields")
		return
	}
	if !s.ownPlaylist(w, r, userID, id) {
		return
	}
	var title, desc any
	if f.Title != nil {
		title = strings.TrimSpace(*f.Title)
	}
	if f.Description != nil {
		desc = strings.TrimSpace(*f.Description)
	}
	if _, err := s.DB.Exec(
		`UPDATE playlists SET title = COALESCE($2, title), description = COALESCE($3, description),
		        is_public = COALESCE($4, is_public), updated_at = now()
		  WHERE id = $1`, id, title, desc, f.IsPublic,
	); err != nil {
		serverError(w, r, "could not update the playlist", err)
		return
	}
	p, _ := s.visiblePlaylist(userID, id)
	writeJSON(w, http.StatusOK, p)
}

func (s *Server) handleDeletePlaylist(w http.ResponseWriter, r *http.Request) {
	userID := currentUser(r)
	id := r.PathValue("id")
	if !s.ownPlaylist(w, r, userID, id) {
		return
	}
	var cover sql.NullString
	if err := s.DB.QueryRow(`DELETE FROM playlists WHERE id = $1 RETURNING cover_key`, id).Scan(&cover); err != nil {
		serverError(w, r, "could not delete the playlist", err)
		return
	}
	if cover.Valid {
		s.removeStorageFiles(cover.String)
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleUploadPlaylistCover(w http.ResponseWriter, r *http.Request) {
	userID := currentUser(r)
	id := r.PathValue("id")
	if !s.ownPlaylist(w, r, userID, id) {
		return
	}
	key, ok := s.saveUploadedImage(w, r)
	if !ok {
		return
	}
	s.setPlaylistCover(w, r, userID, id, &key)
}

func (s *Server) handleDeletePlaylistCover(w http.ResponseWriter, r *http.Request) {
	userID := currentUser(r)
	id := r.PathValue("id")
	if !s.ownPlaylist(w, r, userID, id) {
		return
	}
	s.setPlaylistCover(w, r, userID, id, nil)
}

func (s *Server) setPlaylistCover(w http.ResponseWriter, r *http.Request, userID, id string, key *string) {
	var old sql.NullString
	err := s.DB.QueryRow(
		`UPDATE playlists p SET cover_key = $2, updated_at = now()
		   FROM (SELECT cover_key FROM playlists WHERE id = $1) prev
		  WHERE p.id = $1 RETURNING prev.cover_key`, id, key,
	).Scan(&old)
	if err != nil {
		if key != nil {
			s.removeStorageFiles(*key)
		}
		serverError(w, r, "could not update the cover", err)
		return
	}
	if old.Valid && (key == nil || old.String != *key) {
		s.removeStorageFiles(old.String)
	}
	p, err := s.visiblePlaylist(userID, id)
	if err != nil {
		serverError(w, r, "query failed", err)
		return
	}
	writeJSON(w, http.StatusOK, p)
}

func (s *Server) handleAddToPlaylist(w http.ResponseWriter, r *http.Request) {
	userID := currentUser(r)
	id := r.PathValue("id")
	var req struct {
		DeezerIDs    []string `json:"deezer_ids"`
		Download     *bool    `json:"download"`
		SkipExisting bool     `json:"skip_existing"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || len(req.DeezerIDs) == 0 || len(req.DeezerIDs) > maxPlaylistAdd {
		writeError(w, http.StatusBadRequest, "deezer_ids: 1–200 song IDs are required")
		return
	}
	for _, dz := range req.DeezerIDs {
		if !validCatalogID(dz) {
			writeError(w, http.StatusBadRequest, "deezer_ids must be song IDs")
			return
		}
	}
	if !s.editablePlaylist(w, r, userID, id) {
		return
	}
	metas, err := s.songSnapshots(viewerOf(r), req.DeezerIDs)
	if err != nil {
		writeCatalogError(w, "track lookup failed", err)
		return
	}
	tx, err := s.DB.Begin()
	if err != nil {
		serverError(w, r, "could not add the songs", err)
		return
	}
	defer tx.Rollback()
	if err := tx.QueryRow(`SELECT 1 FROM playlists WHERE id = $1 FOR UPDATE`, id).Scan(new(int)); err != nil {
		serverError(w, r, "could not add the songs", err)
		return
	}
	added, err := appendSongs(tx, id, userID, req.DeezerIDs, metas, req.SkipExisting)
	if err != nil {
		serverError(w, r, "could not add the songs", err)
		return
	}
	tx.Exec(`UPDATE playlists SET updated_at = now() WHERE id = $1`, id)
	if err := tx.Commit(); err != nil {
		serverError(w, r, "could not add the songs", err)
		return
	}
	if req.Download == nil || *req.Download {
		s.downloadTracks(userID, req.DeezerIDs...)
	}
	writeJSON(w, http.StatusOK, map[string]int64{"added": added})
}

func (s *Server) songSnapshots(v viewer, ids []string) ([]string, error) {
	tracks, err := s.catalogTracks(v, ids)
	if err != nil {
		return nil, err
	}
	if len(tracks) != len(ids) {
		return nil, errNotFound
	}
	metas := make([]string, len(tracks))
	for i, track := range tracks {
		meta, _ := json.Marshal(track)
		metas[i] = string(meta)
	}
	return metas, nil
}

type playlistRow struct {
	id         int64
	song, meta string
}

func (s *Server) playlistSnapshots(v viewer, playlistID string, songs []string) (metas map[string]string, added []string, err error) {
	rows, err := s.DB.Query(`SELECT deezer_id, meta FROM playlist_items WHERE playlist_id = $1 AND deezer_id = ANY($2)`, playlistID, pq.Array(songs))
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	metas = map[string]string{}
	for rows.Next() {
		var song, meta string
		if err := rows.Scan(&song, &meta); err != nil {
			return nil, nil, err
		}
		metas[song] = meta
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	for _, song := range songs {
		if _, known := metas[song]; !known {
			metas[song] = ""
			added = append(added, song)
		}
	}
	found, err := s.songSnapshots(v, added)
	if err != nil {
		return nil, nil, err
	}
	for i, song := range added {
		metas[song] = found[i]
	}
	return metas, added, nil
}

func playlistRows(q querier, playlistID string) ([]playlistRow, error) {
	rows, err := q.Query(`SELECT id, deezer_id, meta FROM playlist_items WHERE playlist_id = $1 ORDER BY position, id`, playlistID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []playlistRow
	for rows.Next() {
		var row playlistRow
		if err := rows.Scan(&row.id, &row.song, &row.meta); err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

func arrangePlaylist(now []playlistRow, songs []string, metas map[string]string, shown map[int64]bool) (list []playlistRow, dropped []int64) {
	rowsOf := map[string][]playlistRow{}
	for _, row := range now {
		rowsOf[row.song] = append(rowsOf[row.song], row)
	}
	stays := map[int64]bool{}
	for _, song := range songs {
		if same := rowsOf[song]; len(same) > 0 {
			list, rowsOf[song] = append(list, same[0]), same[1:]
			stays[same[0].id] = true
		} else {
			list = append(list, playlistRow{song: song, meta: metas[song]})
		}
	}
	for i, row := range now {
		switch {
		case stays[row.id]:
		case shown[row.id]:
			dropped = append(dropped, row.id)
		default:
			list = slices.Insert(list, min(i, len(list)), row)
		}
	}
	return list, dropped
}

func (s *Server) replacePlaylistSongs(v viewer, playlistID string, songs []string) error {
	items, err := s.playlistTracks(playlistID)
	if err != nil {
		return err
	}
	shown := map[int64]bool{}
	for _, it := range items {
		shown[it.ItemID] = !it.Hidden
	}
	metas, added, err := s.playlistSnapshots(v, playlistID, songs)
	if err != nil {
		return err
	}
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := tx.QueryRow(`SELECT 1 FROM playlists WHERE id = $1 FOR UPDATE`, playlistID).Scan(new(int)); err != nil {
		return err
	}
	rows, err := playlistRows(tx, playlistID)
	if err != nil {
		return err
	}
	list, dropped := arrangePlaylist(rows, songs, metas, shown)
	ids := make([]int64, len(list))
	ordered := make([]string, len(list))
	snapshots := make([]string, len(list))
	for i, row := range list {
		ids[i], ordered[i], snapshots[i] = row.id, row.song, row.meta
	}
	if _, err := tx.Exec(`DELETE FROM playlist_items WHERE id = ANY($1)`, pq.Array(dropped)); err != nil {
		return err
	}
	if _, err := tx.Exec(
		`UPDATE playlist_items i SET position = n.position
		   FROM unnest($1::bigint[]) WITH ORDINALITY AS n(id, position)
		  WHERE i.id = n.id`, pq.Array(ids)); err != nil {
		return err
	}
	if _, err := tx.Exec(
		`INSERT INTO playlist_items (playlist_id, position, deezer_id, meta, added_by)
		 SELECT $1::uuid, n.position, n.song, n.meta::jsonb, $2::uuid
		   FROM unnest($3::bigint[], $4::text[], $5::text[]) WITH ORDINALITY AS n(id, song, meta, position)
		  WHERE n.id = 0`,
		playlistID, v.userID, pq.Array(ids), pq.Array(ordered), pq.Array(snapshots)); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE playlists SET updated_at = now() WHERE id = $1`, playlistID); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.downloadTracks(v.userID, added...)
	return nil
}

func (s *Server) changePlaylistSongs(v viewer, playlistID string, removed []int64, songs []string) error {
	metas, added, err := s.playlistSnapshots(v, playlistID, songs)
	if err != nil {
		return err
	}
	snapshots := make([]string, len(songs))
	for i, song := range songs {
		snapshots[i] = metas[song]
	}
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := tx.QueryRow(`SELECT 1 FROM playlists WHERE id = $1 FOR UPDATE`, playlistID).Scan(new(int)); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM playlist_items WHERE playlist_id = $1 AND id = ANY($2)`, playlistID, pq.Array(removed)); err != nil {
		return err
	}
	if _, err := appendSongs(tx, playlistID, v.userID, songs, snapshots, false); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE playlists SET updated_at = now() WHERE id = $1`, playlistID); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.downloadTracks(v.userID, added...)
	return nil
}

func appendSongs(tx *sql.Tx, playlistID, userID string, songs, snapshots []string, skipExisting bool) (added int64, err error) {
	res, err := tx.Exec(
		`INSERT INTO playlist_items (playlist_id, position, deezer_id, meta, added_by)
		 SELECT $1::uuid, last.position + n.position, n.song, n.meta::jsonb, $2::uuid
		   FROM (SELECT coalesce(max(position), 0) AS position FROM playlist_items WHERE playlist_id = $1::uuid) last,
		        unnest($3::text[], $4::text[]) WITH ORDINALITY AS n(song, meta, position)
		  WHERE NOT ($5 AND EXISTS (SELECT 1 FROM playlist_items i WHERE i.playlist_id = $1::uuid AND i.deezer_id = n.song))`,
		playlistID, userID, pq.Array(songs), pq.Array(snapshots), skipExisting)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func (s *Server) createPlaylistOf(v viewer, title string, songs []string) (id string, err error) {
	snapshots, err := s.songSnapshots(v, songs)
	if err != nil {
		return "", err
	}
	tx, err := s.DB.Begin()
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	if err := tx.QueryRow(`INSERT INTO playlists (user_id, title) VALUES ($1, $2) RETURNING id`, v.userID, title).Scan(&id); err != nil {
		return "", err
	}
	if _, err := appendSongs(tx, id, v.userID, songs, snapshots, false); err != nil {
		return "", err
	}
	if err := tx.Commit(); err != nil {
		return "", err
	}
	s.downloadTracks(v.userID, songs...)
	return id, nil
}

var errPositionsTooClose = errors.New("positions too close")

func (s *Server) handleMovePlaylistItem(w http.ResponseWriter, r *http.Request) {
	userID := currentUser(r)
	id := r.PathValue("id")
	itemID, err := strconv.ParseInt(r.PathValue("item"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid item id")
		return
	}
	var req struct {
		Before *int64 `json:"before"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || (req.Before != nil && *req.Before == itemID) {
		writeError(w, http.StatusBadRequest, `"before" must be another song of the playlist or null`)
		return
	}
	if !s.editablePlaylist(w, r, userID, id) {
		return
	}
	tx, err := s.DB.Begin()
	if err != nil {
		serverError(w, r, "could not move the song", err)
		return
	}
	defer tx.Rollback()
	if err := tx.QueryRow(`SELECT 1 FROM playlists WHERE id = $1 FOR UPDATE`, id).Scan(new(int)); err != nil {
		serverError(w, r, "could not move the song", err)
		return
	}
	var found bool
	err = tx.QueryRow(`SELECT true FROM playlist_items WHERE id = $1 AND playlist_id = $2`, itemID, id).Scan(&found)
	if err == nil {
		var pos float64
		pos, err = newItemPosition(tx, id, itemID, req.Before)
		if errors.Is(err, errPositionsTooClose) {
			if _, err = tx.Exec(
				`UPDATE playlist_items i SET position = n.rn
				   FROM (SELECT id, row_number() OVER (ORDER BY position, id) AS rn
				           FROM playlist_items WHERE playlist_id = $1) n
				  WHERE i.id = n.id`, id); err == nil {
				pos, err = newItemPosition(tx, id, itemID, req.Before)
			}
		}
		if err == nil {
			_, err = tx.Exec(`UPDATE playlist_items SET position = $2 WHERE id = $1`, itemID, pos)
		}
	}
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "song not in this playlist")
		return
	}
	if err == nil {
		_, err = tx.Exec(`UPDATE playlists SET updated_at = now() WHERE id = $1`, id)
	}
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		serverError(w, r, "could not move the song", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func newItemPosition(tx *sql.Tx, playlistID string, itemID int64, before *int64) (float64, error) {
	if before == nil {
		var last float64
		err := tx.QueryRow(`SELECT COALESCE(max(position), 0) FROM playlist_items WHERE playlist_id = $1 AND id <> $2`,
			playlistID, itemID).Scan(&last)
		return last + 1, err
	}
	var next float64
	if err := tx.QueryRow(`SELECT position FROM playlist_items WHERE id = $1 AND playlist_id = $2`,
		*before, playlistID).Scan(&next); err != nil {
		return 0, err
	}
	var prev float64
	err := tx.QueryRow(
		`SELECT position FROM playlist_items
		  WHERE playlist_id = $1 AND id <> $2 AND (position, id) < ($3, $4)
		  ORDER BY position DESC, id DESC LIMIT 1`, playlistID, itemID, next, *before,
	).Scan(&prev)
	if errors.Is(err, sql.ErrNoRows) {
		return next - 1, nil
	} else if err != nil {
		return 0, err
	}
	if next-prev < 1e-9 {
		return 0, errPositionsTooClose
	}
	return (prev + next) / 2, nil
}

func (s *Server) handleRemoveFromPlaylist(w http.ResponseWriter, r *http.Request) {
	userID := currentUser(r)
	id := r.PathValue("id")
	itemID, err := strconv.ParseInt(r.PathValue("item"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid item id")
		return
	}
	if !s.editablePlaylist(w, r, userID, id) {
		return
	}
	res, err := s.DB.Exec(`DELETE FROM playlist_items WHERE id = $1 AND playlist_id = $2`, itemID, id)
	if err != nil {
		serverError(w, r, "could not remove the song", err)
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		writeError(w, http.StatusNotFound, "song not in this playlist")
		return
	}
	s.DB.Exec(`UPDATE playlists SET updated_at = now() WHERE id = $1`, id)
	w.WriteHeader(http.StatusNoContent)
}
