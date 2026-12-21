package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/lib/pq"

	"kaikku/internal/deezer"
	"kaikku/internal/safe"
	"kaikku/internal/spotify"
)

const (
	spotifyEvery       = 15 * time.Minute
	spotifyFirstPass   = 45 * time.Second
	spotifyBatch       = 40
	spotifyPasses      = 10
	spotifyTimeout     = 60 * time.Second
	spotifyStatsTTL    = 24 * time.Hour
	spotifyRetryMatch  = 14 * 24 * time.Hour
	spotifyRecentPlays = 30 * 24 * time.Hour
	spotifyGiveUpAfter = 3
	spotifyByISRC      = "isrc"
	spotifyByHand      = "manual"
	spotifyByName      = "name"
	isrcAlbums         = 10
)

type spotifyRow struct {
	spotifyID string
	matchedBy string
	matchedAt time.Time
	statsAt   sql.NullTime
}

func (r *spotifyRow) stale(now time.Time) bool {
	if r == nil {
		return true
	}
	if r.spotifyID == "" {
		return r.matchedBy != spotifyByHand && now.Sub(r.matchedAt) > spotifyRetryMatch
	}
	return !r.statsAt.Valid || now.Sub(r.statsAt.Time) > spotifyStatsTTL
}

func (s *Server) spotifyRowOf(id string) (*spotifyRow, error) {
	var r spotifyRow
	var spotifyID sql.NullString
	err := s.DB.QueryRow(
		`SELECT spotify_id, matched_by, matched_at, stats_at FROM spotify_artists WHERE deezer_id = $1`, id,
	).Scan(&spotifyID, &r.matchedBy, &r.matchedAt, &r.statsAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	r.spotifyID = spotifyID.String
	return &r, nil
}

type spotifyStats struct {
	followers, listeners int64
}

func (s *Server) spotifyStatsOf(ids []string) map[string]spotifyStats {
	out := map[string]spotifyStats{}
	if s.Spotify == nil || len(ids) == 0 {
		return out
	}
	rows, err := s.DB.Query(
		`SELECT deezer_id, coalesce(followers, 0), coalesce(monthly_listeners, 0) FROM spotify_artists
		  WHERE deezer_id = ANY($1) AND spotify_id IS NOT NULL AND monthly_listeners IS NOT NULL`, pq.Array(ids))
	if err != nil {
		log.Printf("spotify stats: %v", err)
		return out
	}
	defer closeRows("spotify stats", rows)
	for rows.Next() {
		var id string
		var st spotifyStats
		if rows.Scan(&id, &st.followers, &st.listeners) == nil {
			out[id] = st
		}
	}
	return out
}

func (s *Server) addListeners(artists []*deezer.Artist) {
	ids := make([]string, 0, len(artists))
	for _, a := range artists {
		if validDeezerID(a.ID) {
			ids = append(ids, a.ID)
		}
	}
	stats := s.spotifyStatsOf(ids)
	for _, a := range artists {
		a.Listeners = stats[a.ID].listeners
	}
}

func (s *Server) spotifyFollowers(id string) int64 {
	if !validDeezerID(id) {
		return 0
	}
	return s.spotifyStatsOf([]string{id})[id].followers
}

func (s *Server) loadSpotifySoon(id string) { s.loadSpotify(context.Background(), id) }

func (s *Server) loadSpotify(ctx context.Context, id string) {
	if s.Spotify == nil || !validDeezerID(id) {
		return
	}
	row, err := s.spotifyRowOf(id)
	if err != nil {
		log.Printf("spotify of %s: %v", id, err)
		return
	}
	if !row.stale(time.Now()) {
		return
	}
	if _, busy := s.spotifyLoading.LoadOrStore(id, true); busy {
		return
	}
	s.inBackground(func() {
		defer s.spotifyLoading.Delete(id)
		a, err := s.catalogArtist(id)
		if err != nil || a.Name == "" {
			return
		}
		ctx, cancel := context.WithTimeout(ctx, spotifyTimeout)
		defer cancel()
		if err := s.refreshSpotify(ctx, id, a.Name); err != nil {
			log.Printf("spotify of %s: %v", id, err)
			return
		}
		s.resolveTopOf(id)
	})
}

func (s *Server) refreshSpotify(ctx context.Context, id, name string) error {
	row, err := s.spotifyRowOf(id)
	if err != nil {
		return err
	}
	now := time.Now()
	if !row.stale(now) {
		return nil
	}
	spotifyID := ""
	if row != nil {
		spotifyID = row.spotifyID
	}
	if spotifyID == "" {
		m, err := s.matchSpotify(ctx, id, name)
		if err != nil {
			return err
		}
		if err := s.saveSpotifyMatch(id, m); err != nil || m.id == "" {
			return err
		}
		spotifyID = m.id
	}
	a, err := s.Spotify.Artist(ctx, spotifyID)
	if errors.Is(err, spotify.ErrNotFound) {
		_, err = s.DB.Exec(
			`UPDATE spotify_artists
			    SET spotify_id = CASE WHEN matched_by = $2 THEN spotify_id END,
			        stats_at = CASE WHEN matched_by = $2 THEN now() END,
			        matched_by = CASE WHEN matched_by = $2 THEN matched_by ELSE '' END,
			        followers = NULL, monthly_listeners = NULL, avatar_url = '', header_url = '', biography = '', related = '[]', top = '[]', links = '[]',
			        matched_at = now()
			  WHERE deezer_id = $1 AND spotify_id = $3`, id, spotifyByHand, spotifyID)
		return err
	}
	if err != nil {
		return err
	}
	if a.QueryError != nil {
		log.Printf("spotify of %s: %v, took what the artist page has", id, a.QueryError)
		return s.saveFromArtistPage(id, a)
	}
	_, err = s.DB.Exec(
		`UPDATE spotify_artists SET followers = $3, monthly_listeners = $4, avatar_url = $5, header_url = $6, biography = $7, related = $8,
		        top = $9, links = $10, stats_at = now()
		  WHERE deezer_id = $1 AND spotify_id = $2`,
		id, spotifyID, a.Followers, a.MonthlyListeners, a.AvatarURL, a.HeaderURL, a.Biography, relatedJSON(a), topJSON(a), linksJSON(a))
	return err
}

func (s *Server) saveFromArtistPage(id string, a *spotify.Artist) error {
	_, err := s.DB.Exec(
		`UPDATE spotify_artists SET followers = $3, monthly_listeners = $4, stats_at = now(),
		        avatar_url = COALESCE(NULLIF(avatar_url, ''), $5), biography = COALESCE(NULLIF(biography, ''), $6),
		        related = COALESCE(NULLIF(related, '[]'), $7), top = COALESCE(NULLIF(top, '[]'), $8), links = COALESCE(NULLIF(links, '[]'), $9)
		  WHERE deezer_id = $1 AND spotify_id = $2`,
		id, a.ID, a.Followers, a.MonthlyListeners, a.AvatarURL, a.Biography, relatedJSON(a), topJSON(a), linksJSON(a))
	return err
}

type spotifyMatch struct {
	id string
	by string
}

func (s *Server) saveSpotifyMatch(id string, m spotifyMatch) error {
	_, err := s.DB.Exec(
		`INSERT INTO spotify_artists (deezer_id, spotify_id, matched_by) VALUES ($1, NULLIF($2, ''), $3)
		 ON CONFLICT (deezer_id) DO UPDATE SET spotify_id = EXCLUDED.spotify_id, matched_by = EXCLUDED.matched_by,
		        matched_at = now(), stats_at = NULL
		  WHERE spotify_artists.matched_by <> $4`, id, m.id, m.by, spotifyByHand)
	if err != nil {
		return err
	}
	_, err = s.DB.Exec(`DELETE FROM spotify_deezer WHERE spotify_id = $1 AND deezer_id IS NULL`, m.id)
	return err
}

func (s *Server) matchSpotify(ctx context.Context, id, name string) (spotifyMatch, error) {
	want := matchKey(name)
	if want == "" {
		return spotifyMatch{}, nil
	}
	named := map[string]int{}
	onTrack := map[string]int{}
	found := 0
	err := s.eachArtistISRC(id, func(isrc string) (bool, error) {
		refs, err := s.Spotify.ArtistsOfISRC(ctx, isrc)
		if err != nil || len(refs) == 0 {
			return false, err
		}
		found++
		for _, r := range refs {
			onTrack[r.ID]++
			if matchKey(r.Name) == want {
				named[r.ID]++
			}
		}
		_, n := leader(named)
		return n >= isrcVotes, nil
	})
	if err != nil {
		return spotifyMatch{}, err
	}
	if best, _ := leader(named); best != "" {
		return spotifyMatch{best, spotifyByISRC}, nil
	}
	if found >= isrcVotes {
		if only := onEveryTrack(onTrack, found); only != "" {
			return spotifyMatch{only, spotifyByISRC}, nil
		}
	}
	return s.matchSpotifyByName(ctx, id, name, want)
}

func onEveryTrack(onTrack map[string]int, tracks int) string {
	only := ""
	for id, n := range onTrack {
		if n != tracks {
			continue
		}
		if only != "" {
			return ""
		}
		only = id
	}
	return only
}

func (s *Server) eachArtistISRC(id string, yield func(isrc string) (stop bool, err error)) error {
	seen := map[string]bool{}
	try := func(t deezer.Track) (bool, error) {
		isrc, err := s.trackISRC(t)
		if err != nil || isrc == "" || seen[isrc] {
			return false, err
		}
		seen[isrc] = true
		return yield(isrc)
	}
	top, err := s.artistTop(id)
	if err != nil {
		return err
	}
	for _, t := range top {
		if len(seen) == isrcTracks {
			return nil
		}
		if stop, err := try(t); stop || err != nil {
			return err
		}
	}
	if len(seen) >= isrcVotes {
		return nil
	}
	albums, err := s.artistDiscography(id)
	if err != nil {
		return err
	}
	for i := range albums[:min(len(albums), isrcAlbums)] {
		if len(seen) == isrcTracks {
			return nil
		}
		album := albums[i]
		tracks, err := s.Deezer.GetAlbumTracks(&album, 1)
		if err != nil && !goneFromDeezer(err) {
			return err
		}
		if len(tracks) == 0 {
			continue
		}
		if stop, err := try(tracks[0]); stop || err != nil {
			return err
		}
	}
	return nil
}

func (s *Server) matchSpotifyByName(ctx context.Context, id, name, want string) (spotifyMatch, error) {
	refs, err := s.Spotify.SearchArtists(ctx, name, nameSearchLimit)
	if err != nil {
		return spotifyMatch{}, err
	}
	var named []string
	for _, r := range refs {
		if len(named) < nameCandidates && matchKey(r.Name) == want {
			named = append(named, r.ID)
		}
	}
	if len(named) == 0 {
		return spotifyMatch{}, nil
	}
	albums, err := s.artistDiscography(id)
	if err != nil {
		return spotifyMatch{}, err
	}
	titles := map[string]bool{}
	for _, a := range albums {
		for _, k := range titleKeys(a.Title) {
			titles[k] = true
		}
	}
	var hits []string
	for _, candidate := range named {
		a, err := s.Spotify.Artist(ctx, candidate)
		if errors.Is(err, spotify.ErrNotFound) {
			continue
		}
		if err != nil {
			return spotifyMatch{}, err
		}
		if slices.ContainsFunc(a.Releases, func(t string) bool {
			return slices.ContainsFunc(titleKeys(t), func(k string) bool { return titles[k] })
		}) {
			hits = append(hits, candidate)
		}
	}
	if len(hits) == 1 {
		return spotifyMatch{hits[0], spotifyByName}, nil
	}
	return spotifyMatch{}, nil
}

func (s *Server) StartSpotify(ctx context.Context) {
	if s.Spotify == nil {
		return
	}
	go func() {
		t := time.NewTimer(spotifyFirstPass)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
			safe.Run("spotify", func() { s.spotifyForListenedArtists(ctx) })
			safe.Run("spotify related", func() { s.resolveRelatedArtists(ctx) })
			safe.Run("spotify top", func() { s.resolveTopTracks(ctx) })
			safe.Run("spotify albums", func() { s.spotifyForListenedAlbums(ctx) })
			t.Reset(spotifyEvery)
		}
	}()
}

func workThrough[T any](ctx context.Context, what string, todo []T, work func(context.Context, T) error) bool {
	failedInARow := 0
	for _, item := range todo {
		if ctx.Err() != nil {
			return false
		}
		cctx, cancel := context.WithTimeout(ctx, spotifyTimeout)
		err := work(cctx, item)
		cancel()
		if err == nil {
			failedInARow = 0
			continue
		}
		log.Printf("%s: %v (next pass later)", what, err)
		if failedInARow++; failedInARow == spotifyGiveUpAfter || spotify.RateLimited(err) {
			return false
		}
	}
	return true
}

func (s *Server) spotifyForListenedArtists(ctx context.Context) {
	for range spotifyPasses {
		if full := s.spotifyBatch(ctx); !full {
			return
		}
	}
}

func (s *Server) spotifyBatch(ctx context.Context) bool {
	rows, err := s.DB.Query(`
		WITH artists AS (
			SELECT id, max(name) AS name, bool_or(recent) AS recent FROM (
				SELECT meta->>'artist_id' AS id, meta->>'artist' AS name, played_at > now() - $4 * interval '1 second' AS recent
				  FROM plays WHERE played_at > now() - interval '180 days'
				UNION ALL SELECT meta->>'artist_id', meta->>'artist', false FROM liked_tracks
				UNION ALL SELECT deezer_id, meta->>'name', false FROM followed_artists) x
			 WHERE id ~ '^[1-9][0-9]*$' AND COALESCE(name, '') <> ''
			 GROUP BY id)
		SELECT a.id, a.name FROM artists a
		  LEFT JOIN spotify_artists s ON s.deezer_id = a.id
		 WHERE s.deezer_id IS NULL
		    OR (s.spotify_id IS NOT NULL AND s.stats_at IS NULL)
		    OR (a.recent AND CASE WHEN s.spotify_id IS NULL
		                          THEN s.matched_by <> $5 AND s.matched_at < now() - $2 * interval '1 second'
		                          ELSE s.stats_at IS NULL OR s.stats_at < now() - $3 * interval '1 second' END)
		 ORDER BY random()
		 LIMIT $1`, spotifyBatch, int(spotifyRetryMatch.Seconds()), int(spotifyStatsTTL.Seconds()),
		int(spotifyRecentPlays.Seconds()), spotifyByHand)
	if err != nil {
		log.Printf("spotify: %v", err)
		return false
	}
	type artist struct{ id, name string }
	var todo []artist
	for rows.Next() {
		var a artist
		if rows.Scan(&a.id, &a.name) == nil {
			todo = append(todo, a)
		}
	}
	closeRows("spotify", rows)
	done := workThrough(ctx, "spotify", todo, func(ctx context.Context, a artist) error {
		if _, busy := s.spotifyLoading.LoadOrStore(a.id, true); busy {
			return nil
		}
		defer s.spotifyLoading.Delete(a.id)
		err := s.refreshSpotify(ctx, a.id, a.name)
		if goneFromDeezer(err) {
			err = s.saveSpotifyMatch(a.id, spotifyMatch{})
		}
		if err != nil {
			return fmt.Errorf("%s (%s): %w", a.id, a.name, err)
		}
		return nil
	})
	return done && len(todo) == spotifyBatch
}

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

func (s *Server) writeSpotifyLink(w http.ResponseWriter, r *http.Request, id string) {
	row, err := s.spotifyRowOf(id)
	if err != nil {
		serverError(w, r, "spotify lookup failed", err)
		return
	}
	out := spotifyLink{Checked: row != nil}
	if row != nil {
		out.SpotifyID, out.MatchedBy = row.spotifyID, row.matchedBy
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleArtistSpotify(w http.ResponseWriter, r *http.Request) {
	if id, ok := s.spotifyEditor(w, r); ok {
		s.loadSpotify(spotify.Interactive(context.Background()), id)
		s.writeSpotifyLink(w, r, id)
	}
}

func (s *Server) handlePutArtistSpotify(w http.ResponseWriter, r *http.Request) {
	id, ok := s.spotifyEditor(w, r)
	if !ok {
		return
	}
	var req struct {
		Link string `json:"link"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid body")
		return
	}
	if strings.TrimSpace(req.Link) == "" {
		if err := s.saveSpotifyByHand(id, nil); err != nil {
			serverError(w, r, "could not save", err)
			return
		}
		s.writeSpotifyLink(w, r, id)
		return
	}
	spotifyID, ok := spotify.ArtistIDFrom(req.Link)
	if !ok {
		writeError(w, http.StatusBadRequest, "a Spotify artist link is required")
		return
	}
	ctx, cancel := context.WithTimeout(spotify.Interactive(r.Context()), spotifyTimeout)
	defer cancel()
	a, err := s.Spotify.Artist(ctx, spotifyID)
	if errors.Is(err, spotify.ErrNotFound) {
		writeError(w, http.StatusBadRequest, "there is no such artist on Spotify")
		return
	}
	if err != nil {
		log.Printf("spotify link of %s: %v", id, err)
		writeError(w, http.StatusBadGateway, "could not reach Spotify")
		return
	}
	if err := s.saveSpotifyByHand(id, a); err != nil {
		serverError(w, r, "could not save", err)
		return
	}
	s.inBackground(func() {
		workThrough(context.Background(), "spotify related", []spotify.Related{{ID: a.ID, Name: a.Name}}, s.resolveRelated)
		s.resolveTopOf(id)
	})
	s.writeSpotifyLink(w, r, id)
}

func (s *Server) saveSpotifyByHand(id string, a *spotify.Artist) error {
	var followers, listeners, statsAt any
	var spotifyID, avatar, header, bio string
	if a != nil {
		spotifyID, followers, listeners = a.ID, a.Followers, a.MonthlyListeners
		avatar, header, bio = a.AvatarURL, a.HeaderURL, a.Biography
		if a.QueryError == nil {
			statsAt = time.Now()
		}
	}
	_, err := s.DB.Exec(
		`INSERT INTO spotify_artists (deezer_id, spotify_id, matched_by, followers, monthly_listeners, stats_at, avatar_url, header_url,
		        biography, related, top, links)
		 VALUES ($1, NULLIF($2, ''), $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)
		 ON CONFLICT (deezer_id) DO UPDATE SET spotify_id = EXCLUDED.spotify_id, matched_by = EXCLUDED.matched_by,
		        followers = EXCLUDED.followers, monthly_listeners = EXCLUDED.monthly_listeners, stats_at = EXCLUDED.stats_at,
		        avatar_url = EXCLUDED.avatar_url, header_url = EXCLUDED.header_url, biography = EXCLUDED.biography,
		        related = EXCLUDED.related, top = EXCLUDED.top, links = EXCLUDED.links, matched_at = now()`,
		id, spotifyID, spotifyByHand, followers, listeners, statsAt, avatar, header, bio, relatedJSON(a), topJSON(a), linksJSON(a))
	if err != nil {
		return err
	}
	return s.forgetRelated(id, spotifyID)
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
	s.loadSpotify(spotify.Interactive(context.Background()), id)
	s.writeSpotifyLink(w, r, id)
}

func linksJSON(a *spotify.Artist) string {
	if a == nil || len(a.Links) == 0 {
		return "[]"
	}
	b, err := json.Marshal(a.Links)
	if err != nil {
		return "[]"
	}
	return string(b)
}

func (s *Server) spotifyLinks(id string) []spotify.Link {
	out := []spotify.Link{}
	if s.Spotify == nil || !validDeezerID(id) {
		return out
	}
	var raw []byte
	err := s.DB.QueryRow(`SELECT links FROM spotify_artists WHERE deezer_id = $1 AND spotify_id IS NOT NULL`, id).Scan(&raw)
	if err != nil {
		if !errors.Is(err, sql.ErrNoRows) {
			log.Printf("spotify links of %s: %v", id, err)
		}
		return out
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		log.Printf("spotify links of %s: %v", id, err)
		return []spotify.Link{}
	}
	return out
}

func relatedJSON(a *spotify.Artist) string {
	if a == nil || len(a.Related) == 0 {
		return "[]"
	}
	b, err := json.Marshal(a.Related)
	if err != nil {
		return "[]"
	}
	return string(b)
}
