package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/lib/pq"

	"kaikku/internal/deezer"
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
	spotifyRetryFresh  = 24 * time.Hour
	spotifyRecentPlays = 30 * 24 * time.Hour
	spotifyGiveUpAfter = 3
)

type spotifyState struct {
	spotifyID string
	matchedBy string
	matchedAt time.Time
	statsAt   sql.NullTime
}

func (st spotifyState) known() bool { return !st.matchedAt.IsZero() }

func (st spotifyState) stale(now time.Time) bool {
	if st.spotifyID == "" {
		return st.matchedBy != spotifyByHand && now.Sub(st.matchedAt) > spotifyRetryMatch
	}
	return !st.statsAt.Valid || now.Sub(st.statsAt.Time) > spotifyStatsTTL
}

type spotifyRow struct {
	spotifyState
	followers int64
	header    string
	biography string
	links     []spotify.Link
	upcoming  *spotify.Upcoming
}

func (s *Server) spotifyRowOf(id string) (spotifyRow, error) {
	var r spotifyRow
	var links, upcoming []byte
	err := s.DB.QueryRow(
		`SELECT coalesce(spotify_id, ''), matched_by, matched_at, stats_at, coalesce(followers, 0), header_url, biography, links,
		        coalesce(upcoming, 'null')
		   FROM spotify_artists WHERE deezer_id = $1`, id,
	).Scan(&r.spotifyID, &r.matchedBy, &r.matchedAt, &r.statsAt, &r.followers, &r.header, &r.biography, &links, &upcoming)
	if errors.Is(err, sql.ErrNoRows) {
		return spotifyRow{}, nil
	}
	if err != nil {
		return spotifyRow{}, err
	}
	if err := json.Unmarshal(links, &r.links); err != nil {
		return spotifyRow{}, err
	}
	if err := json.Unmarshal(upcoming, &r.upcoming); err != nil {
		return spotifyRow{}, err
	}
	return r, nil
}

func (s *Server) spotifyProfile(id string) spotifyRow {
	if s.Spotify == nil || !validDeezerID(id) {
		return spotifyRow{}
	}
	row, err := s.spotifyRowOf(id)
	if err != nil {
		log.Printf("spotify of %s: %v", id, err)
	}
	if row.spotifyID == "" {
		return spotifyRow{}
	}
	return row
}

type spotifyCard struct {
	avatar, header string
	listeners      int64
}

func (s *Server) spotifyCards(ids []string) map[string]spotifyCard {
	out := map[string]spotifyCard{}
	if s.Spotify == nil || len(ids) == 0 {
		return out
	}
	rows, err := s.DB.Query(
		`SELECT deezer_id, avatar_url, header_url, coalesce(monthly_listeners, 0) FROM spotify_artists
		  WHERE deezer_id = ANY($1) AND spotify_id IS NOT NULL`, pq.Array(ids))
	if err != nil {
		log.Printf("spotify cards: %v", err)
		return out
	}
	defer closeRows("spotify cards", rows)
	for rows.Next() {
		var id string
		var c spotifyCard
		if rows.Scan(&id, &c.avatar, &c.header, &c.listeners) == nil {
			out[id] = c
		}
	}
	return out
}

func (s *Server) addListeners(artists []*deezer.Artist) {
	ids := make([]string, len(artists))
	for i, a := range artists {
		ids[i] = a.ID
	}
	cards := s.spotifyCards(ids)
	for _, a := range artists {
		a.Listeners = cards[a.ID].listeners
	}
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
	if !row.stale(time.Now()) {
		return nil
	}
	spotifyID := row.spotifyID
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
			        followers = NULL, monthly_listeners = NULL, avatar_url = '', header_url = '', biography = '', related = '[]', top = '[]', links = '[]', upcoming = NULL,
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
	upcoming, err := json.Marshal(s.nextUpcoming(ctx, row.upcoming, a.Upcoming))
	if err != nil {
		return err
	}
	_, err = s.DB.Exec(
		`UPDATE spotify_artists SET followers = $3, monthly_listeners = $4, avatar_url = $5, header_url = $6, biography = $7, related = $8,
		        top = $9, links = $10, upcoming = NULLIF($11::jsonb, 'null'), stats_at = now()
		  WHERE deezer_id = $1 AND spotify_id = $2`,
		id, spotifyID, a.Followers, a.MonthlyListeners, a.AvatarURL, a.HeaderURL, a.Biography, listJSON(a.Related), listJSON(a.Top), listJSON(a.Links), upcoming)
	return err
}

func listJSON[T any](list []T) string {
	b, err := json.Marshal(append([]T{}, list...))
	if err != nil {
		return "[]"
	}
	return string(b)
}

func (s *Server) saveFromArtistPage(id string, a *spotify.Artist) error {
	_, err := s.DB.Exec(
		`UPDATE spotify_artists SET followers = $3, monthly_listeners = $4, stats_at = now(),
		        avatar_url = COALESCE(NULLIF(avatar_url, ''), $5), biography = COALESCE(NULLIF(biography, ''), $6),
		        related = COALESCE(NULLIF(related, '[]'), $7), top = COALESCE(NULLIF(top, '[]'), $8), links = COALESCE(NULLIF(links, '[]'), $9)
		  WHERE deezer_id = $1 AND spotify_id = $2`,
		id, a.ID, a.Followers, a.MonthlyListeners, a.AvatarURL, a.Biography, listJSON(a.Related), listJSON(a.Top), listJSON(a.Links))
	return err
}

func (s *Server) StartSpotify(ctx context.Context) {
	if s.Spotify == nil {
		return
	}
	go every(ctx, spotifyFirstPass, spotifyEvery, func() {
		inPasses(ctx, "spotify", spotifyPasses, s.spotifyBatch)
		inPasses(ctx, "spotify related", relatedPasses, s.relatedBatch)
		inPasses(ctx, "spotify top", topTracksPasses, func(ctx context.Context) bool { return s.topTracksBatch(ctx, "") })
		inPasses(ctx, "spotify albums", albumPasses, s.spotifyAlbumBatch)
	})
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

func (s *Server) saveSpotifyByHand(ctx context.Context, id string, a *spotify.Artist) error {
	var followers, listeners, statsAt any
	if a == nil {
		a = &spotify.Artist{}
	} else {
		followers, listeners = a.Followers, a.MonthlyListeners
		if a.QueryError == nil {
			statsAt = time.Now()
		}
	}
	upcoming, err := json.Marshal(s.nextUpcoming(ctx, nil, a.Upcoming))
	if err != nil {
		return err
	}
	_, err = s.DB.Exec(
		`INSERT INTO spotify_artists (deezer_id, spotify_id, matched_by, followers, monthly_listeners, stats_at, avatar_url, header_url,
		        biography, related, top, links, upcoming)
		 VALUES ($1, NULLIF($2, ''), $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, NULLIF($13::jsonb, 'null'))
		 ON CONFLICT (deezer_id) DO UPDATE SET spotify_id = EXCLUDED.spotify_id, matched_by = EXCLUDED.matched_by,
		        followers = EXCLUDED.followers, monthly_listeners = EXCLUDED.monthly_listeners, stats_at = EXCLUDED.stats_at,
		        avatar_url = EXCLUDED.avatar_url, header_url = EXCLUDED.header_url, biography = EXCLUDED.biography,
		        related = EXCLUDED.related, top = EXCLUDED.top, links = EXCLUDED.links, upcoming = EXCLUDED.upcoming, matched_at = now()`,
		id, a.ID, spotifyByHand, followers, listeners, statsAt, a.AvatarURL, a.HeaderURL, a.Biography,
		listJSON(a.Related), listJSON(a.Top), listJSON(a.Links), upcoming)
	if err != nil {
		return err
	}
	return s.forgetRelated(id, a.ID)
}
