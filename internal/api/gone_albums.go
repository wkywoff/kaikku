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
	live, err := s.Deezer.GetAlbum(id)
	if !goneFromDeezer(err) {
		return live, err
	}
	kept, ok := s.keptAlbum(id)
	if !ok {
		return nil, err
	}
	return kept.album, nil
}

type keptAlbum struct {
	album  *deezer.Album
	tracks []deezer.Track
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
	for _, c := range s.reissuesOf(songIDs(kept.tracks)) {
		if c.deadCover != "" && c.deadCover == kept.album.CoverURL {
			kept.album.CoverURL = ""
		}
	}
	return kept, true
}

const keptSongsOfAlbum = `
	SELECT substr(source_ref, 8) FROM ingest_jobs WHERE album_deezer_id = $1 AND source_ref ~ '^deezer:[0-9]+$'
	UNION SELECT deezer_id FROM liked_tracks WHERE meta->>'album_id' = $1
	UNION SELECT deezer_id FROM playlist_items WHERE meta->>'album_id' = $1
	UNION SELECT deezer_id FROM plays WHERE meta->>'album_id' = $1`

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
	return tracks, nil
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

func songIDs(tracks []deezer.Track) []string {
	ids := make([]string, len(tracks))
	for i, t := range tracks {
		ids[i] = t.ID
	}
	return ids
}
