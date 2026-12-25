package api

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"slices"
	"time"

	"kaikku/internal/deezer"
)

const artistSongsTop = 100

var artistSongsLimit = deezer.NewLimiter(20, 5*time.Second)

func (s *Server) handleArtistSongsOnRelease(w http.ResponseWriter, r *http.Request) {
	artistID, albumID := r.PathValue("id"), r.PathValue("album")
	if !validCatalogID(artistID) || !validCatalogID(albumID) {
		writeError(w, http.StatusBadRequest, "invalid artist or album id")
		return
	}
	v := viewerOf(r)
	if isLocalID(albumID) {
		_, tracks, _, err := s.localAlbum(v, albumID)
		if err != nil {
			writeCatalogError(w, "album lookup failed", err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"tracks": tracks})
		return
	}
	album, err := s.releaseOfArtist(artistID, albumID)
	if err != nil {
		writeDeezerError(w, "deezer album lookup failed", err)
		return
	}
	if !s.Deezer.HasTracklist(albumID, albumTracksLimit) {
		if artistSongsLimit.WaitContext(r.Context()) != nil {
			return
		}
	}
	tracks, _, err := s.albumTracks(v, album)
	if err != nil {
		writeDeezerError(w, "deezer album tracks lookup failed", err)
		return
	}
	if err := s.nameGuests(r.Context(), artistID, tracks); err != nil {
		writeDeezerError(w, "deezer track lookup failed", err)
		return
	}
	s.overlayFor(nil, nil, tracks)
	writeJSON(w, http.StatusOK, map[string]any{"tracks": tracks})
}

func (s *Server) releaseOfArtist(artistID, albumID string) (*deezer.Album, error) {
	if a, ok := s.Deezer.CachedAlbum(albumID); ok {
		return &a, nil
	}
	if !isLocalID(artistID) {
		list, err := s.artistDiscography(artistID)
		if err != nil {
			log.Printf("songs of %s: discography: %v", artistID, err)
		}
		if i := slices.IndexFunc(list, func(a deezer.Album) bool { return a.ID == albumID }); i >= 0 {
			return &cloneAlbums(list[i : i+1])[0], nil
		}
	}
	return s.Deezer.GetAlbum(albumID)
}

func (s *Server) nameGuests(ctx context.Context, artistID string, tracks []deezer.Track) error {
	missing := slices.DeleteFunc(s.Deezer.EnrichContributorsCached(tracks), isLocalID)
	if len(missing) == 0 {
		return nil
	}
	top := s.topSongsWithGuests(artistID)
	var own, others []string
	for i := range tracks {
		t := &tracks[i]
		if !slices.Contains(missing, t.ID) {
			continue
		}
		same := slices.IndexFunc(top, func(x deezer.Track) bool {
			return x.ArtistID == t.ArtistID && closeEnough(int64(x.DurationMs), int64(t.DurationMs)) && sameRecording(x, *t)
		})
		switch {
		case same >= 0:
			t.Contributors = slices.Clone(top[same].Contributors)
		case t.ArtistID == artistID:
			own = append(own, t.ID)
		default:
			others = append(others, t.ID)
		}
	}
	s.enrichLater(own)
	ctx, cancel := context.WithTimeout(ctx, longestAnswer)
	defer cancel()
	failed := slices.DeleteFunc(s.askForTracks(ctx, artistSongsLimit, others), deezer.NotFound)
	if len(failed) > 0 {
		return fmt.Errorf("%d of %d songs by others: %w", len(failed), len(others), failed[0])
	}
	s.Deezer.EnrichContributorsCached(tracks)
	return nil
}

func (s *Server) topSongsWithGuests(artistID string) []deezer.Track {
	if isLocalID(artistID) {
		return nil
	}
	top, err := storedCached(s, "songs:"+artistID, artistTTL, func() ([]deezer.Track, error) {
		return s.Deezer.GetArtistTop(artistID, artistSongsTop)
	})
	if err != nil {
		log.Printf("songs of %s: top: %v", artistID, err)
	}
	return top
}
