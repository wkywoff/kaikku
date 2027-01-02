package api

import (
	"database/sql"
	"errors"
	"log"
	"strconv"
	"strings"
	"time"

	"kaikku/internal/deezer"
)

func init() {
	subsonicRoute("getPlaylists", subsonicGetPlaylists)
	subsonicRoute("getPlaylist", subsonicGetPlaylist)
	subsonicEdit("createPlaylist", subsonicCreatePlaylist)
	subsonicEdit("updatePlaylist", subsonicUpdatePlaylist)
	subsonicEdit("deletePlaylist", subsonicDeletePlaylist)
}

type subPlaylistInfo struct {
	ID        string    `xml:"id,attr" json:"id"`
	Name      string    `xml:"name,attr" json:"name"`
	Comment   string    `xml:"comment,attr,omitempty" json:"comment,omitempty"`
	Owner     string    `xml:"owner,attr" json:"owner"`
	Public    bool      `xml:"public,attr" json:"public"`
	SongCount int       `xml:"songCount,attr" json:"songCount"`
	Duration  int       `xml:"duration,attr" json:"duration"`
	Created   string    `xml:"created,attr" json:"created"`
	Changed   string    `xml:"changed,attr" json:"changed"`
	CoverArt  string    `xml:"coverArt,attr,omitempty" json:"coverArt,omitempty"`
	Readonly  bool      `xml:"readonly,attr" json:"readonly"`
	Entries   []subSong `xml:"entry" json:"entry,omitempty"`
}

func toSubPlaylist(p playlistInfo) subPlaylistInfo {
	out := subPlaylistInfo{
		ID: subPlaylist + p.ID, Name: p.Title, Comment: p.Description, Owner: p.Owner.Username, Public: p.IsPublic,
		SongCount: p.TrackCount, Duration: int(p.DurationMs / 1000), Created: subTime(p.CreatedAt), Changed: subTime(p.UpdatedAt),
		CoverArt: subPlaylist + p.ID, Readonly: !p.CanEdit,
	}
	if len(p.Covers) > 0 {
		out.CoverArt = coverID(p.Covers[0], out.CoverArt)
	}
	return out
}

func subsonicGetPlaylists(c *subCtx) error {
	var out struct {
		Mine   []playlistInfo `json:"mine"`
		Others []playlistInfo `json:"others"`
	}
	if err := c.call(c.s.handlePlaylists, "GET", "/", nil, nil, &out); err != nil {
		return err
	}
	var list []subPlaylistInfo
	for _, p := range append(out.Mine, out.Others...) {
		list = append(list, toSubPlaylist(p))
	}
	return c.ok("playlists", struct {
		Playlists []subPlaylistInfo `xml:"playlist" json:"playlist,omitempty"`
	}{list})
}

func (c *subCtx) playlist(id string) (playlistInfo, []collectionTrack, error) {
	var out struct {
		Playlist playlistInfo      `json:"playlist"`
		Tracks   []collectionTrack `json:"tracks"`
	}
	if err := c.call(c.s.handleGetPlaylist, "GET", "/", map[string]string{"id": id}, nil, &out); err != nil {
		return playlistInfo{}, nil, err
	}
	var visible []collectionTrack
	for _, t := range out.Tracks {
		if !t.Hidden {
			visible = append(visible, t)
		}
	}
	return out.Playlist, visible, nil
}

func (c *subCtx) playlistWithSongs(id string) (subPlaylistInfo, error) {
	info, items, err := c.playlist(id)
	if err != nil {
		return subPlaylistInfo{}, err
	}
	tracks := make([]deezer.Track, len(items))
	for i, it := range items {
		tracks[i] = it.Track
	}
	p := toSubPlaylist(info)
	p.Entries = c.songs(tracks)
	p.SongCount = len(p.Entries)
	return p, nil
}

func subsonicGetPlaylist(c *subCtx) error {
	id, err := c.catalogParam("id", subPlaylist)
	if err != nil {
		return err
	}
	p, err := c.playlistWithSongs(id)
	if err != nil {
		return err
	}
	return c.ok("playlist", p)
}

func (c *subCtx) songIDs(name string) ([]string, error) {
	var out []string
	for _, id := range c.params(name) {
		kind, raw := parseSubID(id)
		if kind != subTrack || !validCatalogID(raw) {
			return nil, subFail(subErrNotFound, "no such song: "+id)
		}
		out = append(out, raw)
	}
	return out, nil
}

func songFail(err error) error {
	if errors.Is(err, errNotFound) || goneFromDeezer(err) {
		return subFail(subErrNotFound, "song not found")
	}
	return err
}

func (c *subCtx) editSongs(playlistID string, edit func(v viewer) error) error {
	p, err := c.s.visiblePlaylist(c.userID, playlistID)
	if errors.Is(err, sql.ErrNoRows) || err == nil && !p.CanEdit {
		return subFail(subErrNotFound, "playlist not found")
	}
	if err != nil {
		return err
	}
	return songFail(edit(viewerOf(c.r)))
}

func subsonicCreatePlaylist(c *subCtx) error {
	songs, err := c.songIDs("songId")
	if err != nil {
		return err
	}
	var id, name string
	if c.param("playlistId") != "" {
		if id, err = c.catalogParam("playlistId", subPlaylist); err != nil {
			return err
		}
		if err := c.editSongs(id, func(v viewer) error { return c.s.replacePlaylistSongs(v, id, songs) }); err != nil {
			return err
		}
	} else {
		if name = strings.TrimSpace(c.param("name")); name == "" {
			return subMissing("name")
		}
		if !validName(name) {
			return subFail(subErrGeneric, "a playlist name may have up to 300 characters")
		}
		if id, err = c.s.createPlaylistOf(viewerOf(c.r), name, songs); err != nil {
			return songFail(err)
		}
	}
	p, err := c.playlistWithSongs(id)
	if err == nil {
		return c.ok("playlist", p)
	}
	log.Printf("subsonic createPlaylist %s: saved, but not read back: %v", id, err)
	if name == "" {
		return c.ok("", nil)
	}
	now := subTime(time.Now())
	return c.ok("playlist", subPlaylistInfo{ID: subPlaylist + id, Name: name, Owner: c.user, SongCount: len(songs), Created: now, Changed: now})
}

func subsonicUpdatePlaylist(c *subCtx) error {
	id, err := c.catalogParam("playlistId", subPlaylist)
	if err != nil {
		return err
	}
	fields := map[string]any{}
	if v, ok := c.r.Form["name"]; ok {
		fields["title"] = v[0]
	}
	if v, ok := c.r.Form["comment"]; ok {
		fields["description"] = v[0]
	}
	if v, ok := c.r.Form["public"]; ok {
		fields["is_public"] = v[0] == "true"
	}
	changesSongs := c.r.Form.Has("songIdToAdd") || c.r.Form.Has("songIndexToRemove")
	if changesSongs && len(fields) > 0 {
		if p, err := c.s.visiblePlaylist(c.userID, id); err == nil && !p.Mine {
			clear(fields)
		}
	}
	if len(fields) > 0 {
		if err := c.call(c.s.handleUpdatePlaylist, "PUT", "/", map[string]string{"id": id}, fields, nil); err != nil {
			return err
		}
	}
	songs, err := c.songIDs("songIdToAdd")
	if err != nil {
		return err
	}
	var removed []int64
	if remove := c.params("songIndexToRemove"); len(remove) > 0 {
		_, items, err := c.playlist(id)
		if err != nil {
			return err
		}
		for _, s := range remove {
			i, err := strconv.Atoi(s)
			if err != nil || i < 0 || i >= len(items) {
				return subFail(subErrNotFound, "no song at index "+s)
			}
			removed = append(removed, items[i].ItemID)
		}
	}
	if len(removed)+len(songs) > 0 {
		if err := c.editSongs(id, func(v viewer) error { return c.s.changePlaylistSongs(v, id, removed, songs) }); err != nil {
			return err
		}
	}
	return c.ok("", nil)
}

func subsonicDeletePlaylist(c *subCtx) error {
	id, err := c.catalogParam("id", subPlaylist)
	if err != nil {
		return err
	}
	if err := c.call(c.s.handleDeletePlaylist, "DELETE", "/", map[string]string{"id": id}, nil, nil); err != nil {
		return err
	}
	return c.ok("", nil)
}
