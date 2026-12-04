package lastfm

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"testing"
	"time"
)

func TestSign_MatchesSpec(t *testing.T) {
	c := &Client{Key: "xxxxxxxx", Secret: "mysecret"}
	v := url.Values{"token": {"xxxxxxx"}, "method": {"auth.getSession"}, "api_key": {"xxxxxxxx"}, "format": {"json"}}
	sum := md5.Sum([]byte("api_keyxxxxxxxxmethodauth.getSessiontokenxxxxxxxmysecret"))
	if got := c.sign(v); got != hex.EncodeToString(sum[:]) {
		t.Fatalf("sign = %s", got)
	}
}

func fakeLastfm(t *testing.T, handle func(v url.Values) string) (*Client, *[]url.Values) {
	t.Helper()
	var got []url.Values
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.ParseForm()
		got = append(got, r.Form)
		w.Write([]byte(handle(r.Form)))
	}))
	t.Cleanup(srv.Close)
	return &Client{Key: "k", Secret: "s", BaseURL: srv.URL}, &got
}

func TestScrobble_BatchParamsAndSignature(t *testing.T) {
	c, got := fakeLastfm(t, func(url.Values) string { return `{"scrobbles":{"@attr":{"accepted":2,"ignored":0}}}` })
	at := time.Unix(1700000000, 0)
	err := c.Scrobble(context.Background(), "sess", []Track{
		{Artist: "A", Title: "One", Album: "Al", Duration: 200, Started: at},
		{Artist: "B", Title: "Two", Started: at.Add(time.Minute)},
	})
	if err != nil {
		t.Fatal(err)
	}
	v := (*got)[0]
	if v.Get("method") != "track.scrobble" || v.Get("sk") != "sess" || v.Get("artist[0]") != "A" || v.Get("track[1]") != "Two" ||
		v.Get("timestamp[1]") != "1700000060" || v.Get("duration[0]") != "200" || v.Has("album[1]") || v.Get("format") != "json" {
		t.Fatalf("params: %v", v)
	}
	sig := v.Get("api_sig")
	v.Del("api_sig")
	if c.sign(v) != sig {
		t.Fatal("bad signature")
	}
}

func TestErrors_Classified(t *testing.T) {
	code := 9
	c, _ := fakeLastfm(t, func(url.Values) string { return `{"error":` + strconv.Itoa(code) + `,"message":"x"}` })
	err := c.NowPlaying(context.Background(), "sess", Track{Artist: "A", Title: "T"})
	if !SessionInvalid(err) || Retryable(err) {
		t.Fatalf("code 9: %v", err)
	}
	code = 11
	err = c.NowPlaying(context.Background(), "sess", Track{Artist: "A", Title: "T"})
	if SessionInvalid(err) || !Retryable(err) {
		t.Fatalf("code 11: %v", err)
	}
	code = 6
	if err = c.NowPlaying(context.Background(), "sess", Track{Artist: "A", Title: "T"}); Retryable(err) {
		t.Fatalf("code 6 must not be retried: %v", err)
	}
	if !Retryable(errors.New("connection refused")) {
		t.Fatal("network errors are retried")
	}
}

func TestSession(t *testing.T) {
	c, got := fakeLastfm(t, func(url.Values) string { return `{"session":{"name":"testuser","key":"abc","subscriber":0}}` })
	name, key, err := c.Session(context.Background(), "tok")
	if err != nil || name != "testuser" || key != "abc" || (*got)[0].Get("token") != "tok" {
		t.Fatalf("%q %q %v", name, key, err)
	}
	if u := c.AuthURL("https://music.example/lastfm"); u != "https://www.last.fm/api/auth/?api_key=k&cb=https%3A%2F%2Fmusic.example%2Flastfm" {
		t.Fatal(u)
	}
}
