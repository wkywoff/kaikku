package api

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"os"
	"strings"
	"time"

	"kaikku/internal/ytdlp"
)

const (
	youtubeReserve  = 30 << 20
	youtubeDownload = 5 * time.Minute
	youtubeListWait = 2 * time.Minute
	youtubeFallback = "YouTube"
)

var (
	youtubeListing = ytdlp.Listing
	downloadVideo  = ytdlp.Download
)

type youtubeVideo struct {
	ID         string `json:"id"`
	Title      string `json:"title"`
	DurationMs int    `json:"duration_ms"`
}

func writeYouTubeError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, ytdlp.ErrNotYouTube):
		writeError(w, http.StatusBadRequest, "a YouTube video or playlist link is required")
	case errors.Is(err, ytdlp.ErrBlocked):
		writeError(w, http.StatusBadGateway, "YouTube is refusing the server right now, try again later")
	default:
		log.Printf("youtube for %s: %v", r.URL.Path, err)
		writeError(w, http.StatusBadGateway, "could not get this from YouTube")
	}
}

func (s *Server) handleYouTubeListing(w http.ResponseWriter, r *http.Request) {
	if !canUpload(r) {
		writeError(w, http.StatusForbidden, "sign in to upload")
		return
	}
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(youtubeListWait + 30*time.Second))
	ctx, cancel := context.WithTimeout(r.Context(), youtubeListWait)
	defer cancel()
	entries, err := youtubeListing(ctx, r.URL.Query().Get("url"))
	if err != nil {
		writeYouTubeError(w, r, err)
		return
	}
	videos := make([]youtubeVideo, 0, len(entries))
	for _, e := range entries {
		videos = append(videos, youtubeVideo{ID: e.ID, Title: e.Title, DurationMs: e.DurationSec * 1000})
	}
	writeJSON(w, http.StatusOK, map[string]any{"videos": videos})
}

func (s *Server) receiveYouTube(w http.ResponseWriter, r *http.Request, videoID string) (a receivedAudio, ok bool) {
	if s.StorageDir == "" {
		writeError(w, http.StatusServiceUnavailable, "storage is not configured")
		return a, false
	}
	release, ok := s.reserveBytes(w, r, youtubeReserve)
	if !ok {
		return a, false
	}
	defer release()
	rc := http.NewResponseController(w)
	_ = rc.SetWriteDeadline(time.Now().Add(youtubeDownload + 30*time.Second))
	dir, err := os.MkdirTemp(s.StorageDir, ".youtube-*")
	if err != nil {
		serverError(w, r, "could not save audio", err)
		return a, false
	}
	defer os.RemoveAll(dir)
	ctx, cancel := context.WithTimeout(r.Context(), youtubeDownload)
	path, err := downloadVideo(ctx, videoID, dir, "audio")
	cancel()
	if err != nil {
		writeYouTubeError(w, r, err)
		return a, false
	}
	src, err := os.CreateTemp(s.StorageDir, ".upload-*")
	if err != nil {
		serverError(w, r, "could not save audio", err)
		return a, false
	}
	src.Close()
	if err := os.Rename(path, src.Name()); err != nil {
		os.Remove(src.Name())
		serverError(w, r, "could not save audio", err)
		return a, false
	}
	a.src = src.Name()
	return s.prepareReceived(w, r, a)
}

type youtubeRequest struct {
	Video string `json:"video"`
	Title string `json:"title"`
}

func readYouTubeRequest(w http.ResponseWriter, r *http.Request) (youtubeRequest, string, bool) {
	var req youtubeRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid body")
		return req, "", false
	}
	id, ok := ytdlp.VideoIDFromURL(req.Video)
	if !ok {
		writeError(w, http.StatusBadRequest, "a YouTube video link is required")
		return req, "", false
	}
	return req, id, true
}

func youtubeTitle(asked string, a receivedAudio) string {
	title := strings.TrimSpace(asked)
	if title == "" {
		title = a.info.Tags.Title
	}
	if title == "" {
		title = youtubeFallback
	}
	if tooLong(title) {
		title = string([]rune(title)[:maxTitle])
	}
	return title
}

func (s *Server) handleAddReleaseYouTube(w http.ResponseWriter, r *http.Request) {
	rel, ok := s.releaseFor(w, r)
	if !ok {
		return
	}
	req, videoID, ok := readYouTubeRequest(w, r)
	if !ok {
		return
	}
	a, ok := s.receiveYouTube(w, r, videoID)
	if !ok {
		return
	}
	defer os.Remove(a.src)
	defer releaseAudioSlot()
	title := youtubeTitle(req.Title, a)
	trackID, disc, err := s.insertOwnTrack(rel, title, a)
	if err != nil {
		s.removeStorageFiles(a.key)
		serverError(w, r, "could not save the track", err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"track": uploadTrack{ID: trackID, Title: title, DurationMs: a.durationMs, Disc: disc},
		"tags":  a.info.Tags,
	})
}

func (s *Server) handleReplaceTrackYouTube(w http.ResponseWriter, r *http.Request) {
	rel, trackID, ok := s.ownTrackFor(w, r)
	if !ok {
		return
	}
	_, videoID, ok := readYouTubeRequest(w, r)
	if !ok {
		return
	}
	a, ok := s.receiveYouTube(w, r, videoID)
	if !ok {
		return
	}
	defer os.Remove(a.src)
	defer releaseAudioSlot()
	s.replaceOwnAudio(w, r, rel, trackID, a)
}
