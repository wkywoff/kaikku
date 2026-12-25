package api

import (
	"net/http"
	"testing"
	"time"
)

func TestSessionStarts(t *testing.T) {
	var s sessionStarts
	at := time.Now()
	for _, step := range []struct {
		user  string
		after time.Duration
		want  bool
	}{
		{"a", 0, true},
		{"a", time.Second, false},
		{"b", time.Second, true},
		{"a", sessionBreak - time.Minute, false},
		{"a", sessionBreak - time.Minute, false},
		{"a", sessionBreak, true},
		{"a", time.Second, false},
	} {
		at = at.Add(step.after)
		if got := s.begins(step.user, at); got != step.want {
			t.Errorf("%s after %v: a new session = %v, want %v", step.user, step.after, got, step.want)
		}
	}
}

func TestListenerWhoComesBackWakesTheHelper(t *testing.T) {
	_, router, token, srv := newTestServer(t)
	woken := 0
	srv.Streams = &StreamHub{Wake: func() { woken++ }}
	expect := func(want int, when string) {
		t.Helper()
		if woken != want {
			t.Errorf("%s: woken %d times, want %d", when, woken, want)
		}
	}
	call(t, router, "GET", "/api/me", "wrong", "", http.StatusUnauthorized)
	expect(0, "a stranger")
	call(t, router, "GET", "/api/me", token, "", http.StatusOK)
	call(t, router, "GET", "/api/me/collection", token, "", http.StatusOK)
	call(t, router, "GET", "/api/playlists", token, "", http.StatusOK)
	expect(1, "opening the app")

	app := newSubClient(t, router, token)
	comeBack := func() { srv.sessions.last = map[string]time.Time{} }
	comeBack()
	app.get("ping", nil)
	app.get("getMusicFolders", nil)
	expect(2, "opening another app after a break")
	comeBack()
	app.raw("ping", map[string][]string{"p": {"wrong"}, "f": {"json"}})
	expect(2, "a wrong app password")
}
