package lyrics

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"sync"
	"time"

	"kaikku/internal/safe"
)

const (
	retryMissing      = 7 * 24 * time.Hour
	retryBasic        = 30 * 24 * time.Hour
	retryMissingFresh = 4 * time.Hour
	retryBasicFresh   = 24 * time.Hour
	retryFailed       = time.Hour
	findTimeout       = 8 * time.Second
)

type Service struct {
	DB        *sql.DB
	Providers []Provider

	mu       sync.Mutex
	inflight map[string]*call
}

type call struct {
	done chan struct{}
	res  *Lyrics
	err  error
}

var errInterrupted = errors.New("lyrics: the search was interrupted")

func (s *Service) Get(ctx context.Context, t Track) (*Lyrics, error) {
	old, fresh, err := s.load(ctx, t)
	if err != nil {
		return nil, err
	} else if fresh {
		return old, nil
	}
	c, mine := s.enter(t)
	if old != nil {
		if mine {
			safe.Go("lyrics", func() { s.search(context.WithoutCancel(ctx), t, old, c) })
		}
		return old, nil
	}
	if mine {
		s.search(context.WithoutCancel(ctx), t, nil, c)
		return c.res, c.err
	}
	select {
	case <-c.done:
		return c.res, c.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (t Track) recording() string {
	if t.ISRC != "" {
		return "isrc:" + t.ISRC
	}
	return t.DeezerID
}

func (s *Service) enter(t Track) (c *call, mine bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if c, ok := s.inflight[t.recording()]; ok {
		return c, false
	}
	if s.inflight == nil {
		s.inflight = map[string]*call{}
	}
	c = &call{done: make(chan struct{}), err: errInterrupted}
	s.inflight[t.recording()] = c
	return c, true
}

func (s *Service) leave(t Track, c *call) {
	close(c.done)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.inflight[t.recording()] == c {
		delete(s.inflight, t.recording())
	}
}

func (s *Service) dropped(t Track, c *call) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.inflight[t.recording()] != c
}

func (s *Service) search(ctx context.Context, t Track, old *Lyrics, c *call) {
	defer s.leave(t, c)
	res, complete, err := s.find(ctx, t)
	if old != nil && (res == nil || better(old, res)) {
		res, complete, err = old, err == nil, nil
	}
	c.res, c.err = res, err
	if s.dropped(t, c) {
		return
	}
	if improved := old != nil && res != old; err == nil && (complete || improved) {
		if err := s.save(ctx, t, res); err != nil {
			log.Printf("lyrics: save %s: %v", t.DeezerID, err)
		}
	}
	if old != nil && !complete {
		if err := s.postpone(ctx, t); err != nil {
			log.Printf("lyrics: postpone %s: %v", t.DeezerID, err)
		}
	}
}

func (s *Service) find(ctx context.Context, t Track) (best *Lyrics, complete bool, err error) {
	ctx, cancel := context.WithTimeout(ctx, findTimeout)
	defer cancel()
	type result struct {
		name string
		l    *Lyrics
		err  error
	}
	results := make(chan result, len(s.Providers))
	pending := map[string]bool{}
	for _, p := range s.Providers {
		pending[p.Name()] = true
		go func(p Provider) {
			l, err := p.Find(ctx, t)
			results <- result{p.Name(), l, err}
		}(p)
	}
	var errs []error
	var failed []string
	for range s.Providers {
		r := <-results
		delete(pending, r.name)
		switch {
		case r.err != nil:
			log.Printf("lyrics: %s %s: %v", r.name, t.DeezerID, r.err)
			errs = append(errs, r.err)
			failed = append(failed, r.name)
		case r.l != nil && len(r.l.Lines) > 0:
			r.l.Source = r.name
			if best == nil || better(r.l, best) {
				best = r.l
			}
		}
		if best != nil && !beatable(best, pending) {
			break
		}
	}
	if best == nil {
		if len(errs) > 0 {
			return nil, false, errors.Join(errs...)
		}
		return nil, true, nil
	}
	complete = true
	for _, name := range failed {
		if best.Sync == SyncNone || outranked(best, map[string]bool{name: true}) {
			complete = false
			log.Printf("lyrics: %s from %s, not saved: %s did not answer", t.DeezerID, best.Source, name)
		}
	}
	return best, complete, nil
}

func beatable(l *Lyrics, sources map[string]bool) bool {
	for name := range sources {
		if better(&Lyrics{Source: name, Sync: bestSyncOf(name)}, l) {
			return true
		}
	}
	return false
}

func bestSyncOf(source string) Sync {
	switch source {
	case "deezer":
		return SyncWord
	case "lrclib":
		return SyncLine
	}
	return SyncSyllable
}

func outranked(l *Lyrics, sources map[string]bool) bool {
	for name := range sources {
		if sourceOrder[name] > sourceOrder[l.Source] {
			return true
		}
	}
	return false
}

var sourceOrder = map[string]int{"lrcred": 3, "deezer": 2, "lrclib": 1}

const topSource = "lrcred"

func better(a, b *Lyrics) bool {
	if sa, sb := a.Sync != SyncNone, b.Sync != SyncNone; sa != sb {
		return sa
	}
	if wa, wb := a.Sync.Rank() >= SyncWord.Rank(), b.Sync.Rank() >= SyncWord.Rank(); wa != wb {
		return wa
	}
	if oa, ob := sourceOrder[a.Source], sourceOrder[b.Source]; oa != ob {
		return oa > ob
	}
	return a.Sync.Rank() > b.Sync.Rank()
}

func (s *Service) load(ctx context.Context, t Track) (*Lyrics, bool, error) {
	var body []byte
	var sync string
	var fetched time.Time
	err := s.DB.QueryRowContext(ctx, `
		SELECT body, sync, fetched_at FROM lyrics
		WHERE deezer_id = $1 OR ($2 <> '' AND isrc = $2)
		ORDER BY body IS NOT NULL DESC, fetched_at DESC
		LIMIT 1`, t.DeezerID, t.ISRC).Scan(&body, &sync, &fetched)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	age := time.Since(fetched)
	missing, basic := t.retryAfter()
	if body == nil {
		return nil, age < missing, nil
	}
	var l Lyrics
	if err := json.Unmarshal(body, &l); err != nil {
		return nil, false, nil
	}
	return &l, Sync(sync).Rank() >= SyncWord.Rank() && l.Source == topSource || age < basic, nil
}

func (t Track) retryAfter() (missing, basic time.Duration) {
	if t.Fresh {
		return retryMissingFresh, retryBasicFresh
	}
	return retryMissing, retryBasic
}

func (s *Service) postpone(ctx context.Context, t Track) error {
	_, basic := t.retryAfter()
	_, err := s.DB.ExecContext(ctx, `
		UPDATE lyrics SET fetched_at = now() - $3 * interval '1 second'
		 WHERE body IS NOT NULL AND (deezer_id = $1 OR ($2 <> '' AND isrc = $2))`, t.DeezerID, t.ISRC, int((basic - retryFailed).Seconds()))
	return err
}

func (s *Service) save(ctx context.Context, t Track, l *Lyrics) error {
	var body []byte
	source, sync := "", ""
	if l != nil {
		var err error
		if body, err = json.Marshal(l); err != nil {
			return err
		}
		source, sync = l.Source, string(l.Sync)
	}
	_, err := s.DB.ExecContext(ctx, `
		INSERT INTO lyrics (deezer_id, isrc, source, sync, body, fetched_at) VALUES ($1, $2, $3, $4, $5, now())
		ON CONFLICT (deezer_id) DO UPDATE SET isrc = $2, source = $3, sync = $4, body = $5, fetched_at = now()`,
		t.DeezerID, t.ISRC, source, sync, body)
	return err
}

func (s *Service) Stored(ctx context.Context, deezerID string) (*Lyrics, error) {
	var body []byte
	err := s.DB.QueryRowContext(ctx, `SELECT body FROM lyrics WHERE deezer_id = $1`, deezerID).Scan(&body)
	if errors.Is(err, sql.ErrNoRows) || err == nil && body == nil {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var l Lyrics
	if err := json.Unmarshal(body, &l); err != nil {
		return nil, nil
	}
	return &l, nil
}

func (s *Service) Put(ctx context.Context, deezerID string, l *Lyrics) error {
	if l == nil {
		_, err := s.DB.ExecContext(ctx, `DELETE FROM lyrics WHERE deezer_id = $1`, deezerID)
		return err
	}
	return s.save(ctx, Track{DeezerID: deezerID}, l)
}

func (s *Service) Forget(ctx context.Context, deezerID, isrc string) error {
	s.mu.Lock()
	delete(s.inflight, Track{DeezerID: deezerID, ISRC: isrc}.recording())
	s.mu.Unlock()
	_, err := s.DB.ExecContext(ctx, `DELETE FROM lyrics WHERE deezer_id = $1 OR ($2 <> '' AND isrc = $2)`, deezerID, isrc)
	return err
}
