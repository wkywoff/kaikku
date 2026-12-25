package api

import (
	"context"
	"encoding/json"
	"log"
	"time"

	"kaikku/internal/deezer"
	"kaikku/internal/safe"
)

const (
	releasesTTL       = 6 * time.Hour
	releasesKept      = 7 * 24 * time.Hour
	releasesFirstPass = time.Minute
	releasesEvery     = time.Hour
	releasesKeys      = "albums:"
)

var releasesPace = deezer.NewLimiter(10, 5*time.Second)

type keptReleases struct {
	albums     []deezer.Album
	freshUntil time.Time
}

func (s *Server) releasesOf(artistID string) (keptReleases, error) {
	key := releasesKeys + artistID
	return cachedUntil(&s.cache, key, func() (keptReleases, time.Time, error) {
		var kept keptReleases
		if s.DeezerCache != nil {
			if data, expires, ok := s.DeezerCache.Get("api:" + key); ok && json.Unmarshal(data, &kept.albums) == nil {
				kept.freshUntil = expires.Add(releasesTTL - releasesKept)
				return kept, kept.freshUntil, nil
			}
		}
		var err error
		kept.albums, err = s.askReleases(artistID)
		kept.freshUntil = time.Now().Add(releasesTTL)
		return kept, kept.freshUntil, err
	})
}

func (s *Server) askReleases(artistID string) ([]deezer.Album, error) {
	albums, err := s.Deezer.GetArtistAlbums(artistID, artistAlbumsFirstPage)
	if err != nil {
		return nil, err
	}
	if s.DeezerCache != nil {
		if data, err := json.Marshal(albums); err == nil {
			s.DeezerCache.Put("api:"+releasesKeys+artistID, data, time.Now().Add(releasesKept))
		}
	}
	return albums, nil
}

func (s *Server) StartReleases(ctx context.Context) {
	if s.DeezerCache == nil {
		return
	}
	go every(ctx, releasesFirstPass, releasesEvery, func() {
		safe.Run("new releases", func() { s.refreshReleases(ctx) })
	})
}

func (s *Server) refreshReleases(ctx context.Context) {
	todo, err := s.idList(`
		SELECT f.deezer_id FROM followed_artists f
		 WHERE f.deezer_id ~ '^[1-9][0-9]*$'
		   AND NOT EXISTS (SELECT 1 FROM deezer_cache c
		                    WHERE c.key = 'api:' || $1 || f.deezer_id AND c.expires_at > now() + $2 * interval '1 second')
		 GROUP BY f.deezer_id
		 ORDER BY random()`, releasesKeys, int((releasesKept - releasesTTL + 2*releasesEvery).Seconds()))
	if err != nil {
		log.Printf("new releases: %v", err)
		return
	}
	workThrough(ctx, "new releases", todo, func(ctx context.Context, artistID string) error {
		if err := releasesPace.WaitContext(ctx); err != nil {
			return err
		}
		_, err := s.askReleases(artistID)
		return err
	})
}
