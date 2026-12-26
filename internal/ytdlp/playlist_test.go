package ytdlp

import (
	"errors"
	"strings"
	"testing"
)

func TestPlaylistIDFromURL(t *testing.T) {
	for link, want := range map[string]string{
		"https://www.youtube.com/playlist?list=PLx0sYbCqOb8TBPRdmBHs5Iftvv9TPboYG":          "PLx0sYbCqOb8TBPRdmBHs5Iftvv9TPboYG",
		"https://music.youtube.com/playlist?list=OLAK5uy_kAbCdEfGhIjKlMnOpQrStUvWxYz012345": "OLAK5uy_kAbCdEfGhIjKlMnOpQrStUvWxYz012345",
		"youtube.com/watch?v=dQw4w9WgXcQ&list=PLx0sYbCqOb8TBPRdmBHs5Iftvv9TPboYG":           "PLx0sYbCqOb8TBPRdmBHs5Iftvv9TPboYG",
		"https://www.youtube.com/watch?v=dQw4w9WgXcQ":                                       "",
		"https://evil.example/playlist?list=PLx0sYbCqOb8TBPRdmBHs5Iftvv9TPboYG":             "",
	} {
		got, ok := PlaylistIDFromURL(link)
		if got != want || ok != (want != "") {
			t.Errorf("%s: %q %v, want %q", link, got, ok, want)
		}
	}
}

func TestParseListing(t *testing.T) {
	playlist := []byte(`{"_type":"playlist","title":"Album","entries":[
		{"id":"dQw4w9WgXcQ","title":" One ","duration":212},
		{"id":"aaaaaaaaaaa","title":"[Private video]","duration":null},
		{"id":"bad","title":"Broken"},
		{"id":"bbbbbbbbbbb","title":"Two","duration":95.6}]}`)
	got, err := parseListing(playlist)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0] != (Entry{ID: "dQw4w9WgXcQ", Title: "One", DurationSec: 212}) || got[1].ID != "bbbbbbbbbbb" {
		t.Fatalf("playlist = %+v", got)
	}
	video := []byte(`{"id":"dQw4w9WgXcQ","title":"Single","duration":180,"formats":[]}`)
	if got, err := parseListing(video); err != nil || len(got) != 1 || got[0].Title != "Single" || got[0].DurationSec != 180 {
		t.Fatalf("video = %+v %v", got, err)
	}
	if _, err := Listing(t.Context(), "https://example.com/watch?v=1"); !errors.Is(err, ErrNotYouTube) {
		t.Fatalf("a non-YouTube link: %v", err)
	}
}

func TestListingOfASongPlayedFromAMix(t *testing.T) {
	const video, playlist = "https://www.youtube.com/watch?v=dQw4w9WgXcQ", "https://www.youtube.com/playlist?list="
	for link, want := range map[string]string{
		video + "&list=RDdQw4w9WgXcQ&start_radio=1":                            video,
		"https://music.youtube.com/watch?v=dQw4w9WgXcQ&list=RDAMVMdQw4w9WgXcQ": video,
		video + "&list=PLx0sYbCqOb8TBPRdmBHs5Iftvv9TPboYG":                     playlist + "PLx0sYbCqOb8TBPRdmBHs5Iftvv9TPboYG",
		video + "&list=RDCLAK5uy_kAbCdEfGhIjKlMnOpQrStUvWxYz01234":             playlist + "RDCLAK5uy_kAbCdEfGhIjKlMnOpQrStUvWxYz01234",
	} {
		calls := fakeYtDlp(t, "{}")
		Listing(t.Context(), link)
		if len(*calls) == 0 || !strings.HasSuffix((*calls)[0], " "+want) {
			t.Errorf("%s: yt-dlp was asked for %v, want %s", link, *calls, want)
		}
	}
}
