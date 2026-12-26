package api

import (
	"cmp"
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"slices"

	"kaikku/internal/deezer"
)

type openedAlbum struct {
	album  *deezer.Album
	tracks []deezer.Track
	discs  map[string]int
	gone   bool
}

func (s *Server) openAlbum(v viewer, id string) (openedAlbum, error) {
	live, err := s.albumOnDeezer(v, id)
	if !goneFromDeezer(err) || v.editing {
		return live, err
	}
	kept, ok := s.keptAlbum(id)
	if !ok {
		return live, err
	}
	if kept.reissue != "" {
		if reissued, err := s.albumOnDeezer(v, kept.reissue); err == nil {
			return reissued, nil
		}
	}
	tracks, discs, err := s.withSavedTracklist(v, id, kept.tracks)
	return openedAlbum{album: kept.album, tracks: tracks, discs: discs, gone: true}, err
}

func (s *Server) albumOnDeezer(v viewer, id string) (opened openedAlbum, err error) {
	if opened.album, err = s.Deezer.GetAlbum(id); err != nil {
		return opened, err
	}
	opened.tracks, opened.discs, err = s.albumTracks(v, opened.album)
	return opened, err
}

func (s *Server) knownAlbum(id string) (*deezer.Album, error) {
	album, reissue, err := s.albumOrCopy(id)
	if reissue != "" {
		if reissued, err := s.Deezer.GetAlbum(reissue); err == nil {
			return reissued, nil
		}
	}
	return album, err
}

func (s *Server) albumOrCopy(id string) (album *deezer.Album, reissue string, err error) {
	album, err = s.Deezer.GetAlbum(id)
	if !goneFromDeezer(err) {
		return album, "", err
	}
	kept, ok := s.keptAlbum(id)
	if !ok {
		return nil, "", err
	}
	return kept.album, kept.reissue, nil
}

func (s *Server) savedUnderOldIDs(userID, albumID string) []string {
	old, err := s.idList(`
		SELECT DISTINCT a.deezer_id FROM saved_albums a JOIN track_checks c ON c.album_id = a.deezer_id
		 WHERE a.user_id = $1 AND a.deezer_id <> $2 AND c.successor->>'album_id' = $2`, userID, albumID)
	if err != nil {
		log.Printf("old releases of album %s: %v", albumID, err)
	}
	return slices.DeleteFunc(old, func(id string) bool {
		kept, ok := s.keptAlbum(id)
		return !ok || kept.reissue != albumID
	})
}

type keptAlbum struct {
	album   *deezer.Album
	tracks  []deezer.Track
	reissue string
}

func (s *Server) keptAlbum(id string) (kept keptAlbum, ok bool) {
	var err error
	if kept.tracks, err = s.keptTracks(id); err == nil {
		kept.album, err = s.keptAlbumInfo(id, kept.tracks)
	}
	if err != nil {
		log.Printf("kept album %s: %v", id, err)
		return kept, false
	}
	if kept.album == nil {
		return kept, false
	}
	checks := s.reissuesOf(songIDs(kept.tracks))
	kept.reissue = reissueOf(kept.album.Title, kept.tracks, checks)
	for _, c := range checks {
		if c.deadCover != "" && c.deadCover == kept.album.CoverURL {
			kept.album.CoverURL = ""
		}
	}
	return kept, true
}

const keptSongsOfAlbum = `
	SELECT id FROM (
		SELECT substr(source_ref, 8) AS id FROM ingest_jobs WHERE album_deezer_id = $1 AND source_ref LIKE 'deezer:%'
		UNION SELECT deezer_id FROM liked_tracks WHERE meta->>'album_id' = $1
		UNION SELECT deezer_id FROM playlist_items WHERE meta->>'album_id' = $1
		UNION SELECT deezer_id FROM plays WHERE meta->>'album_id' = $1
		UNION SELECT deezer_id FROM track_checks WHERE successor->>'album_id' = $1) known
	 WHERE id ~ '^[0-9]+$'`

func (s *Server) keptTracks(albumID string) ([]deezer.Track, error) {
	ids, err := s.idList(keptSongsOfAlbum, albumID)
	if err != nil {
		return nil, err
	}
	saved, err := s.savedTracks(ids)
	if err != nil {
		return nil, err
	}
	tracks := make([]deezer.Track, 0, len(saved))
	for _, t := range saved {
		tracks = append(tracks, t)
	}
	slices.SortFunc(tracks, func(a, b deezer.Track) int {
		return cmp.Or(cmp.Compare(a.DiscNo, b.DiscNo), cmp.Compare(a.TrackNo, b.TrackNo), cmp.Compare(a.ID, b.ID))
	})
	return oneVersionOfEach(tracks, s.successorsOf(tracks)), nil
}

func oneVersionOfEach(tracks []deezer.Track, successors map[string]string) []deezer.Track {
	listed := make(map[string]bool, len(tracks))
	for _, t := range tracks {
		listed[t.ID] = true
	}
	return slices.DeleteFunc(tracks, func(t deezer.Track) bool {
		newer := successors[t.ID]
		if newer == "" {
			return false
		}
		again := listed[newer]
		listed[newer], listed[t.ID] = true, !again
		return again
	})
}

func (s *Server) keptAlbumInfo(id string, tracks []deezer.Track) (*deezer.Album, error) {
	var meta []byte
	err := s.DB.QueryRow(`
		SELECT meta FROM (
			SELECT meta, 1 AS choice, added_at AS saved_at FROM saved_albums WHERE deezer_id = $1
			UNION ALL SELECT jsonb_build_object(
				'title', album_title, 'artist_id', COALESCE(album_artist_deezer_id, ''), 'artist_name', album_artist_name,
				'cover_url', COALESCE(cover_url, ''), 'release_date', COALESCE(to_char(release_date, 'YYYY-MM-DD'), ''),
				'record_type', COALESCE(album_record_type, '')), 2, created_at
			  FROM ingest_jobs WHERE album_deezer_id = $1) x
		 ORDER BY choice, saved_at LIMIT 1`, id).Scan(&meta)
	if errors.Is(err, sql.ErrNoRows) {
		if len(tracks) == 0 {
			return nil, nil
		}
		t := tracks[0]
		return &deezer.Album{ID: id, Title: t.Album, ArtistID: t.ArtistID, ArtistName: t.Artist, CoverURL: t.CoverURL}, nil
	}
	if err != nil {
		return nil, err
	}
	var album deezer.Album
	if err := json.Unmarshal(meta, &album); err != nil {
		return nil, err
	}
	album.ID = id
	return &album, nil
}

func reissueOf(title string, tracks []deezer.Track, checks map[string]trackCheck) string {
	sameTitle := sameTitleAs(title)
	songsOn := map[string]int{}
	for _, t := range tracks {
		c := checks[t.ID]
		if c.successor == nil || c.albumKept {
			return ""
		}
		if sameTitle(c.successor.Album) {
			songsOn[c.successor.AlbumID]++
		}
	}
	for id, songs := range songsOn {
		if 2*songs > len(tracks) {
			return id
		}
	}
	return ""
}

func songIDs(tracks []deezer.Track) []string {
	ids := make([]string, len(tracks))
	for i, t := range tracks {
		ids[i] = t.ID
	}
	return ids
}
