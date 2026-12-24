package spotify

import (
	"context"
	"encoding/json"
	"fmt"
	"math/big"
	"net/http"
	"regexp"
	"slices"
	"strings"
)

const creditsMax = 100

const base62 = "0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ"

func gid(id string) string {
	n, sixtyTwo := new(big.Int), big.NewInt(62)
	for _, ch := range id {
		n.Mul(n, sixtyTwo).Add(n, big.NewInt(int64(strings.IndexRune(base62, ch))))
	}
	return fmt.Sprintf("%032x", n)
}

func (c *Client) ISRC(ctx context.Context, trackID string) (string, error) {
	return c.externalID(ctx, "track", trackID, "isrc", isrcPattern)
}

func (c *Client) UPC(ctx context.Context, albumID string) (string, error) {
	return c.externalID(ctx, "album", albumID, "upc", upcPattern)
}

func (c *Client) externalID(ctx context.Context, kind, id, wanted string, valid *regexp.Regexp) (string, error) {
	if !ValidID(id) {
		return "", ErrNotFound
	}
	for attempt := 0; ; attempt++ {
		token, err := c.accessToken(ctx)
		if err != nil {
			return "", err
		}
		req, err := http.NewRequest(http.MethodGet, c.metadata+kind+"/"+gid(id)+"?market=from_token", nil)
		if err != nil {
			return "", err
		}
		req.Header.Set("User-Agent", browserAgent)
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Accept", "application/json")
		req.Header.Set("App-Platform", "WebPlayer")
		code, body, err := c.do(ctx, req, maxReply)
		switch {
		case err != nil:
			return "", err
		case code == http.StatusUnauthorized && attempt == 0:
			c.forgetToken()
			continue
		case code == http.StatusNotFound:
			return "", ErrNotFound
		case code != http.StatusOK:
			return "", &StatusError{Code: code}
		}
		var meta struct {
			ExternalID []struct {
				Type string `json:"type"`
				ID   string `json:"id"`
			} `json:"external_id"`
		}
		if err := json.Unmarshal(body, &meta); err != nil {
			return "", err
		}
		for _, x := range meta.ExternalID {
			if code := strings.ToUpper(x.ID); x.Type == wanted && valid.MatchString(code) {
				return code, nil
			}
		}
		return "", nil
	}
}

type Credit struct {
	Name   string `json:"name"`
	Role   string `json:"role"`
	Group  string `json:"group"`
	Artist string `json:"artist,omitempty"`
}

type Credits struct {
	Sources []string `json:"sources"`
	People  []Credit `json:"people"`
}

func (c *Client) Credits(ctx context.Context, trackID string) (*Credits, error) {
	if !ValidID(trackID) {
		return nil, ErrNotFound
	}
	var r struct {
		Data struct {
			TrackUnion struct {
				Typename     string `json:"__typename"`
				CreditsTrait struct {
					Contributors struct {
						Items []struct {
							Name      string `json:"name"`
							Role      string `json:"role"`
							URI       string `json:"uri"`
							RoleGroup struct {
								Name string `json:"name"`
							} `json:"roleGroup"`
						} `json:"items"`
					} `json:"contributors"`
					Sources struct {
						Items []struct {
							Name string `json:"name"`
						} `json:"items"`
					} `json:"sources"`
				} `json:"creditsTrait"`
			} `json:"trackUnion"`
		} `json:"data"`
	}
	vars := map[string]any{"trackUri": "spotify:track:" + trackID, "contributorsLimit": creditsMax, "contributorsOffset": 0, "enableAiDisclosure": false}
	if err := c.run(ctx, opCredits, vars, &r); err != nil {
		return nil, err
	}
	u := r.Data.TrackUnion
	if u.Typename == "NotFound" {
		return nil, ErrNotFound
	}
	out := &Credits{Sources: []string{}, People: []Credit{}}
	for _, s := range u.CreditsTrait.Sources.Items {
		if name := strings.TrimSpace(s.Name); name != "" && !slices.Contains(out.Sources, name) {
			out.Sources = append(out.Sources, name)
		}
	}
	for _, p := range u.CreditsTrait.Contributors.Items {
		name := strings.TrimSpace(p.Name)
		if name == "" {
			continue
		}
		out.People = append(out.People, Credit{
			Name: name, Role: strings.TrimSpace(p.Role), Group: strings.TrimSpace(p.RoleGroup.Name), Artist: idOf("artist", p.URI),
		})
	}
	return out, nil
}
