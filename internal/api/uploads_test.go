package api

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"image"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"kaikku/internal/lyrics"
)

func sameSet(a, b []string) bool {
	return slices.Equal(slices.Sorted(slices.Values(a)), slices.Sorted(slices.Values(b)))
}

func whileAlbumIsLocked(t *testing.T, db *sql.DB, albumDeezerID string, waiting func(), change func(tx *sql.Tx)) {
	t.Helper()
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if err := tx.QueryRow(`SELECT 1 FROM albums WHERE deezer_id = $1 FOR UPDATE`, albumDeezerID).Scan(new(int)); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		waiting()
	}()
	for start, blocked := time.Now(), false; !blocked; time.Sleep(5 * time.Millisecond) {
		db.QueryRow(`SELECT EXISTS (SELECT 1 FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock')`).Scan(&blocked)
		if time.Since(start) > 10*time.Second {
			t.Fatal("nothing waits for the album")
		}
	}
	change(tx)
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	<-done
}

func testJPEG(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 100, 100)), nil); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

type releaseResp struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	RecordType  string `json:"record_type"`
	ReleaseDate string `json:"release_date"`
	CoverURL    string `json:"cover_url"`
	Draft       bool   `json:"draft"`
	Artists     []struct {
		ID, Name string
	} `json:"artists"`
	Tracks []struct {
		ID       string `json:"id"`
		Title    string `json:"title"`
		Explicit bool   `json:"explicit"`
		Artists  []struct {
			ID, Name string
		} `json:"artists"`
	} `json:"tracks"`
}

func newDraft(t *testing.T, db *sql.DB, router http.Handler, token string, n int) (string, []string) {
	t.Helper()
	var created struct{ ID string }
	json.Unmarshal(call(t, router, "POST", "/api/uploads/releases", token, "", http.StatusCreated), &created)
	if !isLocalID(created.ID) {
		t.Fatalf("release id %q", created.ID)
	}
	var tracks []string
	for i := range n {
		var id string
		if err := db.QueryRow(
			`INSERT INTO tracks (deezer_id, album_id, title, duration_ms, track_no, disc_no, storage_key, isrc, edited)
			 SELECT 'k' || nextval('kaikku_ids'), id, $2, 1000, $3, 1, 'uploads/' || md5(random()::text) || '.m4a', '', true
			   FROM albums WHERE deezer_id = $1 RETURNING deezer_id`,
			created.ID, "Song "+string(rune('A'+i)), i+1).Scan(&id); err != nil {
			t.Fatal(err)
		}
		tracks = append(tracks, id)
	}
	return created.ID, tracks
}

func TestUploads_EveryoneUploadsAdminSeesAll(t *testing.T) {
	_, router, admin := newTestRouter(t)
	user := invitedUser(t, router, admin, "plain")
	var me struct {
		CanUpload bool `json:"can_upload"`
	}
	json.Unmarshal(call(t, router, "GET", "/api/me", user, "", http.StatusOK), &me)
	if !me.CanUpload {
		t.Error("a plain user can't upload")
	}
	call(t, router, "POST", "/api/uploads/artists", user, `{"name":"X"}`, http.StatusCreated)
	var mine, theirs struct{ ID string }
	json.Unmarshal(call(t, router, "POST", "/api/uploads/releases", user, "", http.StatusCreated), &mine)
	json.Unmarshal(call(t, router, "POST", "/api/uploads/releases", admin, "", http.StatusCreated), &theirs)

	type list struct {
		Releases []struct{ ID, Owner string }
	}
	var l list
	json.Unmarshal(call(t, router, "GET", "/api/uploads", user, "", http.StatusOK), &l)
	if len(l.Releases) != 1 || l.Releases[0].ID != mine.ID || l.Releases[0].Owner != "" {
		t.Errorf("user's uploads = %+v", l.Releases)
	}
	json.Unmarshal(call(t, router, "GET", "/api/uploads", admin, "", http.StatusOK), &l)
	if len(l.Releases) != 2 || l.Releases[0].ID != theirs.ID || l.Releases[0].Owner != "" || l.Releases[1].Owner != "plain" {
		t.Errorf("admin's uploads = %+v", l.Releases)
	}
	var st struct{ Owner string }
	json.Unmarshal(call(t, router, "GET", "/api/uploads/releases/"+mine.ID, admin, "", http.StatusOK), &st)
	if st.Owner != "plain" {
		t.Errorf("editor owner = %q", st.Owner)
	}
	call(t, router, "GET", "/api/uploads/releases/"+theirs.ID, user, "", http.StatusNotFound)
}

func TestUploads_SaveAndPublish(t *testing.T) {
	db, router, admin, srv := newTestServer(t)
	srv.StorageDir = t.TempDir()
	listener := invitedUser(t, router, admin, "ears")
	id, tracks := newDraft(t, db, router, admin, 2)

	var artist struct{ ID, Name string }
	json.Unmarshal(call(t, router, "POST", "/api/uploads/artists", admin, `{"name":"  Nightvox  "}`, http.StatusCreated), &artist)
	if !isLocalID(artist.ID) || artist.Name != "Nightvox" {
		t.Fatalf("artist = %+v", artist)
	}

	call(t, router, "PUT", "/api/uploads/releases/"+id, admin,
		`{"title":"","tracks":[{"id":"`+tracks[0]+`","title":""},{"id":"`+tracks[1]+`","title":"B"}]}`, http.StatusOK)

	body := `{"title":"Big Miss","artists":["` + artist.ID + `","1"],"record_type":"ep","release_date":"2026-10-15",
		"tracks":[{"id":"` + tracks[1] + `","title":"Second first","explicit":true,"artists":["` + artist.ID + `","2"]},
		          {"id":"` + tracks[0] + `","title":"Then this"}],"published":true}`
	var missing struct{ Missing []string }
	json.Unmarshal(call(t, router, "PUT", "/api/uploads/releases/"+id, admin, strings.Replace(body, `"Big Miss"`, `""`, 1), http.StatusBadRequest), &missing)
	if !slices.Equal(missing.Missing, []string{"title"}) {
		t.Errorf("missing = %v", missing.Missing)
	}
	call(t, router, "GET", "/api/discover/albums/"+id, listener, "", http.StatusNotFound)

	var st releaseResp
	json.Unmarshal(call(t, router, "PUT", "/api/uploads/releases/"+id, admin, body, http.StatusOK), &st)
	placeholder := strings.TrimPrefix(st.CoverURL, "/media/")
	if st.Draft || !strings.HasPrefix(placeholder, "covers/custom/") {
		t.Fatalf("published without a cover: %+v", st)
	}
	if f, err := os.Open(filepath.Join(srv.StorageDir, placeholder)); err != nil {
		t.Fatalf("placeholder: %v", err)
	} else {
		cfg, format, err := image.DecodeConfig(f)
		f.Close()
		if err != nil || format != "jpeg" || cfg.Width != placeholderSide || cfg.Height != placeholderSide {
			t.Errorf("placeholder: %v %s %dx%d", err, format, cfg.Width, cfg.Height)
		}
	}
	rec := adminRequest(router, "PUT", "/api/uploads/releases/"+id+"/cover", admin, testJPEG(t), "image/jpeg")
	if rec.Code != http.StatusOK {
		t.Fatalf("cover: %d %s", rec.Code, rec.Body.String())
	}
	if _, err := os.Stat(filepath.Join(srv.StorageDir, placeholder)); !os.IsNotExist(err) {
		t.Errorf("placeholder left behind: %v", err)
	}
	json.Unmarshal(call(t, router, "PUT", "/api/uploads/releases/"+id, admin, body, http.StatusOK), &st)
	if st.Draft || st.Title != "Big Miss" || st.RecordType != "ep" || st.ReleaseDate != "2026-10-15" || !strings.HasPrefix(st.CoverURL, "/media/covers/custom/") {
		t.Errorf("state = %+v", st)
	}
	if len(st.Artists) != 2 || st.Artists[0].Name != "Nightvox" || st.Artists[1].Name != "Test Artist" {
		t.Errorf("artists = %+v", st.Artists)
	}
	if len(st.Tracks) != 2 || st.Tracks[0].ID != tracks[1] || !st.Tracks[0].Explicit || len(st.Tracks[0].Artists) != 2 ||
		st.Tracks[1].Artists != nil {
		t.Errorf("tracks = %+v", st.Tracks)
	}

	var page localAlbumPage
	getJSON(t, router, "/api/discover/albums/"+id, listener, false, &page)
	if page.Album.Title != "Big Miss" || page.Tracks[0].Contributors[1].Name != "Other Artist" || page.Tracks[1].ArtistID != artist.ID {
		t.Errorf("published page = %+v", page)
	}
	var mine struct {
		Releases []struct {
			ID    string
			Draft bool
		}
	}
	json.Unmarshal(call(t, router, "GET", "/api/uploads", admin, "", http.StatusOK), &mine)
	if len(mine.Releases) != 1 || mine.Releases[0].ID != id || mine.Releases[0].Draft {
		t.Errorf("uploads = %+v", mine.Releases)
	}

	call(t, router, "PUT", "/api/uploads/releases/"+id, admin, `{"title":"X","artists":["k999999"],"tracks":[]}`, http.StatusBadRequest)

	call(t, router, "PUT", "/api/uploads/releases/"+id, admin, strings.Replace(body, `"published":true`, `"published":false`, 1), http.StatusOK)
	call(t, router, "GET", "/api/discover/albums/"+id, listener, "", http.StatusNotFound)
}

func TestUploads_SongThatArrivedDuringASaveStaysLast(t *testing.T) {
	db, router, admin, srv := newTestServer(t)
	id, tracks := newDraft(t, db, router, admin, 2)
	path := "/api/uploads/releases/" + id
	var lib string
	if err := db.QueryRow(`SELECT id FROM albums WHERE deezer_id = $1`, id).Scan(&lib); err != nil {
		t.Fatal(err)
	}
	arrive := func(title string) string {
		t.Helper()
		added, _, err := srv.insertOwnTrack(releaseRow{id: id, libraryID: lib}, title, receivedAudio{key: "uploads/" + title + ".m4a", durationMs: 1000})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(`INSERT INTO track_overrides (deezer_id, explicit) VALUES ($1, true)`, added); err != nil {
			t.Fatal(err)
		}
		return added
	}
	type row struct {
		ID, Title string
		Explicit  bool
		Disc      int
	}
	save := func(want int, songs string) []row {
		t.Helper()
		var st struct{ Tracks []row }
		json.Unmarshal(call(t, router, "PUT", path, admin, `{"title":"Mix","tracks":[`+songs+`]}`, want), &st)
		return st.Tracks
	}
	song := func(id, title string, disc int) string {
		return fmt.Sprintf(`{"id":%q,"title":%q,"disc":%d}`, id, title, disc)
	}
	a, b := tracks[0], tracks[1]

	first := arrive("First")
	second := arrive("Second")
	want := []row{{b, "B", false, 1}, {a, "A", false, 2}, {first, "First", true, 2}, {second, "Second", true, 2}}
	if got := save(http.StatusOK, song(b, "B", 1)+","+song(a, "A", 2)); !slices.Equal(got, want) {
		t.Errorf("own songs only: %+v, want %+v", got, want)
	}
	var page struct{ Tracks []tracklistTrack }
	getJSON(t, router, "/api/discover/albums/"+id, admin, false, &page)
	if got, want := trackIDs(page.Tracks), b+" "+a+" "+first+" "+second+" "; got != want {
		t.Errorf("the page has %s, want %s", got, want)
	}

	third := arrive("Third")
	want = []row{{"12345", "Test Song", false, 1}, {second, "Second", false, 1}, {first, "First", false, 1}, {a, "A", false, 1}, {b, "B", false, 1}, {third, "Third", true, 1}}
	if got := save(http.StatusOK, `{"id":"12345","disc":1},`+song(second, "Second", 1)+","+song(first, "First", 1)+","+song(a, "A", 1)+","+song(b, "B", 1)); !slices.Equal(got, want) {
		t.Errorf("with a linked song: %+v, want %+v", got, want)
	}
	if got := mustIDs(db, `SELECT unnest(tracklist) FROM albums WHERE deezer_id = $1`, id); !slices.Equal(got, []string{"12345", second, first, a, b, third}) {
		t.Errorf("saved tracklist = %v", got)
	}

	call(t, router, "DELETE", "/api/uploads/tracks/"+third, admin, "", http.StatusNoContent)
	save(http.StatusBadRequest, song(a, "A", 1)+","+song(third, "Third", 1))
	fourth := arrive("Fourth")
	var late *httptest.ResponseRecorder
	whileAlbumIsLocked(t, db, id, func() {
		late = adminRequest(router, "PUT", path, admin, []byte(`{"title":"Mix","tracks":[`+song(fourth, "Fourth", 1)+`]}`), "application/json")
	}, func(tx *sql.Tx) {
		if _, err := tx.Exec(`DELETE FROM tracks WHERE deezer_id = $1`, fourth); err != nil {
			t.Fatal(err)
		}
	})
	if late.Code != http.StatusConflict {
		t.Errorf("a song deleted while the save was waiting: %d %s", late.Code, late.Body.String())
	}
	if got := save(http.StatusOK, ""); len(got) != 4 {
		t.Errorf("an empty list from a page that knew no songs: %+v", got)
	}
}

func TestUploads_Version(t *testing.T) {
	db, router, admin, srv := newTestServer(t)
	srv.StorageDir = t.TempDir()
	listener := invitedUser(t, router, admin, "ears")
	id, tracks := newDraft(t, db, router, admin, 1)
	if rec := adminRequest(router, "PUT", "/api/uploads/releases/"+id+"/cover", admin, testJPEG(t), "image/jpeg"); rec.Code != http.StatusOK {
		t.Fatalf("cover: %d %s", rec.Code, rec.Body.String())
	}
	body := func(version string) string {
		return `{"title":"Deluxe","artists":["1"],"record_type":"album","release_date":"2026-10-20",
			"tracks":[{"id":"` + tracks[0] + `","title":"Bonus"}],"version_of":` + version + `,"published":true}`
	}
	call(t, router, "PUT", "/api/uploads/releases/"+id, admin, body(`"`+id+`"`), http.StatusBadRequest)

	var st struct {
		VersionOf *struct{ ID, Title string } `json:"version_of"`
	}
	json.Unmarshal(call(t, router, "PUT", "/api/uploads/releases/"+id, admin, body(`"9"`), http.StatusOK), &st)
	if st.VersionOf == nil || st.VersionOf.ID != "9" || st.VersionOf.Title != "Test Album" {
		t.Errorf("version_of = %+v", st.VersionOf)
	}

	var page struct {
		Album struct {
			VersionOf string `json:"version_of"`
		}
		Versions []pageAlbum
	}
	getJSON(t, router, "/api/discover/albums/"+id, listener, false, &page)
	if page.Album.VersionOf != "9" || !slices.Equal(albumIDs(page.Versions), []string{"9"}) {
		t.Errorf("release page = %+v", page)
	}
	getJSON(t, router, "/api/discover/albums/9", listener, false, &page)
	if !slices.Equal(albumIDs(page.Versions), []string{id}) {
		t.Errorf("main release versions = %+v", page.Versions)
	}
	for _, c := range []struct {
		tracks string
		want   bool
	}{
		{`{"id":"` + tracks[0] + `","title":"Bonus"}`, false},
		{`{"id":"` + tracks[0] + `","title":"Bonus","explicit":true}`, true},
		{`{"id":"` + tracks[0] + `","title":"Bonus"},{"id":"888"}`, true},
	} {
		call(t, router, "PUT", "/api/uploads/releases/"+id, admin, `{"title":"Deluxe","artists":["1"],"record_type":"album",
			"release_date":"2026-10-20","tracks":[`+c.tracks+`],"version_of":"9","published":true}`, http.StatusOK)
		var p struct {
			Versions []struct{ Explicit bool }
		}
		getJSON(t, router, "/api/discover/albums/9", listener, false, &p)
		if len(p.Versions) != 1 || p.Versions[0].Explicit != c.want {
			t.Errorf("tracks %s: versions = %+v, want explicit %v", c.tracks, p.Versions, c.want)
		}
	}
	var disco struct{ Albums []pageAlbum }
	getJSON(t, router, "/api/discover/artists/1/albums", listener, false, &disco)
	if slices.Contains(albumIDs(disco.Albums), id) {
		t.Errorf("a version must leave the discography: %v", albumIDs(disco.Albums))
	}

	call(t, router, "PUT", "/api/uploads/releases/"+id, admin, body(`""`), http.StatusOK)
	var n int
	db.QueryRow(`SELECT count(*) FROM albums WHERE deezer_id = $1 AND version_of IS NULL`, id).Scan(&n)
	if n != 1 {
		t.Error("the version link must be cleared")
	}
}

func TestUploads_VersionOfWithdrawnRelease(t *testing.T) {
	db, router, admin, srv := newTestServer(t)
	srv.StorageDir = t.TempDir()
	linker := invitedUser(t, router, admin, "linker")
	invitedUser(t, router, admin, "author")
	var author string
	if err := db.QueryRow(`SELECT id FROM users WHERE username = 'author'`).Scan(&author); err != nil {
		t.Fatal(err)
	}
	orig := seedOwnRelease(t, db, author, false)
	id, tracks := newDraft(t, db, router, linker, 1)

	var st struct {
		VersionOf *struct{ ID, Title string } `json:"version_of"`
	}
	json.Unmarshal(call(t, router, "PUT", "/api/uploads/releases/"+id, linker, `{"title":"Deluxe","artists":["1"],"record_type":"album",
		"release_date":"2026-10-20","tracks":[{"id":"`+tracks[0]+`","title":"Bonus"}],"version_of":"`+orig.album+`","published":false}`, http.StatusOK), &st)
	if st.VersionOf == nil || st.VersionOf.Title != "Own EP" {
		t.Fatalf("version_of a published release = %+v", st.VersionOf)
	}

	if _, err := db.Exec(`UPDATE albums SET draft = true, title = 'Unreleased' WHERE deezer_id = $1`, orig.album); err != nil {
		t.Fatal(err)
	}
	raw := call(t, router, "GET", "/api/uploads/releases/"+id, linker, "", http.StatusOK)
	json.Unmarshal(raw, &st)
	if st.VersionOf == nil || st.VersionOf.ID != orig.album || st.VersionOf.Title != orig.album {
		t.Errorf("version_of a withdrawn release = %+v, want only its ID", st.VersionOf)
	}
	if strings.Contains(string(raw), "Unreleased") || strings.Contains(string(raw), "00112233445566778899aabbccddeeff") {
		t.Errorf("the editor shows someone else's draft: %s", raw)
	}
}

func TestUploads_VersionIsListedWhenItsMainReleaseIsNot(t *testing.T) {
	db, router, admin, srv := newTestServer(t)
	srv.StorageDir = t.TempDir()
	listener := invitedUser(t, router, admin, "ears-version")
	call(t, router, "PUT", "/api/me/artists/1", listener, "", http.StatusNoContent)
	save := func(id, track, title, versionOf string, published bool) {
		t.Helper()
		call(t, router, "PUT", "/api/uploads/releases/"+id, admin, fmt.Sprintf(`{"title":%q,"artists":["1"],"record_type":"album","release_date":%q,
			"tracks":[{"id":%q,"title":"Song"}],"version_of":%q,"published":%t}`, title, daysAgo(3), track, versionOf, published), http.StatusOK)
	}
	main, mainTracks := newDraft(t, db, router, admin, 1)
	deluxe, deluxeTracks := newDraft(t, db, router, admin, 1)
	save(main, mainTracks[0], "Night", "", true)
	save(deluxe, deluxeTracks[0], "Night Deluxe", main, true)

	expect := func(when, listed string) {
		t.Helper()
		for _, path := range []string{"/api/discover/artists/1", "/api/discover/artists/1/albums", "/api/me/releases", "/api/search?q=night"} {
			var page struct{ Albums []pageAlbum }
			getJSON(t, router, path, listener, false, &page)
			own := slices.DeleteFunc(albumIDs(page.Albums), validDeezerID)
			if !slices.Equal(own, []string{listed}) {
				t.Errorf("%s: %s lists %v, want %s", when, path, own, listed)
			}
		}
	}
	expect("both published", main)
	save(main, mainTracks[0], "Night", "", false)
	expect("main release withdrawn", deluxe)
	save(main, mainTracks[0], "Night", "", true)
	expect("main release published again", main)
	call(t, router, "DELETE", "/api/uploads/releases/"+main, admin, "", http.StatusNoContent)
	expect("main release deleted", deluxe)
	var links int
	db.QueryRow(`SELECT count(*) FROM albums WHERE version_of IS NOT NULL`).Scan(&links)
	if links != 0 {
		t.Error("the version still points to the deleted release")
	}
}

func TestMigration_VersionsOfDeletedReleases(t *testing.T) {
	db, _, _, _ := newTestServer(t)
	kept, orphan, catalog := seedOwnRelease(t, db, "", false), seedOwnRelease(t, db, "", false), seedOwnRelease(t, db, "", false)
	main := seedOwnRelease(t, db, "", true)
	for album, versionOf := range map[string]string{kept.album: main.album, orphan.album: "k999999", catalog.album: "9"} {
		if _, err := db.Exec(`UPDATE albums SET version_of = $2 WHERE deezer_id = $1`, album, versionOf); err != nil {
			t.Fatal(err)
		}
	}
	migration, err := os.ReadFile("../../migrations/0061_versions_of_deleted_releases.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(string(migration)); err != nil {
		t.Fatal(err)
	}
	linked := mustIDs(db, `SELECT deezer_id FROM albums WHERE version_of IS NOT NULL`)
	if want := []string{kept.album, catalog.album}; !sameSet(linked, want) {
		t.Errorf("still versions: %v, want %v", linked, want)
	}
}

func TestUploads_OtherTracks(t *testing.T) {
	db, router, admin, srv := newTestServer(t)
	srv.StorageDir = t.TempDir()
	listener := invitedUser(t, router, admin, "ears")
	id, tracks := newDraft(t, db, router, admin, 1)
	if rec := adminRequest(router, "PUT", "/api/uploads/releases/"+id+"/cover", admin, testJPEG(t), "image/jpeg"); rec.Code != http.StatusOK {
		t.Fatalf("cover: %d %s", rec.Code, rec.Body.String())
	}
	body := func(trackList string) string {
		return `{"title":"Deluxe","artists":["1"],"record_type":"album","release_date":"2026-10-20",
			"tracks":[` + trackList + `],"published":true}`
	}
	own := `{"id":"` + tracks[0] + `","title":"Bonus"}`
	call(t, router, "PUT", "/api/uploads/releases/"+id, admin, body(own+`,`+own), http.StatusBadRequest)
	call(t, router, "PUT", "/api/uploads/releases/"+id, admin, body(own+`,{"id":"k999999"}`), http.StatusBadRequest)

	var st struct {
		Tracks []struct {
			ID    string `json:"id"`
			Title string `json:"title"`
			Other bool   `json:"other"`
		} `json:"tracks"`
	}
	json.Unmarshal(call(t, router, "PUT", "/api/uploads/releases/"+id, admin, body(`{"id":"12345","title":"Renamed"},`+own), http.StatusOK), &st)
	if len(st.Tracks) != 2 || st.Tracks[0].ID != "12345" || !st.Tracks[0].Other || st.Tracks[0].Title != "Test Song" || st.Tracks[1].Other {
		t.Errorf("tracks = %+v", st.Tracks)
	}
	var n int
	db.QueryRow(`SELECT count(*) FROM tracks WHERE deezer_id = '12345' AND title = 'Renamed'`).Scan(&n)
	if n != 0 {
		t.Error("an added track must not be renamed by the release")
	}

	var page struct {
		Album struct {
			NbTracks int `json:"nb_tracks"`
		}
		Tracks []tracklistTrack
	}
	getJSON(t, router, "/api/discover/albums/"+id, listener, false, &page)
	if trackIDs(page.Tracks) != "12345 "+tracks[0]+" " || page.Tracks[0].Album != "Deluxe" || page.Tracks[0].TrackNo != 1 || page.Tracks[1].TrackNo != 2 {
		t.Errorf("release tracks = %+v", page.Tracks)
	}
	if page.Album.NbTracks != 2 {
		t.Errorf("nb_tracks = %d", page.Album.NbTracks)
	}
	var mine struct {
		Releases []struct {
			NbTracks    int `json:"nb_tracks"`
			DurationSec int `json:"duration_sec"`
		}
	}
	json.Unmarshal(call(t, router, "GET", "/api/uploads", admin, "", http.StatusOK), &mine)
	if len(mine.Releases) != 1 || mine.Releases[0].NbTracks != 2 || mine.Releases[0].DurationSec != 201 {
		t.Errorf("card = %+v", mine.Releases)
	}

	call(t, router, "PUT", "/api/uploads/releases/"+id, admin, body(own), http.StatusOK)
	db.QueryRow(`SELECT count(*) FROM albums WHERE deezer_id = $1 AND tracklist IS NULL`, id).Scan(&n)
	if n != 1 {
		t.Error("the tracklist must be cleared")
	}

	call(t, router, "DELETE", "/api/uploads/tracks/"+tracks[0], admin, "", http.StatusConflict)
	call(t, router, "PUT", "/api/uploads/releases/"+id, admin, body(`{"id":"12345"},`+own), http.StatusOK)
	call(t, router, "DELETE", "/api/uploads/tracks/"+tracks[0], admin, "", http.StatusNoContent)
	getJSON(t, router, "/api/discover/albums/"+id, listener, false, &page)
	if trackIDs(page.Tracks) != "12345 " {
		t.Errorf("after deleting the own track: %+v", page.Tracks)
	}
}

func TestUploads_LinkedSongThatFailedToLoadStays(t *testing.T) {
	db, router, admin, _ := newTestServer(t)
	listener := invitedUser(t, router, admin, "ears-unloaded")
	id, tracks := newDraft(t, db, router, admin, 1)
	path := "/api/uploads/releases/" + id
	own := `{"id":"` + tracks[0] + `","title":"Own","disc":2}`
	call(t, router, "PUT", path, admin, `{"title":"Mix","tracks":[{"id":"12345","disc":1},`+own+`]}`, http.StatusOK)
	if _, err := db.Exec(`UPDATE albums SET tracklist = '{12345,404,999999,`+tracks[0]+`}', tracklist_discs = '{1,1,2,2}', draft = false WHERE deezer_id = $1`, id); err != nil {
		t.Fatal(err)
	}

	type row struct {
		ID, Title string
		Other     bool
		Disc      int
	}
	var st struct{ Tracks []row }
	json.Unmarshal(call(t, router, "GET", path, admin, "", http.StatusOK), &st)
	want := []row{{"12345", "Test Song", true, 1}, {"404", "404", true, 1}, {"999999", "999999", true, 2}, {tracks[0], "Own", false, 2}}
	if !slices.Equal(st.Tracks, want) {
		t.Fatalf("editor = %+v, want %+v", st.Tracks, want)
	}
	var page struct{ Tracks []tracklistTrack }
	getJSON(t, router, "/api/discover/albums/"+id, listener, false, &page)
	if got, want := trackIDs(page.Tracks), "12345 "+tracks[0]+" "; got != want {
		t.Errorf("a listener sees %s, want %s", got, want)
	}

	json.Unmarshal(call(t, router, "PUT", path, admin, `{"title":"Renamed","tracks":[{"id":"404","disc":1},{"id":"12345","disc":1},{"id":"999999","disc":2},`+own+`]}`, http.StatusOK), &st)
	want[0], want[1] = want[1], want[0]
	if !slices.Equal(st.Tracks, want) {
		t.Errorf("after a save = %+v, want %+v", st.Tracks, want)
	}
	if got := mustIDs(db, `SELECT unnest(tracklist) FROM albums WHERE deezer_id = $1`, id); !slices.Equal(got, []string{"404", "12345", "999999", tracks[0]}) {
		t.Errorf("saved tracklist = %v", got)
	}
	call(t, router, "PUT", path, admin, `{"title":"Renamed","tracks":[{"id":"999998","disc":1},`+own+`]}`, http.StatusBadRequest)
}

func TestUploads_Discs(t *testing.T) {
	db, router, admin, srv := newTestServer(t)
	id, tracks := newDraft(t, db, router, admin, 3)
	tr := func(id string, disc int) string {
		return `{"id":"` + id + `","title":"T` + id + `","disc":` + strconv.Itoa(disc) + `}`
	}
	save := func(want int, list ...string) {
		t.Helper()
		call(t, router, "PUT", "/api/uploads/releases/"+id, admin, `{"title":"Deluxe","tracks":[`+strings.Join(list, ",")+`]}`, want)
	}
	page := func() string {
		t.Helper()
		var p struct{ Tracks []tracklistTrack }
		getJSON(t, router, "/api/discover/albums/"+id, admin, false, &p)
		out := ""
		for _, x := range p.Tracks {
			out += fmt.Sprintf("%s:%d.%d ", x.ID, x.DiscNo, x.TrackNo)
		}
		return out
	}
	a, b, c := tracks[0], tracks[1], tracks[2]

	save(http.StatusBadRequest, tr(a, 2), tr(b, 1), tr(c, 1))
	save(http.StatusBadRequest, tr(a, 1), tr(b, 1), tr(c, 100))
	save(http.StatusOK, tr(a, 1), tr(b, 2), tr(c, 2))
	if got, want := page(), a+":1.1 "+b+":2.1 "+c+":2.2 "; got != want {
		t.Errorf("own discs = %q, want %q", got, want)
	}

	save(http.StatusOK, `{"id":"12345","disc":1}`, tr(a, 1), tr(b, 2), tr(c, 2))
	if got, want := page(), "12345:1.1 "+a+":1.2 "+b+":2.1 "+c+":2.2 "; got != want {
		t.Errorf("discs with an added track = %q, want %q", got, want)
	}

	var lib string
	db.QueryRow(`SELECT id FROM albums WHERE deezer_id = $1`, id).Scan(&lib)
	added, disc, err := srv.insertOwnTrack(releaseRow{id: id, libraryID: lib}, "New", receivedAudio{key: "uploads/new.m4a", durationMs: 1000})
	if err != nil || disc != 2 {
		t.Fatalf("insert: disc %d, %v", disc, err)
	}
	if got, want := page(), "12345:1.1 "+a+":1.2 "+b+":2.1 "+c+":2.2 "+added+":2.3 "; got != want {
		t.Errorf("after an upload = %q, want %q", got, want)
	}

	call(t, router, "DELETE", "/api/uploads/tracks/"+a, admin, "", http.StatusNoContent)
	if got, want := page(), "12345:1.1 "+b+":2.1 "+c+":2.2 "+added+":2.3 "; got != want {
		t.Errorf("after deleting a track = %q, want %q", got, want)
	}
}

func TestUploads_Permissions(t *testing.T) {
	db, router, admin := newTestRouter(t)
	author := invitedUser(t, router, admin, "author5")
	stranger := invitedUser(t, router, admin, "stranger5")
	rel := seedOwnRelease(t, db, userIDOf(t, router, author), true)
	save := `{"title":"T","tracks":[{"id":"` + rel.tracks[0] + `","title":"a"},{"id":"` + rel.tracks[1] + `","title":"b"}]}`

	call(t, router, "GET", "/api/uploads/releases/"+rel.album, stranger, "", http.StatusNotFound)
	call(t, router, "PUT", "/api/uploads/releases/"+rel.album, stranger, save, http.StatusNotFound)
	call(t, router, "PUT", "/api/uploads/releases/"+rel.album, author, save, http.StatusOK)
	call(t, router, "PUT", "/api/uploads/releases/"+rel.album, admin, save, http.StatusOK)

	db.Exec(`UPDATE albums SET draft = false WHERE deezer_id = $1`, rel.album)
	call(t, router, "PUT", "/api/uploads/releases/"+rel.album, stranger, save, http.StatusForbidden)
	call(t, router, "DELETE", "/api/uploads/releases/"+rel.album, stranger, "", http.StatusForbidden)
	call(t, router, "PUT", "/api/uploads/releases/"+rel.album+"/cover", stranger, "", http.StatusForbidden)

	var artistID, deezerArtistID string
	db.QueryRow(`SELECT id FROM artists WHERE deezer_id = $1`, rel.artist).Scan(&artistID)
	db.QueryRow(`SELECT id FROM artists WHERE deezer_id = '1'`).Scan(&deezerArtistID)
	call(t, router, "PUT", "/api/artists/"+artistID, stranger, `{"name":"Hacked"}`, http.StatusForbidden)
	call(t, router, "PUT", "/api/artists/"+artistID, author, `{"name":"Renamed"}`, http.StatusOK)
	call(t, router, "PUT", "/api/artists/"+deezerArtistID, author, `{"name":"Nope"}`, http.StatusForbidden)
	call(t, router, "PUT", "/api/artists/"+deezerArtistID, admin, `{"name":"Test Artist"}`, http.StatusOK)
	var page struct{ Artist struct{ Name string } }
	getJSON(t, router, "/api/discover/artists/"+rel.artist, stranger, false, &page)
	if page.Artist.Name != "Renamed" {
		t.Errorf("artist name = %q", page.Artist.Name)
	}
}

func TestUploads_CoverAndDelete(t *testing.T) {
	db, router, admin, srv := newTestServer(t)
	srv.StorageDir = t.TempDir()
	fan := invitedUser(t, router, admin, "fan6")
	rel := seedOwnRelease(t, db, userIDOf(t, router, admin), false)
	db.Exec(`UPDATE albums SET cover_key = NULL, cover_custom = false WHERE deezer_id = $1`, rel.album)
	for _, id := range rel.tracks {
		os.MkdirAll(filepath.Join(srv.StorageDir, "uploads"), 0o755)
		os.WriteFile(filepath.Join(srv.StorageDir, "uploads", id+".m4a"), []byte("audio"), 0o644)
	}

	call(t, router, "PUT", "/api/me/liked/"+rel.tracks[0], fan, "", http.StatusNoContent)
	call(t, router, "PUT", "/api/me/albums/"+rel.album, fan, "", http.StatusNoContent)
	var p struct{ ID string }
	json.Unmarshal(call(t, router, "POST", "/api/playlists", fan, `{"title":"Mine"}`, http.StatusCreated), &p)
	call(t, router, "POST", "/api/playlists/"+p.ID+"/tracks", fan, `{"deezer_ids":["`+rel.tracks[1]+`","12345"]}`, http.StatusOK)
	call(t, router, "POST", "/api/me/plays", fan, `{"deezer_id":"`+rel.tracks[0]+`"}`, http.StatusOK)
	db.Exec(`INSERT INTO lyrics (deezer_id, source, sync, body) VALUES ($1, 'upload', 'none', '{}')`, rel.tracks[0])

	for range 2 {
		rec := adminRequest(router, "PUT", "/api/uploads/releases/"+rel.album+"/cover", admin, testJPEG(t), "image/jpeg")
		if rec.Code != http.StatusOK {
			t.Fatalf("cover: %d %s", rec.Code, rec.Body.String())
		}
	}
	var cover string
	db.QueryRow(`SELECT cover_key FROM albums WHERE deezer_id = $1`, rel.album).Scan(&cover)
	for _, q := range []string{
		`SELECT meta->>'cover_url' FROM liked_tracks WHERE deezer_id = $1`,
		`SELECT meta->>'cover_url' FROM saved_albums WHERE deezer_id = $1`,
	} {
		var got string
		arg := rel.tracks[0]
		if strings.Contains(q, "saved_albums") {
			arg = rel.album
		}
		db.QueryRow(q, arg).Scan(&got)
		if got != "/media/"+cover {
			t.Errorf("%s: %q, want /media/%s", q, got, cover)
		}
	}
	if files, _ := filepath.Glob(filepath.Join(srv.StorageDir, "covers", "custom", "*.jpg")); len(files) != 1 {
		t.Errorf("cover files: %v (the replaced one should be gone)", files)
	}

	call(t, router, "DELETE", "/api/uploads/releases/"+rel.album, admin, "", http.StatusNoContent)
	for _, q := range []string{
		`SELECT count(*) FROM liked_tracks`, `SELECT count(*) FROM saved_albums`, `SELECT count(*) FROM plays`,
		`SELECT count(*) FROM track_overrides WHERE deezer_id LIKE 'k%'`, `SELECT count(*) FROM tracks WHERE deezer_id LIKE 'k%'`,
		`SELECT count(*) FROM albums WHERE deezer_id LIKE 'k%'`,
	} {
		var n int
		db.QueryRow(q).Scan(&n)
		if n != 0 {
			t.Errorf("%s = %d after delete", q, n)
		}
	}
	var left int
	db.QueryRow(`SELECT count(*) FROM lyrics WHERE deezer_id = $1`, rel.tracks[0]).Scan(&left)
	if left != 0 {
		t.Error("lyrics left after delete")
	}
	db.QueryRow(`SELECT count(*) FROM playlist_items WHERE playlist_id = $1`, p.ID).Scan(&left)
	if left != 1 {
		t.Errorf("playlist items left = %d, want only the Deezer song", left)
	}
	if files, _ := filepath.Glob(filepath.Join(srv.StorageDir, "uploads", "*")); len(files) != 0 {
		t.Errorf("audio left: %v", files)
	}
	if files, _ := filepath.Glob(filepath.Join(srv.StorageDir, "covers", "custom", "*.jpg")); len(files) != 0 {
		t.Errorf("cover left: %v", files)
	}
	call(t, router, "GET", "/api/discover/albums/"+rel.album, fan, "", http.StatusNotFound)
}

func TestUploads_DeleteKeepsPlaysOfBorrowedSongs(t *testing.T) {
	db, router, admin, srv := newTestServer(t)
	srv.StorageDir = t.TempDir()
	fan := invitedUser(t, router, admin, "fan-borrowed")
	other := seedOwnRelease(t, db, "", false)
	id, tracks := newDraft(t, db, router, admin, 1)
	call(t, router, "PUT", "/api/uploads/releases/"+id, admin, `{"title":"Mixtape","artists":["1"],"record_type":"album","release_date":"2026-10-20",
		"tracks":[{"id":"`+tracks[0]+`","title":"Own"},{"id":"12345"},{"id":"`+other.tracks[0]+`"}],"published":true}`, http.StatusOK)
	for _, song := range []string{tracks[0], "12345", other.tracks[0]} {
		call(t, router, "POST", "/api/me/plays", fan, `{"deezer_id":"`+song+`","context":{"kind":"album","id":"`+id+`"}}`, http.StatusOK)
	}
	if _, err := db.Exec(`INSERT INTO plays (user_id, deezer_id, meta, context_kind, context_id)
		SELECT user_id, song, meta || jsonb_build_object('id', song, 'title', 'Gone from Deezer'), context_kind, context_id
		  FROM plays, unnest(ARRAY['404', '405']) song WHERE deezer_id = '12345' ORDER BY song`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO ingest_jobs (source_ref, title, artist_name, album_artist_name, album_title, album_deezer_id, cover_url, duration_ms, status)
		VALUES ('deezer:405', 'Gone from Deezer', 'A', 'A', 'Its Own Album', '63', 'http://example.com/63.jpg', 1000, 'done')`); err != nil {
		t.Fatal(err)
	}
	type play struct{ song, context, albumID, album, cover, title string }
	plays := func() []play {
		t.Helper()
		rows, err := db.Query(`SELECT deezer_id, context_kind || ':' || context_id, meta->>'album_id', meta->>'album', meta->>'cover_url', meta->>'title'
			FROM plays ORDER BY id`)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var out []play
		for rows.Next() {
			var p play
			if err := rows.Scan(&p.song, &p.context, &p.albumID, &p.album, &p.cover, &p.title); err != nil {
				t.Fatal(err)
			}
			out = append(out, p)
		}
		return out
	}
	for _, p := range plays() {
		if p.context != "album:"+id || p.album != "Mixtape" {
			t.Fatalf("control: recorded as %+v", p)
		}
	}

	call(t, router, "DELETE", "/api/uploads/releases/"+id, admin, "", http.StatusNoContent)
	want := []play{
		{"12345", "album:9", "9", "Test Album", "http://example.com/cover.jpg", "Test Song"},
		{other.tracks[0], "album:" + other.album, other.album, "Own EP", "/media/covers/custom/00112233445566778899aabbccddeeff.jpg", "First"},
		{"404", "album:", "", "", "", "Gone from Deezer"},
		{"405", "album:63", "63", "Its Own Album", "http://example.com/63.jpg", "Gone from Deezer"},
	}
	if got := plays(); !slices.Equal(got, want) {
		t.Errorf("plays after the delete:\n%+v\nwant\n%+v", got, want)
	}
	var recent struct {
		Items []struct{ Album *struct{ ID, Title string } }
	}
	json.Unmarshal(call(t, router, "GET", "/api/me/recent", fan, "", http.StatusOK), &recent)
	titles := map[string]bool{}
	for _, item := range recent.Items {
		titles[item.Album.Title] = true
	}
	if len(titles) != 3 || !titles["Own EP"] || !titles["Test Album"] || !titles["Its Own Album"] {
		t.Errorf("recently played = %v", titles)
	}
}

func TestUploads_DeleteCover(t *testing.T) {
	db, router, admin, srv := newTestServer(t)
	srv.StorageDir = t.TempDir()
	fan := invitedUser(t, router, admin, "fan10")
	rel := seedOwnRelease(t, db, userIDOf(t, router, admin), false)
	covers := func() []string {
		files, _ := filepath.Glob(filepath.Join(srv.StorageDir, "covers", "custom", "*.jpg"))
		return files
	}
	if rec := adminRequest(router, "PUT", "/api/uploads/releases/"+rel.album+"/cover", admin, testJPEG(t), "image/jpeg"); rec.Code != http.StatusOK {
		t.Fatalf("cover: %d %s", rec.Code, rec.Body.String())
	}
	uploaded := covers()

	call(t, router, "DELETE", "/api/uploads/releases/"+rel.album+"/cover", fan, "", http.StatusForbidden)
	var res struct {
		CoverURL string `json:"cover_url"`
	}
	json.Unmarshal(call(t, router, "DELETE", "/api/uploads/releases/"+rel.album+"/cover", admin, "", http.StatusOK), &res)
	files := covers()
	if !strings.HasPrefix(res.CoverURL, "/media/covers/custom/") || len(files) != 1 || slices.Equal(files, uploaded) {
		t.Errorf("published: cover %q, files %v (uploaded %v)", res.CoverURL, files, uploaded)
	}

	db.Exec(`UPDATE albums SET draft = true WHERE deezer_id = $1`, rel.album)
	json.Unmarshal(call(t, router, "DELETE", "/api/uploads/releases/"+rel.album+"/cover", admin, "", http.StatusOK), &res)
	var key sql.NullString
	db.QueryRow(`SELECT cover_key FROM albums WHERE deezer_id = $1`, rel.album).Scan(&key)
	if res.CoverURL != "" || key.Valid || len(covers()) != 0 {
		t.Errorf("draft: cover %q, key %v, files %v", res.CoverURL, key, covers())
	}
}

func TestTitleFromFilename(t *testing.T) {
	for in, want := range map[string]string{
		"01 - Big Miss.flac":         "Big Miss",
		"07. Zombie.mp3":             "Zombie",
		"3_my_song.wav":              "my song",
		`C:\music\12 Track Name.m4a`: "Track Name",
		"2024.flac":                  "2024",
		"Song.v2.final.flac":         "Song.v2.final",
		".flac":                      "Track",
	} {
		if got := titleFromFilename(in); got != want {
			t.Errorf("titleFromFilename(%q) = %q, want %q", in, got, want)
		}
	}
}

func uploadAudio(router http.Handler, token, path string, body []byte) *httptest.ResponseRecorder {
	return adminRequest(router, http.MethodPost, path, token, body, "audio/wav")
}

func TestUploads_Audio(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
	db, router, admin, srv := newTestServer(t)
	srv.StorageDir = t.TempDir()
	freeSpace = func(string) (uint64, error) { return 50 << 30, nil }
	t.Cleanup(func() { freeSpace = statFree })
	fan := invitedUser(t, router, admin, "fan7")
	id, _ := newDraft(t, db, router, admin, 0)

	rec := uploadAudio(router, admin, "/api/uploads/releases/"+id+"/audio?name=02%20-%20Tone.wav", wavTone())
	if rec.Code != http.StatusCreated {
		t.Fatalf("upload: %d %s", rec.Code, rec.Body.String())
	}
	var added struct {
		Track struct {
			ID         string `json:"id"`
			Title      string `json:"title"`
			DurationMs int    `json:"duration_ms"`
		}
	}
	json.Unmarshal(rec.Body.Bytes(), &added)
	if !isLocalID(added.Track.ID) || added.Track.Title != "Tone" || added.Track.DurationMs < 900 || added.Track.DurationMs > 1100 {
		t.Errorf("track = %+v", added.Track)
	}
	var key string
	db.QueryRow(`SELECT storage_key FROM tracks WHERE deezer_id = $1`, added.Track.ID).Scan(&key)
	if !strings.HasPrefix(key, "uploads/") {
		t.Errorf("storage key %q", key)
	}
	if _, err := os.Stat(filepath.Join(srv.StorageDir, key)); err != nil {
		t.Error(err)
	}
	if tmp, _ := filepath.Glob(filepath.Join(srv.StorageDir, ".upload-*")); len(tmp) != 0 {
		t.Errorf("temp files left: %v", tmp)
	}

	rec = uploadAudio(router, admin, "/api/uploads/releases/"+id+"/audio?name=x.flac", []byte("#EXTM3U\n#EXTINF:1,\nhttp://example.com/a.flac\n"))
	if rec.Code != http.StatusBadRequest {
		t.Errorf("playlist upload: %d %s", rec.Code, rec.Body.String())
	}
	tagged := filepath.Join(t.TempDir(), "tagged.flac")
	pic := filepath.Join(t.TempDir(), "pic.png")
	for _, args := range [][]string{
		{"-f", "lavfi", "-i", "color=c=blue:s=120x120:d=1", "-frames:v", "1", pic},
		{"-f", "lavfi", "-i", "sine=d=1", "-i", pic, "-map", "0:a", "-map", "1:v", "-c:v", "png", "-disposition:v", "attached_pic",
			"-metadata", "title=Tagged Song", "-metadata", "album=Tagged EP", "-metadata", "artist=Nightvox", tagged},
	} {
		if out, err := exec.Command("ffmpeg", append([]string{"-v", "error", "-y"}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("ffmpeg: %v %s", err, out)
		}
	}
	flac, _ := os.ReadFile(tagged)
	rec = uploadAudio(router, admin, "/api/uploads/releases/"+id+"/audio?name=whatever.flac", flac)
	var withTags struct {
		Track    struct{ ID, Title string }
		Tags     struct{ Album, Artist string }
		CoverURL string `json:"cover_url"`
	}
	json.Unmarshal(rec.Body.Bytes(), &withTags)
	if rec.Code != http.StatusCreated || withTags.Track.Title != "Tagged Song" || withTags.Tags.Album != "Tagged EP" ||
		withTags.Tags.Artist != "Nightvox" || !strings.HasPrefix(withTags.CoverURL, "/media/covers/custom/") {
		t.Errorf("tagged upload: %d %s", rec.Code, rec.Body.String())
	}
	var st releaseResp
	getJSON(t, router, "/api/uploads/releases/"+id, admin, false, &st)
	if len(st.Tracks) != 2 || st.Tracks[1].ID != withTags.Track.ID || st.CoverURL != withTags.CoverURL {
		t.Errorf("release = %+v", st)
	}

	db.Exec(`UPDATE albums SET draft = false WHERE deezer_id = $1`, id)
	if rec := uploadAudio(router, fan, "/api/uploads/releases/"+id+"/audio?name=a.wav", wavTone()); rec.Code != http.StatusForbidden {
		t.Errorf("stranger upload: %d", rec.Code)
	}
	call(t, router, "DELETE", "/api/uploads/tracks/"+added.Track.ID, fan, "", http.StatusForbidden)
	call(t, router, "DELETE", "/api/uploads/tracks/"+added.Track.ID, admin, "", http.StatusNoContent)
	call(t, router, "DELETE", "/api/uploads/tracks/"+withTags.Track.ID, admin, "", http.StatusConflict)
	if _, err := os.Stat(filepath.Join(srv.StorageDir, key)); !os.IsNotExist(err) {
		t.Error("deleted track's file is still there")
	}

	call(t, router, "PUT", "/api/me/liked/"+withTags.Track.ID, fan, "", http.StatusNoContent)
	if rec := adminRequest(router, "PUT", "/api/uploads/tracks/"+withTags.Track.ID+"/audio", admin, wavTone(), "audio/wav"); rec.Code != http.StatusOK {
		t.Fatalf("replace: %d %s", rec.Code, rec.Body.String())
	}
	var liked int
	db.QueryRow(`SELECT (meta->>'duration_ms')::int FROM liked_tracks WHERE deezer_id = $1`, withTags.Track.ID).Scan(&liked)
	if liked < 900 || liked > 1100 {
		t.Errorf("liked snapshot duration = %d", liked)
	}

	freeSpace = func(string) (uint64, error) { return 100 << 20, nil }
	if rec := uploadAudio(router, admin, "/api/uploads/releases/"+id+"/audio?name=a.wav", wavTone()); rec.Code != http.StatusInsufficientStorage {
		t.Errorf("low disk: %d", rec.Code)
	}
}

func TestSweepUploads(t *testing.T) {
	db, _, _, srv := newTestServer(t)
	srv.StorageDir = t.TempDir()
	rel := seedOwnRelease(t, db, "", false)
	up := filepath.Join(srv.StorageDir, "uploads")
	os.MkdirAll(up, 0o755)
	old := time.Now().Add(-2 * time.Hour)
	files := map[string]bool{
		filepath.Join(srv.StorageDir, ".upload-123"): false,
		filepath.Join(up, "x.m4a.part"):              false,
		filepath.Join(up, "orphan.m4a"):              false,
		filepath.Join(up, rel.tracks[0]+".m4a"):      true,
	}
	for p := range files {
		os.WriteFile(p, []byte("x"), 0o644)
		os.Chtimes(p, old, old)
	}
	for name, keep := range map[string]bool{".youtube-1": false, ".youtube-2": true} {
		dir := filepath.Join(srv.StorageDir, name)
		os.Mkdir(dir, 0o755)
		os.WriteFile(filepath.Join(dir, "audio.m4a"), []byte("x"), 0o644)
		if files[dir] = keep; !keep {
			os.Chtimes(dir, old, old)
		}
	}
	fresh := filepath.Join(up, "fresh.m4a")
	os.WriteFile(fresh, []byte("x"), 0o644)
	files[fresh] = true

	srv.SweepUploads()
	for p, keep := range files {
		_, err := os.Stat(p)
		if keep != (err == nil) {
			t.Errorf("%s: kept=%v, want %v", filepath.Base(p), err == nil, keep)
		}
	}
}

func TestUploads_Lyrics(t *testing.T) {
	db, router, admin, srv := newTestServer(t)
	srv.Lyrics = &lyrics.Service{DB: db, Providers: []lyrics.Provider{failProvider{t}}}
	fan := invitedUser(t, router, admin, "fan8")
	rel := seedOwnRelease(t, db, userIDOf(t, router, admin), false)
	path := "/api/uploads/tracks/" + rel.tracks[0] + "/lyrics"

	call(t, router, "PUT", path, fan, `{"text":"nope"}`, http.StatusForbidden)
	call(t, router, "PUT", path, admin, `{"text":"[00:01.00]Hello\n[00:02.00]World"}`, http.StatusNoContent)
	var got struct {
		Lyrics *struct {
			Source, Sync string
			Lines        []struct{ T string }
		}
	}
	json.Unmarshal(call(t, router, "GET", "/api/lyrics/"+rel.tracks[0], fan, "", http.StatusOK), &got)
	if got.Lyrics == nil || got.Lyrics.Source != "upload" || got.Lyrics.Sync != "line" || len(got.Lyrics.Lines) != 2 {
		t.Errorf("lyrics = %+v", got.Lyrics)
	}
	var text struct{ Text string }
	json.Unmarshal(call(t, router, "GET", path, admin, "", http.StatusOK), &text)
	if text.Text != "[00:01.00]Hello\n[00:02.00]World" {
		t.Errorf("editor text = %q", text.Text)
	}
	call(t, router, "PUT", path, admin, `{"text":""}`, http.StatusNoContent)
	json.Unmarshal(call(t, router, "GET", "/api/lyrics/"+rel.tracks[0], fan, "", http.StatusOK), &got)
	if got.Lyrics != nil {
		t.Errorf("lyrics after clearing = %+v", got.Lyrics)
	}
}

func TestUploads_QuotaPerUser(t *testing.T) {
	db, router, admin, srv := newTestServer(t)
	srv.StorageDir = t.TempDir()
	srv.UploadQuotaBytes = 1000
	freeSpace = func(string) (uint64, error) { return 50 << 30, nil }
	t.Cleanup(func() { freeSpace = statFree })

	fan := invitedUser(t, router, admin, "quota-fan")
	id, tracks := newDraft(t, db, router, fan, 1)
	var key string
	if err := db.QueryRow(`SELECT storage_key FROM tracks WHERE deezer_id = $1`, tracks[0]).Scan(&key); err != nil {
		t.Fatal(err)
	}
	os.MkdirAll(filepath.Join(srv.StorageDir, "uploads"), 0o755)
	if err := os.WriteFile(filepath.Join(srv.StorageDir, key), make([]byte, 900), 0o644); err != nil {
		t.Fatal(err)
	}
	if rec := uploadAudio(router, fan, "/api/uploads/releases/"+id+"/audio?name=a.wav", make([]byte, 200)); rec.Code != http.StatusInsufficientStorage {
		t.Errorf("over the quota: %d %s", rec.Code, rec.Body.String())
	}
	other := invitedUser(t, router, admin, "quota-other")
	otherID, _ := newDraft(t, db, router, other, 0)
	if rec := uploadAudio(router, other, "/api/uploads/releases/"+otherID+"/audio?name=a.wav", make([]byte, 200)); rec.Code == http.StatusInsufficientStorage {
		t.Errorf("another user's quota was used: %s", rec.Body.String())
	}
	adminID, _ := newDraft(t, db, router, admin, 0)
	if rec := uploadAudio(router, admin, "/api/uploads/releases/"+adminID+"/audio?name=a.wav", make([]byte, 2000)); rec.Code == http.StatusInsufficientStorage {
		t.Errorf("the admin has no quota: %s", rec.Body.String())
	}
}

func TestUploads_SpaceReservedAcrossRequests(t *testing.T) {
	srv := &Server{StorageDir: t.TempDir()}
	freeSpace = func(string) (uint64, error) { return minFreeSpace + 2*100, nil }
	t.Cleanup(func() { freeSpace = statFree })
	request := func() *http.Request {
		r := httptest.NewRequest("POST", "/", bytes.NewReader(make([]byte, 100)))
		return r.WithContext(context.WithValue(r.Context(), userIDCtxKey, "u"))
	}
	release, ok := srv.reserveUpload(httptest.NewRecorder(), request())
	if !ok {
		t.Fatal("the first upload was refused")
	}
	rec := httptest.NewRecorder()
	if _, ok := srv.reserveUpload(rec, request()); ok || rec.Code != http.StatusInsufficientStorage {
		t.Errorf("second upload during the first: ok %v, status %d", ok, rec.Code)
	}
	release()
	if release2, ok := srv.reserveUpload(httptest.NewRecorder(), request()); !ok {
		t.Error("refused after the first upload ended")
	} else {
		release2()
	}
}

func TestUploads_OwnTrack(t *testing.T) {
	db, router, admin, _ := newTestServer(t)
	fan := invitedUser(t, router, admin, "fan9")
	rel := seedOwnRelease(t, db, userIDOf(t, router, admin), false)
	path := "/api/uploads/tracks/" + rel.tracks[0]

	call(t, router, "GET", path, fan, "", http.StatusForbidden)
	call(t, router, "PUT", path, fan, `{"title":"Mine now"}`, http.StatusForbidden)
	call(t, router, "PUT", path, admin, `{"title":"  "}`, http.StatusBadRequest)
	call(t, router, "GET", "/api/uploads/tracks/"+rel.album, admin, "", http.StatusNotFound)

	var st struct {
		ID             string
		Title          string
		Explicit       bool
		Artists        []struct{ ID, Name string }
		AlbumID        string                `json:"album_id"`
		ReleaseArtists []struct{ ID string } `json:"release_artists"`
	}
	json.Unmarshal(call(t, router, "PUT", path, admin, `{"title":" Renamed ","explicit":true,"artists":["2"]}`, http.StatusOK), &st)
	if st.ID != rel.tracks[0] || st.Title != "Renamed" || !st.Explicit || len(st.Artists) != 1 || st.Artists[0].ID != "2" ||
		st.AlbumID != rel.album || len(st.ReleaseArtists) != 2 {
		t.Fatalf("saved = %+v", st)
	}
	var page localAlbumPage
	getJSON(t, router, "/api/discover/albums/"+rel.album, fan, false, &page)
	if tr := page.Tracks[0]; tr.Title != "Renamed" || !tr.Explicit || tr.ArtistID != "2" {
		t.Errorf("listener sees %+v", tr)
	}

	json.Unmarshal(call(t, router, "PUT", path, admin, `{"title":"Renamed","artists":null}`, http.StatusOK), &st)
	if st.Explicit || st.Artists != nil {
		t.Errorf("back to the release's artists = %+v", st)
	}
	var n int
	db.QueryRow(`SELECT count(*) FROM track_overrides WHERE deezer_id = $1`, rel.tracks[0]).Scan(&n)
	if n != 0 {
		t.Errorf("override left: %d", n)
	}
}
