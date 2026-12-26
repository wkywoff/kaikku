package api

import (
	"context"
	"encoding/json"
	"log"
	"strings"
	"time"

	"github.com/lib/pq"

	"kaikku/internal/deezer"
)

const (
	reissueFirstPass = 10 * time.Minute
	reissueEvery     = time.Hour
	reissuePasses    = 4
	reissueBatchSize = 300
	reissueRecheck   = 14 * 24 * time.Hour
)

var reissueLimit = deezer.NewLimiter(3, 5*time.Second)

type trackCheck struct {
	albumID   string
	deadCover string
	successor *deezer.Track
	albumKept bool
}

func (c trackCheck) apply(t *deezer.Track) {
	if c.successor != nil && !c.albumKept && t.AlbumID == c.albumID {
		t.AlbumID, t.Album, t.CoverURL = c.successor.AlbumID, c.successor.Album, c.successor.CoverURL
		return
	}
	if c.deadCover == "" || t.CoverURL != c.deadCover {
		return
	}
	t.CoverURL = ""
	if c.successor != nil {
		t.CoverURL = c.successor.CoverURL
	}
}

func (s *Server) followReissues(tracks []deezer.Track) {
	if len(tracks) == 0 {
		return
	}
	checks := s.reissuesOf(songIDs(tracks))
	for i := range tracks {
		checks[tracks[i].ID].apply(&tracks[i])
	}
}

func (s *Server) reissuesOf(ids []string) map[string]trackCheck {
	out := map[string]trackCheck{}
	rows, err := s.DB.Query(`
		SELECT c.deezer_id, COALESCE(c.album_id, ''), COALESCE(c.dead_cover, ''), c.successor,
		       COALESCE(a.edited OR a.cover_custom OR a.hidden OR a.artist_ids IS NOT NULL OR a.tracklist IS NOT NULL, false)
		  FROM track_checks c LEFT JOIN albums a ON a.deezer_id = c.album_id
		 WHERE c.deezer_id = ANY($1) AND (c.successor_id IS NOT NULL OR c.dead_cover IS NOT NULL)`, pq.Array(ids))
	if err != nil {
		log.Printf("reissues: %v", err)
		return out
	}
	for rows.Next() {
		var id string
		var c trackCheck
		var successor []byte
		if rows.Scan(&id, &c.albumID, &c.deadCover, &successor, &c.albumKept) != nil {
			continue
		}
		if successor != nil && json.Unmarshal(successor, &c.successor) != nil {
			c.successor = nil
		}
		out[id] = c
	}
	closeRows("reissues", rows)
	return out
}

func (s *Server) StartReissues(ctx context.Context) {
	go every(ctx, reissueFirstPass, reissueEvery, func() {
		inPasses(ctx, "reissues", reissuePasses, s.reissueBatch)
	})
}

func (s *Server) reissueBatch(ctx context.Context) bool {
	todo, err := s.idList(`
		SELECT x.deezer_id FROM (
			SELECT deezer_id, 0 AS turn FROM liked_tracks
			UNION ALL SELECT deezer_id, 1 FROM playlist_items
			UNION ALL SELECT deezer_id, 2 FROM plays WHERE played_at > now() - interval '180 days'
			UNION ALL SELECT substr(j.source_ref, 8), 3 FROM ingest_jobs j JOIN saved_albums a ON a.deezer_id = j.album_deezer_id
			           WHERE j.source_ref LIKE 'deezer:%') x
		  LEFT JOIN track_checks c ON c.deezer_id = x.deezer_id
		 WHERE x.deezer_id ~ '^[1-9][0-9]*$'
		   AND (c.checked_at IS NULL OR c.checked_at < now() - $1 * interval '1 second')
		 GROUP BY x.deezer_id
		 ORDER BY min(x.turn), random()
		 LIMIT $2`, int(reissueRecheck.Seconds()), reissueBatchSize)
	if err != nil {
		log.Printf("reissues: %v", err)
		return false
	}
	return workThrough(ctx, "reissues", todo, s.checkReissue) && len(todo) == reissueBatchSize
}

func (s *Server) checkReissue(ctx context.Context, id string) error {
	if err := reissueLimit.WaitContext(ctx); err != nil {
		return err
	}
	known, playable, err := s.Deezer.LiveTrack(id)
	if deezer.NotFound(err) {
		known, err = s.savedTrack(id)
	}
	if err != nil {
		return err
	}
	check := trackCheck{albumID: known.AlbumID}
	if !playable {
		if check, err = s.checkGoneTrack(ctx, id, known); err != nil {
			return err
		}
	}
	return s.storeTrackCheck(id, check)
}

func (s *Server) checkGoneTrack(ctx context.Context, id string, known deezer.Track) (trackCheck, error) {
	check := trackCheck{albumID: known.AlbumID}
	if !validDeezerID(known.AlbumID) {
		return check, nil
	}
	if err := reissueLimit.WaitContext(ctx); err != nil {
		return check, err
	}
	if gone, err := s.Deezer.AlbumGone(known.AlbumID); err != nil || !gone {
		return check, err
	}
	if strings.HasPrefix(known.CoverURL, "http") {
		gone, err := s.Deezer.CoverGone(known.CoverURL)
		if err != nil {
			return check, err
		}
		if gone {
			check.deadCover = known.CoverURL
		}
	}
	var err error
	check.successor, err = s.findSuccessor(ctx, id, known)
	return check, err
}

func (s *Server) findSuccessor(ctx context.Context, id string, known deezer.Track) (*deezer.Track, error) {
	if known.ISRC == "" {
		return nil, nil
	}
	if err := reissueLimit.WaitContext(ctx); err != nil {
		return nil, err
	}
	found, playable, err := s.Deezer.LiveTrack("isrc:" + known.ISRC)
	if deezer.NotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !playable || found.ID == id || !sameLength(found.DurationMs, known.DurationMs) {
		return nil, nil
	}
	return &found, nil
}

func sameLength(a, b int) bool {
	return a-b <= sameRecordingDurationMs && b-a <= sameRecordingDurationMs
}

func (s *Server) savedTrack(id string) (deezer.Track, error) {
	saved, err := s.savedTracks([]string{id})
	return saved[id], err
}

const albumIsOnlyTheContext = `(COALESCE(p.meta->>'album_id', '') = '' OR p.meta->>'album_id' LIKE 'k%'
	OR EXISTS (SELECT 1 FROM albums a WHERE a.deezer_id = p.meta->>'album_id'
	              AND p.deezer_id = ANY(a.tracklist) AND p.deezer_id <> ALL(COALESCE(a.tracklist_from, '{}'))))`

const savedCopies = `
	SELECT DISTINCT ON (deezer_id) deezer_id, meta FROM (
		SELECT deezer_id, meta, 1 AS choice, added_at AS saved_at FROM liked_tracks WHERE deezer_id = ANY($1)
		UNION ALL SELECT deezer_id, meta, 2, added_at FROM playlist_items WHERE deezer_id = ANY($1)
		UNION ALL SELECT p.deezer_id, p.meta, CASE WHEN ` + albumIsOnlyTheContext + ` THEN 5 ELSE 3 END, p.played_at
		  FROM plays p WHERE p.deezer_id = ANY($1)
		UNION ALL SELECT substr(source_ref, 8), jsonb_build_object(
			'title', title, 'artist', artist_name, 'artist_id', artist_deezer_id,
			'album', album_title, 'album_id', album_deezer_id, 'cover_url', cover_url, 'isrc', isrc,
			'track_no', track_no, 'disc_no', disc_no, 'duration_ms', duration_ms, 'explicit', explicit), 4, created_at
		  FROM ingest_jobs WHERE source_ref = ANY($2)) x
	 ORDER BY deezer_id, choice >= 4, choice = 5, COALESCE(meta->>'isrc', '') = '', choice, saved_at`

func (s *Server) savedTracks(ids []string) (map[string]deezer.Track, error) {
	jobs := make([]string, len(ids))
	for i, id := range ids {
		jobs[i] = "deezer:" + id
	}
	rows, err := s.DB.Query(savedCopies, pq.Array(ids), pq.Array(jobs))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	saved := make(map[string]deezer.Track, len(ids))
	for rows.Next() {
		var id string
		var meta []byte
		var t deezer.Track
		if err := rows.Scan(&id, &meta); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(meta, &t); err != nil {
			return nil, err
		}
		t.ID = id
		saved[id] = t
	}
	return saved, rows.Err()
}

func (s *Server) storeTrackCheck(id string, c trackCheck) error {
	var successorID, successor any
	if c.successor != nil {
		raw, err := json.Marshal(c.successor)
		if err != nil {
			return err
		}
		successorID, successor = c.successor.ID, raw
		s.Deezer.ForgetAlbum(c.albumID)
	}
	_, err := s.DB.Exec(`
		INSERT INTO track_checks (deezer_id, album_id, dead_cover, successor_id, successor)
		VALUES ($1, NULLIF($2, ''), NULLIF($3, ''), $4, $5)
		ON CONFLICT (deezer_id) DO UPDATE SET checked_at = now(), album_id = EXCLUDED.album_id,
		   dead_cover = EXCLUDED.dead_cover, successor_id = EXCLUDED.successor_id, successor = EXCLUDED.successor`,
		id, c.albumID, c.deadCover, successorID, successor)
	return err
}

func (s *Server) successorsOf(lists ...[]deezer.Track) map[string]string {
	var ids []string
	for _, tracks := range lists {
		for _, t := range tracks {
			ids = append(ids, t.ID)
		}
	}
	found, err := s.successors(`WHERE successor_id IS NOT NULL AND deezer_id = ANY($1)`, pq.Array(ids))
	if err != nil {
		log.Printf("reissues: %v", err)
	}
	return found
}

func (s *Server) allSuccessors() (map[string]string, error) {
	return s.successors(`WHERE successor_id IS NOT NULL`)
}

func (s *Server) successors(where string, args ...any) (map[string]string, error) {
	rows, err := s.DB.Query(`SELECT deezer_id, successor_id FROM track_checks `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var id, successor string
		if err := rows.Scan(&id, &successor); err != nil {
			return nil, err
		}
		out[id] = successor
	}
	return out, rows.Err()
}
