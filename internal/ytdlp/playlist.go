package ytdlp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
)

const maxPlaylist = 100

var (
	playlistIDRe  = regexp.MustCompile(`^(?:https?://)?(?:www\.|m\.|music\.)?(?:youtube\.com|youtu\.be)/.*[?&]list=([A-Za-z0-9_-]{10,64})`)
	hiddenEntries = []string{"[Private video]", "[Deleted video]", "[Unavailable video]"}
)

var ErrNotYouTube = errors.New("not a YouTube video or playlist link")

type Entry struct {
	ID          string
	Title       string
	DurationSec int
}

type rawEntry struct {
	ID       string  `json:"id"`
	Title    string  `json:"title"`
	Duration float64 `json:"duration"`
}

func PlaylistIDFromURL(s string) (string, bool) {
	m := playlistIDRe.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return "", false
	}
	return m[1], true
}

func isMix(playlistID string) bool {
	return strings.HasPrefix(playlistID, "RD") && !strings.HasPrefix(playlistID, "RDCLAK5uy_")
}

func Listing(ctx context.Context, link string) ([]Entry, error) {
	video, isVideo := VideoIDFromURL(link)
	if id, ok := PlaylistIDFromURL(link); ok && !(isVideo && isMix(id)) {
		return listing(ctx, "--flat-playlist", "--playlist-end", fmt.Sprint(maxPlaylist), "https://www.youtube.com/playlist?list="+id)
	}
	if isVideo {
		return listing(ctx, "--skip-download", "https://www.youtube.com/watch?v="+video)
	}
	return nil, ErrNotYouTube
}

func listing(ctx context.Context, args ...string) ([]Entry, error) {
	out, err := ytdlpOutput(ctx, append([]string{"-J", "--no-warnings"}, args...)...)
	if err != nil {
		stderr := stderrOf(err)
		return nil, classify(fmt.Errorf("yt-dlp listing: %w (output: %s)", err, truncate(stderr, 600)), stderr)
	}
	return parseListing(out)
}

func parseListing(data []byte) ([]Entry, error) {
	var page struct {
		rawEntry
		Type    string     `json:"_type"`
		Entries []rawEntry `json:"entries"`
	}
	if err := json.Unmarshal(data, &page); err != nil {
		return nil, fmt.Errorf("yt-dlp listing: %w", err)
	}
	entries := page.Entries
	if page.Type != "playlist" {
		entries = []rawEntry{page.rawEntry}
	}
	out := make([]Entry, 0, len(entries))
	for _, e := range entries {
		title := strings.TrimSpace(e.Title)
		if !videoIDRe.MatchString(e.ID) || title == "" || isHidden(title) || len(out) == maxPlaylist {
			continue
		}
		out = append(out, Entry{ID: e.ID, Title: title, DurationSec: int(e.Duration + 0.5)})
	}
	return out, nil
}

func isHidden(title string) bool {
	for _, h := range hiddenEntries {
		if strings.EqualFold(title, h) {
			return true
		}
	}
	return false
}
