package api

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"slices"
	"time"

	"github.com/lib/pq"

	"kaikku/internal/deezer"
	"kaikku/internal/spotify"
)

const (
	spotifyByUPC      = "upc"
	albumBatch        = 30
	albumPasses       = 5
	albumISRCSearches = 2
	albumTrackSlackMs = 3000
	albumLoadingKey   = "album:"
)

type spotifyAlbumRow struct {
	spotifyState
	label     string
	copyright []string
	plays     map[string]int64
}

func (s *Server) spotifyAlbumOf(id string) (spotifyAlbumRow, error) {
	var r spotifyAlbumRow
	var copyright, plays []byte
	err := s.DB.QueryRow(
		`SELECT coalesce(spotify_id, ''), matched_by, matched_at, stats_at, label, copyright, plays FROM spotify_albums WHERE deezer_id = $1`, id,
	).Scan(&r.spotifyID, &r.matchedBy, &r.matchedAt, &r.statsAt, &r.label, &copyright, &plays)
	if errors.Is(err, sql.ErrNoRows) {
		return spotifyAlbumRow{}, nil
	}
	if err != nil {
		return spotifyAlbumRow{}, err
	}
	if err := json.Unmarshal(copyright, &r.copyright); err != nil {
		return spotifyAlbumRow{}, err
	}
	if err := json.Unmarshal(plays, &r.plays); err != nil {
		return spotifyAlbumRow{}, err
	}
	return r, nil
}

func (s *Server) addAlbumSpotify(album *deezer.Album, tracks []deezer.Track, mayLoad bool) (pending bool) {
	if s.Spotify == nil || !validDeezerID(album.ID) {
		return false
	}
	row, err := s.spotifyAlbumOf(album.ID)
	if err != nil {
		log.Printf("spotify album %s: %v", album.ID, err)
		return false
	}
	if row.spotifyID != "" {
		album.Copyright = row.copyright
		if row.label != "" {
			album.Label = row.label
		}
	}
	s.addAlbumPlays(album.ID, row, tracks, mayLoad)
	if mayLoad && row.stale(time.Now()) {
		s.loadSpotifyAlbumSoon(album.ID)
	}
	return s.albumLoading(album.ID)
}

func borrowed(t deezer.Track, albumID string) bool {
	return t.AlbumID != "" && t.AlbumID != "0" && t.AlbumID != albumID && validDeezerID(t.AlbumID)
}

func ownFirst(tracks []deezer.Track, albumID string) []deezer.Track {
	out := make([]deezer.Track, 0, len(tracks))
	for _, t := range tracks {
		if !borrowed(t, albumID) {
			out = append(out, t)
		}
	}
	for _, t := range tracks {
		if borrowed(t, albumID) {
			out = append(out, t)
		}
	}
	return out
}

func (s *Server) addAlbumPlays(albumID string, row spotifyAlbumRow, tracks []deezer.Track, mayLoad bool) {
	if row.spotifyID != "" {
		for i := range tracks {
			tracks[i].Plays = row.plays[tracks[i].ID]
		}
	}
	s.playsFromAlbums(tracks, func(t deezer.Track) bool { return borrowed(t, albumID) }, mayLoad)
}

func (s *Server) playsFromAlbums(tracks []deezer.Track, want func(deezer.Track) bool, mayLoad bool) {
	if s.Spotify == nil {
		return
	}
	var from []string
	for _, t := range tracks {
		if want(t) && t.AlbumID != "0" && validDeezerID(t.AlbumID) && !slices.Contains(from, t.AlbumID) {
			from = append(from, t.AlbumID)
		}
	}
	if len(from) == 0 {
		return
	}
	rows, err := s.DB.Query(`SELECT deezer_id, plays FROM spotify_albums WHERE deezer_id = ANY($1) AND spotify_id IS NOT NULL AND stats_at IS NOT NULL`, pq.Array(from))
	if err != nil {
		log.Printf("spotify plays from albums: %v", err)
		return
	}
	defer closeRows("spotify borrowed plays", rows)
	plays := map[string]map[string]int64{}
	for rows.Next() {
		var id string
		var raw []byte
		var p map[string]int64
		if rows.Scan(&id, &raw) == nil && json.Unmarshal(raw, &p) == nil {
			plays[id] = p
		}
	}
	newer := s.successorsOf(tracks)
	for i, t := range tracks {
		if n := cmp.Or(plays[t.AlbumID][t.ID], plays[t.AlbumID][newer[t.ID]]); want(t) && n > 0 {
			tracks[i].Plays = n
		}
	}
	for _, id := range from {
		if _, known := plays[id]; mayLoad && !known {
			s.loadSpotifyAlbumSoon(id)
		}
	}
}

func (s *Server) albumLoading(id string) bool {
	_, loading := s.spotifyLoading.Load(albumLoadingKey + id)
	return loading
}

type albumSpotifyReply struct {
	Pending      bool                          `json:"pending"`
	Label        string                        `json:"label,omitempty"`
	Copyright    []string                      `json:"copyright"`
	Plays        map[string]int64              `json:"plays"`
	NamesPending bool                          `json:"names_pending"`
	Names        map[string][]deezer.ArtistRef `json:"names,omitempty"`
}

func (s *Server) handleAlbumSpotify(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !validDeezerID(id) {
		writeError(w, http.StatusBadRequest, "invalid deezer id")
		return
	}
	names := r.URL.Query().Get("names") == "1"
	reply := albumSpotifyReply{
		Pending: s.albumLoading(id), NamesPending: names && s.loadingNames(id),
		Copyright: []string{}, Plays: map[string]int64{},
	}
	numbers := s.Spotify != nil && !reply.Pending
	if !names && !numbers {
		writeJSON(w, http.StatusOK, reply)
		return
	}
	album, err := s.Deezer.GetAlbum(id)
	if err != nil {
		writeDeezerError(w, "deezer album lookup failed", err)
		return
	}
	tracks, _, err := s.albumTracks(viewerOf(r), album)
	if err != nil {
		writeDeezerError(w, "deezer album tracks lookup failed", err)
		return
	}
	if numbers {
		row, err := s.spotifyAlbumOf(id)
		if err != nil {
			serverError(w, r, "query failed", err)
			return
		}
		if row.spotifyID != "" {
			reply.Label, reply.Copyright = row.label, row.copyright
		}
		s.addAlbumPlays(id, row, tracks, true)
		for _, t := range tracks {
			if t.Plays > 0 {
				reply.Plays[t.ID] = t.Plays
			}
		}
	}
	if names {
		reply.Names = s.namesOf(album, tracks)
	}
	writeJSON(w, http.StatusOK, reply)
}

func (s *Server) namesOf(album *deezer.Album, tracks []deezer.Track) map[string][]deezer.ArtistRef {
	fromDeezer := deezerTracksOnly(tracks)
	s.Deezer.EnrichContributorsCached(fromDeezer)
	s.overlayFor(nil, []*deezer.Album{album}, fromDeezer)
	out := map[string][]deezer.ArtistRef{}
	for _, t := range fromDeezer {
		if len(t.Contributors) > 0 {
			out[t.ID] = t.Contributors
		}
	}
	return out
}

func (s *Server) loadSpotifyAlbumSoon(id string) { s.loadSpotifyAlbum(context.Background(), id) }

func (s *Server) loadSpotifyAlbum(ctx context.Context, id string) {
	key := albumLoadingKey + id
	if _, busy := s.spotifyLoading.LoadOrStore(key, true); busy {
		return
	}
	s.inBackground(func() {
		defer s.spotifyLoading.Delete(key)
		ctx, cancel := context.WithTimeout(ctx, spotifyTimeout)
		defer cancel()
		if err := s.refreshSpotifyAlbum(ctx, id); err != nil {
			log.Printf("spotify album %s: %v", id, err)
		}
	})
}

func (s *Server) refreshSpotifyAlbum(ctx context.Context, id string) error {
	row, err := s.spotifyAlbumOf(id)
	if err != nil || !row.stale(time.Now()) {
		return err
	}
	album, err := s.Deezer.GetAlbum(id)
	if err != nil {
		return err
	}
	tracks, discs, err := s.albumTracks(viewer{adminMode: true}, album)
	if err != nil {
		return err
	}
	if discs != nil {
		renumber(tracks, album.ID, discs)
	}
	spotifyID := row.spotifyID
	if spotifyID == "" {
		m, err := s.matchSpotifyAlbum(ctx, album, tracks)
		if err != nil {
			return err
		}
		if m.id == "" {
			return s.saveSpotifyAlbumMiss(id, album.ReleaseDate)
		}
		if err := s.saveSpotifyAlbum(id, m); err != nil {
			return err
		}
		spotifyID = m.id
	}
	a, err := s.Spotify.Album(ctx, spotifyID)
	if errors.Is(err, spotify.ErrNotFound) {
		if row.matchedBy == spotifyByHand {
			_, err = s.DB.Exec(`UPDATE spotify_albums SET stats_at = now() WHERE deezer_id = $1 AND spotify_id = $2`, id, spotifyID)
			return err
		}
		return s.saveSpotifyAlbum(id, spotifyMatch{})
	}
	if err != nil {
		return err
	}
	ownPlace := func(t deezer.Track, x spotify.AlbumTrack) bool { return !borrowed(t, id) && samePlace(t, x) }
	rules := []sameSong{ownPlace, sameTitle}
	if discs != nil {
		rules = []sameSong{sameTitle, ownPlace}
	}
	paired, ids := pairTracks(ownFirst(tracks, id), a.Tracks, rules...)
	plays, err := json.Marshal(paired)
	if err != nil {
		return err
	}
	trackIDs, err := json.Marshal(ids)
	if err != nil {
		return err
	}
	_, err = s.DB.Exec(
		`UPDATE spotify_albums SET label = $5, copyright = $2, plays = $3, tracks = $6, stats_at = now() WHERE deezer_id = $1 AND spotify_id = $4`,
		id, listJSON(a.Copyright), plays, spotifyID, a.Label, trackIDs)
	return err
}

func (s *Server) saveSpotifyAlbum(id string, m spotifyMatch) error {
	_, err := s.DB.Exec(
		`INSERT INTO spotify_albums (deezer_id, spotify_id, matched_by) VALUES ($1, NULLIF($2, ''), $3)
		 ON CONFLICT (deezer_id) DO UPDATE SET spotify_id = EXCLUDED.spotify_id, matched_by = EXCLUDED.matched_by,
		        label = '', copyright = '[]', plays = '{}', tracks = '{}', matched_at = now(), stats_at = NULL
		  WHERE spotify_albums.matched_by <> $4 OR EXCLUDED.matched_by = $4`, id, m.id, m.by, spotifyByHand)
	return err
}

func (s *Server) saveSpotifyAlbumMiss(id, releaseDate string) error {
	if err := s.saveSpotifyAlbum(id, spotifyMatch{}); err != nil || !deezer.FreshRelease(releaseDate) {
		return err
	}
	_, err := s.DB.Exec(
		`UPDATE spotify_albums SET matched_at = now() - $2 * interval '1 second'
		  WHERE deezer_id = $1 AND spotify_id IS NULL AND matched_by = ''`, id, int((spotifyRetryMatch - spotifyRetryFresh).Seconds()))
	return err
}

func (s *Server) spotifyAlbumWithoutDeezer(id string) error {
	kept, err := s.DB.Exec(`UPDATE spotify_albums SET stats_at = now() WHERE deezer_id = $1 AND spotify_id IS NOT NULL`, id)
	if err != nil {
		return err
	}
	if n, _ := kept.RowsAffected(); n > 0 {
		return nil
	}
	return s.saveSpotifyAlbum(id, spotifyMatch{})
}

func (s *Server) matchSpotifyAlbum(ctx context.Context, album *deezer.Album, tracks []deezer.Track) (spotifyMatch, error) {
	refs, err := s.Spotify.AlbumsOfUPC(ctx, album.UPC)
	if err != nil {
		return spotifyMatch{}, err
	}
	if len(refs) > 0 {
		return spotifyMatch{refs[0].ID, spotifyByUPC}, nil
	}
	want := matchKey(album.Title)
	searches := 0
	for isrc, err := range s.isrcsOf(tracks) {
		if err != nil {
			return spotifyMatch{}, err
		}
		refs, err := s.Spotify.AlbumsOfISRC(ctx, isrc)
		if err != nil {
			return spotifyMatch{}, err
		}
		for _, r := range refs {
			if matchKey(r.Name) == want {
				return spotifyMatch{r.ID, spotifyByISRC}, nil
			}
		}
		if searches++; searches == albumISRCSearches {
			break
		}
	}
	return spotifyMatch{}, nil
}

func closeEnough(a, b int64) bool {
	d := a - b
	return d <= albumTrackSlackMs && d >= -albumTrackSlackMs
}

type sameSong func(deezer.Track, spotify.AlbumTrack) bool

func samePlace(t deezer.Track, x spotify.AlbumTrack) bool {
	return max(x.Disc, 1) == max(t.DiscNo, 1) && x.Number == t.TrackNo
}

func sameTitle(t deezer.Track, x spotify.AlbumTrack) bool {
	key := matchKey(t.Title)
	return key != "" && matchKey(x.Name) == key
}

func pairTracks(tracks []deezer.Track, theirs []spotify.AlbumTrack, rules ...sameSong) (map[string]int64, map[string]string) {
	plays := map[string]int64{}
	ids := map[string]string{}
	paired := make([]bool, len(tracks))
	used := make([]bool, len(theirs))
	for _, same := range rules {
		for i, t := range tracks {
			if paired[i] {
				continue
			}
			for j, x := range theirs {
				if used[j] || !closeEnough(int64(t.DurationMs), x.Duration) || !same(t, x) {
					continue
				}
				paired[i], used[j] = true, true
				if x.Plays > 0 {
					plays[t.ID] = x.Plays
				}
				if spotify.ValidID(x.ID) {
					ids[t.ID] = x.ID
				}
				break
			}
		}
	}
	return plays, ids
}

func (s *Server) spotifyAlbumBatch(ctx context.Context) bool {
	rows, err := s.DB.Query(`
		SELECT p.id FROM (
			SELECT DISTINCT meta->>'album_id' AS id FROM plays
			 WHERE played_at > now() - $2 * interval '1 second' AND meta->>'album_id' ~ '^[1-9][0-9]*$') p
		  LEFT JOIN spotify_albums a ON a.deezer_id = p.id
		 WHERE a.deezer_id IS NULL
		    OR CASE WHEN a.spotify_id IS NULL THEN a.matched_by <> $5 AND a.matched_at < now() - $3 * interval '1 second'
		            ELSE a.stats_at IS NULL OR a.stats_at < now() - $4 * interval '1 second' END
		 ORDER BY random()
		 LIMIT $1`, albumBatch, int(spotifyRecentPlays.Seconds()), int(spotifyRetryMatch.Seconds()), int(spotifyStatsTTL.Seconds()),
		spotifyByHand)
	if err != nil {
		log.Printf("spotify albums: %v", err)
		return false
	}
	var todo []string
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			todo = append(todo, id)
		}
	}
	closeRows("spotify albums", rows)
	done := workThrough(ctx, "spotify albums", todo, func(ctx context.Context, id string) error {
		key := albumLoadingKey + id
		if _, busy := s.spotifyLoading.LoadOrStore(key, true); busy {
			return nil
		}
		defer s.spotifyLoading.Delete(key)
		err := s.refreshSpotifyAlbum(ctx, id)
		if goneFromDeezer(err) {
			err = s.spotifyAlbumWithoutDeezer(id)
		}
		if err != nil {
			return fmt.Errorf("%s: %w", id, err)
		}
		return nil
	})
	return done && len(todo) == albumBatch
}
