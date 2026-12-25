package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"kaikku/internal/deezer"
)

func TestTagSlug(t *testing.T) {
	for in, want := range map[string]string{"russian hip-hop": "russian-hip-hop", "r&b": "r-b", "  lo-fi  ": "lo-fi", "80s": "80s"} {
		if got := tagSlug(in); got != want {
			t.Errorf("tagSlug(%q) = %q, want %q", in, got, want)
		}
	}
}

func tt(id, artistID string, plays, plays30, plays90 int, last, liked time.Time) tasteTrack {
	return tasteTrack{
		Track: deezer.Track{ID: id, Title: "T" + id, ArtistID: artistID, Artist: "A" + artistID, CoverURL: "c" + id},
		plays: plays, plays30: plays30, plays90: plays90, last: last, liked: liked,
	}
}

func TestDistinctCovers(t *testing.T) {
	plans := []mixPlan{{mix: mix{Covers: []string{"a", "b"}}}, {mix: mix{Covers: []string{"a", "c"}}}, {mix: mix{Covers: []string{"a"}}}}
	distinctCovers(plans)
	if plans[0].Covers[0] != "a" || plans[1].Covers[0] != "c" || plans[2].Covers[0] != "a" {
		t.Fatalf("covers: %v", plans)
	}
}

func TestOnRepeatAndForgotten(t *testing.T) {
	now := time.Now()
	old := now.AddDate(0, 0, -100)
	var taste []tasteTrack
	for i := range 6 {
		taste = append(taste, tt(fmt.Sprint(10+i), "1", 2+i, 2+i, 2+i, now, time.Time{}))
	}
	taste = append(taste, tt("99", "2", 1, 1, 1, now, time.Time{}))
	p, ok := onRepeatMix(taste, now)
	if !ok || len(p.tracks) != 6 || p.tracks[0].ID != "15" || p.Artists[0] != "A1" {
		t.Fatalf("on repeat: %v %+v", ok, p)
	}
	if _, ok := forgottenMix(taste, now, dailySeed("u", "forgotten", now)); ok {
		t.Fatal("nothing is forgotten yet")
	}
	for i := range 5 {
		taste = append(taste, tt(fmt.Sprint(50+i), "3", 0, 0, 0, time.Time{}, old))
	}
	taste = append(taste, tt("60", "3", 0, 0, 0, time.Time{}, now))
	p, ok = forgottenMix(taste, now, dailySeed("u", "forgotten", now))
	if !ok || len(p.tracks) != 5 || slices.ContainsFunc(p.tracks, func(x deezer.Track) bool { return x.ID == "60" }) {
		t.Fatalf("forgotten: %v %+v", ok, p.tracks)
	}
	again, _ := forgottenMix(taste, now, dailySeed("u", "forgotten", now))
	if fmt.Sprint(again.tracks) != fmt.Sprint(p.tracks) {
		t.Fatal("the order is the same all day")
	}
}

func TestForgottenKeepsItsOrderAfterAPlay(t *testing.T) {
	now := time.Now()
	var taste []tasteTrack
	for i := range 80 {
		taste = append(taste, tt(fmt.Sprint(1000+i), "3", 0, 0, 0, time.Time{}, now.AddDate(0, 0, -100)))
	}
	order := func(user string, at time.Time) []string {
		t.Helper()
		p, ok := forgottenMix(taste, at, dailySeed(user, "forgotten", at))
		if !ok || len(p.tracks) != mixMaxTracks {
			t.Fatalf("%v, %d songs", ok, len(p.tracks))
		}
		var ids []string
		for _, x := range p.tracks {
			ids = append(ids, x.ID)
		}
		return ids
	}
	before := order("u", now)
	if slices.IsSorted(before) {
		t.Error("the songs are not shuffled")
	}
	neighbors := 0
	for i := range before[1:] {
		if a, b := before[i], before[i+1]; a[:3] == b[:3] {
			neighbors++
		}
	}
	if neighbors > len(before)/3 {
		t.Errorf("%d songs with close IDs, so of one release, stand together", neighbors)
	}
	if slices.Equal(before, order("friend", now)) || slices.Equal(before, order("u", now.AddDate(0, 0, 1))) {
		t.Error("another person or another day must have another order")
	}
	for i := range taste {
		if taste[i].ID == before[0] {
			taste[i].last = now
		}
	}
	if after := order("u", now); !slices.Equal(after[:len(after)-1], before[1:]) {
		t.Errorf("one song was played and the rest moved:\n%v\n%v", before, after)
	}
}

func TestTagMixes(t *testing.T) {
	now := time.Now()
	taste := []tasteTrack{tt("1", "1", 9, 9, 9, now, time.Time{}), tt("2", "2", 5, 5, 5, now, time.Time{}), tt("3", "3", 1, 1, 1, now, now)}
	w, names := artistWeights(taste)
	if w["3"] != 1+mixLikeWeight {
		t.Fatalf("weights: %v", w)
	}
	tags := map[string][]artistTag{
		"1": {{"phonk", 100}, {"rap", 90}, {"jazz", 100}},
		"2": {{"phonk", 80}, {"rap", 100}},
		"3": {{"rap", 50}},
	}
	plans := tagMixes(taste, w, names, topArtists(w, 30), tags)
	if len(plans) != 1 || plans[0].ID != "tag-rap" || strings.Join(plans[0].artists, ",") != "1,2,3" || plans[0].Artists[0] != "A1" {
		t.Fatalf("plans: %+v", plans)
	}
}

func TestMixes_API(t *testing.T) {
	db, router, token, _ := newTestServer(t)
	db.Exec(`TRUNCATE plays, liked_tracks, artist_tags`)
	t.Cleanup(func() { db.Exec(`TRUNCATE plays, liked_tracks, artist_tags`) })
	me := userIDOf(t, router, token)
	play := func(id, artistID string, n int) {
		t.Helper()
		meta := fmt.Sprintf(`{"id":%q,"title":"Song %s","artist":"Artist %s","artist_id":%q,"album":"Al","album_id":"9","cover_url":"http://x/%s.jpg","duration_ms":1000}`,
			id, id, artistID, artistID, id)
		for range n {
			if _, err := db.Exec(`INSERT INTO plays (user_id, deezer_id, meta, context_kind, context_id, played_at) VALUES ($1, $2, $3, 'album', '9', now() - interval '1 day')`, me, id, meta); err != nil {
				t.Fatal(err)
			}
		}
	}
	for i := range 4 {
		play(fmt.Sprint(700+i), "1", 3)
	}
	play("800", "2", 2)
	db.Exec(`INSERT INTO artist_tags (deezer_id, tags) VALUES ('1', '[{"name":"phonk","count":100}]'), ('2', '[{"name":"phonk","count":60}]')`)

	var list struct{ Mixes []mix }
	json.Unmarshal(call(t, router, "GET", "/api/me/mixes", token, "", http.StatusOK), &list)
	ids := []string{}
	for _, m := range list.Mixes {
		ids = append(ids, m.ID)
	}
	if strings.Join(ids, ",") != "on-repeat,tag-phonk" || list.Mixes[1].Tag != "phonk" || len(list.Mixes[1].Covers) != 4 {
		t.Fatalf("mixes: %+v", list.Mixes)
	}

	var got struct {
		Mix    mix
		Tracks []deezer.Track
	}
	json.Unmarshal(call(t, router, "GET", "/api/me/mixes/tag-phonk", token, "", http.StatusOK), &got)
	var order []string
	for _, tr := range got.Tracks {
		order = append(order, tr.ID)
	}
	if got.Mix.Kind != "tag" || strings.Join(order, ",") != "700,800,701,702,888" {
		t.Fatalf("tag mix: %v", order)
	}
	call(t, router, "GET", "/api/me/mixes/tag-jazz", token, "", http.StatusNotFound)
	call(t, router, "GET", "/api/me/mixes/Tag-Phonk", token, "", http.StatusNotFound)

	call(t, router, "POST", "/api/me/plays", token, `{"deezer_id":"888","context":{"kind":"mix","id":"tag-phonk"}}`, http.StatusOK)
	var recent struct{ Items []recentItem }
	json.Unmarshal(call(t, router, "GET", "/api/me/recent", token, "", http.StatusOK), &recent)
	if len(recent.Items) == 0 || recent.Items[0].Kind != "mix" || recent.Items[0].Mix.Tag != "phonk" {
		t.Fatalf("recent: %+v", recent.Items)
	}
	call(t, router, "POST", "/api/me/plays", token, `{"deezer_id":"888","context":{"kind":"mix","id":"tag-jazz"}}`, http.StatusOK)
	var kind string
	db.QueryRow(`SELECT context_kind FROM plays ORDER BY id DESC LIMIT 1`).Scan(&kind)
	if kind != "album" {
		t.Fatalf("unknown mix context: %s", kind)
	}
}

func TestMixes_CachedUntilLike(t *testing.T) {
	db, router, token, _ := newTestServer(t)
	db.Exec(`TRUNCATE plays, liked_tracks, artist_tags`)
	t.Cleanup(func() { db.Exec(`TRUNCATE plays, liked_tracks, artist_tags`) })
	me := userIDOf(t, router, token)
	play := func(id string) {
		t.Helper()
		meta := fmt.Sprintf(`{"id":%q,"title":"Song %s","artist":"A","artist_id":"1","album":"Al","album_id":"9"}`, id, id)
		for range 2 {
			if _, err := db.Exec(`INSERT INTO plays (user_id, deezer_id, meta, context_kind, context_id) VALUES ($1, $2, $3, 'album', '9')`, me, id, meta); err != nil {
				t.Fatal(err)
			}
		}
	}
	mixIDs := func() string {
		var list struct{ Mixes []mix }
		json.Unmarshal(call(t, router, "GET", "/api/me/mixes", token, "", http.StatusOK), &list)
		var ids []string
		for _, m := range list.Mixes {
			ids = append(ids, m.ID)
		}
		return strings.Join(ids, ",")
	}
	for _, id := range []string{"901", "902", "903", "904"} {
		play(id)
	}
	if got := mixIDs(); got != "" {
		t.Fatalf("4 tracks on repeat are not a mix yet: %q", got)
	}
	play("905")
	if got := mixIDs(); got != "" {
		t.Fatalf("the plan comes from the cache: %q", got)
	}
	call(t, router, "PUT", "/api/me/liked/888", token, "", http.StatusNoContent)
	if got := mixIDs(); got != "on-repeat" {
		t.Fatalf("a like recomputes the mixes: %q", got)
	}
}

func TestMixesFollowAdminEdits(t *testing.T) {
	db, router, admin, _ := newTestServer(t)
	clean := func() { db.Exec(`TRUNCATE plays, liked_tracks, artist_tags`) }
	clean()
	t.Cleanup(clean)
	listener := invitedUser(t, router, admin, "ears")
	me := userIDOf(t, router, listener)
	for i := range 8 {
		id, album := fmt.Sprint(910+i), "9"
		if i < 6 {
			album = "77"
		}
		meta := fmt.Sprintf(`{"id":%q,"title":"Song %s","artist":"A","artist_id":"1","album":"Al","album_id":%q,"cover_url":"http://x/%s.jpg"}`, id, id, album, id)
		for range 2 {
			if _, err := db.Exec(`INSERT INTO plays (user_id, deezer_id, meta, context_kind, context_id) VALUES ($1, $2, $3, 'album', $4)`, me, id, meta, album); err != nil {
				t.Fatal(err)
			}
		}
	}
	songs := func() int {
		t.Helper()
		var got struct{ Tracks []deezer.Track }
		json.Unmarshal(call(t, router, "GET", "/api/me/mixes/on-repeat", listener, "", http.StatusOK), &got)
		return len(got.Tracks)
	}
	if n := songs(); n != 8 {
		t.Fatalf("%d songs on repeat, want 8", n)
	}
	call(t, router, "PUT", "/api/albums/deezer/9/hidden", admin, `{"hidden":true}`, http.StatusOK)
	if n := songs(); n != 6 {
		t.Errorf("a release was hidden, but the mix still has %d songs, want 6", n)
	}
	call(t, router, "PUT", "/api/albums/deezer/9/hidden", admin, `{"hidden":false}`, http.StatusOK)
	if n := songs(); n != 8 {
		t.Errorf("the release is back, but the mix has %d songs, want 8", n)
	}
	if _, err := db.Exec(`UPDATE albums SET hidden = true WHERE deezer_id = '9'`); err != nil {
		t.Fatal(err)
	}
	if n := songs(); n != 6 {
		t.Errorf("hidden without a request, and the kept mix still has %d songs, want 6", n)
	}
}

func TestLikeDuringTheGenrePageIsNotLost(t *testing.T) {
	db, router, token, srv := newTestServer(t)
	clean := func() { db.Exec(`TRUNCATE plays, liked_tracks, artist_tags`) }
	clean()
	t.Cleanup(clean)
	me := userIDOf(t, router, token)
	db.Exec(`INSERT INTO artist_tags (deezer_id, tags) VALUES ('1', '[{"name":"phonk","count":100}]')`)
	history, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer history.Rollback()
	if _, err := history.Exec(`LOCK TABLE plays IN ACCESS EXCLUSIVE MODE`); err != nil {
		t.Fatal(err)
	}
	opened := make(chan struct{})
	go func() {
		defer close(opened)
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("GET", "/api/genres/phonk", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		router.ServeHTTP(rec, req)
	}()
	plan := mixesKey(me) + "false"
	for deadline := time.Now().Add(5 * time.Second); !srv.cache.has(plan); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Error("the page reads the history before anything can tell it that the history has changed")
			break
		}
	}
	srv.forgetMixes(me)
	history.Rollback()
	<-opened
	if srv.cache.has(plan) {
		t.Error("the mixes were made before the like and are kept for half an hour")
	}
}

func TestNewGenresReachTheMixes(t *testing.T) {
	db, router, admin, _ := newTestServer(t)
	clean := func() { db.Exec(`TRUNCATE plays, liked_tracks, artist_tags`) }
	clean()
	t.Cleanup(clean)
	me := userIDOf(t, router, admin)
	for i, artist := range []string{"1", "2"} {
		id := fmt.Sprint(920 + i)
		meta := fmt.Sprintf(`{"id":%q,"title":"Song","artist":"A","artist_id":%q,"album":"Al","album_id":"77","cover_url":"http://x/%s.jpg"}`, id, artist, id)
		if _, err := db.Exec(`INSERT INTO plays (user_id, deezer_id, meta, context_kind, context_id) VALUES ($1, $2, $3, 'album', '77')`, me, id, meta); err != nil {
			t.Fatal(err)
		}
	}
	mixes := func() string { return string(call(t, router, "GET", "/api/me/mixes", admin, "", http.StatusOK)) }
	genres := func() string { return string(call(t, router, "GET", "/api/genres", admin, "", http.StatusOK)) }
	if got := mixes(); strings.Contains(got, "phonk") {
		t.Fatalf("no genres yet: %s", got)
	}
	for _, artist := range []string{"1", "2"} {
		call(t, router, "PUT", "/api/discover/artists/"+artist+"/tags", admin, `{"tags":["phonk"]}`, http.StatusOK)
	}
	if got := mixes(); !strings.Contains(got, `"tag-phonk"`) {
		t.Errorf("mixes after the edit: %s", got)
	}
	if got := genres(); !strings.Contains(got, `"phonk"`) {
		t.Errorf("genres after the edit: %s", got)
	}
}

func TestInterleaveSkipsRepeats(t *testing.T) {
	tr := func(id string) deezer.Track { return deezer.Track{ID: id} }
	got := interleave([][]deezer.Track{{tr("1"), tr("shared"), tr("2")}, {tr("shared"), tr("3")}}, 10)
	var ids []string
	for _, x := range got {
		ids = append(ids, x.ID)
	}
	if strings.Join(ids, ",") != "1,shared,3,2" {
		t.Errorf("interleave = %v", ids)
	}
}
