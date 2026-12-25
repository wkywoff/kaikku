package ytdlp

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"testing"
)

func TestBlocked_MarksOnlyServerWideRefusals(t *testing.T) {
	base := errors.New("exit status 1")
	for out, want := range map[string]bool{
		"ERROR: [youtube] x: Sign in to confirm you’re not a bot. Use --cookies":                true,
		"ERROR: [youtube] x: Sign in to confirm you're not a bot":                               true,
		"ERROR: [youtube] x: The current session has been rate-limited by YouTube for up to an": true,
		"ERROR: [youtube] x: Video unavailable":                                                 false,
		"ERROR: [youtube] x: Sign in to confirm your age":                                       false,
	} {
		err := classify(base, out)
		if errors.Is(err, ErrBlocked) != want {
			t.Errorf("%q: blocked = %v, want %v", out, !want, want)
		}
		if !errors.Is(err, base) || err.Error() != base.Error() {
			t.Errorf("%q: the original error is lost: %v", out, err)
		}
	}
	if classify(nil, "not a bot") != nil {
		t.Error("no error became an error")
	}
	if !errors.Is(fmt.Errorf("download: %w", classify(base, "not a bot")), ErrBlocked) {
		t.Error("wrapping hides ErrBlocked")
	}
}

func TestDownload_BlockedStopsAfterDefaultClients(t *testing.T) {
	calls := fakeYtDlp(t, "")
	_, err := Download(context.Background(), "blockedVideo", t.TempDir(), "x")
	if !errors.Is(err, ErrBlocked) {
		t.Fatalf("Download: %v, want ErrBlocked", err)
	}
	if len(*calls) != 2 {
		t.Errorf("yt-dlp ran %d times, want 2: %q", len(*calls), *calls)
	}
}

func TestFindMatches_BlockedSearchStopsTheCascade(t *testing.T) {
	calls := fakeYtDlp(t, "BLOCKED")
	_, err := FindMatches(context.Background(), Want{Artist: "Artist", Title: "Song", Album: "Album", DurationMs: 200000}, 15, 4000)
	if !errors.Is(err, ErrBlocked) {
		t.Fatalf("FindMatches: %v, want ErrBlocked", err)
	}
	if len(*calls) != 1 {
		t.Errorf("searches: %q, want only the first one", *calls)
	}
}

func fakeSearches(t *testing.T, results ...string) *[]string {
	t.Helper()
	var calls []string
	var fakes []func(context.Context, string, ...string) *exec.Cmd
	for _, r := range results {
		fakeYtDlp(t, r)
		fakes = append(fakes, execCommand)
	}
	execCommand = func(ctx context.Context, name string, args ...string) *exec.Cmd {
		calls = append(calls, strings.Join(args, " "))
		return fakes[min(len(calls), len(fakes))-1](ctx, name, args...)
	}
	return &calls
}

func TestFindMatches_NotFoundOnlyWhenEverySearchAnswered(t *testing.T) {
	want := Want{Artist: "Artist", Title: "Song", Album: "Album", DurationMs: 200000}
	other, right := searchLine("live", "Song (Live)", 200), searchLine("okA", "Song", 200)
	for name, tc := range map[string]struct {
		searches []string
		runs     int
		is       error
		says     string
	}{
		"nothing fits":               {[]string{other}, 4, ErrNoMatch, "Artist Song\": only other versions"},
		"refused after the first":    {[]string{other, "BLOCKED"}, 2, ErrBlocked, "not a bot"},
		"refused after a failure":    {[]string{"FAILED", "BLOCKED"}, 2, ErrBlocked, "not a bot"},
		"one search failed":          {[]string{other, "FAILED", other}, 4, nil, "Connection refused"},
		"found in spite of failures": {[]string{"FAILED", other, right}, 3, nil, ""},
	} {
		t.Run(name, func(t *testing.T) {
			calls := fakeSearches(t, tc.searches...)
			_, err := FindMatches(context.Background(), want, 15, 4000)
			if tc.says == "" && err != nil || tc.says != "" && (err == nil || !strings.Contains(err.Error(), tc.says)) {
				t.Errorf("error %v, want %q in it", err, tc.says)
			}
			for _, kind := range []error{ErrNoMatch, ErrBlocked} {
				if errors.Is(err, kind) != (tc.is == kind) {
					t.Errorf("error %v: is %q = %v", err, kind, errors.Is(err, kind))
				}
			}
			if len(*calls) != tc.runs {
				t.Errorf("%d searches, want %d: %q", len(*calls), tc.runs, *calls)
			}
		})
	}
}

func TestFindMatches_OutOfTimeIsNotNotFound(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	calls := fakeYtDlp(t, searchLine("live", "Song (Live)", 200))
	fake := execCommand
	execCommand = func(ctx context.Context, name string, args ...string) *exec.Cmd {
		if len(*calls) == 1 {
			cancel()
		}
		return fake(ctx, name, args...)
	}
	_, err := FindMatches(ctx, Want{Artist: "Artist", Title: "Song", DurationMs: 200000}, 15, 4000)
	if !errors.Is(err, context.Canceled) || errors.Is(err, ErrNoMatch) {
		t.Errorf("error %v, want the canceled context", err)
	}
	if len(*calls) != 2 {
		t.Errorf("searches after the time ran out: %q", *calls)
	}
}

func TestOpenStream_BlockedGivesUpAtOnce(t *testing.T) {
	calls := fakeYtDlp(t, searchLine("blockedA", "Song", 200)+searchLine("okB", "Song", 200))
	_, _, err := OpenStream(context.Background(), Want{Artist: "Artist", Title: "Song", DurationMs: 200000}, 15, 4000, 3)
	if !errors.Is(err, ErrBlocked) {
		t.Fatalf("OpenStream: %v, want ErrBlocked", err)
	}
	if len(*calls) != 2 {
		t.Errorf("yt-dlp calls: %q", *calls)
	}
}

func TestBlocked_FromStreamAndHelper(t *testing.T) {
	calls := fakeYtDlp(t, "")
	if _, err := Stream(context.Background(), "blockedV"); !errors.Is(err, ErrBlocked) {
		t.Errorf("Stream: %v, want ErrBlocked", err)
	}
	enableWarmForTest(t)
	if _, err := Resolve(context.Background(), "blockedV"); !errors.Is(err, ErrBlocked) {
		t.Errorf("Resolve via the helper: %v, want ErrBlocked", err)
	}
	if n := countCalls(*calls, "-c "); n != 1 {
		t.Errorf("helper started %d times: %q", n, *calls)
	}
}
