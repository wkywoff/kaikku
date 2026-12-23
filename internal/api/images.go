package api

import (
	"container/list"
	"context"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

var deezerImageHost = "https://cdn-images.dzcdn.net/images/"

var (
	imageKindRe = regexp.MustCompile(`^(cover|artist|misc|playlist|user)$`)
	imageHashRe = regexp.MustCompile(`^[0-9a-f]{32}$`)
	imageFileRe = regexp.MustCompile(`^([0-9]{2,4})x([0-9]{2,4})-[0-9a-z.-]{1,40}\.(jpg|png)$`)
)

var imageSizes = map[string]bool{"56": true, "64": true, "200": true, "250": true, "300": true, "320": true, "500": true, "640": true, "1000": true}

var imageClient = &http.Client{Timeout: 20 * time.Second}

func (s *Server) handleDeezerImage(w http.ResponseWriter, r *http.Request) {
	kind, hash, file := r.PathValue("kind"), r.PathValue("hash"), r.PathValue("file")
	size := imageFileRe.FindStringSubmatch(file)
	if !imageKindRe.MatchString(kind) || !imageHashRe.MatchString(hash) || size == nil || size[1] != size[2] || !imageSizes[size[1]] {
		http.NotFound(w, r)
		return
	}
	key := kind + "/" + hash + "/" + file
	serveRemoteImage(w, r, key, deezerImageHost+key)
}

const spotifyImageURL = "https://i.scdn.co/image/"

var (
	spotifyImageHost = spotifyImageURL
	spotifyAvatarRe  = regexp.MustCompile(`^ab6761610000(?:e5eb|5174|f178)[0-9a-f]{24}$`)
	spotifyCoverRe   = regexp.MustCompile(`^ab67616d0000(?:b273|1e02|4851)[0-9a-f]{24}$`)
)

var spotifyAvatarSizes = []struct {
	px   int
	code string
}{{160, "f178"}, {320, "5174"}, {640, "e5eb"}}

func spotifyAvatarID(u string) (string, bool) {
	id, ok := strings.CutPrefix(u, spotifyImageURL)
	return id, ok && spotifyAvatarRe.MatchString(id)
}

func spotifyAvatarAt(id string, px int) string {
	code := spotifyAvatarSizes[len(spotifyAvatarSizes)-1].code
	for _, size := range spotifyAvatarSizes {
		if px > 0 && size.px >= px {
			code = size.code
			break
		}
	}
	return id[:12] + code + id[16:]
}

const spotifyHeaderURL = "https://i2o.scdn.co/image/"

var (
	spotifyHeaderHost = spotifyHeaderURL
	spotifyHeaderRe   = regexp.MustCompile(`^ab6761860000(?:1016|1666|660e|6fba)[0-9a-f]{24}$`)
)

func (s *Server) handleSpotifyHeader(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !spotifyHeaderRe.MatchString(id) {
		http.NotFound(w, r)
		return
	}
	serveRemoteImage(w, r, "spotify-header/"+id, spotifyHeaderHost+id)
}

func (s *Server) handleSpotifyImage(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !spotifyAvatarRe.MatchString(id) && !spotifyCoverRe.MatchString(id) {
		http.NotFound(w, r)
		return
	}
	serveRemoteImage(w, r, "spotify/"+id, spotifyImageHost+id)
}

func serveRemoteImage(w http.ResponseWriter, r *http.Request, key, target string) {
	img, ok := imageCache.get(key)
	if !ok {
		var err error
		if img, err = fetchImage(r.Context(), target); err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		imageCache.put(key, img)
	}
	w.Header().Set("Content-Type", img.contentType)
	w.Header().Set("Content-Length", strconv.Itoa(len(img.data)))
	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	w.Write(img.data)
}

const maxImageBytes = 4 << 20

func fetchImage(ctx context.Context, target string) (cachedImage, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return cachedImage{}, errors.New("bad image path")
	}
	resp, err := imageClient.Do(req)
	if err != nil {
		return cachedImage{}, errors.New("image fetch failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return cachedImage{}, errors.New("image not available")
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxImageBytes))
	if err != nil {
		return cachedImage{}, errors.New("image fetch failed")
	}
	ct := resp.Header.Get("Content-Type")
	if ct != "image/jpeg" && ct != "image/png" {
		ct = "image/jpeg"
	}
	return cachedImage{contentType: ct, data: data}, nil
}

var imageCache = &byteCache{max: 48 << 20}

type cachedImage struct {
	contentType string
	data        []byte
}

type byteCache struct {
	max int

	mu    sync.Mutex
	size  int
	order list.List
	m     map[string]*list.Element
}

type byteCacheEntry struct {
	key string
	img cachedImage
}

func (c *byteCache) get(key string) (cachedImage, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.m[key]
	if !ok {
		return cachedImage{}, false
	}
	c.order.MoveToFront(e)
	return e.Value.(*byteCacheEntry).img, true
}

func (c *byteCache) put(key string, img cachedImage) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.m == nil {
		c.m = map[string]*list.Element{}
	}
	if _, ok := c.m[key]; ok || len(img.data) > c.max {
		return
	}
	c.m[key] = c.order.PushFront(&byteCacheEntry{key, img})
	c.size += len(img.data)
	for c.size > c.max {
		last := c.order.Back()
		e := last.Value.(*byteCacheEntry)
		c.order.Remove(last)
		delete(c.m, e.key)
		c.size -= len(e.img.data)
	}
}
