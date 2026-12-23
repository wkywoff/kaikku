package spotify

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
)

const (
	opArtist   = "queryArtistOverview"
	opTracks   = "searchTracks"
	opArtists  = "searchArtists"
	opAlbums   = "searchAlbums"
	opAlbum    = "getAlbum"
	opCredits  = "queryTrackCreditsGroupedModal"
	opUpcoming = "albumPreRelease"
)

var rootOf = map[string]string{
	opArtist: "artistUnion", opAlbum: "albumUnion", opCredits: "trackUnion", opUpcoming: "lookup",
	opTracks: "searchV2", opArtists: "searchV2", opAlbums: "searchV2",
}

func (c *Client) run(ctx context.Context, op string, vars any, out any) error {
	for attempt := 0; ; attempt++ {
		hash, err := c.operationHash(ctx, op)
		if err != nil {
			return err
		}
		token, err := c.accessToken(ctx)
		if err != nil {
			return err
		}
		code, body, err := c.post(ctx, op, hash, token, vars)
		if err != nil {
			return err
		}
		switch {
		case code == http.StatusOK:
			if err := checkReply(op, body); err != nil {
				return err
			}
			return json.Unmarshal(body, out)
		case code == http.StatusUnauthorized && attempt == 0:
			c.forgetToken()
		case code == http.StatusPreconditionFailed && attempt == 0:
			c.forgetPlayer()
		default:
			return &StatusError{Code: code}
		}
	}
}

func checkReply(op string, body []byte) error {
	var r struct {
		Data   map[string]json.RawMessage `json:"data"`
		Errors []struct {
			Message string `json:"message"`
			Path    []any  `json:"path"`
		} `json:"errors"`
	}
	if err := json.Unmarshal(body, &r); err != nil {
		return err
	}
	for _, e := range r.Errors {
		if len(e.Path) == 0 || e.Path[0] == rootOf[op] {
			return fmt.Errorf("spotify %s: %s", op, e.Message)
		}
	}
	if root := r.Data[rootOf[op]]; len(root) == 0 || string(root) == "null" {
		return fmt.Errorf("spotify %s: empty reply", op)
	}
	return nil
}

func (c *Client) post(ctx context.Context, op, hash, token string, vars any) (int, []byte, error) {
	payload, err := json.Marshal(map[string]any{
		"operationName": op,
		"variables":     vars,
		"extensions":    map[string]any{"persistedQuery": map[string]any{"version": 1, "sha256Hash": hash}},
	})
	if err != nil {
		return 0, nil, err
	}
	req, err := http.NewRequest(http.MethodPost, c.query, bytes.NewReader(payload))
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("User-Agent", browserAgent)
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("App-Platform", "WebPlayer")
	return c.do(ctx, req, maxReply)
}
