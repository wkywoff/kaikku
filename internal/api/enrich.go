package api

import (
	"context"
	"log"
	"net/http"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"kaikku/internal/deezer"
	"kaikku/internal/safe"
)

var (
	enrichLimit atomic.Pointer[deezer.Limiter]
	enrichMu    sync.Mutex
	enrichQueue = map[string]*deezer.Client{}
	enrichWake  = make(chan struct{}, 1)
	enrichOnce  sync.Once
)

func init() { enrichLimit.Store(deezer.NewLimiter(3, 5*time.Second)) }

const enrichQueueMax = 5000

func deezerTracksOnly(tracks []deezer.Track) []deezer.Track {
	out := make([]deezer.Track, 0, len(tracks))
	for _, t := range tracks {
		if !isLocalID(t.ID) {
			out = append(out, t)
		}
	}
	return out
}

const (
	longestAnswer = 45 * time.Second
	namesTimeout  = 2 * time.Minute
	namesParallel = 8
)

var namesPatience = 300 * time.Millisecond

var namesLimit = deezer.NewLimiter(20, 5*time.Second)

func (s *Server) enrichAlbumTracks(r *http.Request, v viewer, album *deezer.Album, tracks []deezer.Track) (namesPending bool) {
	fromDeezer := deezerTracksOnly(tracks)
	if missing := s.Deezer.EnrichContributorsCached(fromDeezer); len(missing) > 0 {
		if fromApp(r) {
			s.enrichLater(missing)
		} else {
			patience := namesPatience
			if v.editing {
				patience = longestAnswer
			}
			namesPending = !arrives(s.loadNames(album.ID, missing), patience)
			s.Deezer.EnrichContributorsCached(fromDeezer)
		}
	}
	guessContributors(album, fromDeezer)
	enriched := make(map[string]deezer.Track, len(fromDeezer))
	for _, t := range fromDeezer {
		enriched[t.ID] = t
	}
	for i := range tracks {
		if t, ok := enriched[tracks[i].ID]; ok {
			tracks[i] = t
		}
	}
	return namesPending
}

func arrives(loaded <-chan struct{}, patience time.Duration) bool {
	select {
	case <-loaded:
		return true
	case <-time.After(patience):
		return false
	}
}

func (s *Server) loadNames(albumID string, trackIDs []string) <-chan struct{} {
	loaded := make(chan struct{})
	if running, busy := s.namesLoading.LoadOrStore(albumID, loaded); busy {
		return running.(chan struct{})
	}
	s.inBackground(func() {
		defer close(loaded)
		defer s.namesLoading.Delete(albumID)
		ctx, cancel := context.WithTimeout(context.Background(), namesTimeout)
		defer cancel()
		if failed := s.askForTracks(ctx, namesLimit, trackIDs); len(failed) > 0 {
			log.Printf("names of album %s: %d of %d songs failed: %v", albumID, len(failed), len(trackIDs), failed[0])
		}
	})
	return loaded
}

func (s *Server) loadingNames(albumID string) bool {
	_, loading := s.namesLoading.Load(albumID)
	return loading
}

func (s *Server) askForTracks(ctx context.Context, limit *deezer.Limiter, ids []string) []error {
	errs := make([]error, len(ids))
	sem := make(chan struct{}, namesParallel)
	var wg sync.WaitGroup
	for i, id := range ids {
		sem <- struct{}{}
		if errs[i] = limit.WaitContext(ctx); errs[i] != nil {
			<-sem
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			errs[i] = guard("song names", func() error { _, err := s.Deezer.GetTrack(id); return err })
		}()
	}
	wg.Wait()
	return slices.DeleteFunc(errs, func(err error) bool { return err == nil })
}

func guessContributors(album *deezer.Album, tracks []deezer.Track) {
	if len(album.Contributors) < 2 {
		return
	}
	for i := range tracks {
		t := &tracks[i]
		if len(t.Contributors) > 0 {
			continue
		}
		for _, c := range album.Contributors {
			if c.ID == t.ArtistID {
				t.Contributors = append([]deezer.ArtistRef(nil), album.Contributors...)
				break
			}
		}
	}
}

func (s *Server) enrichLater(ids []string) {
	if len(ids) == 0 {
		return
	}
	enrichMu.Lock()
	added := false
	for _, id := range ids {
		if len(enrichQueue) >= enrichQueueMax {
			break
		}
		if _, queued := enrichQueue[id]; validDeezerID(id) && !queued {
			enrichQueue[id] = s.Deezer
			added = true
		}
	}
	enrichMu.Unlock()
	if !added {
		return
	}
	enrichOnce.Do(func() { safe.Go("enrich tracks", enrichLoop) })
	select {
	case enrichWake <- struct{}{}:
	default:
	}
}

func enrichLoop() {
	for range enrichWake {
		for {
			enrichMu.Lock()
			var id string
			var dz *deezer.Client
			for id, dz = range enrichQueue {
				break
			}
			enrichMu.Unlock()
			if dz == nil {
				break
			}
			if !dz.HasTrack(id) {
				enrichLimit.Load().Wait()
				if _, err := dz.GetTrack(id); err != nil {
					log.Printf("enrich track %s: %v", id, err)
				}
			}
			enrichMu.Lock()
			delete(enrichQueue, id)
			enrichMu.Unlock()
		}
	}
}
