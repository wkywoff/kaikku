package lyrics

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	_ "github.com/lib/pq"
)

func openTestDB(t *testing.T) *sql.DB {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set, skipping DB-backed test")
	}
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Ping(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		db.Exec(`DELETE FROM lyrics WHERE deezer_id LIKE 'test-lyrics-%'`)
		db.Close()
	})
	return db
}

type fakeProvider struct {
	name  string
	l     *Lyrics
	err   error
	calls atomic.Int32
	delay time.Duration
}

func (f *fakeProvider) Name() string { return f.name }
func (f *fakeProvider) Find(ctx context.Context, t Track) (*Lyrics, error) {
	f.calls.Add(1)
	time.Sleep(f.delay)
	if f.l == nil {
		return nil, f.err
	}
	cp := *f.l
	return &cp, f.err
}

func waitForSearches(t *testing.T, s *Service) {
	t.Helper()
	for range 300 {
		s.mu.Lock()
		running := len(s.inflight)
		s.mu.Unlock()
		if running == 0 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("a search did not end")
}

func storedText(t *testing.T, db *sql.DB, id, source string, sync Sync, age time.Duration) {
	t.Helper()
	old := lines(sync)
	old.Source = source
	body, _ := json.Marshal(old)
	if _, err := db.Exec(`INSERT INTO lyrics (deezer_id, source, sync, body, fetched_at) VALUES ($1, $2, $3, $4, now() - $5 * interval '1 second')`,
		id, source, string(sync), body, age.Seconds()); err != nil {
		t.Fatal(err)
	}
}

func lines(sync Sync) *Lyrics {
	return &Lyrics{Sync: sync, Lines: []Line{{Start: 1, End: 2, Text: "строка"}}}
}

func TestService_WordSyncWinsAtOnceOtherwiseBestWithPreferences(t *testing.T) {
	db := openTestDB(t)
	dz := &fakeProvider{name: "deezer", l: lines(SyncWord)}
	lc := &fakeProvider{name: "lrclib", l: lines(SyncLine), delay: 2 * time.Second}
	s := &Service{DB: db, Providers: []Provider{dz, lc}}
	started := time.Now()
	if l, err := s.Get(context.Background(), Track{DeezerID: "test-lyrics-1"}); err != nil || l == nil || l.Source != "deezer" || time.Since(started) > time.Second {
		t.Fatalf("got %+v, %v after %v", l, err, time.Since(started))
	}
	if l, _ := s.Get(context.Background(), Track{DeezerID: "test-lyrics-1"}); l == nil || dz.calls.Load() != 1 {
		t.Fatalf("not cached: deezer calls %d", dz.calls.Load())
	}

	s2 := &Service{DB: db, Providers: []Provider{
		&fakeProvider{name: "lrclib", l: lines(SyncLine)},
		&fakeProvider{name: "deezer", l: lines(SyncLine)},
	}}
	if l, _ := s2.Get(context.Background(), Track{DeezerID: "test-lyrics-2"}); l == nil || l.Source != "deezer" {
		t.Fatalf("line sync tie: %+v", l)
	}
	slow := func(name string) *fakeProvider {
		return &fakeProvider{name: name, l: lines(SyncLine), delay: 300 * time.Millisecond}
	}
	sp := &Service{DB: db, Providers: []Provider{slow("deezer"), slow("lrcred"), slow("lrclib")}}
	started = time.Now()
	if l, _ := sp.Get(context.Background(), Track{DeezerID: "test-lyrics-8"}); l == nil || l.Source != "lrcred" || time.Since(started) > 700*time.Millisecond {
		t.Fatalf("parallel: %+v after %v", l, time.Since(started))
	}
	s3 := &Service{DB: db, Providers: []Provider{
		&fakeProvider{name: "deezer", l: lines(SyncNone)},
		&fakeProvider{name: "lrcred"},
		&fakeProvider{name: "lrclib", l: lines(SyncLine)},
	}}
	if l, _ := s3.Get(context.Background(), Track{DeezerID: "test-lyrics-3"}); l == nil || l.Source != "lrclib" {
		t.Fatalf("timing first: %+v", l)
	}
	s4 := &Service{DB: db, Providers: []Provider{
		&fakeProvider{name: "deezer", l: lines(SyncNone)},
		&fakeProvider{name: "lrclib", l: lines(SyncNone)},
	}}
	if l, _ := s4.Get(context.Background(), Track{DeezerID: "test-lyrics-6"}); l == nil || l.Source != "deezer" {
		t.Fatalf("text tie: %+v", l)
	}
}

func TestService_MissingIsRememberedUnlessAllFailed(t *testing.T) {
	db := openTestDB(t)
	none := &fakeProvider{name: "deezer"}
	s := &Service{DB: db, Providers: []Provider{none}}
	for i := 0; i < 2; i++ {
		if l, err := s.Get(context.Background(), Track{DeezerID: "test-lyrics-4"}); l != nil || err != nil {
			t.Fatalf("got %+v, %v", l, err)
		}
	}
	if none.calls.Load() != 1 {
		t.Errorf("missing lyrics not remembered: %d calls", none.calls.Load())
	}

	down := &fakeProvider{name: "lrclib", err: errors.New("timeout")}
	s2 := &Service{DB: db, Providers: []Provider{&fakeProvider{name: "deezer"}, down}}
	for i := 0; i < 2; i++ {
		if _, err := s2.Get(context.Background(), Track{DeezerID: "test-lyrics-7"}); err == nil {
			t.Fatal("want an error when a source is down and nothing was found")
		}
	}
	if down.calls.Load() != 2 {
		t.Fatalf("failure was cached: calls %d", down.calls.Load())
	}
}

func TestService_BetterSourceDownIsAskedAgain(t *testing.T) {
	db := openTestDB(t)
	deezer := &fakeProvider{name: "deezer", err: errors.New("HTTP 503: busy")}
	lrclib := &fakeProvider{name: "lrclib", l: lines(SyncLine)}
	s := &Service{DB: db, Providers: []Provider{&fakeProvider{name: "lrcred"}, deezer, lrclib}}
	for i := 0; i < 2; i++ {
		if l, err := s.Get(context.Background(), Track{DeezerID: "test-lyrics-9"}); err != nil || l == nil || l.Source != "lrclib" {
			t.Fatalf("got %+v, %v", l, err)
		}
	}
	if deezer.calls.Load() != 2 {
		t.Errorf("deezer asked %d times, want 2 (result not saved)", deezer.calls.Load())
	}
	s2 := &Service{DB: db, Providers: []Provider{&fakeProvider{name: "deezer", l: lines(SyncLine)}, &fakeProvider{name: "lrclib", err: errors.New("timeout")}}}
	s2.Get(context.Background(), Track{DeezerID: "test-lyrics-10"})
	var n int
	db.QueryRow(`SELECT count(*) FROM lyrics WHERE deezer_id = 'test-lyrics-10'`).Scan(&n)
	if n != 1 {
		t.Error("deezer result must be saved when only lrclib failed")
	}
}

func TestService_ConcurrentRequestsShareOneSearch(t *testing.T) {
	db := openTestDB(t)
	slow := &fakeProvider{name: "apple", l: lines(SyncSyllable), delay: 100 * time.Millisecond}
	s := &Service{DB: db, Providers: []Provider{slow}}
	var wg sync.WaitGroup
	for i := 0; i < 5; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if l, err := s.Get(context.Background(), Track{DeezerID: "test-lyrics-5"}); err != nil || l == nil {
				t.Errorf("got %+v, %v", l, err)
			}
		}()
	}
	wg.Wait()
	if slow.calls.Load() != 1 {
		t.Errorf("searched %d times", slow.calls.Load())
	}
}

func TestService_SameRecordingOnAnotherReleaseSharesLyrics(t *testing.T) {
	db := openTestDB(t)
	p := &fakeProvider{name: "lrclib", l: lines(SyncLine)}
	s := &Service{DB: db, Providers: []Provider{p}}
	single := Track{DeezerID: "test-lyrics-20", ISRC: "TESTLYRICS01", Title: "Song"}
	album := Track{DeezerID: "test-lyrics-21", ISRC: "TESTLYRICS01", Title: "Song"}
	if l, err := s.Get(context.Background(), single); err != nil || l == nil {
		t.Fatalf("single: %+v, %v", l, err)
	}
	l, err := s.Get(context.Background(), album)
	if err != nil || l == nil || l.Source != "lrclib" {
		t.Fatalf("album: %+v, %v", l, err)
	}
	if p.calls.Load() != 1 {
		t.Errorf("searched %d times for one recording", p.calls.Load())
	}
	if err := s.Forget(context.Background(), album.DeezerID, album.ISRC); err != nil {
		t.Fatal(err)
	}
	var n int
	db.QueryRow(`SELECT count(*) FROM lyrics WHERE isrc = 'TESTLYRICS01'`).Scan(&n)
	if n != 0 {
		t.Errorf("%d rows left after Forget", n)
	}
}

func TestService_RecheckThatFindsNothingKeepsOldLyrics(t *testing.T) {
	db := openTestDB(t)
	storedText(t, db, "test-lyrics-30", "lrclib", SyncLine, 40*24*time.Hour)
	p := &fakeProvider{name: "lrclib"}
	s := &Service{DB: db, Providers: []Provider{p}}
	l, err := s.Get(context.Background(), Track{DeezerID: "test-lyrics-30"})
	if err != nil || l == nil || len(l.Lines) != 1 {
		t.Fatalf("got %+v, %v; want the old lyrics", l, err)
	}
	waitForSearches(t, s)
	if p.calls.Load() != 1 {
		t.Errorf("expired lyrics must be searched again, calls=%d", p.calls.Load())
	}
	var fresh bool
	db.QueryRow(`SELECT fetched_at > now() - interval '1 minute' FROM lyrics WHERE deezer_id = 'test-lyrics-30'`).Scan(&fresh)
	if !fresh {
		t.Error("kept lyrics must be marked as checked now")
	}
}

func TestService_LRCRedOutranksDeezerWords(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	dz := func() *fakeProvider { return &fakeProvider{name: "deezer", l: lines(SyncWord)} }
	s := &Service{DB: db, Providers: []Provider{dz(), &fakeProvider{name: "lrcred", l: lines(SyncWord), delay: 200 * time.Millisecond}}}
	if l, _ := s.Get(ctx, Track{DeezerID: "test-lyrics-40"}); l == nil || l.Source != "lrcred" {
		t.Fatalf("lrcred words: %+v", l)
	}
	s = &Service{DB: db, Providers: []Provider{dz(), &fakeProvider{name: "lrcred", l: lines(SyncLine)}}}
	if l, _ := s.Get(ctx, Track{DeezerID: "test-lyrics-41"}); l == nil || l.Source != "deezer" {
		t.Fatalf("deezer words over lrcred lines: %+v", l)
	}
	down := &fakeProvider{name: "lrcred", err: errors.New("HTTP 429")}
	s = &Service{DB: db, Providers: []Provider{dz(), down}}
	for i := 0; i < 2; i++ {
		if l, err := s.Get(ctx, Track{DeezerID: "test-lyrics-42"}); err != nil || l == nil || l.Source != "deezer" {
			t.Fatalf("got %+v, %v", l, err)
		}
	}
	if down.calls.Load() != 2 {
		t.Errorf("lrcred asked %d times, want 2 (deezer result not saved)", down.calls.Load())
	}
}

func TestService_OldDeezerWordsAreRechecked(t *testing.T) {
	db := openTestDB(t)
	storedText(t, db, "test-lyrics-43", "deezer", SyncWord, 40*24*time.Hour)
	storedText(t, db, "test-lyrics-44", "lrcred", SyncWord, 40*24*time.Hour)
	p := &fakeProvider{name: "lrcred", l: lines(SyncWord)}
	s := &Service{DB: db, Providers: []Provider{p}}
	s.Get(context.Background(), Track{DeezerID: "test-lyrics-43"})
	waitForSearches(t, s)
	if l, _ := s.Get(context.Background(), Track{DeezerID: "test-lyrics-43"}); l == nil || l.Source != "lrcred" {
		t.Fatalf("old deezer words: %+v", l)
	}
	if l, _ := s.Get(context.Background(), Track{DeezerID: "test-lyrics-44"}); l == nil || p.calls.Load() != 1 {
		t.Fatalf("lrcred words must stay: %+v, calls %d", l, p.calls.Load())
	}
}

func TestService_FreshReleasesAreRecheckedSooner(t *testing.T) {
	db := openTestDB(t)
	stored := func(id, source string, sync Sync, hoursAgo int) {
		t.Helper()
		var body []byte
		if source != "" {
			l := lines(sync)
			l.Source = source
			body, _ = json.Marshal(l)
		}
		if _, err := db.Exec(`INSERT INTO lyrics (deezer_id, source, sync, body, fetched_at) VALUES ($1, $2, $3, $4, now() - $5 * interval '1 hour')`,
			id, source, string(sync), body, hoursAgo); err != nil {
			t.Fatal(err)
		}
	}
	for i, c := range []struct {
		what     string
		source   string
		sync     Sync
		hoursAgo int
		fresh    bool
		searched int32
	}{
		{"nothing found on a new song", "", "", 5, true, 1},
		{"nothing found on a new song just now", "", "", 2, true, 0},
		{"nothing found on an old song", "", "", 5, false, 0},
		{"lines of a new song", "lrclib", SyncLine, 25, true, 1},
		{"lines of a new song from today", "lrclib", SyncLine, 20, true, 0},
		{"lines of an old song", "lrclib", SyncLine, 25, false, 0},
		{"words of a new song", "lrcred", SyncWord, 25, true, 0},
	} {
		id := fmt.Sprintf("test-lyrics-5%d", i)
		stored(id, c.source, c.sync, c.hoursAgo)
		p := &fakeProvider{name: "lrcred", l: lines(SyncWord)}
		s := &Service{DB: db, Providers: []Provider{p}}
		if _, err := s.Get(context.Background(), Track{DeezerID: id, Fresh: c.fresh}); err != nil {
			t.Fatal(err)
		}
		waitForSearches(t, s)
		if p.calls.Load() != c.searched {
			t.Errorf("%s: searched %d times, want %d", c.what, p.calls.Load(), c.searched)
		}
	}
}

func TestService_FailedRecheckKeepsTheText(t *testing.T) {
	db := openTestDB(t)
	storedText(t, db, "test-lyrics-60", "lrclib", SyncLine, 2*24*time.Hour)
	down := &fakeProvider{name: "lrclib", err: errors.New("HTTP 503: busy")}
	s := &Service{DB: db, Providers: []Provider{down, &fakeProvider{name: "deezer"}}}
	read := func(want int32, why string) {
		t.Helper()
		if l, err := s.Get(context.Background(), Track{DeezerID: "test-lyrics-60", Fresh: true}); err != nil || l == nil || len(l.Lines) != 1 {
			t.Fatalf("got %+v, %v; want the text we already have", l, err)
		}
		waitForSearches(t, s)
		if down.calls.Load() != want {
			t.Errorf("searched %d times, want %d: %s", down.calls.Load(), want, why)
		}
	}
	read(1, "the text is a day old")
	read(1, "nobody waits for a source that is down again within the hour")
	if _, err := db.Exec(`UPDATE lyrics SET fetched_at = fetched_at - interval '61 minutes' WHERE deezer_id = 'test-lyrics-60'`); err != nil {
		t.Fatal(err)
	}
	read(2, "a failed recheck isn't an answer for the whole day")
}

func TestService_BetterTextIsKeptForAnHourWhileTheBestSourceIsDown(t *testing.T) {
	db := openTestDB(t)
	storedText(t, db, "test-lyrics-72", "lrclib", SyncLine, 40*24*time.Hour)
	down := &fakeProvider{name: "lrcred", err: errors.New("HTTP 503: busy")}
	s := &Service{DB: db, Providers: []Provider{down, &fakeProvider{name: "deezer", l: lines(SyncWord)}}}
	read := func(source string, searches int32) {
		t.Helper()
		l, err := s.Get(context.Background(), Track{DeezerID: "test-lyrics-72"})
		if err != nil || l == nil || l.Source != source {
			t.Fatalf("got %+v, %v; want the text of %s", l, err, source)
		}
		waitForSearches(t, s)
		if n := down.calls.Load(); n != searches {
			t.Errorf("searched %d times, want %d", n, searches)
		}
	}
	read("lrclib", 1)
	read("deezer", 1)
	if _, err := db.Exec(`UPDATE lyrics SET fetched_at = fetched_at - interval '61 minutes' WHERE deezer_id = 'test-lyrics-72'`); err != nil {
		t.Fatal(err)
	}
	read("deezer", 2)
}

func TestService_ForgottenTextDoesNotComeBackFromARunningSearch(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	storedText(t, db, "test-lyrics-71", "lrclib", SyncLine, 40*24*time.Hour)
	p := &fakeProvider{name: "lrclib", delay: 200 * time.Millisecond}
	s := &Service{DB: db, Providers: []Provider{p}}
	song := Track{DeezerID: "test-lyrics-71", ISRC: "TESTLYRICS71"}
	if l, _ := s.Get(ctx, song); l == nil {
		t.Fatal("the known text was not shown")
	}
	if err := s.Forget(ctx, song.DeezerID, song.ISRC); err != nil {
		t.Fatal(err)
	}
	if l, err := s.Get(ctx, song); l != nil || err != nil {
		t.Errorf("found again: %+v, %v; want a new search that finds nothing", l, err)
	}
	time.Sleep(100 * time.Millisecond)
	if l, _ := s.Stored(ctx, song.DeezerID); l != nil {
		t.Errorf("the forgotten text was saved again: %+v", l)
	}
	if n := p.calls.Load(); n != 2 {
		t.Errorf("searched %d times, want 2", n)
	}
}

func TestService_KnownTextIsShownWhileABetterOneIsLookedFor(t *testing.T) {
	db := openTestDB(t)
	storedText(t, db, "test-lyrics-70", "lrclib", SyncLine, 2*24*time.Hour)
	p := &fakeProvider{name: "lrcred", l: lines(SyncWord), delay: 500 * time.Millisecond}
	s := &Service{DB: db, Providers: []Provider{p}}
	song := Track{DeezerID: "test-lyrics-70", Fresh: true}
	started := time.Now()
	for i := range 2 {
		ctx, leave := context.WithCancel(context.Background())
		l, err := s.Get(ctx, song)
		leave()
		if err != nil || l == nil || l.Source != "lrclib" || time.Since(started) > 400*time.Millisecond {
			t.Fatalf("listener %d: %+v, %v after %v; want the known text at once", i, l, err, time.Since(started))
		}
	}
	waitForSearches(t, s)
	if l, err := s.Get(context.Background(), song); err != nil || l == nil || l.Source != "lrcred" {
		t.Errorf("the next time: %+v, %v; want the better text", l, err)
	}
	if n := p.calls.Load(); n != 1 {
		t.Errorf("searched %d times, want 1", n)
	}
}

func TestService_StopsWaitingForSourcesThatCannotDoBetter(t *testing.T) {
	db := openTestDB(t)
	const soon, late = 100 * time.Millisecond, 900 * time.Millisecond
	for i, c := range []struct {
		what      string
		providers []Provider
		source    string
		waits     bool
	}{
		{"lines of Deezer, LRCLIB has lines at best", []Provider{
			&fakeProvider{name: "deezer", l: lines(SyncLine)}, &fakeProvider{name: "lrclib", l: lines(SyncLine), delay: late},
		}, "deezer", false},
		{"lines of Deezer, then lrc.red has nothing", []Provider{
			&fakeProvider{name: "lrcred", delay: soon}, &fakeProvider{name: "deezer", l: lines(SyncLine)}, &fakeProvider{name: "lrclib", l: lines(SyncLine), delay: late},
		}, "deezer", false},
		{"words of Deezer, then lrc.red has nothing", []Provider{
			&fakeProvider{name: "lrcred", delay: soon}, &fakeProvider{name: "deezer", l: lines(SyncWord)}, &fakeProvider{name: "lrclib", l: lines(SyncLine), delay: late},
		}, "deezer", false},
		{"lines of Deezer, then lrc.red fails", []Provider{
			&fakeProvider{name: "lrcred", err: errors.New("HTTP 503: busy"), delay: soon}, &fakeProvider{name: "deezer", l: lines(SyncLine)}, &fakeProvider{name: "lrclib", l: lines(SyncLine), delay: late},
		}, "deezer", false},
		{"plain text of Deezer, LRCLIB may have lines", []Provider{
			&fakeProvider{name: "deezer", l: lines(SyncNone)}, &fakeProvider{name: "lrclib", l: lines(SyncLine), delay: late},
		}, "lrclib", true},
		{"lines of LRCLIB, Deezer may have words", []Provider{
			&fakeProvider{name: "deezer", l: lines(SyncWord), delay: late}, &fakeProvider{name: "lrclib", l: lines(SyncLine)},
		}, "deezer", true},
		{"lines of lrc.red, Deezer may have words", []Provider{
			&fakeProvider{name: "lrcred", l: lines(SyncLine)}, &fakeProvider{name: "deezer", l: lines(SyncWord), delay: late},
		}, "deezer", true},
		{"lines of lrc.red, LRCLIB has lines at best", []Provider{
			&fakeProvider{name: "lrcred", l: lines(SyncLine)}, &fakeProvider{name: "lrclib", l: lines(SyncLine), delay: late},
		}, "lrcred", false},
	} {
		t.Run(c.what, func(t *testing.T) {
			t.Parallel()
			s := &Service{DB: db, Providers: c.providers}
			id := fmt.Sprintf("test-lyrics-8%d", i)
			started := time.Now()
			l, err := s.Get(context.Background(), Track{DeezerID: id})
			if err != nil || l == nil || l.Source != c.source {
				t.Fatalf("got %+v, %v; want the text of %s", l, err, c.source)
			}
			if waited := time.Since(started) >= late; waited != c.waits {
				t.Errorf("answered after %v", time.Since(started))
			}
			var saved bool
			db.QueryRow(`SELECT EXISTS (SELECT 1 FROM lyrics WHERE deezer_id = $1 AND source = $2)`, id, c.source).Scan(&saved)
			if want := !strings.HasSuffix(c.what, "fails"); saved != want {
				t.Errorf("saved: %v, want %v", saved, want)
			}
		})
	}
}
