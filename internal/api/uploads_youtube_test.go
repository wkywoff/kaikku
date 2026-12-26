package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"kaikku/internal/deezer"
	"kaikku/internal/ytdlp"
)

func fakeYouTube(t *testing.T) *[]string {
	t.Helper()
	var downloads []string
	oldList, oldDownload := youtubeListing, downloadVideo
	youtubeListing = func(ctx context.Context, link string) ([]ytdlp.Entry, error) {
		switch {
		case strings.Contains(link, "list="):
			return []ytdlp.Entry{{ID: "aaaaaaaaaaa", Title: "First", DurationSec: 1}, {ID: "bbbbbbbbbbb", Title: "Second", DurationSec: 1}}, nil
		case strings.Contains(link, "blocked"):
			return nil, ytdlp.ErrBlocked
		case strings.Contains(link, "youtube.com/watch"):
			return []ytdlp.Entry{{ID: "ccccccccccc", Title: "Only", DurationSec: 1}}, nil
		}
		return nil, ytdlp.ErrNotYouTube
	}
	downloadVideo = func(ctx context.Context, videoID, dir, base string) (string, error) {
		downloads = append(downloads, videoID)
		path := filepath.Join(dir, base+".m4a")
		return path, os.WriteFile(path, wavTone(), 0o644)
	}
	t.Cleanup(func() { youtubeListing, downloadVideo = oldList, oldDownload })
	return &downloads
}

func TestUploads_YouTube(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
	db, router, admin, srv := newTestServer(t)
	srv.StorageDir = t.TempDir()
	freeSpace = func(string) (uint64, error) { return 50 << 30, nil }
	t.Cleanup(func() { freeSpace = statFree })
	downloads := fakeYouTube(t)
	id, _ := newDraft(t, db, router, admin, 0)

	var list struct{ Videos []youtubeVideo }
	json.Unmarshal(call(t, router, "GET", "/api/uploads/youtube?url=https://www.youtube.com/playlist%3Flist%3DPLx0sYbCqOb8TBPRdmBHs5Iftvv9TPboYG", admin, "", http.StatusOK), &list)
	if len(list.Videos) != 2 || list.Videos[1].Title != "Second" || list.Videos[0].DurationMs != 1000 {
		t.Fatalf("playlist = %+v", list.Videos)
	}
	call(t, router, "GET", "/api/uploads/youtube?url=https://example.com/x", admin, "", http.StatusBadRequest)
	call(t, router, "GET", "/api/uploads/youtube?url=https://www.youtube.com/watch%3Fv%3Dblocked1234", admin, "", http.StatusBadGateway)

	var added struct {
		Track struct {
			ID         string `json:"id"`
			Title      string `json:"title"`
			DurationMs int    `json:"duration_ms"`
		}
	}
	json.Unmarshal(call(t, router, "POST", "/api/uploads/releases/"+id+"/youtube", admin, `{"video":"aaaaaaaaaaa","title":"First"}`, http.StatusCreated), &added)
	if !isLocalID(added.Track.ID) || added.Track.Title != "First" || added.Track.DurationMs < 900 {
		t.Fatalf("track = %+v", added.Track)
	}
	call(t, router, "POST", "/api/uploads/releases/"+id+"/youtube", admin, `{"video":"https://evil.example/x"}`, http.StatusBadRequest)

	var oldKey string
	db.QueryRow(`SELECT storage_key FROM tracks WHERE deezer_id = $1`, added.Track.ID).Scan(&oldKey)
	call(t, router, "PUT", "/api/uploads/tracks/"+added.Track.ID+"/youtube", admin, `{"video":"https://youtu.be/ccccccccccc"}`, http.StatusOK)
	var newKey string
	db.QueryRow(`SELECT storage_key FROM tracks WHERE deezer_id = $1`, added.Track.ID).Scan(&newKey)
	if newKey == oldKey || !strings.HasPrefix(newKey, "uploads/") {
		t.Fatalf("audio not replaced: %q -> %q", oldKey, newKey)
	}
	var bonus struct{ Track deezer.Track }
	json.Unmarshal(call(t, router, "POST", "/api/albums/deezer/77/tracklist/youtube", admin, `{"video":"https://www.youtube.com/watch?v=ddddddddddd","title":"Bonus Clip"}`, http.StatusCreated), &bonus)
	if !isLocalID(bonus.Track.ID) || bonus.Track.Title != "Bonus Clip" || bonus.Track.AlbumID != "77" {
		t.Fatalf("bonus track = %+v", bonus.Track)
	}
	if got := trackIDs(albumTracklist(t, router, admin)); !strings.HasSuffix(got, " "+bonus.Track.ID+" ") {
		t.Errorf("tracklist: %s, want the video last", got)
	}

	if strings.Join(*downloads, ",") != "aaaaaaaaaaa,ccccccccccc,ddddddddddd" {
		t.Errorf("downloads = %v", *downloads)
	}
	if left, _ := filepath.Glob(filepath.Join(srv.StorageDir, ".*")); len(left) != 0 {
		t.Errorf("temporary files left: %v", left)
	}
}

func TestYouTubeListingOutlivesTheServersWriteTimeout(t *testing.T) {
	_, router, admin := newTestRouter(t)
	fakeYouTube(t)
	quick := youtubeListing
	youtubeListing = func(ctx context.Context, link string) ([]ytdlp.Entry, error) {
		time.Sleep(300 * time.Millisecond)
		return quick(ctx, link)
	}
	ts := httptest.NewUnstartedServer(router)
	ts.Config.WriteTimeout = 100 * time.Millisecond
	ts.Start()
	defer ts.Close()
	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/uploads/youtube?url="+url.QueryEscape("https://www.youtube.com/watch?v=ccccccccccc"), nil)
	req.Header.Set("Authorization", "Bearer "+admin)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("the answer was cut off: %v", err)
	}
	defer res.Body.Close()
	var list struct{ Videos []youtubeVideo }
	json.NewDecoder(res.Body).Decode(&list)
	if res.StatusCode != http.StatusOK || len(list.Videos) != 1 {
		t.Errorf("%d %+v", res.StatusCode, list)
	}
}
