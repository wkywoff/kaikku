package musicbrainz

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const (
	apiRoot       = "https://musicbrainz.org/ws/2"
	userAgent     = "kaikku (https://github.com/wkywoff/kaikku)"
	requestGap    = 1100 * time.Millisecond
	busyRetries   = 3
	busyPauseGaps = 3
	maxBody       = 4 << 20
)

type Client struct {
	base string
	gap  time.Duration
	http *http.Client

	mu   sync.Mutex
	next time.Time
}

func New() *Client {
	return NewWithBaseURL(apiRoot, requestGap)
}

func NewWithBaseURL(base string, gap time.Duration) *Client {
	return &Client{base: strings.TrimRight(base, "/"), gap: gap, http: &http.Client{Timeout: 15 * time.Second}}
}

type StatusError struct{ Code int }

func (e *StatusError) Error() string { return fmt.Sprintf("musicbrainz: HTTP %d", e.Code) }

var errNotFound = errors.New("musicbrainz: not found")

func (c *Client) wait(ctx context.Context) error {
	c.mu.Lock()
	now := time.Now()
	at := now
	if c.next.After(now) {
		at = c.next
	}
	c.next = at.Add(c.gap)
	c.mu.Unlock()
	if at.Equal(now) {
		return nil
	}
	t := time.NewTimer(at.Sub(now))
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func (c *Client) backOff(pause time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if until := time.Now().Add(pause); until.After(c.next) {
		c.next = until
	}
}

func (c *Client) get(ctx context.Context, path string, q url.Values, out any) error {
	q.Set("fmt", "json")
	for attempt := 1; ; attempt++ {
		err := c.getOnce(ctx, c.base+path+"?"+q.Encode(), out)
		var se *StatusError
		if !errors.As(err, &se) || se.Code != http.StatusServiceUnavailable || attempt > busyRetries {
			return err
		}
		c.backOff(busyPauseGaps * c.gap * time.Duration(attempt))
	}
}

func (c *Client) getOnce(ctx context.Context, target string, out any) error {
	if err := c.wait(ctx); err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return errNotFound
	}
	if resp.StatusCode != http.StatusOK {
		return &StatusError{Code: resp.StatusCode}
	}
	return json.NewDecoder(io.LimitReader(resp.Body, maxBody)).Decode(out)
}

type Credit struct {
	ID   string
	Name string
}

func (c *Client) ISRCCredits(ctx context.Context, isrc string) ([][]Credit, error) {
	var r struct {
		Recordings []struct {
			ArtistCredit []struct {
				Artist struct {
					ID   string `json:"id"`
					Name string `json:"name"`
				} `json:"artist"`
			} `json:"artist-credit"`
		} `json:"recordings"`
	}
	err := c.get(ctx, "/isrc/"+url.PathEscape(isrc), url.Values{"inc": {"artist-credits"}}, &r)
	if errors.Is(err, errNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	out := make([][]Credit, 0, len(r.Recordings))
	for _, rec := range r.Recordings {
		credits := make([]Credit, 0, len(rec.ArtistCredit))
		for _, ac := range rec.ArtistCredit {
			credits = append(credits, Credit{ID: ac.Artist.ID, Name: ac.Artist.Name})
		}
		out = append(out, credits)
	}
	return out, nil
}

type Candidate struct {
	ID      string
	Name    string
	Score   int
	Aliases []string
}

func (c *Client) SearchArtists(ctx context.Context, name string, limit int) ([]Candidate, error) {
	var r struct {
		Artists []struct {
			ID      string `json:"id"`
			Name    string `json:"name"`
			Score   int    `json:"score"`
			Aliases []struct {
				Name string `json:"name"`
			} `json:"aliases"`
		} `json:"artists"`
	}
	q := url.Values{"query": {`artist:"` + quoteLucene(name) + `"`}, "limit": {fmt.Sprint(limit)}}
	if err := c.get(ctx, "/artist", q, &r); err != nil {
		return nil, err
	}
	out := make([]Candidate, 0, len(r.Artists))
	for _, a := range r.Artists {
		cand := Candidate{ID: a.ID, Name: a.Name, Score: a.Score}
		for _, al := range a.Aliases {
			cand.Aliases = append(cand.Aliases, al.Name)
		}
		out = append(out, cand)
	}
	return out, nil
}

func quoteLucene(s string) string {
	return strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s)
}

func (c *Client) ReleaseGroupTitles(ctx context.Context, artistID string) ([]string, error) {
	var r struct {
		ReleaseGroups []struct {
			Title string `json:"title"`
		} `json:"release-groups"`
	}
	if err := c.get(ctx, "/release-group", url.Values{"artist": {artistID}, "limit": {"100"}}, &r); err != nil {
		return nil, err
	}
	out := make([]string, 0, len(r.ReleaseGroups))
	for _, rg := range r.ReleaseGroups {
		out = append(out, rg.Title)
	}
	return out, nil
}

type Area struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Countries    []string `json:"iso-3166-1-codes"`
	Subdivisions []string `json:"iso-3166-2-codes"`
}

func (a *Area) CountryCode() string {
	if len(a.Countries) > 0 {
		return a.Countries[0]
	}
	if len(a.Subdivisions) > 0 {
		country, _, _ := strings.Cut(a.Subdivisions[0], "-")
		return country
	}
	return ""
}

type Genre struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

type Artist struct {
	ID        string  `json:"id"`
	Name      string  `json:"name"`
	Type      string  `json:"type"`
	Country   string  `json:"country"`
	Area      *Area   `json:"area"`
	BeginArea *Area   `json:"begin-area"`
	Genres    []Genre `json:"genres"`
	LifeSpan  struct {
		Begin string `json:"begin"`
		End   string `json:"end"`
	} `json:"life-span"`
}

func (c *Client) Artist(ctx context.Context, id string) (*Artist, error) {
	var a Artist
	if err := c.get(ctx, "/artist/"+url.PathEscape(id), url.Values{"inc": {"genres"}}, &a); err != nil {
		return nil, err
	}
	return &a, nil
}

type AreaDetails struct {
	Area
	Names  map[string]string
	Parent *Area
}

func (c *Client) AreaDetails(ctx context.Context, id string) (*AreaDetails, error) {
	var r struct {
		Area
		Aliases []struct {
			Name    string `json:"name"`
			Locale  string `json:"locale"`
			Primary bool   `json:"primary"`
		} `json:"aliases"`
		Relations []struct {
			Type      string `json:"type"`
			Direction string `json:"direction"`
			Area      *Area  `json:"area"`
		} `json:"relations"`
	}
	if err := c.get(ctx, "/area/"+url.PathEscape(id), url.Values{"inc": {"aliases area-rels"}}, &r); err != nil {
		return nil, err
	}
	d := &AreaDetails{Area: r.Area, Names: map[string]string{}}
	for _, a := range r.Aliases {
		if a.Locale != "" && (a.Primary || d.Names[a.Locale] == "") {
			d.Names[a.Locale] = a.Name
		}
	}
	for _, rel := range r.Relations {
		if rel.Type == "part of" && rel.Direction == "backward" && rel.Area != nil && rel.Area.ID != "" {
			d.Parent = rel.Area
			break
		}
	}
	return d, nil
}
