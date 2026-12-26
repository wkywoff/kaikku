package api

import (
	"context"
	"errors"
	"log"
	"net/http"
	"slices"
	"strings"
	"time"

	"kaikku/internal/deezer"
	"kaikku/internal/spotify"
)

const (
	upcomingWaitForDeezer = 30 * 24 * time.Hour
	upcomingDateSlack     = 7 * 24 * time.Hour
	upcomingLookEvery     = 10 * time.Minute
	upcomingLookTime      = 10 * time.Second
)

func (s *Server) nextUpcoming(ctx context.Context, known, announced *spotify.Upcoming) *spotify.Upcoming {
	if announced == nil {
		if known != nil && time.Now().After(known.ReleaseAt) {
			return known
		}
		return nil
	}
	next := s.announcementDetails(ctx, known, announced)
	if known != nil && known.ID == next.ID {
		next.UPC, next.DeezerID = known.UPC, known.DeezerID
	}
	return next
}

func (s *Server) announcementDetails(ctx context.Context, known, announced *spotify.Upcoming) *spotify.Upcoming {
	full, err := s.Spotify.Upcoming(ctx, announced.ID)
	if err == nil {
		s.addReleaseLines(ctx, full, known)
		return full
	}
	if !errors.Is(err, spotify.ErrNotFound) {
		log.Printf("spotify announcement %s: %v", announced.ID, err)
	}
	next := *announced
	if known != nil && known.ID == next.ID {
		next.AlbumID, next.Label, next.Copyright, next.Tracks = known.AlbumID, known.Label, known.Copyright, known.Tracks
		if known.ReleaseAt.Equal(next.ReleaseAt) {
			next.LocalDay, next.Day = known.LocalDay, known.Day
		}
	}
	return &next
}

func (s *Server) addReleaseLines(ctx context.Context, u, known *spotify.Upcoming) {
	album, err := s.Spotify.Album(ctx, u.AlbumID)
	if err == nil {
		u.Label, u.Copyright, u.Day = album.Label, album.Copyright, album.Day
		return
	}
	log.Printf("spotify announcement %s: album %s: %v", u.ID, u.AlbumID, err)
	if known == nil || known.ID != u.ID || known.Label == "" {
		return
	}
	u.Label, u.Copyright = known.Label, known.Copyright
	if known.ReleaseAt.Equal(u.ReleaseAt) {
		u.Day = known.Day
	}
}

func (s *Server) announcedBy(artistID string) *spotify.Upcoming {
	u := s.spotifyProfile(artistID).upcoming
	if u == nil || time.Since(u.ReleaseAt) > upcomingWaitForDeezer {
		return nil
	}
	return u
}

func sameTitleAs(title string) func(string) bool {
	keys := titleKeys(title)
	return func(other string) bool {
		return strings.EqualFold(strings.TrimSpace(title), strings.TrimSpace(other)) ||
			slices.ContainsFunc(titleKeys(other), func(k string) bool { return slices.Contains(keys, k) })
	}
}

func releasedOnDeezer(u *spotify.Upcoming, albums []deezer.Album) string {
	if u.DeezerID != "" {
		return u.DeezerID
	}
	same := sameTitleAs(u.Title)
	for _, a := range albums {
		if a.Hidden {
			continue
		}
		date, err := time.Parse(time.DateOnly, a.ReleaseDate)
		if err == nil && date.Sub(u.ReleaseAt).Abs() <= upcomingDateSlack && same(a.Title) {
			return a.ID
		}
	}
	return ""
}

func (s *Server) lookOnDeezerSoon(artistID string, u *spotify.Upcoming) {
	if s.mayLookOnDeezer(artistID, u) {
		s.inBackground(func() { s.lookOnDeezer(context.Background(), artistID, u) })
	}
}

func (s *Server) mayLookOnDeezer(artistID string, u *spotify.Upcoming) bool {
	now := time.Now()
	if u.AlbumID == "" || now.Before(u.ReleaseAt) {
		return false
	}
	if last, ok := s.upcomingLooks.Load(artistID); ok && now.Sub(last.(time.Time)) < upcomingLookEvery {
		return false
	}
	s.upcomingLooks.Store(artistID, now)
	return true
}

func (s *Server) lookOnDeezer(ctx context.Context, artistID string, u *spotify.Upcoming) string {
	ctx, cancel := context.WithTimeout(ctx, upcomingLookTime)
	defer cancel()
	upc, deezerID, err := s.findByUPC(ctx, u)
	if err != nil {
		log.Printf("upcoming of %s: look on Deezer: %v", artistID, err)
	}
	if upc == "" {
		return ""
	}
	if _, err := s.DB.Exec(
		`UPDATE spotify_artists SET upcoming = upcoming || jsonb_build_object('upc', $3::text, 'deezer_id', $4::text)
		  WHERE deezer_id = $1 AND upcoming->>'id' = $2`, artistID, u.ID, upc, deezerID); err != nil {
		log.Printf("upcoming of %s: save: %v", artistID, err)
	}
	return deezerID
}

func (s *Server) findByUPC(ctx context.Context, u *spotify.Upcoming) (upc, deezerID string, err error) {
	upc = u.UPC
	if upc == "" {
		upc, err = s.Spotify.UPC(ctx, u.AlbumID)
		if errors.Is(err, spotify.ErrNotFound) {
			return "", "", nil
		}
		if err != nil || upc == "" {
			return "", "", err
		}
	}
	album, err := s.Deezer.GetAlbum("upc:" + upc)
	if goneFromDeezer(err) {
		return upc, "", nil
	}
	if err != nil {
		return upc, "", err
	}
	if !validDeezerID(album.ID) {
		return upc, "", nil
	}
	s.noteReleaseOutsideDiscography(album)
	return upc, album.ID, nil
}

type upcomingCard struct {
	Title      string    `json:"title"`
	RecordType string    `json:"record_type"`
	CoverURL   string    `json:"cover_url"`
	ReleaseAt  time.Time `json:"release_at"`
	LocalDay   string    `json:"local_day,omitempty"`
	Day        string    `json:"day,omitempty"`
	Label      string    `json:"label,omitempty"`
	Copyright  []string  `json:"copyright,omitempty"`
}

func upcomingCardOf(u *spotify.Upcoming) *upcomingCard {
	if u == nil {
		return nil
	}
	return &upcomingCard{
		Title: u.Title, RecordType: u.Type, CoverURL: u.CoverURL, ReleaseAt: u.ReleaseAt, LocalDay: u.LocalDay,
		Day: u.Day, Label: u.Label, Copyright: u.Copyright,
	}
}

func (s *Server) handleUpcoming(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !validDeezerID(id) {
		writeError(w, http.StatusBadRequest, "invalid deezer id")
		return
	}
	u := s.announcedBy(id)
	if u == nil {
		writeError(w, http.StatusNotFound, "no upcoming release")
		return
	}
	artist, err := s.artistInfo(id)
	if err != nil {
		writeDeezerError(w, "deezer artist lookup failed", err)
		return
	}
	albums, err := s.artistDiscography(id)
	if err != nil {
		writeDeezerError(w, "deezer artist albums lookup failed", err)
		return
	}
	albums = s.creditedDiscography(id, cloneAlbums(albums))
	albumID := releasedOnDeezer(u, albums)
	if albumID == "" && s.mayLookOnDeezer(id, u) {
		albumID = s.lookOnDeezer(spotify.Interactive(r.Context()), id, u)
	}
	if albumID != "" {
		writeJSON(w, http.StatusOK, map[string]any{"album_id": albumID})
		return
	}
	s.overlayFor([]*deezer.Artist{&artist}, nil, nil)
	writeJSON(w, http.StatusOK, map[string]any{
		"upcoming": upcomingCardOf(u), "artist": artist, "tracks": s.upcomingTracks(r, u, artist, albums),
	})
}

func (s *Server) upcomingTracks(r *http.Request, u *spotify.Upcoming, artist deezer.Artist, albums []deezer.Album) []deezer.Track {
	announced := s.announcedTracks(u, artist)
	out := s.alreadyOut(announced, artist.ID, albums)
	s.overlayFor(nil, nil, out)
	for i := range out {
		if out[i].ID == "" || out[i].Hidden && !showHidden(r) {
			out[i] = announced[i]
		}
		out[i].TrackNo, out[i].DiscNo = i+1, 1
	}
	return out
}

func (s *Server) announcedTracks(u *spotify.Upcoming, artist deezer.Artist) []deezer.Track {
	var ids []string
	for _, t := range u.Tracks {
		for _, a := range t.Artists {
			if a.ID != "" {
				ids = append(ids, a.ID)
			}
		}
	}
	deezerOf := s.deezerArtistsOf(ids)
	out := make([]deezer.Track, len(u.Tracks))
	for i, t := range u.Tracks {
		out[i] = deezer.Track{Title: t.Name, Artist: artist.Name, ArtistID: artist.ID, DurationMs: int(t.Duration), Explicit: t.Explicit}
		for _, a := range t.Artists {
			ref := deezer.ArtistRef{ID: deezerOf[a.ID], Name: a.Name}
			if ref.ID == artist.ID {
				ref.Name = artist.Name
			}
			out[i].Contributors = append(out[i].Contributors, ref)
		}
	}
	return out
}

func (s *Server) alreadyOut(announced []deezer.Track, artistID string, albums []deezer.Album) []deezer.Track {
	top, err := s.artistTop(artistID)
	if err != nil {
		log.Printf("upcoming of %s: top: %v", artistID, err)
	}
	known := slices.Concat(cloneTracks(top), s.spotifyTop(artistID))
	out := make([]deezer.Track, len(announced))
	listed := map[string]bool{}
	for i, t := range announced {
		same := func(x deezer.Track) bool { return !listed[x.ID] && isCredited(artistID, x) && sameRecording(t, x) }
		if j := slices.IndexFunc(known, same); j >= 0 {
			out[i] = known[j]
		} else {
			out[i] = s.fromSingle(t, albums, same)
		}
		listed[out[i].ID] = true
	}
	return out
}

func (s *Server) fromSingle(t deezer.Track, albums []deezer.Album, same func(deezer.Track) bool) deezer.Track {
	if t.DurationMs == 0 {
		return deezer.Track{}
	}
	sameName := sameTitleAs(t.Title)
	for i := range albums {
		single := &albums[i]
		if !sameName(single.Title) || !validDeezerID(single.ID) {
			continue
		}
		tracks, err := s.Deezer.GetAlbumTracks(single, 0)
		if err != nil {
			log.Printf("upcoming: tracks of %s: %v", single.ID, err)
			continue
		}
		if j := slices.IndexFunc(tracks, same); j >= 0 {
			found := cloneTracks(tracks[j : j+1])[0]
			found.Album, found.AlbumID, found.CoverURL = single.Title, single.ID, single.CoverURL
			return found
		}
	}
	return deezer.Track{}
}
