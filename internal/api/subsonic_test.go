package api

import (
	"bytes"
	"context"
	"crypto/md5"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"image"
	"image/jpeg"
	"image/png"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"kaikku/internal/deezer"
	"kaikku/internal/spotify"
)

type subClient struct {
	t      *testing.T
	router http.Handler
	user   string
	pass   string
}

func newSubClient(t *testing.T, router http.Handler, token string) *subClient {
	t.Helper()
	var a subsonicAccess
	json.Unmarshal(call(t, router, "POST", "/api/me/subsonic", token, "", http.StatusOK), &a)
	if !a.Enabled || len(a.Password) != 16 || a.Username == "" {
		t.Fatalf("app password: %+v", a)
	}
	return &subClient{t: t, router: router, user: a.Username, pass: a.Password}
}

func (c *subClient) raw(method string, params url.Values) *httptest.ResponseRecorder {
	if params == nil {
		params = url.Values{}
	}
	if params.Get("u") == "" {
		params.Set("u", c.user)
	}
	if params.Get("p") == "" && params.Get("t") == "" {
		sum := md5.Sum([]byte(c.pass + "salt42"))
		params.Set("t", hex.EncodeToString(sum[:]))
		params.Set("s", "salt42")
	}
	params.Set("v", "1.16.1")
	params.Set("c", "test")
	req := httptest.NewRequest(http.MethodGet, "/rest/"+method+".view?"+params.Encode(), nil)
	rec := httptest.NewRecorder()
	c.router.ServeHTTP(rec, req)
	return rec
}

func (c *subClient) get(method string, params url.Values) map[string]any {
	c.t.Helper()
	if params == nil {
		params = url.Values{}
	}
	params.Set("f", "json")
	resp := subResponse(c.t, c.raw(method, params))
	if resp["status"] != "ok" {
		c.t.Fatalf("%s: %v", method, resp["error"])
	}
	return resp
}

func subResponse(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var body map[string]map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("not JSON (%d): %s", rec.Code, rec.Body.String())
	}
	return body["subsonic-response"]
}

func subErrorCode(t *testing.T, rec *httptest.ResponseRecorder) int {
	t.Helper()
	resp := subResponse(t, rec)
	e, ok := resp["error"].(map[string]any)
	if !ok {
		return -1
	}
	return int(e["code"].(float64))
}

func TestSubsonicLogin(t *testing.T) {
	db, router, token := newTestRouter(t)

	var a subsonicAccess
	json.Unmarshal(call(t, router, "GET", "/api/me/subsonic", token, "", http.StatusOK), &a)
	if a.Enabled || a.Password != "" {
		t.Fatalf("enabled before it was created: %+v", a)
	}
	off := &subClient{t: t, router: router, user: a.Username, pass: "testpass123"}
	if code := subErrorCode(t, off.raw("ping", url.Values{"f": {"json"}})); code != subErrWrongCreds {
		t.Errorf("main password: code %d, want 40", code)
	}

	c := newSubClient(t, router, token)
	c.get("ping", nil)
	for _, p := range []string{c.pass, "enc:" + hex.EncodeToString([]byte(c.pass))} {
		if code := subErrorCode(t, c.raw("ping", url.Values{"f": {"json"}, "p": {p}})); code != -1 {
			t.Errorf("p=%s: code %d", p, code)
		}
	}
	if code := subErrorCode(t, c.raw("ping", url.Values{"f": {"json"}, "p": {"wrong"}})); code != subErrWrongCreds {
		t.Errorf("wrong password: code %d, want 40", code)
	}
	if code := subErrorCode(t, c.raw("ping", url.Values{"f": {"json"}, "apiKey": {"x"}})); code != subErrAuthNotAllow {
		t.Errorf("apiKey: code %d, want 42", code)
	}

	var sealed []byte
	db.QueryRow(`SELECT subsonic_secret FROM users WHERE username = $1`, c.user).Scan(&sealed)
	if strings.Contains(string(sealed), c.pass) {
		t.Error("app password stored in the clear")
	}

	old := c.pass
	c2 := newSubClient(t, router, token)
	if c2.pass == old {
		t.Fatal("same password twice")
	}
	if code := subErrorCode(t, c.raw("ping", url.Values{"f": {"json"}})); code != subErrWrongCreds {
		t.Errorf("old password: code %d, want 40", code)
	}
	c2.get("ping", nil)

	call(t, router, "DELETE", "/api/me/subsonic", token, "", http.StatusNoContent)
	if code := subErrorCode(t, c2.raw("ping", url.Values{"f": {"json"}})); code != subErrWrongCreds {
		t.Errorf("disabled: code %d, want 40", code)
	}
}

func TestSubsonicRightPasswordWorksAfterFailedAttempts(t *testing.T) {
	_, router, token := newTestRouter(t)
	old, c := newSubClient(t, router, token), newSubClient(t, router, token)
	refusal := func() string {
		t.Helper()
		e, _ := subResponse(t, old.raw("ping", url.Values{"f": {"json"}}))["error"].(map[string]any)
		if e["code"] != float64(subErrWrongCreds) {
			t.Fatalf("the old password: %v, want code 40", e)
		}
		return e["message"].(string)
	}
	first := refusal()
	for range 2 * loginFreeAttempts {
		refusal()
	}
	if refusal() == first {
		t.Error("the app with the old password isn't told about the many attempts")
	}
	c.get("ping", nil)
	if got := refusal(); got != first {
		t.Errorf("after the right password: %q, want the count to start over", got)
	}
}

func TestSubsonicLoginOwnCounter(t *testing.T) {
	_, router, token, s := newTestServer(t)
	c := newSubClient(t, router, token)
	c.raw("ping", url.Values{"f": {"json"}, "p": {"wrong"}})
	if len(s.subsonicLogins.m) != 1 || len(s.logins.m) != 0 {
		t.Errorf("after a wrong app password: subsonic %d names, site %d", len(s.subsonicLogins.m), len(s.logins.m))
	}

	long := &subClient{t: t, router: router, user: strings.Repeat("x", 4*maxUsernameLen+1), pass: "x"}
	if code := subErrorCode(t, long.raw("ping", url.Values{"f": {"json"}})); code != subErrWrongCreds {
		t.Errorf("name over the limit: code %d, want 40", code)
	}
	if len(s.subsonicLogins.m) != 1 {
		t.Errorf("name over the limit was tracked: %d names", len(s.subsonicLogins.m))
	}
}

func TestSubsonicEnvelope(t *testing.T) {
	_, router, token := newTestRouter(t)
	c := newSubClient(t, router, token)

	resp := c.get("getMusicFolders", nil)
	if resp["version"] != subsonicVersion || resp["openSubsonic"] != true || resp["type"] != "kaikku" || resp["serverVersion"] != Version {
		t.Errorf("envelope: %v", resp)
	}
	folders := resp["musicFolders"].(map[string]any)["musicFolder"].([]any)
	if len(folders) != 1 {
		t.Errorf("folders: %v", folders)
	}

	rec := c.raw("getMusicFolders", nil)
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/xml") {
		t.Errorf("content type %q", ct)
	}
	var x struct {
		XMLName xml.Name `xml:"subsonic-response"`
		Status  string   `xml:"status,attr"`
		Folders []struct {
			ID   int    `xml:"id,attr"`
			Name string `xml:"name,attr"`
		} `xml:"musicFolders>musicFolder"`
	}
	if err := xml.Unmarshal(rec.Body.Bytes(), &x); err != nil || x.Status != "ok" || len(x.Folders) != 1 || x.Folders[0].Name != "kaikku" {
		t.Errorf("xml: %v %+v\n%s", err, x, rec.Body.String())
	}

	if code := subErrorCode(t, c.raw("noSuchMethod", url.Values{"f": {"json"}})); code != subErrGeneric {
		t.Errorf("unknown method: code %d", code)
	}
	req := httptest.NewRequest(http.MethodGet, "/rest/getOpenSubsonicExtensions?f=json", nil)
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if resp := subResponse(t, rec); resp["status"] != "ok" {
		t.Errorf("extensions: %v", resp)
	}
	if user := c.get("getUser", url.Values{"username": {c.user}})["user"].(map[string]any); user["streamRole"] != true {
		t.Errorf("user: %v", user)
	}
	if code := subErrorCode(t, c.raw("getUser", url.Values{"f": {"json"}, "username": {"someone-else"}})); code != subErrForbidden {
		t.Errorf("other user: code %d", code)
	}
}

func jsonList(t *testing.T, v any, keys ...string) []map[string]any {
	t.Helper()
	for _, k := range keys {
		m, ok := v.(map[string]any)
		if !ok {
			return nil
		}
		v = m[k]
	}
	arr, _ := v.([]any)
	out := make([]map[string]any, len(arr))
	for i, x := range arr {
		out[i] = x.(map[string]any)
	}
	return out
}

func ids(items []map[string]any) []string {
	out := []string{}
	for _, it := range items {
		out = append(out, it["id"].(string))
	}
	return out
}

func TestSubsonicLibrary(t *testing.T) {
	_, router, token := newTestRouter(t)
	c := newSubClient(t, router, token)

	c.get("star", url.Values{"id": {"t12345"}, "albumId": {"al9"}, "artistId": {"ar2"}})
	starred := c.get("getStarred2", nil)
	if got := ids(jsonList(t, starred, "starred2", "song")); !slices.Equal(got, []string{"t12345"}) {
		t.Errorf("starred songs %v", got)
	}
	if got := ids(jsonList(t, starred, "starred2", "album")); !slices.Equal(got, []string{"al9"}) {
		t.Errorf("starred albums %v", got)
	}
	if got := ids(jsonList(t, starred, "starred2", "artist")); !slices.Equal(got, []string{"ar2"}) {
		t.Errorf("starred artists %v (only the followed one)", got)
	}
	song := jsonList(t, starred, "starred2", "song")[0]
	if song["title"] != "Test Song" || song["albumId"] != "al9" || song["coverArt"] != "al9" || song["starred"] == nil || song["suffix"] != "m4a" {
		t.Errorf("song %v", song)
	}

	var names []string
	for _, idx := range jsonList(t, c.get("getArtists", nil), "artists", "index") {
		for _, a := range jsonList(t, idx, "artist") {
			names = append(names, idx["name"].(string)+":"+a["name"].(string))
		}
	}
	if !slices.Equal(names, []string{"O:Other Artist", "T:Test Artist"}) {
		t.Errorf("artists %v", names)
	}

	album := c.get("getAlbum", url.Values{"id": {"al9"}})["album"].(map[string]any)
	if album["name"] != "Test Album" || album["year"] != float64(2020) || album["starred"] == nil || album["songCount"] != float64(1) {
		t.Errorf("album %v", album)
	}
	if got := ids(jsonList(t, album, "song")); !slices.Equal(got, []string{"t12345"}) {
		t.Errorf("album songs %v", got)
	}
	if got := c.get("getSong", url.Values{"id": {"t12345"}})["song"].(map[string]any); got["artistId"] != "ar1" {
		t.Errorf("getSong %v", got)
	}
	artist := c.get("getArtist", url.Values{"id": {"ar1"}})["artist"].(map[string]any)
	if got := ids(jsonList(t, artist, "album")); !slices.Equal(got, []string{"al9", "al10"}) {
		t.Errorf("artist albums %v", got)
	}
	dir := c.get("getMusicDirectory", url.Values{"id": {"al9"}})["directory"].(map[string]any)
	if dir["parent"] != "ar1" || len(jsonList(t, dir, "child")) != 1 {
		t.Errorf("directory %v", dir)
	}
	if got := ids(jsonList(t, c.get("getAlbumList2", url.Values{"type": {"alphabeticalByName"}}), "albumList2", "album")); !slices.Equal(got, []string{"al9"}) {
		t.Errorf("album list %v", got)
	}

	if got := ids(jsonList(t, c.get("search3", url.Values{"query": {`""`}}), "searchResult3", "song")); !slices.Equal(got, []string{"t12345"}) {
		t.Errorf("empty search %v", got)
	}
	if got := ids(jsonList(t, c.get("search3", url.Values{"query": {"test song"}}), "searchResult3", "song")); !slices.Contains(got, "t12345") {
		t.Errorf("search %v", got)
	}

	if code := subErrorCode(t, c.raw("getAlbum", url.Values{"f": {"json"}, "id": {"t12345"}})); code != subErrNotFound {
		t.Errorf("song id as album: code %d", code)
	}
	if code := subErrorCode(t, c.raw("getAlbumList2", url.Values{"f": {"json"}})); code != subErrMissing {
		t.Errorf("no type: code %d", code)
	}

	call(t, router, "PUT", "/api/albums/deezer/9/hidden", token, `{"hidden":true}`, http.StatusOK)
	if code := subErrorCode(t, c.raw("getAlbum", url.Values{"f": {"json"}, "id": {"al9"}})); code != subErrNotFound {
		t.Errorf("hidden album: code %d", code)
	}
	call(t, router, "PUT", "/api/albums/deezer/9/hidden", token, `{"hidden":false}`, http.StatusOK)

	c.get("unstar", url.Values{"id": {"t12345"}, "albumId": {"al9"}})
	starred = c.get("getStarred2", nil)
	if len(jsonList(t, starred, "starred2", "song")) != 0 || len(jsonList(t, starred, "starred2", "album")) != 0 {
		t.Errorf("after unstar: %v", starred)
	}
}

func TestSubsonicLibraryIsReadOnceForTheWholeSync(t *testing.T) {
	db, router, token := newTestRouter(t)
	db.Exec(`TRUNCATE liked_tracks, saved_albums, followed_artists`)
	c := newSubClient(t, router, token)
	me := userIDOf(t, router, token)
	like := func(id string) {
		t.Helper()
		if _, err := db.Exec(`INSERT INTO liked_tracks (user_id, deezer_id, meta) VALUES ($1, $2::text, jsonb_build_object('id', $2::text, 'title', 'S', 'artist', 'A', 'artist_id', '1', 'album_id', '9'))`, me, id); err != nil {
			t.Fatal(err)
		}
	}
	library := func() string {
		t.Helper()
		found := c.get("search3", url.Values{"query": {""}})
		return strings.Join(slices.Concat(ids(jsonList(t, found, "searchResult3", "song")), ids(jsonList(t, found, "searchResult3", "album")), ids(jsonList(t, found, "searchResult3", "artist"))), " ")
	}
	like("701")
	like("702")
	before := library()
	like("703")
	if got := library(); got != before {
		t.Errorf("the next page read the whole library again: %s, then %s", before, got)
	}

	for _, change := range []struct {
		what string
		do   func()
		has  string
		not  string
	}{
		{"a like on the site", func() { call(t, router, "PUT", "/api/me/liked/12345", token, "", http.StatusNoContent) }, "t12345", ""},
		{"a like taken back on the site", func() { call(t, router, "DELETE", "/api/me/liked/12345", token, "", http.StatusNoContent) }, "t703", "t12345"},
		{"a star in an app", func() { c.get("star", url.Values{"id": {"t888"}}) }, "t888", ""},
		{"a star taken off in an app", func() { c.get("unstar", url.Values{"id": {"t888"}}) }, "", "t888"},
		{"a saved album", func() { call(t, router, "PUT", "/api/me/albums/10", token, "", http.StatusNoContent) }, "al10", ""},
		{"an album saved in an app", func() { c.get("star", url.Values{"albumId": {"al11"}}) }, "al11", ""},
		{"an album no longer saved", func() { call(t, router, "DELETE", "/api/me/albums/10", token, "", http.StatusNoContent) }, "", "al10"},
		{"a followed artist", func() { call(t, router, "PUT", "/api/me/artists/30", token, "", http.StatusNoContent) }, "ar30", ""},
		{"an artist no longer followed", func() { call(t, router, "DELETE", "/api/me/artists/30", token, "", http.StatusNoContent) }, "", "ar30"},
		{"a hidden release", func() {
			call(t, router, "PUT", "/api/albums/deezer/9/hidden", token, `{"hidden":true}`, http.StatusOK)
		}, "al11", "t701"},
	} {
		library()
		change.do()
		got := strings.Fields(library())
		if change.has != "" && !slices.Contains(got, change.has) || slices.Contains(got, change.not) {
			t.Errorf("after %s: %v, want %q and not %q", change.what, got, change.has, change.not)
		}
	}
}

func TestSubsonicSharedLibraryStaysAsItIs(t *testing.T) {
	_, router, token, srv := newTestServer(t)
	c := newSubClient(t, router, token)
	c.get("star", url.Values{"id": {"t12345", "t888", "t501"}, "albumId": {"al11", "al10"}, "artistId": {"ar31", "ar2"}})
	me := &subCtx{s: srv, userID: userIDOf(t, router, token)}
	shared := func() string {
		t.Helper()
		lib, err := me.library()
		if err != nil {
			t.Fatal(err)
		}
		body, _ := json.Marshal([]any{lib.liked, lib.albums, lib.followed, lib.artists, lib.counts})
		return string(body)
	}
	before := shared()
	for method, params := range map[string]url.Values{
		"getArtists": nil, "getIndexes": nil, "getStarred": nil, "getStarred2": nil, "getAlbumList2": {"type": {"random"}},
		"search3": {"query": {""}, "songCount": {"1"}, "songOffset": {"1"}, "albumCount": {"1"}, "artistCount": {"1"}}, "search2": {"query": {""}},
	} {
		c.get(method, params)
		if after := shared(); after != before {
			t.Fatalf("%s changed the library that is kept:\n%s\n%s", method, before, after)
		}
	}
}

func TestSubsonicAlbumXML(t *testing.T) {
	_, router, token := newTestRouter(t)
	c := newSubClient(t, router, token)
	var x struct {
		Album struct {
			ID    string `xml:"id,attr"`
			Name  string `xml:"name,attr"`
			Songs []struct {
				ID       string `xml:"id,attr"`
				Duration int    `xml:"duration,attr"`
				IsDir    bool   `xml:"isDir,attr"`
			} `xml:"song"`
		} `xml:"album"`
	}
	rec := c.raw("getAlbum", url.Values{"id": {"al9"}})
	if err := xml.Unmarshal(rec.Body.Bytes(), &x); err != nil || x.Album.ID != "al9" || len(x.Album.Songs) != 1 || x.Album.Songs[0].Duration != 200 {
		t.Errorf("xml: %v %+v\n%s", err, x, rec.Body.String())
	}
}

func TestSubsonicAlbumEntriesHaveNameSongsAndLength(t *testing.T) {
	db, router, token := newTestRouter(t)
	c := newSubClient(t, router, token)
	rel := seedOwnRelease(t, db, userIDOf(t, router, token), false)
	c.get("star", url.Values{"albumId": {subAlbum + rel.album}})
	for _, x := range []struct {
		method       string
		params       url.Values
		list, albums string
	}{
		{"getStarred", url.Values{}, "starred", "album"},
		{"getAlbumList", url.Values{"type": {"starred"}}, "albumList", "album"},
		{"search2", url.Values{"query": {""}}, "searchResult2", "album"},
		{"getMusicDirectory", url.Values{"id": {subArtist + rel.artist}}, "directory", "child"},
	} {
		type entry struct {
			Name  string `xml:"name,attr"`
			Songs int    `xml:"songCount,attr"`
		}
		var doc struct {
			List struct {
				Entries []entry `xml:",any"`
			} `xml:",any"`
		}
		if err := xml.Unmarshal(c.raw(x.method, x.params).Body.Bytes(), &doc); err != nil || !slices.Contains(doc.List.Entries, entry{"Own EP", 2}) {
			t.Errorf("%s in XML: %v %+v", x.method, err, doc.List.Entries)
		}

		albums := jsonList(t, c.get(x.method, x.params), x.list, x.albums)
		if len(albums) != 1 {
			t.Fatalf("%s: %v", x.method, albums)
		}
		for key, want := range map[string]any{
			"id": subAlbum + rel.album, "albumId": subAlbum + rel.album, "parent": subArtist + rel.artist, "isDir": true, "mediaType": "album",
			"title": "Own EP", "name": "Own EP", "songCount": float64(2), "duration": float64(180), "displayArtist": "Own Artist, Test Artist",
		} {
			if got := albums[0][key]; got != want {
				t.Errorf("%s: %s = %v, want %v", x.method, key, got, want)
			}
		}
	}
}

func TestSubsonicEmptyAlbumListIsStillAList(t *testing.T) {
	_, router, token := newTestRouter(t)
	c := newSubClient(t, router, token)
	empty := func(why string, params url.Values) {
		t.Helper()
		for method, list := range map[string]string{"getAlbumList": "albumList", "getAlbumList2": "albumList2"} {
			if albums, ok := c.get(method, params)[list].(map[string]any)["album"].([]any); !ok || len(albums) != 0 {
				t.Errorf("%s, %s: albums = %v, want []", why, method, albums)
			}
		}
	}
	for _, typ := range []string{"newest", "recent", "frequent", "random", "starred", "alphabeticalByName", "alphabeticalByArtist", "byYear"} {
		empty("nothing saved or played, "+typ, url.Values{"type": {typ}})
	}
	c.get("star", url.Values{"albumId": {"al9"}})
	empty("no album from those years", url.Values{"type": {"byYear"}, "fromYear": {"1950"}, "toYear": {"1960"}})
	empty("past the last page", url.Values{"type": {"alphabeticalByName"}, "offset": {"500"}, "size": {"500"}})
}

func TestSubsonicStreamDownloaded(t *testing.T) {
	srv, _, token, _ := newStreamTestServer(t)
	db, router := srv.DB, NewRouter(srv)
	srv.StorageDir = t.TempDir()
	os.WriteFile(filepath.Join(srv.StorageDir, "a.m4a"), make([]byte, 1234), 0o644)
	var artistID, albumID string
	db.QueryRow(`INSERT INTO artists (name, deezer_id) VALUES ('Test Artist', '1') RETURNING id`).Scan(&artistID)
	db.QueryRow(`INSERT INTO albums (artist_id, title, deezer_id) VALUES ($1, 'Test Album', '9') RETURNING id`, artistID).Scan(&albumID)
	if _, err := db.Exec(`INSERT INTO tracks (album_id, artist_id, title, duration_ms, storage_key, deezer_id, gain_db)
		VALUES ($1, $2, 'Test Song', 200000, 'a.m4a', '12345', -3)`, albumID, artistID); err != nil {
		t.Fatal(err)
	}
	c := newSubClient(t, router, token)

	rec := c.raw("stream", url.Values{"id": {"t12345"}})
	if loc := rec.Header().Get("Location"); rec.Code != http.StatusFound || !strings.HasPrefix(loc, "/media/a.m4a?st=") {
		t.Errorf("stream: %d %q %s", rec.Code, loc, rec.Body.String())
	}
	song := c.get("getSong", url.Values{"id": {"t12345"}})["song"].(map[string]any)
	if song["size"] != float64(1234) || song["replayGain"].(map[string]any)["trackGain"] != float64(-7) {
		t.Errorf("downloaded song: %v", song)
	}
	if code := subErrorCode(t, c.raw("stream", url.Values{"f": {"json"}, "id": {"al9"}})); code != subErrNotFound {
		t.Errorf("album id to stream: code %d", code)
	}
}

func TestSubsonicStreamNotDownloaded(t *testing.T) {
	srv, _, token, _ := newStreamTestServer(t)
	c := newSubClient(t, NewRouter(srv), token)
	rec := c.raw("stream", url.Values{"id": {"t12345"}})
	if loc := rec.Header().Get("Location"); rec.Code != http.StatusFound || !strings.HasPrefix(loc, "/api/stream/deezer/12345?st=") {
		t.Errorf("stream: %d %q %s", rec.Code, loc, rec.Body.String())
	}
	var status string
	srv.DB.QueryRow(`SELECT status FROM ingest_jobs WHERE source_ref = 'deezer:12345'`).Scan(&status)
	if status == "" {
		t.Error("not queued")
	}
}

func TestSubsonicStreamLinkOutlivesALongPause(t *testing.T) {
	srv, _, token, _ := newStreamTestServer(t)
	if _, err := srv.DB.Exec(`INSERT INTO tracks (title, duration_ms, storage_key, deezer_id) VALUES ('Album Track One', 180000, 'b.m4a', '501')`); err != nil {
		t.Fatal(err)
	}
	c := newSubClient(t, NewRouter(srv), token)
	for _, x := range []struct {
		what, id, path string
		longest        time.Duration
	}{
		{"a file on disk", "t501", "/media/b.m4a", 24 * time.Hour},
		{"a song still downloading", "t12345", streamPath("12345"), srv.MediaSigner.TTL},
	} {
		link, err := url.Parse(c.raw("stream", url.Values{"id": {x.id}}).Header().Get("Location"))
		if err != nil || link.Path != x.path {
			t.Fatalf("%s: link %v %v", x.what, link, err)
		}
		if err := srv.MediaSigner.Verify(link.Path, link.Query().Get("st"), link.Query().Get("e")); err != nil {
			t.Errorf("%s: %v", x.what, err)
		}
		expires, _ := strconv.ParseInt(link.Query().Get("e"), 10, 64)
		if lives := time.Until(time.Unix(expires, 0)); lives > x.longest || lives < x.longest-time.Minute {
			t.Errorf("%s: the link lives %v, want %v", x.what, lives, x.longest)
		}
	}
	srv.MediaSigner.TTL = 7 * 24 * time.Hour
	link, _ := url.Parse(c.raw("stream", url.Values{"id": {"t501"}}).Header().Get("Location"))
	if expires, _ := strconv.ParseInt(link.Query().Get("e"), 10, 64); time.Until(time.Unix(expires, 0)) < 6*24*time.Hour {
		t.Errorf("links set to live a week expire on %v", time.Unix(expires, 0))
	}
}

func TestSubsonicCoverArt(t *testing.T) {
	db, router, token, srv := newTestServer(t)
	srv.StorageDir = t.TempDir()
	c := newSubClient(t, router, token)

	rec := c.raw("getCoverArt", url.Values{"id": {"al9"}})
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "http://example.com/cover.jpg" {
		t.Errorf("deezer cover: %d %q", rec.Code, rec.Header().Get("Location"))
	}

	key := "covers/custom/" + strings.Repeat("ab", 16) + ".jpg"
	os.MkdirAll(filepath.Join(srv.StorageDir, "covers", "custom"), 0o755)
	var buf bytes.Buffer
	jpeg.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 500, 500)), nil)
	os.WriteFile(filepath.Join(srv.StorageDir, key), buf.Bytes(), 0o644)
	var artistID string
	db.QueryRow(`INSERT INTO artists (name, deezer_id) VALUES ('Test Artist', '1') RETURNING id`).Scan(&artistID)
	db.Exec(`INSERT INTO albums (artist_id, title, deezer_id, cover_key, cover_custom) VALUES ($1, 'Test Album', '9', $2, true)`, artistID, key)
	for _, id := range []string{"al9", "t12345"} {
		rec = c.raw("getCoverArt", url.Values{"id": {id}, "size": {"64"}})
		img, err := jpeg.Decode(rec.Body)
		if rec.Code != http.StatusOK || err != nil || img.Bounds().Dx() != 64 {
			t.Errorf("%s custom cover: %d %v", id, rec.Code, err)
		}
	}
	rec = c.raw("getCoverArt", url.Values{"id": {"al9"}})
	if img, err := jpeg.Decode(rec.Body); err != nil || img.Bounds().Dx() != 500 {
		t.Errorf("full-size custom cover: %v", err)
	}
	if code := subErrorCode(t, c.raw("getCoverArt", url.Values{"f": {"json"}, "id": {"zz1"}})); code != subErrNotFound {
		t.Errorf("unknown id: code %d", code)
	}
}

func TestSubsonicDeezerImageAt(t *testing.T) {
	u := "https://cdn-images.dzcdn.net/images/cover/" + strings.Repeat("0f", 16) + "/1000x1000-000000-80-0-0.jpg"
	for size, want := range map[int]string{300: "300x300-000000-80-0-0.jpg", 0: "1000x1000-000000-80-0-0.jpg", 5000: "1000x1000-000000-80-0-0.jpg", 100: "200x200-000000-80-0-0.jpg"} {
		kind, hash, file, ok := deezerImageAt(u, size)
		if !ok || kind != "cover" || hash != strings.Repeat("0f", 16) || file != want {
			t.Errorf("size %d: %s %s %s %v", size, kind, hash, file, ok)
		}
	}
	if _, _, _, ok := deezerImageAt("/media/covers/x.jpg", 300); ok {
		t.Error("a local cover taken for Deezer's")
	}
}

func TestSubsonicScrobbleAndLyrics(t *testing.T) {
	db, router, token := newTestRouter(t)
	c := newSubClient(t, router, token)
	plays := func() (n int) {
		db.QueryRow(`SELECT count(*) FROM plays WHERE deezer_id = '12345'`).Scan(&n)
		return
	}
	c.get("scrobble", url.Values{"id": {"t12345"}, "submission": {"false"}})
	if plays() != 0 {
		t.Error("now playing counted as a play")
	}
	c.get("scrobble", url.Values{"id": {"t12345"}, "time": {strconv.FormatInt(time.Now().UnixMilli(), 10)}})
	if plays() != 1 {
		t.Errorf("plays %d, want 1", plays())
	}
	if l := c.get("getLyricsBySongId", url.Values{"id": {"t12345"}})["lyricsList"]; l == nil {
		t.Error("no lyricsList")
	}
}

func TestSubsonicScrobble_OfflinePlays(t *testing.T) {
	db, router, token, _, _ := newLastfmTestServer(t)
	call(t, router, "POST", "/api/me/lastfm", token, `{"token":"tok"}`, http.StatusOK)
	c := newSubClient(t, router, token)
	ago := func(d time.Duration) time.Time { return time.Now().Add(-d).Truncate(time.Millisecond) }
	ms := func(at time.Time) string { return strconv.FormatInt(at.UnixMilli(), 10) }
	times := func(query string) []time.Time {
		t.Helper()
		rows, err := db.Query(query)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var out []time.Time
		for rows.Next() {
			var at time.Time
			if err := rows.Scan(&at); err != nil {
				t.Fatal(err)
			}
			out = append(out, at)
		}
		return out
	}
	same := func(got []time.Time, want ...time.Time) bool { return slices.EqualFunc(got, want, time.Time.Equal) }
	const plays = `SELECT played_at FROM plays ORDER BY id`

	weekend, month := ago(3*24*time.Hour), ago(20*24*time.Hour)
	for range 2 {
		c.get("scrobble", url.Values{"id": {"t12345", "t12345"}, "time": {ms(weekend), ms(month)}})
	}
	if got := times(plays); !same(got, weekend, month) {
		t.Errorf("plays = %v, want each once at %v and %v", got, weekend, month)
	}
	if got := times(`SELECT played_at FROM lastfm_queue`); !same(got, weekend.Truncate(time.Second)) {
		t.Errorf("queued for Last.fm = %v, want only the one from %v", got, weekend)
	}

	db.Exec(`TRUNCATE plays`)
	soon := ago(-20 * time.Second)
	for range 2 {
		c.get("scrobble", url.Values{"id": {"t12345"}, "time": {ms(soon)}})
	}
	if got := times(plays); !same(got, soon) {
		t.Errorf("clock 20 s ahead: plays = %v, want one at %v", got, soon)
	}

	for i, unknown := range []string{"t404", "junk"} {
		noon := ago(time.Duration(i+2) * time.Hour)
		db.Exec(`TRUNCATE plays`)
		for range 2 {
			if code := subErrorCode(t, c.raw("scrobble", url.Values{"f": {"json"}, "id": {unknown, "t501"}, "time": {ms(noon), ms(noon)}})); code != subErrNotFound {
				t.Errorf("a batch with %s: code %d, want %d", unknown, code, subErrNotFound)
			}
		}
		if got := times(plays); !same(got, noon) {
			t.Errorf("after a batch with %s = %v, want the other song once at %v", unknown, got, noon)
		}
	}

	for name, sent := range map[string]string{"clock ahead": ms(ago(-2 * time.Minute)), "seconds": strconv.FormatInt(time.Now().Unix(), 10), "garbage": "yesterday"} {
		db.Exec(`TRUNCATE plays`)
		c.get("scrobble", url.Values{"id": {"t12345"}, "time": {sent}})
		if got := times(plays); len(got) != 1 || time.Since(got[0]) < 0 || time.Since(got[0]) > time.Minute {
			t.Errorf("%s: plays = %v, want one now", name, got)
		}
	}
}

func TestSubsonicPlaylists(t *testing.T) {
	_, router, token := newTestRouter(t)
	owner := newSubClient(t, router, token)

	p := owner.get("createPlaylist", url.Values{"name": {"Road"}, "songId": {"t12345", "t888"}})["playlist"].(map[string]any)
	id := p["id"].(string)
	if !strings.HasPrefix(id, "pl") || p["name"] != "Road" || p["readonly"] != false {
		t.Fatalf("created %v", p)
	}
	if got := ids(jsonList(t, p, "entry")); !slices.Equal(got, []string{"t12345", "t888"}) {
		t.Errorf("entries %v", got)
	}
	owner.get("updatePlaylist", url.Values{"playlistId": {id}, "name": {"Road trip"}, "songIdToAdd": {"t501"}, "songIndexToRemove": {"0"}})
	p = owner.get("getPlaylist", url.Values{"id": {id}})["playlist"].(map[string]any)
	if got := ids(jsonList(t, p, "entry")); p["name"] != "Road trip" || !slices.Equal(got, []string{"t888", "t501"}) {
		t.Errorf("after update: %v %v", p["name"], got)
	}
	owner.get("createPlaylist", url.Values{"playlistId": {id}, "songId": {"t12345"}})
	if got := ids(jsonList(t, owner.get("getPlaylist", url.Values{"id": {id}}), "playlist", "entry")); !slices.Equal(got, []string{"t12345"}) {
		t.Errorf("after replace: %v", got)
	}

	invite := newInvite(t, router, token)
	var reg struct{ Token string }
	json.Unmarshal(postJSON(router, "/api/register", `{"username":"subsonic-friend-`+strconv.FormatInt(time.Now().UnixNano(), 36)+`","password":"testpass123","invite":"`+invite+`"}`, "").Body.Bytes(), &reg)
	var me struct{ ID string }
	json.Unmarshal(call(t, router, "GET", "/api/me", reg.Token, "", http.StatusOK), &me)
	friend := newSubClient(t, router, reg.Token)
	if code := subErrorCode(t, friend.raw("getPlaylist", url.Values{"f": {"json"}, "id": {id}})); code != subErrNotFound {
		t.Errorf("private playlist seen by a stranger: code %d", code)
	}
	call(t, router, "PUT", "/api/users/"+me.ID+"/follow", token, "", http.StatusOK)
	call(t, router, "PUT", "/api/users/"+userIDOf(t, router, token)+"/follow", reg.Token, "", http.StatusOK)
	call(t, router, "PUT", "/api/playlists/"+strings.TrimPrefix(id, "pl")+"/collaborators/"+me.ID, token, "", http.StatusNoContent)
	friend.get("updatePlaylist", url.Values{"playlistId": {id}, "songIdToAdd": {"t888"}})
	if code := subErrorCode(t, friend.raw("updatePlaylist", url.Values{"f": {"json"}, "playlistId": {id}, "name": {"Mine now"}})); code != subErrForbidden {
		t.Errorf("collaborator renames: code %d", code)
	}
	if code := subErrorCode(t, friend.raw("deletePlaylist", url.Values{"f": {"json"}, "id": {id}})); code != subErrForbidden {
		t.Errorf("collaborator deletes: code %d", code)
	}
	var found bool
	for _, pl := range jsonList(t, friend.get("getPlaylists", nil), "playlists", "playlist") {
		if pl["id"] == id && pl["readonly"] == false && pl["songCount"] == float64(2) {
			found = true
		}
	}
	if !found {
		t.Error("collaborator doesn't see the playlist as editable")
	}

	owner.get("deletePlaylist", url.Values{"id": {id}})
	if code := subErrorCode(t, owner.raw("getPlaylist", url.Values{"f": {"json"}, "id": {id}})); code != subErrNotFound {
		t.Errorf("deleted playlist: code %d", code)
	}
}

type playlistItem struct {
	id                           int64
	song, meta, addedAt, addedBy string
}

func playlistItems(t *testing.T, db *sql.DB, playlistID string) []playlistItem {
	t.Helper()
	rows, err := db.Query(`SELECT id, deezer_id, meta::text, added_at::text, coalesce(added_by::text, '')
		FROM playlist_items WHERE playlist_id = $1 ORDER BY position, id`, strings.TrimPrefix(playlistID, subPlaylist))
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []playlistItem
	for rows.Next() {
		var it playlistItem
		if err := rows.Scan(&it.id, &it.song, &it.meta, &it.addedAt, &it.addedBy); err != nil {
			t.Fatal(err)
		}
		out = append(out, it)
	}
	return out
}

func songsOf(items []playlistItem) []string {
	var out []string
	for _, it := range items {
		out = append(out, it.song)
	}
	return out
}

func TestSubsonicNewPlaylist_RefusedLeavesNothing(t *testing.T) {
	db, router, token := newTestRouter(t)
	c := newSubClient(t, router, token)
	playlists := func() (n int) {
		db.QueryRow(`SELECT count(*) FROM playlists`).Scan(&n)
		return n
	}
	for _, refused := range []struct {
		name, song string
		code       int
	}{
		{"Road", "t404", subErrNotFound},
		{"Road", "t404", subErrNotFound},
		{"Road", "t999999", subErrGeneric},
		{strings.Repeat("x", 301), "t888", subErrGeneric},
		{" ", "t888", subErrMissing},
	} {
		if code := subErrorCode(t, c.raw("createPlaylist", url.Values{"f": {"json"}, "name": {refused.name}, "songId": {"t888", refused.song}})); code != refused.code {
			t.Errorf("%.10q with %s: code %d, want %d", refused.name, refused.song, code, refused.code)
		}
		if n := playlists(); n != 0 {
			t.Fatalf("a refused playlist with %s left %d behind", refused.song, n)
		}
	}

	songs := slices.Repeat([]string{"t888", "t12345"}, 110)
	p := c.get("createPlaylist", url.Values{"name": {"Road"}, "songId": songs})["playlist"].(map[string]any)
	if got := ids(jsonList(t, p, "entry")); !slices.Equal(got, songs) || p["name"] != "Road" || playlists() != 1 {
		t.Errorf("created %q with %d songs, %d playlists", p["name"], len(got), playlists())
	}
	if _, status := jobOf(t, db, "888"); status != "pending" {
		t.Errorf("the songs of a new playlist must be queued: %s", status)
	}
	if p := c.get("createPlaylist", url.Values{"name": {"Empty"}})["playlist"].(map[string]any); p["songCount"] != float64(0) {
		t.Errorf("an empty playlist: %v", p)
	}
}

func TestSubsonicReplacePlaylist_RefusedChangesNothing(t *testing.T) {
	db, router, token := newTestRouter(t)
	owner := newSubClient(t, router, token)
	stranger := newSubClient(t, router, invitedUser(t, router, token, "replace-stranger"))
	id := owner.get("createPlaylist", url.Values{"name": {"Road"}, "songId": {"t12345", "t888"}})["playlist"].(map[string]any)["id"].(string)
	owner.get("updatePlaylist", url.Values{"playlistId": {id}, "public": {"true"}})
	before := playlistItems(t, db, id)

	for _, c := range []struct {
		who  *subClient
		song string
		code int
	}{
		{owner, "t999999", subErrGeneric},
		{owner, "t404", subErrNotFound},
		{stranger, "t501", subErrNotFound},
	} {
		if code := subErrorCode(t, c.who.raw("createPlaylist", url.Values{"f": {"json"}, "playlistId": {id}, "songId": {"t888", c.song}})); code != c.code {
			t.Errorf("replace with %s: code %d, want %d", c.song, code, c.code)
		}
		if got := playlistItems(t, db, id); !slices.Equal(got, before) {
			t.Fatalf("after a refused replace with %s: %v, want %v", c.song, songsOf(got), songsOf(before))
		}
	}
}

func TestSubsonicReplacePlaylist_SongsThatStayKeepTheirRows(t *testing.T) {
	db, router, token := newTestRouter(t)
	friendToken := invitedUser(t, router, token, "replace-friend")
	friend := newSubClient(t, router, friendToken)
	owner := newSubClient(t, router, token)
	id := owner.get("createPlaylist", url.Values{"name": {"Road"}, "songId": {"t12345", "t501"}})["playlist"].(map[string]any)["id"].(string)
	for _, q := range []string{
		`INSERT INTO playlist_items (playlist_id, position, deezer_id, meta) VALUES ($1, 3, '404', '{"id":"404","title":"Gone from Deezer"}')`,
		`INSERT INTO playlist_items (playlist_id, position, deezer_id, meta) SELECT $1, 4, deezer_id, meta FROM playlist_items WHERE deezer_id = '12345'`,
		`UPDATE playlist_items SET added_at = now() - interval '1 year' WHERE playlist_id = $1`,
		`INSERT INTO playlist_collaborators (playlist_id, user_id) SELECT $1, id FROM users WHERE username = 'replace-friend'`,
		`DELETE FROM ingest_jobs WHERE $1 <> ''`,
	} {
		if _, err := db.Exec(q, strings.TrimPrefix(id, subPlaylist)); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	call(t, router, "PUT", "/api/albums/deezer/77/hidden", token, `{"hidden":true}`, http.StatusOK)
	shown := func(p map[string]any) []string { return ids(jsonList(t, p, "playlist", "entry")) }
	if got := shown(friend.get("getPlaylist", url.Values{"id": {id}})); !slices.Equal(got, []string{"t12345", "t404", "t12345"}) {
		t.Fatalf("the app sees %v", got)
	}
	before := playlistItems(t, db, id)

	got := shown(friend.get("createPlaylist", url.Values{"playlistId": {id}, "songId": {"t404", "t888", "t12345"}}))
	if !slices.Equal(got, []string{"t404", "t888", "t12345"}) {
		t.Errorf("the app gets back %v", got)
	}
	after := playlistItems(t, db, id)
	if want := []string{"404", "501", "888", "12345"}; !slices.Equal(songsOf(after), want) {
		t.Fatalf("songs = %v, want %v with the hidden one still there", songsOf(after), want)
	}
	if after[0] != before[2] || after[1] != before[1] || after[3] != before[0] {
		t.Errorf("rows changed: %v, were %v", after, before)
	}
	if after[2].addedBy != userIDOf(t, router, friendToken) || !strings.Contains(after[2].meta, "Feat Song") {
		t.Errorf("new song = %+v", after[2])
	}
	if refs := mustIDs(db, `SELECT source_ref FROM ingest_jobs`); !slices.Equal(refs, []string{"deezer:888"}) {
		t.Errorf("queued downloads = %v, want only the new song", refs)
	}

	owner.get("createPlaylist", url.Values{"playlistId": {id}})
	if got := songsOf(playlistItems(t, db, id)); !slices.Equal(got, []string{"501"}) {
		t.Errorf("replaced with an empty list: %v, want only the hidden song", got)
	}
}

func TestSubsonicReplacePlaylist_ChangedDuringTheLookup(t *testing.T) {
	db, router, token, srv := newTestServer(t)
	owner := newSubClient(t, router, token)
	id := owner.get("createPlaylist", url.Values{"name": {"Road"}, "songId": {"t12345", "t501"}})["playlist"].(map[string]any)["id"].(string)
	mux := http.NewServeMux()
	mux.HandleFunc("/track/700", func(w http.ResponseWriter, r *http.Request) {
		db.Exec(`DELETE FROM playlist_items WHERE deezer_id = '12345'`)
		db.Exec(`INSERT INTO playlist_items (playlist_id, position, deezer_id, meta) VALUES ($1, 3, '888', '{"id":"888","title":"From a friend"}')`,
			strings.TrimPrefix(id, subPlaylist))
		w.Write([]byte(`{"id":700,"title":"New Song","duration":100,"artist":{"id":1,"name":"Test Artist"},"album":{"id":9,"title":"Test Album"}}`))
	})
	dz := httptest.NewServer(mux)
	t.Cleanup(dz.Close)
	srv.Deezer = deezer.NewClientWithBaseURL(dz.URL)

	owner.get("createPlaylist", url.Values{"playlistId": {id}, "songId": {"t700", "t12345"}})
	if got := songsOf(playlistItems(t, db, id)); !slices.Equal(got, []string{"700", "888", "12345"}) {
		t.Errorf("songs = %v, want the app's two and the one a friend added meanwhile", got)
	}
}

func TestSubsonicUpdatePlaylist_RefusedChangesNothing(t *testing.T) {
	db, router, token := newTestRouter(t)
	owner := newSubClient(t, router, token)
	stranger := newSubClient(t, router, invitedUser(t, router, token, "update-stranger"))

	for _, c := range []struct {
		why    string
		who    *subClient
		change url.Values
		code   int
	}{
		{"Deezer fails on the new song", owner, url.Values{"songIndexToRemove": {"0"}, "songIdToAdd": {"t999999"}}, subErrGeneric},
		{"the new song is gone from Deezer", owner, url.Values{"songIndexToRemove": {"0"}, "songIdToAdd": {"t404"}}, subErrNotFound},
		{"one index is out of range", owner, url.Values{"songIndexToRemove": {"0", "3"}}, subErrNotFound},
		{"a stranger removes a song", stranger, url.Values{"songIndexToRemove": {"0"}}, subErrNotFound},
		{"a stranger adds a song", stranger, url.Values{"songIdToAdd": {"t888"}}, subErrNotFound},
	} {
		id := owner.get("createPlaylist", url.Values{"name": {"Road"}, "songId": {"t12345", "t888", "t501"}})["playlist"].(map[string]any)["id"].(string)
		owner.get("updatePlaylist", url.Values{"playlistId": {id}, "public": {"true"}})
		before := playlistItems(t, db, id)
		c.change.Set("f", "json")
		c.change.Set("playlistId", id)
		for range 3 {
			if code := subErrorCode(t, c.who.raw("updatePlaylist", c.change)); code != c.code {
				t.Errorf("%s: code %d, want %d", c.why, code, c.code)
			}
		}
		if got := playlistItems(t, db, id); !slices.Equal(got, before) {
			t.Errorf("%s: left %v, want %v", c.why, songsOf(got), songsOf(before))
		}
	}
}

func TestSubsonicUpdatePlaylist_CollaboratorsAppSendsTheNameToo(t *testing.T) {
	db, router, token := newTestRouter(t)
	owner := newSubClient(t, router, token)
	friend := newSubClient(t, router, invitedUser(t, router, token, "name-friend"))
	stranger := newSubClient(t, router, invitedUser(t, router, token, "name-stranger"))
	id := owner.get("createPlaylist", url.Values{"name": {"Road"}, "songId": {"t12345", "t888"}})["playlist"].(map[string]any)["id"].(string)
	if _, err := db.Exec(`INSERT INTO playlist_collaborators (playlist_id, user_id) SELECT $1, id FROM users WHERE username = 'name-friend'`, strings.TrimPrefix(id, subPlaylist)); err != nil {
		t.Fatal(err)
	}
	edit := func(who *subClient, change url.Values) int {
		change.Set("f", "json")
		change.Set("playlistId", id)
		return subErrorCode(t, who.raw("updatePlaylist", change))
	}
	is := func(after, name string, songs ...string) {
		t.Helper()
		p := owner.get("getPlaylist", url.Values{"id": {id}})["playlist"].(map[string]any)
		if got := ids(jsonList(t, p, "entry")); p["name"] != name || p["comment"] != nil || p["public"] != false || !slices.Equal(got, songs) {
			t.Errorf("after %s: %q, comment %v, public %v, %v; want %q with %v", after, p["name"], p["comment"], p["public"], got, name, songs)
		}
	}
	for _, x := range []struct {
		what   string
		change url.Values
		songs  []string
	}{
		{"adding a song", url.Values{"name": {"Road"}, "songIdToAdd": {"t501"}}, []string{"t12345", "t888", "t501"}},
		{"removing one", url.Values{"name": {"A name from before"}, "comment": {"old"}, "public": {"true"}, "songIndexToRemove": {"0"}}, []string{"t888", "t501"}},
		{"reordering", url.Values{"name": {"Road"}, "songIndexToRemove": {"0", "1"}, "songIdToAdd": {"t501", "t888"}}, []string{"t501", "t888"}},
	} {
		if code := edit(friend, x.change); code != -1 {
			t.Errorf("a collaborator %s: code %d", x.what, code)
		}
		is("a collaborator "+x.what, "Road", x.songs...)
	}
	if code := edit(friend, url.Values{"name": {"Mine now"}}); code != subErrForbidden {
		t.Errorf("a collaborator renaming: code %d, want %d", code, subErrForbidden)
	}
	if code := edit(stranger, url.Values{"name": {"Road"}, "songIdToAdd": {"t501"}}); code != subErrNotFound {
		t.Errorf("a stranger adding a song: code %d, want %d", code, subErrNotFound)
	}
	is("refused edits", "Road", "t501", "t888")
	if code := edit(owner, url.Values{"name": {"Road trip"}, "songIdToAdd": {"t12345"}}); code != -1 {
		t.Errorf("the owner renaming and adding: code %d", code)
	}
	is("the owner's edit", "Road trip", "t501", "t888", "t12345")
}

func TestSubsonicUpdatePlaylist_RemovesTheRowsTheAppNamed(t *testing.T) {
	db, router, token := newTestRouter(t)
	c := newSubClient(t, router, token)
	id := c.get("createPlaylist", url.Values{"name": {"Road"}, "songId": {"t12345", "t501"}})["playlist"].(map[string]any)["id"].(string)
	for _, q := range []string{
		`INSERT INTO playlist_items (playlist_id, position, deezer_id, meta) VALUES ($1, 3, '404', '{"id":"404","title":"Gone from Deezer"}')`,
		`INSERT INTO playlist_items (playlist_id, position, deezer_id, meta) SELECT $1, 4, deezer_id, meta FROM playlist_items WHERE deezer_id = '12345'`,
		`UPDATE playlist_items SET added_at = now() - interval '1 year' WHERE playlist_id = $1`,
		`DELETE FROM ingest_jobs WHERE $1 <> ''`,
	} {
		if _, err := db.Exec(q, strings.TrimPrefix(id, subPlaylist)); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	call(t, router, "PUT", "/api/albums/deezer/77/hidden", token, `{"hidden":true}`, http.StatusOK)
	before := playlistItems(t, db, id)

	c.get("updatePlaylist", url.Values{"playlistId": {id}, "songIndexToRemove": {"0", "1", "0"}, "songIdToAdd": {"t404", "t888"}})
	after := playlistItems(t, db, id)
	if want := []string{"501", "12345", "404", "888"}; !slices.Equal(songsOf(after), want) {
		t.Fatalf("songs = %v, want %v", songsOf(after), want)
	}
	if after[0] != before[1] || after[1] != before[3] {
		t.Errorf("rows that stay changed: %v, were %v", after[:2], before)
	}
	if after[2].meta != before[2].meta || after[3].addedBy != userIDOf(t, router, token) {
		t.Errorf("added = %+v", after[2:])
	}
	if refs := mustIDs(db, `SELECT source_ref FROM ingest_jobs`); !slices.Equal(refs, []string{"deezer:888"}) {
		t.Errorf("queued downloads = %v, want only the new song", refs)
	}

	c.get("updatePlaylist", url.Values{"playlistId": {id}, "songIndexToRemove": {"1"}})
	if got := playlistItems(t, db, id); !slices.Equal(got, []playlistItem{after[0], after[1], after[3]}) {
		t.Errorf("after removing one more: %v, want it gone and the rest untouched", got)
	}
}

func TestSubsonicUpdatePlaylist_ChangedDuringTheLookup(t *testing.T) {
	db, router, token, srv := newTestServer(t)
	c := newSubClient(t, router, token)
	id := c.get("createPlaylist", url.Values{"name": {"Road"}, "songId": {"t12345", "t888", "t501"}})["playlist"].(map[string]any)["id"].(string)
	mux := http.NewServeMux()
	mux.HandleFunc("/track/700", func(w http.ResponseWriter, r *http.Request) {
		db.Exec(`DELETE FROM playlist_items WHERE deezer_id = '888'`)
		db.Exec(`INSERT INTO playlist_items (playlist_id, position, deezer_id, meta) VALUES ($1, 4, '12346', '{"id":"12346","title":"From a friend"}')`,
			strings.TrimPrefix(id, subPlaylist))
		w.Write([]byte(`{"id":700,"title":"New Song","duration":100,"artist":{"id":1,"name":"Test Artist"},"album":{"id":9,"title":"Test Album"}}`))
	})
	dz := httptest.NewServer(mux)
	t.Cleanup(dz.Close)
	srv.Deezer = deezer.NewClientWithBaseURL(dz.URL)

	c.get("updatePlaylist", url.Values{"playlistId": {id}, "songIndexToRemove": {"0"}, "songIdToAdd": {"t700"}})
	if got := songsOf(playlistItems(t, db, id)); !slices.Equal(got, []string{"501", "12346", "700"}) {
		t.Errorf("songs = %v, want a friend's removal and addition kept", got)
	}
}

func TestSubsonicFailedEditIsNotTakenForASavedOne(t *testing.T) {
	_, router, token := newTestRouter(t)
	c := newSubClient(t, router, token)
	id := c.get("createPlaylist", url.Values{"name": {"Road"}, "songId": {"t12345"}})["playlist"].(map[string]any)["id"].(string)
	long := strings.Repeat("x", 301)
	for _, x := range []struct {
		why, method  string
		params       url.Values
		status, code int
	}{
		{"Deezer fails on the song", "star", url.Values{"id": {"t999999"}}, http.StatusBadGateway, subErrGeneric},
		{"Deezer fails on the album", "star", url.Values{"albumId": {"al999999"}}, http.StatusBadGateway, subErrGeneric},
		{"Deezer fails on the artist", "star", url.Values{"artistId": {"ar999999"}}, http.StatusBadGateway, subErrGeneric},
		{"Deezer fails on the played song", "scrobble", url.Values{"id": {"t999999"}}, http.StatusBadGateway, subErrGeneric},
		{"Deezer fails on a song of a new playlist", "createPlaylist", url.Values{"name": {"New"}, "songId": {"t999999"}}, http.StatusInternalServerError, subErrGeneric},
		{"Deezer fails on a song to add", "updatePlaylist", url.Values{"playlistId": {id}, "songIdToAdd": {"t999999"}}, http.StatusInternalServerError, subErrGeneric},
		{"the name is too long", "updatePlaylist", url.Values{"playlistId": {id}, "name": {long}}, http.StatusBadRequest, subErrGeneric},
		{"the name of a new playlist is too long", "createPlaylist", url.Values{"name": {long}}, http.StatusBadRequest, subErrGeneric},
		{"the song is gone", "star", url.Values{"id": {"t404"}}, http.StatusOK, subErrNotFound},
		{"the playlist is gone", "deletePlaylist", url.Values{"id": {"plgone"}}, http.StatusOK, subErrNotFound},
		{"nothing to like", "star", url.Values{}, http.StatusOK, subErrMissing},
		{"a saved edit", "star", url.Values{"id": {"t12345"}}, http.StatusOK, -1},
		{"reading while Deezer fails", "getSong", url.Values{"id": {"t999999"}}, http.StatusOK, subErrGeneric},
	} {
		if rec := c.raw(x.method, x.params); rec.Code != x.status || !strings.HasPrefix(rec.Header().Get("Content-Type"), "application/xml") {
			t.Errorf("%s, XML: HTTP %d %s, want %d", x.why, rec.Code, rec.Header().Get("Content-Type"), x.status)
		}
		x.params.Set("f", "json")
		rec := c.raw(x.method, x.params)
		if code := subErrorCode(t, rec); rec.Code != x.status || code != x.code {
			t.Errorf("%s: HTTP %d with code %d, want %d with %d", x.why, rec.Code, code, x.status, x.code)
		}
	}

	tooLong := httptest.NewRequest(http.MethodPost, "/rest/updatePlaylist", strings.NewReader("songIdToAdd="+strings.Repeat("1", maxJSONBody)))
	tooLong.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, tooLong)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("an edit too long to read: HTTP %d, want %d", rec.Code, http.StatusBadRequest)
	}
}

func TestSubsonicNewPlaylist_IsSavedEvenWhenItCantBeReadBack(t *testing.T) {
	db, router, token := newTestRouter(t)
	c := newSubClient(t, router, token)
	old := c.get("createPlaylist", url.Values{"name": {"Road"}, "songId": {"t12345"}})["playlist"].(map[string]any)["id"].(string)
	t.Cleanup(func() { db.Exec(`ALTER TABLE playlist_collaborators RENAME COLUMN away TO added_at`) })
	if _, err := db.Exec(`ALTER TABLE playlist_collaborators RENAME COLUMN added_at TO away`); err != nil {
		t.Fatal(err)
	}
	if code := subErrorCode(t, c.raw("getPlaylist", url.Values{"f": {"json"}, "id": {old}})); code != subErrGeneric {
		t.Fatalf("control: a playlist can still be read, code %d", code)
	}

	p := c.get("createPlaylist", url.Values{"name": {"Trip"}, "songId": {"t12345", "t888"}})["playlist"].(map[string]any)
	if got := songsOf(playlistItems(t, db, p["id"].(string))); p["name"] != "Trip" || p["songCount"] != float64(2) || !slices.Equal(got, []string{"12345", "888"}) {
		t.Errorf("new playlist %v with %v", p, got)
	}
	if answer := c.get("createPlaylist", url.Values{"playlistId": {old}, "songId": {"t888"}}); answer["playlist"] != nil {
		t.Errorf("replaced playlist: %v, want no details that aren't known", answer["playlist"])
	}
	if got := songsOf(playlistItems(t, db, old)); !slices.Equal(got, []string{"888"}) {
		t.Errorf("replaced with %v", got)
	}
}

func TestSubsonicRadio(t *testing.T) {
	_, router, token := newTestRouter(t)
	c := newSubClient(t, router, token)

	for _, q := range []struct{ method, id, key string }{
		{"getSimilarSongs2", "ar1", "similarSongs2"},
		{"getSimilarSongs", "t12345", "similarSongs"},
	} {
		if got := ids(jsonList(t, c.get(q.method, url.Values{"id": {q.id}}), q.key, "song")); !slices.Equal(got, []string{"t501"}) {
			t.Errorf("%s %s: %v", q.method, q.id, got)
		}
	}
	if got := ids(jsonList(t, c.get("getTopSongs", url.Values{"artist": {"test artist"}}), "topSongs", "song")); !slices.Equal(got, []string{"t888"}) {
		t.Errorf("top songs %v", got)
	}
	c.get("star", url.Values{"id": {"t12345"}})
	if got := ids(jsonList(t, c.get("getRandomSongs", url.Values{"size": {"5"}}), "randomSongs", "song")); !slices.Equal(got, []string{"t12345"}) {
		t.Errorf("random songs %v", got)
	}
	info := c.get("getArtistInfo2", url.Values{"id": {"ar1"}})["artistInfo2"].(map[string]any)
	if got := ids(jsonList(t, info, "similarArtist")); !slices.Equal(got, []string{"ar2", "ar3", "ar4"}) {
		t.Errorf("similar artists %v", got)
	}
	if album := c.get("getAlbumInfo2", url.Values{"id": {"al9"}})["albumInfo"].(map[string]any); album["largeImageUrl"] != "http://example.com/cover.jpg" {
		t.Errorf("album info %v", album)
	}
	c.get("getGenres", nil)
	if code := subErrorCode(t, c.raw("getSongsByGenre", url.Values{"f": {"json"}, "genre": {"no such genre"}})); code != subErrNotFound {
		t.Errorf("unknown genre: code %d", code)
	}
}

func TestSubsonicCoverIDs(t *testing.T) {
	hash := strings.Repeat("0f", 16)
	for u, want := range map[string]string{
		"https://cdn-images.dzcdn.net/images/cover/" + hash + "/500x500-000000-80-0-0.jpg": "img_cover_" + hash + "_000000-80-0-0.jpg",
		"/media/covers/custom/" + hash + ".jpg":                                            "med_custom_" + hash,
		"/media/covers/" + hash + ".jpg":                                                   "med__" + hash,
		"http://example.com/x.jpg":                                                         "al9",
	} {
		id := coverID(u, "al9")
		if id != want {
			t.Errorf("coverID(%s) = %s, want %s", u, id, want)
			continue
		}
		back, direct := coverFromID(id)
		if want == "al9" {
			if direct {
				t.Errorf("%s taken for a picture", id)
			}
			continue
		}
		if wantBack := strings.Replace(u, "500x500", "1000x1000", 1); back != wantBack {
			t.Errorf("coverFromID(%s) = %s, want %s", id, back, wantBack)
		}
	}
	if u, direct := coverFromID("img_cover_../x_y"); !direct || u != "" {
		t.Errorf("bad img id: %q %v", u, direct)
	}
}

func TestSubsonicCoverPlaceholder(t *testing.T) {
	_, router, token := newTestRouter(t)
	c := newSubClient(t, router, token)
	rec := c.raw("getCoverArt", url.Values{"id": {"ar1"}, "size": {"300"}})
	if _, err := png.Decode(rec.Body); rec.Code != http.StatusOK || err != nil || rec.Header().Get("Content-Type") != "image/png" {
		t.Errorf("placeholder: %d %v %q", rec.Code, err, rec.Header().Get("Content-Type"))
	}
}

func TestDeezerImageCached(t *testing.T) {
	var hits atomic.Int32
	cdn := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "image/jpeg")
		w.Write([]byte("jpeg bytes"))
	}))
	defer cdn.Close()
	old := deezerImageHost
	deezerImageHost = cdn.URL + "/images/"
	t.Cleanup(func() { deezerImageHost = old })

	router := NewRouter(&Server{})
	path := "/api/img/cover/" + strings.Repeat("1a", 16) + "/300x300-000000-80-0-0.jpg"
	for range 3 {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusOK || rec.Body.String() != "jpeg bytes" {
			t.Fatalf("image: %d %q", rec.Code, rec.Body.String())
		}
	}
	if hits.Load() != 1 {
		t.Errorf("CDN asked %d times, want once", hits.Load())
	}
}

func TestGuessContributors(t *testing.T) {
	album := &deezer.Album{Contributors: []deezer.ArtistRef{{ID: "1", Name: "A"}, {ID: "2", Name: "B"}}}
	tracks := []deezer.Track{
		{ID: "10", ArtistID: "1"},
		{ID: "11", ArtistID: "3"},
		{ID: "12", ArtistID: "2", Contributors: []deezer.ArtistRef{{ID: "2", Name: "B"}}},
	}
	guessContributors(album, tracks)
	if len(tracks[0].Contributors) != 2 || len(tracks[1].Contributors) != 0 || len(tracks[2].Contributors) != 1 {
		t.Errorf("guessed: %+v", tracks)
	}
	solo := []deezer.Track{{ID: "13", ArtistID: "1"}}
	guessContributors(&deezer.Album{Contributors: album.Contributors[:1]}, solo)
	if len(solo[0].Contributors) != 0 {
		t.Error("a solo album's artist guessed as a feature")
	}
}

func TestSubsonicDeezerShareCancelled(t *testing.T) {
	fullAppSlots(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	c := &subCtx{r: httptest.NewRequest(http.MethodGet, "/", nil).WithContext(ctx)}
	if _, err := c.deezerShare(2); err == nil {
		t.Error("waited although the app left")
	}
	if release, err := c.deezerShare(0); err != nil {
		t.Errorf("a cached album waited: %v", err)
	} else {
		release()
	}
}

func fullAppSlots(t *testing.T) {
	t.Helper()
	for range cap(appSlots) {
		appSlots <- struct{}{}
	}
	t.Cleanup(func() {
		for range cap(appSlots) {
			<-appSlots
		}
	})
}

func TestSubsonicArtistsTakeOnlyTheAppsShare(t *testing.T) {
	db, _, _, srv := newTestServer(t)
	srv.Spotify = spotify.New()
	clean := func() { db.Exec(`DELETE FROM spotify_artists WHERE deezer_id IN ('2', '3')`) }
	clean()
	t.Cleanup(clean)
	var asked atomic.Int32
	mux := http.NewServeMux()
	picture := func(id string) string {
		return "https://cdn-images.dzcdn.net/images/artist/" + strings.Repeat(id, 32)[:32] + "/1000x1000-000000-80-0-0.jpg"
	}
	mux.HandleFunc("/artist/{id}", func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		w.Write([]byte(`{"id":` + r.PathValue("id") + `,"name":"Artist","picture_xl":"` + picture(r.PathValue("id")) + `"}`))
	})
	mux.HandleFunc("/artist/{id}/{list}", func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		w.Write([]byte(`{"data":[],"total":0}`))
	})
	dz := httptest.NewServer(mux)
	t.Cleanup(dz.Close)
	srv.Deezer = deezer.NewClientWithBaseURL(dz.URL)
	const avatar, own = "https://i.scdn.co/image/ab6761610000e5eb0123456789abcdef01234567", "/media/covers/custom/0123456789abcdef0123456789abcdef.jpg"
	if _, err := db.Exec(`INSERT INTO spotify_artists (deezer_id, spotify_id, matched_by, avatar_url) VALUES ('2', 'a', 'isrc', $1), ('3', 'b', 'isrc', $1)`, avatar); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO artists (deezer_id, name, picture_url, picture_key, picture_custom) VALUES
		('3', 'With an own picture', $1, $2, true), ('4', 'Known from Deezer', $1, NULL, false)`, picture("4"), strings.TrimPrefix(own, "/media/")); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	c := &subCtx{s: srv, r: httptest.NewRequest(http.MethodGet, "/", nil).WithContext(ctx)}
	for _, x := range []struct {
		id, want string
		requests int32
	}{
		{"2", avatar, 0}, {"3", own, 0}, {"4", picture("4"), 0}, {"5", picture("5"), 1}, {"5", picture("5"), 0},
	} {
		before := asked.Load()
		if got, err := c.coverURL(subArtist + x.id); err != nil || got != x.want {
			t.Errorf("picture of %s: %q %v, want %q", x.id, got, err, x.want)
		}
		if n := asked.Load() - before; n != x.requests {
			t.Errorf("picture of %s: %d requests to Deezer, want %d", x.id, n, x.requests)
		}
	}
	if _, err := db.Exec(`UPDATE artists SET picture_url = 'https://example.com/old.jpg' WHERE deezer_id = '4'`); err != nil {
		t.Fatal(err)
	}
	if got, _ := c.coverURL(subArtist + "4"); got != "https://example.com/old.jpg" {
		t.Errorf("picture of an artist nobody opened lately: %q", got)
	}
	if _, err := srv.artistInfo("4"); err != nil {
		t.Fatal(err)
	}
	if got, _ := c.coverURL(subArtist + "4"); got != picture("4") {
		t.Errorf("Deezer's current picture is known, but apps get %q", got)
	}
	srv.Spotify = nil
	if _, err := c.artistPage("7"); err != nil {
		t.Fatal(err)
	}

	fullAppSlots(t)
	cancel()
	before := asked.Load()
	if _, err := c.coverURL(subArtist + "6"); err == nil {
		t.Error("a new picture didn't wait for the apps' turn")
	}
	if _, err := c.artistPage("8"); err == nil {
		t.Error("a new artist didn't wait for the apps' turn")
	}
	if _, err := c.coverURL(subArtist + "5"); err != nil {
		t.Errorf("a known picture waited: %v", err)
	}
	if _, err := c.artistPage("7"); err != nil {
		t.Errorf("a known artist waited: %v", err)
	}
	if n := asked.Load() - before; n != 0 {
		t.Errorf("%d requests to Deezer for an app that has left", n)
	}
}

func TestAppDeezerShare(t *testing.T) {
	one := &Server{Deezer: deezer.NewClient()}
	u, _ := url.Parse("socks5://127.0.0.1:40000")
	two := &Server{Deezer: deezer.NewClient().WithProxy(u, 40, 5*time.Second)}
	if one.appDeezerShare() == two.appDeezerShare() {
		t.Fatal("the same share with and without the proxy")
	}
	for _, n := range []int{25, 50} {
		if _, ok := appShares.Load(n); !ok {
			t.Errorf("no share of %d", n)
		}
	}
}

func TestSubsonicAppPasswordOffAfterPasswordChange(t *testing.T) {
	_, router, token := newTestRouter(t)
	c := newSubClient(t, router, token)
	var fresh struct{ Token string }
	json.Unmarshal(call(t, router, "PUT", "/api/me/password", token, `{"old_password":"testpass123","new_password":"newpass12345"}`, http.StatusOK), &fresh)
	if code := subErrorCode(t, c.raw("ping", url.Values{"f": {"json"}})); code != subErrWrongCreds {
		t.Errorf("app password after the change: code %d, want 40", code)
	}
	newSubClient(t, router, fresh.Token).get("ping", nil)
}

func TestSubsonicHidesStrangersDraftCover(t *testing.T) {
	db, router, admin, srv := newTestServer(t)
	srv.StorageDir = t.TempDir()
	ownerToken := invitedUser(t, router, admin, "cover-owner")
	var owner string
	if err := db.QueryRow(`SELECT id FROM users WHERE username = 'cover-owner'`).Scan(&owner); err != nil {
		t.Fatal(err)
	}
	rel := seedOwnRelease(t, db, owner, true)
	const key = "covers/custom/00112233445566778899aabbccddeeff.jpg"
	os.MkdirAll(filepath.Dir(filepath.Join(srv.StorageDir, key)), 0o755)
	if err := os.WriteFile(filepath.Join(srv.StorageDir, key), []byte("DRAFT-COVER"), 0o644); err != nil {
		t.Fatal(err)
	}
	if body := newSubClient(t, router, ownerToken).raw("getCoverArt", url.Values{"id": {subAlbum + rel.album}}).Body.String(); !strings.Contains(body, "DRAFT-COVER") {
		t.Error("control: the owner does not get their own cover")
	}
	c := newSubClient(t, router, invitedUser(t, router, admin, "cover-stranger"))
	if body := c.raw("getCoverArt", url.Values{"id": {subAlbum + rel.album}}).Body.String(); strings.Contains(body, "DRAFT-COVER") {
		t.Error("getCoverArt served a stranger's draft cover")
	}
	if body := c.raw("getAlbumInfo2", url.Values{"id": {subAlbum + rel.album}, "f": {"json"}}).Body.String(); strings.Contains(body, "00112233445566778899aabbccddeeff") {
		t.Error("getAlbumInfo2 returned a stranger's draft cover link")
	}
	if code := subErrorCode(t, c.raw("getSimilarSongs", url.Values{"id": {subAlbum + rel.album}, "f": {"json"}})); code != subErrNotFound {
		t.Errorf("getSimilarSongs on a stranger's draft: code %d", code)
	}
}
