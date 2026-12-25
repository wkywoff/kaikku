package ytdlp

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

const audioFile = "0123456789abcdefghijklmnopqrstuvwxyz0123456789ABCD"

type shakyServer struct {
	*httptest.Server
	mu     sync.Mutex
	ranges []string
	conns  []string
}

const (
	wholeRange = -1
	noAnswer   = -2
)

type answer struct {
	bytes  int
	stall  bool
	status int
}

func newShakyServer(t *testing.T, http2 bool, answers ...answer) *shakyServer {
	t.Helper()
	s := &shakyServer{}
	s.Server = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		a := answers[min(len(s.ranges), len(answers)-1)]
		s.ranges = append(s.ranges, strings.TrimPrefix(r.Header.Get("Range"), "bytes="))
		s.conns = append(s.conns, r.RemoteAddr)
		s.mu.Unlock()
		if a.status != 0 {
			http.Error(w, "no", a.status)
			return
		}
		var from, to int
		fmt.Sscanf(r.Header.Get("Range"), "bytes=%d-%d", &from, &to)
		to = min(to, len(audioFile)-1)
		if a.bytes != noAnswer {
			w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", from, to, len(audioFile)))
			w.Header().Set("Content-Length", fmt.Sprint(to-from+1))
			w.WriteHeader(http.StatusPartialContent)
			if a.bytes == wholeRange || a.bytes >= to-from+1 {
				io.WriteString(w, audioFile[from:to+1])
				return
			}
			io.WriteString(w, audioFile[from:from+a.bytes])
			w.(http.Flusher).Flush()
		}
		if a.stall {
			<-r.Context().Done()
		}
		panic(http.ErrAbortHandler)
	}))
	s.EnableHTTP2 = http2
	s.StartTLS()
	t.Cleanup(s.Close)
	return s
}

func (s *shakyServer) asked() (ranges []string, conns int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	addrs := slices.Clone(s.conns)
	slices.Sort(addrs)
	return slices.Clone(s.ranges), len(slices.Compact(addrs))
}

func impatientFetch(t *testing.T, answers ...answer) {
	t.Helper()
	oldIdle, oldPauses := fetchIdle, fetchPauses
	fetchIdle, fetchPauses = time.Minute, []time.Duration{0, time.Millisecond, time.Millisecond}
	if slices.ContainsFunc(answers, func(a answer) bool { return a.stall }) {
		fetchIdle = 400 * time.Millisecond
	}
	t.Cleanup(func() { fetchIdle, fetchPauses = oldIdle, oldPauses })
}

func (s *shakyServer) fetch(t *testing.T, link string) (string, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	body, err := Fetch(ctx, s.Client(), &Media{URL: link})
	if err != nil {
		return "", err
	}
	defer body.Close()
	data, err := io.ReadAll(body)
	return string(data), err
}

func TestFetch_GoesOnWhereTheConnectionBroke(t *testing.T) {
	whole := answer{bytes: wholeRange}
	for name, tc := range map[string]struct {
		answers []answer
		ranges  []string
	}{
		"stalled halfway":           {[]answer{{bytes: 20, stall: true}, whole}, []string{"0-10485759", "20-49"}},
		"dropped halfway":           {[]answer{{bytes: 20}, whole}, []string{"0-10485759", "20-49"}},
		"stalled before the answer": {[]answer{{bytes: 20}, {bytes: noAnswer, stall: true}, whole}, []string{"0-10485759", "20-49", "20-49"}},
		"server trouble":            {[]answer{{bytes: 20}, {status: http.StatusServiceUnavailable}, whole}, []string{"0-10485759", "20-49", "20-49"}},
		"dropped every 9 bytes":     {[]answer{{bytes: 9}}, []string{"0-10485759", "9-49", "18-49", "27-49", "36-49", "45-49"}},
	} {
		for _, http2 := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, http2=%v", name, http2), func(t *testing.T) {
				impatientFetch(t, tc.answers...)
				srv := newShakyServer(t, http2, tc.answers...)
				if data, err := srv.fetch(t, srv.URL); err != nil || data != audioFile {
					t.Errorf("got %q, %v", data, err)
				}
				ranges, conns := srv.asked()
				if !slices.Equal(ranges, tc.ranges) {
					t.Errorf("asked for %q, want %q", ranges, tc.ranges)
				}
				if conns != len(ranges) {
					t.Errorf("%d requests over %d connections, want a new one each time", len(ranges), conns)
				}
			})
		}
	}
}

func TestFetch_RedirectedRequestsDoNotShareAConnection(t *testing.T) {
	answers := []answer{{bytes: 20, stall: true}, {bytes: wholeRange}}
	impatientFetch(t, answers...)
	srv := newShakyServer(t, true, answers...)
	front := httptest.NewServer(http.RedirectHandler(srv.URL, http.StatusFound))
	defer front.Close()
	if data, err := srv.fetch(t, front.URL); err != nil || data != audioFile {
		t.Errorf("got %q, %v", data, err)
	}
	if ranges, conns := srv.asked(); len(ranges) != 2 || conns != 2 {
		t.Errorf("%d requests over %d connections, want the second one away from the stalled connection", len(ranges), conns)
	}
}

func TestFetch_GivesUpWithoutProgress(t *testing.T) {
	for name, tc := range map[string]struct {
		then     answer
		requests int
	}{
		"dropped at once": {answer{}, 4},
		"stalled":         {answer{bytes: noAnswer, stall: true}, 4},
		"expired link":    {answer{status: http.StatusForbidden}, 2},
	} {
		t.Run(name, func(t *testing.T) {
			impatientFetch(t, tc.then)
			srv := newShakyServer(t, false, answer{bytes: 20}, tc.then)
			data, err := srv.fetch(t, srv.URL)
			if !errors.Is(err, errFetch) || data != audioFile[:20] {
				t.Errorf("got %q, %v; want the first 20 bytes and errFetch", data, err)
			}
			if strings.Contains(fmt.Sprint(err), srv.URL) {
				t.Errorf("the signed link is in the error: %v", err)
			}
			if ranges, _ := srv.asked(); len(ranges) != tc.requests {
				t.Errorf("%d requests, want %d: %q", len(ranges), tc.requests, ranges)
			}
		})
	}
}

func TestFetch_StalledStartIsLeftToTheDownloader(t *testing.T) {
	silent := answer{bytes: noAnswer, stall: true}
	impatientFetch(t, silent)
	srv := newShakyServer(t, false, silent)
	if _, err := srv.fetch(t, srv.URL); !errors.Is(err, errStalled) || !errors.Is(err, errFetch) {
		t.Errorf("Fetch = %v, want errFetch because of the stall", err)
	}
	if ranges, _ := srv.asked(); len(ranges) != 1 {
		t.Errorf("%d requests, want one and yt-dlp's downloader next", len(ranges))
	}
}

func TestFetch_StopsWithItsContext(t *testing.T) {
	impatientFetch(t)
	srv := newShakyServer(t, false, answer{bytes: 20, stall: true})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	body, err := Fetch(ctx, srv.Client(), &Media{URL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	defer body.Close()
	time.AfterFunc(50*time.Millisecond, cancel)
	if _, err := io.ReadAll(body); !errors.Is(err, context.Canceled) {
		t.Errorf("read error %v, want the context's", err)
	}
	if ranges, _ := srv.asked(); len(ranges) != 1 {
		t.Errorf("asked again after the end: %q", ranges)
	}
}
