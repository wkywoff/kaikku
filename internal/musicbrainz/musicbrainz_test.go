package musicbrainz

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func fakeServer(t *testing.T, h http.HandlerFunc) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return srv
}

func TestRequestsArePacedAndIdentified(t *testing.T) {
	var mu sync.Mutex
	var at []time.Time
	srv := fakeServer(t, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		at = append(at, time.Now())
		mu.Unlock()
		if r.Header.Get("User-Agent") != userAgent || r.URL.Query().Get("fmt") != "json" {
			t.Errorf("request %s, UA %q", r.URL, r.Header.Get("User-Agent"))
		}
		w.Write([]byte(`{"id":"a","name":"A","genres":[{"name":"rock","count":3}]}`))
	})
	c := NewWithBaseURL(srv.URL, 50*time.Millisecond)
	for range 3 {
		a, err := c.Artist(context.Background(), "a")
		if err != nil || a.Name != "A" || len(a.Genres) != 1 {
			t.Fatalf("%+v %v", a, err)
		}
	}
	if gap := at[2].Sub(at[0]); gap < 90*time.Millisecond {
		t.Fatalf("3 requests took %v", gap)
	}
}

func TestWaitGivesUpWithContext(t *testing.T) {
	c := NewWithBaseURL("http://127.0.0.1:1", time.Hour)
	c.wait(context.Background())
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := c.wait(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
}

func TestISRCCredits(t *testing.T) {
	srv := fakeServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/isrc/GBAYE0601498" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if r.URL.Query().Get("inc") != "artist-credits" {
			t.Errorf("inc = %q", r.URL.Query().Get("inc"))
		}
		w.Write([]byte(`{"recordings":[{"artist-credit":[{"artist":{"id":"1","name":"A"}},{"artist":{"id":"2","name":"B"}}]}]}`))
	})
	c := NewWithBaseURL(srv.URL, 0)
	got, err := c.ISRCCredits(context.Background(), "GBAYE0601498")
	if err != nil || len(got) != 1 || len(got[0]) != 2 || got[0][1] != (Credit{ID: "2", Name: "B"}) {
		t.Fatalf("%+v %v", got, err)
	}
	if got, err := c.ISRCCredits(context.Background(), "NONE"); got != nil || err != nil {
		t.Fatalf("unknown ISRC: %+v %v", got, err)
	}
}

func TestSearchQuotesName(t *testing.T) {
	srv := fakeServer(t, func(w http.ResponseWriter, r *http.Request) {
		if q := r.URL.Query().Get("query"); q != `artist:"Say \"Hi\" \\ Bye"` {
			t.Errorf("query = %s", q)
		}
		w.Write([]byte(`{"artists":[{"id":"1","name":"Say","score":97,"aliases":[{"name":"Sei"}]}]}`))
	})
	c := NewWithBaseURL(srv.URL, 0)
	got, err := c.SearchArtists(context.Background(), `Say "Hi" \ Bye`, 5)
	if err != nil || len(got) != 1 || got[0].Score != 97 || got[0].Aliases[0] != "Sei" {
		t.Fatalf("%+v %v", got, err)
	}
}

func TestBusyIsRetriedThenGivenUp(t *testing.T) {
	var calls, busyFor atomic.Int32
	busyFor.Store(2)
	srv := fakeServer(t, func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) <= busyFor.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.Write([]byte(`{"release-groups":[{"title":"A"}]}`))
	})
	c := NewWithBaseURL(srv.URL, 0)
	if got, err := c.ReleaseGroupTitles(context.Background(), "x"); err != nil || len(got) != 1 || calls.Load() != 3 {
		t.Fatalf("%v %v after %d calls", got, err, calls.Load())
	}

	calls.Store(0)
	busyFor.Store(100)
	_, err := c.ReleaseGroupTitles(context.Background(), "x")
	var se *StatusError
	if !errors.As(err, &se) || se.Code != http.StatusServiceUnavailable || calls.Load() != busyRetries+1 {
		t.Fatalf("err = %v after %d calls", err, calls.Load())
	}
}

func TestOtherErrorsAreNotRetried(t *testing.T) {
	var calls atomic.Int32
	srv := fakeServer(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusBadRequest)
	})
	c := NewWithBaseURL(srv.URL, 0)
	if _, err := c.Artist(context.Background(), "x"); err == nil || calls.Load() != 1 {
		t.Fatalf("err = %v after %d calls", err, calls.Load())
	}
}

func TestAreaDetails(t *testing.T) {
	var inc string
	srv := fakeServer(t, func(w http.ResponseWriter, r *http.Request) {
		inc = r.URL.Query().Get("inc")
		w.Write([]byte(`{"id":"a","name":"Khabarovsk","aliases":[{"name":"Хабаровске","locale":"ru"},{"name":"Хабаровск","locale":"ru","primary":true},{"name":"Habarovsk","locale":"fi","primary":true}],
			"relations":[{"type":"part of","direction":"forward","area":{"id":"child","name":"Suburb"}},
			             {"type":"part of","direction":"backward","area":{"id":"krai","name":"Khabarovsk Krai","iso-3166-2-codes":["RU-KHA"]}}]}`))
	})
	c := NewWithBaseURL(srv.URL, 0)
	d, err := c.AreaDetails(context.Background(), "a")
	if err != nil {
		t.Fatal(err)
	}
	if inc != "aliases area-rels" {
		t.Errorf("inc = %q", inc)
	}
	if d.Name != "Khabarovsk" || d.Names["ru"] != "Хабаровск" || d.Names["fi"] != "Habarovsk" || d.Names["en"] != "" {
		t.Errorf("names = %q %v", d.Name, d.Names)
	}
	if d.CountryCode() != "" || d.Parent == nil || d.Parent.ID != "krai" || d.Parent.CountryCode() != "RU" {
		t.Errorf("parent = %+v", d.Parent)
	}
}

func TestAreaCountryCode(t *testing.T) {
	for _, tc := range []struct {
		area Area
		want string
	}{
		{Area{Countries: []string{"GB"}, Subdivisions: []string{"GB-ENG"}}, "GB"},
		{Area{Subdivisions: []string{"US-CA"}}, "US"},
		{Area{}, ""},
	} {
		if got := tc.area.CountryCode(); got != tc.want {
			t.Errorf("%+v: %q, want %q", tc.area, got, tc.want)
		}
	}
}
