package spotify

import (
	"context"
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
	siteRoot     = "https://open.spotify.com"
	queryURL     = "https://api-partner.spotify.com/pathfinder/v2/query"
	metadataURL  = "https://spclient.wg.spotify.com/metadata/4/track/"
	browserAgent = "Mozilla/5.0 (X11; Linux x86_64; rv:140.0) Gecko/20100101 Firefox/140.0"
	plainAgent   = "curl/8.5.0"
	requestGap   = time.Second
	maxPage      = 8 << 20
	maxReply     = 4 << 20
)

var ErrNotFound = errors.New("spotify: not found")

type StatusError struct{ Code int }

func (e *StatusError) Error() string { return fmt.Sprintf("spotify: HTTP %d", e.Code) }

func hasStatus(err error, code int) bool {
	var se *StatusError
	return errors.As(err, &se) && se.Code == code
}

func RateLimited(err error) bool { return hasStatus(err, http.StatusTooManyRequests) }

type Client struct {
	site     string
	query    string
	metadata string
	gap      time.Duration
	http     *http.Client

	mu         sync.Mutex
	next       time.Time
	lastQuick  time.Time
	pauseUntil time.Time

	authMu     sync.Mutex
	token      string
	tokenUntil time.Time

	playerMu sync.Mutex
	player   *webPlayer
}

func New() *Client {
	return NewWithBaseURLs(siteRoot, queryURL, metadataURL, requestGap)
}

func NewWithBaseURLs(site, query, metadata string, gap time.Duration) *Client {
	return &Client{
		site:     strings.TrimRight(site, "/"),
		query:    query,
		metadata: metadata,
		gap:      gap,
		http:     &http.Client{Timeout: 20 * time.Second},
	}
}

func (c *Client) WithProxy(proxy *url.URL) *Client {
	c.http = &http.Client{Timeout: 20 * time.Second, Transport: &http.Transport{Proxy: http.ProxyURL(proxy)}}
	return c
}

func (c *Client) do(ctx context.Context, req *http.Request, limit int64) (int, []byte, error) {
	if err := c.wait(ctx); err != nil {
		return 0, nil, err
	}
	resp, err := c.http.Do(req.WithContext(ctx))
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusTooManyRequests {
		c.backOff(resp)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, limit))
	return resp.StatusCode, body, err
}

func (c *Client) get(ctx context.Context, target, agent string, limit int64) ([]byte, error) {
	req, err := http.NewRequest(http.MethodGet, target, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", agent)
	req.Header.Set("Accept-Language", "en")
	code, body, err := c.do(ctx, req, limit)
	if err != nil {
		return nil, err
	}
	if code != http.StatusOK {
		return nil, &StatusError{Code: code}
	}
	return body, nil
}
