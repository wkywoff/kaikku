package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"net/http"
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
	spotifyByISRC      = "isrc"
	spotifyByHand      = "manual"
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
		  WHERE deezer_id = ANY($1) AND spotify_id IS NOT NULL AND stats_at IS NOT NULL`, pq.Array(ids))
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

func (s *Server) loadSpotifySoon(id string) {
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
		ctx, cancel := context.WithTimeout(context.Background(), spotifyTimeout)
		defer cancel()
		if err := s.refreshSpotify(ctx, id, a.Name); err != nil {
			log.Printf("spotify of %s: %v", id, err)
		}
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
		if spotifyID, err = s.matchSpotify(ctx, id, name); err != nil {
			return err
		}
		if err := s.saveSpotifyMatch(id, spotifyID); err != nil || spotifyID == "" {
			return err
		}
	}
	a, err := s.Spotify.Artist(ctx, spotifyID)
	if errors.Is(err, spotify.ErrNotFound) {
		_, err = s.DB.Exec(
			`UPDATE spotify_artists
			    SET spotify_id = CASE WHEN matched_by = $2 THEN spotify_id END,
			        stats_at = CASE WHEN matched_by = $2 THEN now() END,
			        matched_by = CASE WHEN matched_by = $2 THEN matched_by ELSE '' END,
			        followers = NULL, monthly_listeners = NULL, matched_at = now()
			  WHERE deezer_id = $1`, id, spotifyByHand)
		return err
	}
	if err != nil {
		return err
	}
	_, err = s.DB.Exec(
		`UPDATE spotify_artists SET followers = $3, monthly_listeners = $4, stats_at = now()
		  WHERE deezer_id = $1 AND spotify_id = $2`, id, spotifyID, a.Followers, a.MonthlyListeners)
	return err
}

func (s *Server) saveSpotifyMatch(id, spotifyID string) error {
	by := ""
	if spotifyID != "" {
		by = spotifyByISRC
	}
	_, err := s.DB.Exec(
		`INSERT INTO spotify_artists (deezer_id, spotify_id, matched_by) VALUES ($1, NULLIF($2, ''), $3)
		 ON CONFLICT (deezer_id) DO UPDATE SET spotify_id = EXCLUDED.spotify_id, matched_by = EXCLUDED.matched_by,
		        matched_at = now(), stats_at = NULL
		  WHERE spotify_artists.matched_by <> $4`, id, spotifyID, by, spotifyByHand)
	return err
}

func (s *Server) matchSpotify(ctx context.Context, id, name string) (string, error) {
	want := matchKey(name)
	if want == "" {
		return "", nil
	}
	top, err := s.artistTop(id)
	if err != nil {
		return "", err
	}
	votes := map[string]int{}
	for _, t := range top[:min(len(top), isrcTracks)] {
		isrc, err := s.trackISRC(t)
		if err != nil {
			return "", err
		}
		if isrc == "" {
			continue
		}
		refs, err := s.Spotify.ArtistsOfISRC(ctx, isrc)
		if err != nil {
			return "", err
		}
		for _, r := range refs {
			if matchKey(r.Name) == want {
				votes[r.ID]++
			}
		}
		if best, n := leader(votes); n >= isrcVotes {
			return best, nil
		}
	}
	best, _ := leader(votes)
	return best, nil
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
			t.Reset(spotifyEvery)
		}
	}()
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
	for _, a := range todo {
		if ctx.Err() != nil {
			return false
		}
		if _, busy := s.spotifyLoading.LoadOrStore(a.id, true); busy {
			continue
		}
		cctx, cancel := context.WithTimeout(ctx, spotifyTimeout)
		err := s.refreshSpotify(cctx, a.id, a.name)
		cancel()
		s.spotifyLoading.Delete(a.id)
		if goneFromDeezer(err) {
			err = s.saveSpotifyMatch(a.id, "")
		}
		if err != nil {
			log.Printf("spotify: %s (%s): %v (next pass later)", a.id, a.name, err)
			return false
		}
	}
	return len(todo) == spotifyBatch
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
	ctx, cancel := context.WithTimeout(r.Context(), spotifyTimeout)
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
	s.writeSpotifyLink(w, r, id)
}

func (s *Server) saveSpotifyByHand(id string, a *spotify.Artist) error {
	var spotifyID any
	var followers, listeners, statsAt any
	if a != nil {
		spotifyID, followers, listeners, statsAt = a.ID, a.Followers, a.MonthlyListeners, time.Now()
	}
	_, err := s.DB.Exec(
		`INSERT INTO spotify_artists (deezer_id, spotify_id, matched_by, followers, monthly_listeners, stats_at)
		 VALUES ($1, $2, $3, $4, $5, $6)
		 ON CONFLICT (deezer_id) DO UPDATE SET spotify_id = EXCLUDED.spotify_id, matched_by = EXCLUDED.matched_by,
		        followers = EXCLUDED.followers, monthly_listeners = EXCLUDED.monthly_listeners,
		        stats_at = EXCLUDED.stats_at, matched_at = now()`,
		id, spotifyID, spotifyByHand, followers, listeners, statsAt)
	return err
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
	s.loadSpotifySoon(id)
	s.writeSpotifyLink(w, r, id)
}
