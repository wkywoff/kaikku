package deezer

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const emptyImageHash = "d41d8cd98f00b204e9800998ecf8427e"

var imageProbe = &http.Client{
	Timeout:       10 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func NotFound(err error) bool {
	var apiErr *APIError
	return errors.As(err, &apiErr) && apiErr.NotFound()
}

func (c *Client) LiveTrack(id string) (track Track, playable bool, err error) {
	var t struct {
		deezerTrack
		Readable bool `json:"readable"`
	}
	if err := c.get("/track/"+url.PathEscape(id), &t); err != nil {
		return Track{}, false, fmt.Errorf("live track: %w", err)
	}
	return convertTrack(t.deezerTrack), t.Readable, nil
}

func (c *Client) AlbumGone(id string) (bool, error) {
	var a deezerAlbum
	err := c.get("/album/"+url.PathEscape(id), &a)
	if NotFound(err) {
		return true, nil
	}
	if err != nil {
		return false, fmt.Errorf("live album: %w", err)
	}
	return strconv.FormatInt(a.ID, 10) != id, nil
}

func (c *Client) CoverGone(coverURL string) (bool, error) {
	resp, err := imageProbe.Head(coverURL)
	if err != nil {
		return false, fmt.Errorf("cover: %w", err)
	}
	resp.Body.Close()
	if resp.StatusCode >= http.StatusInternalServerError {
		return false, fmt.Errorf("cover: unexpected status %d", resp.StatusCode)
	}
	return strings.Contains(resp.Header.Get("Location"), emptyImageHash), nil
}
