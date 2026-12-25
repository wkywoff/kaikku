package api

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"maps"
	"math/rand/v2"
	"net/http"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"kaikku/internal/deezer"
)

const (
	mixMinTracks    = 5
	mixMaxTracks    = 50
	mixTagMixes     = 4
	mixTagArtists   = 10
	mixPerArtist    = 5
	mixOwnPerArtist = 3
	mixTasteDays    = 90
	mixRepeatDays   = 30
	mixForgetDays   = 60
	mixTopArtists   = 30
	mixLikeWeight   = 3
)

type mix struct {
	ID      string   `json:"id"`
	Kind    string   `json:"kind"`
	Tag     string   `json:"tag,omitempty"`
	Artists []string `json:"artists"`
	Covers  []string `json:"covers"`
}

type tasteTrack struct {
	deezer.Track
	plays, plays30, plays90 int
	last, liked             time.Time
}

type mixPlan struct {
	mix
	tracks  []deezer.Track
	artists []string
	own     map[string][]deezer.Track
}

var mixIDRe = regexp.MustCompile(`^(on-repeat|forgotten|tag-[a-z0-9-]{1,60})$`)

func tagSlug(tag string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(tag) {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			b.WriteRune(r)
			dash = false
		} else if !dash && b.Len() > 0 {
			b.WriteByte('-')
			dash = true
		}
	}
	return strings.TrimSuffix(b.String(), "-")
}

func (s *Server) tasteOf(r *http.Request, userID string) ([]tasteTrack, error) {
	rows, err := s.DB.Query(`
		WITH current AS (
			SELECT deezer_id, successor_id FROM track_checks WHERE successor_id IS NOT NULL),
		p AS (
			SELECT COALESCE(c.successor_id, plays.deezer_id) AS song, (array_agg(meta ORDER BY played_at DESC))[1] AS meta, count(*) AS n,
			       count(*) FILTER (WHERE played_at > now() - $2::int * interval '1 day') AS n30,
			       count(*) FILTER (WHERE played_at > now() - $3::int * interval '1 day') AS n90,
			       max(played_at) AS last
			  FROM plays LEFT JOIN current c USING (deezer_id) WHERE user_id = $1 GROUP BY 1),
		l AS (
			SELECT DISTINCT ON (1) COALESCE(c.successor_id, liked_tracks.deezer_id) AS song, meta, added_at
			  FROM liked_tracks LEFT JOIN current c USING (deezer_id) WHERE user_id = $1 ORDER BY 1, added_at)
		SELECT COALESCE(l.meta, p.meta), COALESCE(p.n, 0), COALESCE(p.n30, 0), COALESCE(p.n90, 0), p.last, l.added_at
		  FROM p FULL JOIN l USING (song)`,
		userID, mixRepeatDays, mixTasteDays)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []tasteTrack
	for rows.Next() {
		var t tasteTrack
		var meta []byte
		var last, liked *time.Time
		if err := rows.Scan(&meta, &t.plays, &t.plays30, &t.plays90, &last, &liked); err != nil {
			return nil, err
		}
		if json.Unmarshal(meta, &t.Track) != nil || t.ID == "" {
			continue
		}
		if last != nil {
			t.last = *last
		}
		if liked != nil {
			t.liked = *liked
		}
		out = append(out, t)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	tracks := make([]deezer.Track, len(out))
	for i := range out {
		tracks[i] = out[i].Track
	}
	s.overlayFor(nil, nil, tracks)
	show := showHidden(r)
	kept := out[:0]
	for i := range out {
		out[i].Track = tracks[i]
		if !tracks[i].Hidden || show {
			kept = append(kept, out[i])
		}
	}
	sort.SliceStable(kept, func(i, j int) bool { return kept[i].ID < kept[j].ID })
	return kept, nil
}

func dailySeed(userID, mixID string, now time.Time) string {
	return userID + "|" + mixID + "|" + now.UTC().Format("2006-01-02")
}

func dailyRand(userID, mixID string, now time.Time) *rand.Rand {
	h := fnv.New64a()
	h.Write([]byte(dailySeed(userID, mixID, now)))
	return rand.New(rand.NewPCG(h.Sum64(), 0))
}

func shuffleBySong(tracks []tasteTrack, seed string) {
	place := make(map[string]string, len(tracks))
	for _, t := range tracks {
		sum := sha256.Sum256([]byte(seed + "|" + t.ID))
		place[t.ID] = string(sum[:])
	}
	slices.SortFunc(tracks, func(a, b tasteTrack) int { return strings.Compare(place[a.ID], place[b.ID]) })
}

const (
	mixesTTL  = 30 * time.Minute
	mixesKeys = "mixes:"
)

type listenerMixes struct {
	plans  []mixPlan
	genres []string
}

func mixesKey(userID string) string { return mixesKeys + userID + ":" }

func (s *Server) forgetMixes(userID string) { s.cache.forget(mixesKey(userID)) }

func (s *Server) planMixes(r *http.Request, userID string) ([]mixPlan, error) {
	m, err := s.mixesOf(r, userID)
	return m.plans, err
}

func (s *Server) mixesOf(r *http.Request, userID string) (listenerMixes, error) {
	return s.mixesFrom(r, userID, func() ([]tasteTrack, error) { return s.tasteOf(r, userID) })
}

func (s *Server) mixesFrom(r *http.Request, userID string, taste func() ([]tasteTrack, error)) (listenerMixes, error) {
	return cached(&s.cache, fmt.Sprintf("%s%t", mixesKey(userID), showHidden(r)), mixesTTL, func() (listenerMixes, error) {
		known, err := taste()
		if err != nil {
			return listenerMixes{}, err
		}
		return s.computeMixes(userID, known)
	})
}

func (s *Server) computeMixes(userID string, taste []tasteTrack) (listenerMixes, error) {
	now := time.Now()
	var plans []mixPlan
	if p, ok := onRepeatMix(taste, now); ok {
		plans = append(plans, p)
	}
	if p, ok := forgottenMix(taste, now, dailySeed(userID, "forgotten", now)); ok {
		plans = append(plans, p)
	}
	weights, names := artistWeights(taste)
	top := topArtists(weights, mixTopArtists)
	tags, err := s.tagsOf(top)
	if err != nil {
		return listenerMixes{}, err
	}
	plans = append(plans, tagMixes(taste, weights, names, top, tags)...)
	distinctCovers(plans)
	return listenerMixes{plans: plans, genres: favoriteTags(weights, top, tags)}, nil
}

func tagScores(weights map[string]int, top []string, tags map[string][]artistTag) map[string]float64 {
	score := map[string]float64{}
	for _, id := range top {
		for _, t := range tags[id] {
			score[t.Name] += float64(weights[id]) * float64(t.Count) / 100
		}
	}
	return score
}

func sortByScore(names []string, score map[string]float64) {
	sort.Slice(names, func(i, j int) bool {
		if score[names[i]] != score[names[j]] {
			return score[names[i]] > score[names[j]]
		}
		return names[i] < names[j]
	})
}

func favoriteTags(weights map[string]int, top []string, tags map[string][]artistTag) []string {
	score := tagScores(weights, top, tags)
	names := slices.Collect(maps.Keys(score))
	sortByScore(names, score)
	return names
}

func distinctCovers(plans []mixPlan) {
	used := map[string]bool{}
	for i := range plans {
		c := plans[i].Covers
		if j := slices.IndexFunc(c, func(u string) bool { return !used[u] }); j > 0 {
			c[0], c[j] = c[j], c[0]
		}
		if len(c) > 0 {
			used[c[0]] = true
		}
	}
}

func onRepeatMix(taste []tasteTrack, now time.Time) (mixPlan, bool) {
	var picked []tasteTrack
	for _, t := range taste {
		if t.plays30 >= 2 {
			picked = append(picked, t)
		}
	}
	sort.SliceStable(picked, func(i, j int) bool {
		if picked[i].plays30 != picked[j].plays30 {
			return picked[i].plays30 > picked[j].plays30
		}
		return picked[i].last.After(picked[j].last)
	})
	return finishPlan(mix{ID: "on-repeat", Kind: "on_repeat"}, picked)
}

func forgottenMix(taste []tasteTrack, now time.Time, seed string) (mixPlan, bool) {
	cut := now.AddDate(0, 0, -mixForgetDays)
	var picked []tasteTrack
	for _, t := range taste {
		loved := !t.liked.IsZero() && t.liked.Before(cut) || t.plays >= 3
		if loved && t.last.Before(cut) {
			picked = append(picked, t)
		}
	}
	shuffleBySong(picked, seed)
	return finishPlan(mix{ID: "forgotten", Kind: "forgotten"}, picked)
}

func finishPlan(m mix, picked []tasteTrack) (mixPlan, bool) {
	if len(picked) < mixMinTracks {
		return mixPlan{}, false
	}
	picked = picked[:min(len(picked), mixMaxTracks)]
	tracks := make([]deezer.Track, len(picked))
	count := map[string]int{}
	names := map[string]string{}
	var order []string
	for i, t := range picked {
		tracks[i] = t.Track
		if t.ArtistID == "" {
			continue
		}
		if count[t.ArtistID] == 0 {
			order = append(order, t.ArtistID)
			names[t.ArtistID] = t.Artist
		}
		count[t.ArtistID]++
	}
	sort.SliceStable(order, func(i, j int) bool { return count[order[i]] > count[order[j]] })
	m.Artists = []string{}
	for _, id := range order[:min(len(order), 3)] {
		m.Artists = append(m.Artists, names[id])
	}
	m.Covers = coversOf(tracks)
	return mixPlan{mix: m, tracks: tracks}, true
}

func coversOf(tracks []deezer.Track) []string {
	covers := []string{}
	for _, t := range tracks {
		if t.CoverURL != "" && !slices.Contains(covers, t.CoverURL) {
			covers = append(covers, t.CoverURL)
			if len(covers) == 4 {
				break
			}
		}
	}
	return covers
}

func artistWeights(taste []tasteTrack) (map[string]int, map[string]string) {
	w := map[string]int{}
	names := map[string]string{}
	for _, t := range taste {
		if t.ArtistID == "" || t.ArtistID == "0" {
			continue
		}
		n := t.plays90
		if !t.liked.IsZero() {
			n += mixLikeWeight
		}
		if n == 0 {
			continue
		}
		w[t.ArtistID] += n
		names[t.ArtistID] = t.Artist
	}
	return w, names
}

func topArtists(w map[string]int, n int) []string {
	ids := make([]string, 0, len(w))
	for id := range w {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool {
		if w[ids[i]] != w[ids[j]] {
			return w[ids[i]] > w[ids[j]]
		}
		return ids[i] < ids[j]
	})
	return ids[:min(len(ids), n)]
}

func tagMixes(taste []tasteTrack, weights map[string]int, names map[string]string, top []string, tags map[string][]artistTag) []mixPlan {
	score := tagScores(weights, top, tags)
	members := map[string][]string{}
	for _, id := range top {
		for _, t := range tags[id] {
			members[t.Name] = append(members[t.Name], id)
		}
	}
	var order []string
	for name, ids := range members {
		if len(ids) >= 2 {
			order = append(order, name)
		}
	}
	sortByScore(order, score)

	own := map[string][]deezer.Track{}
	byArtist := map[string][]tasteTrack{}
	for _, t := range taste {
		if slices.Contains(top, t.ArtistID) {
			byArtist[t.ArtistID] = append(byArtist[t.ArtistID], t)
		}
	}
	for id, ts := range byArtist {
		sort.SliceStable(ts, func(i, j int) bool {
			if ts[i].plays != ts[j].plays {
				return ts[i].plays > ts[j].plays
			}
			return ts[i].liked.After(ts[j].liked)
		})
		for _, t := range ts[:min(len(ts), mixOwnPerArtist)] {
			own[id] = append(own[id], t.Track)
		}
	}

	var plans []mixPlan
	var chosen [][]string
	for _, name := range order {
		if len(plans) == mixTagMixes {
			break
		}
		ids := members[name]
		if slices.ContainsFunc(chosen, func(c []string) bool { return overlap(c, ids) >= 0.7 }) {
			continue
		}
		chosen = append(chosen, ids)
		ids = ids[:min(len(ids), mixTagArtists)]
		m := mix{ID: "tag-" + tagSlug(name), Kind: "tag", Tag: name, Artists: []string{}}
		var sample []deezer.Track
		for _, id := range ids {
			if len(m.Artists) < 3 {
				m.Artists = append(m.Artists, names[id])
			}
			sample = append(sample, own[id]...)
		}
		m.Covers = coversOf(sample)
		plans = append(plans, mixPlan{mix: m, artists: ids, own: own})
	}
	return plans
}

func overlap(a, b []string) float64 {
	n := 0
	for _, x := range a {
		if slices.Contains(b, x) {
			n++
		}
	}
	return float64(n) / float64(min(len(a), len(b)))
}

func (s *Server) tagMixTracks(p mixPlan, rnd *rand.Rand) []deezer.Track {
	tops := make([][]deezer.Track, len(p.artists))
	var wg sync.WaitGroup
	sem := make(chan struct{}, 4)
	for i, id := range p.artists {
		if isLocalID(id) {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			guard("mix artist top", func() error {
				if top, err := s.artistTop(id); err == nil {
					tops[i] = slices.Clone(top)
				}
				return nil
			})
		}()
	}
	wg.Wait()

	songOf := s.successorsOf(append(slices.Collect(maps.Values(p.own)), tops...)...)
	seen := map[string]bool{}
	firstTime := func(t deezer.Track) bool {
		song := t.ID
		if successor, ok := songOf[t.ID]; ok {
			song = successor
		}
		if seen[song] {
			return false
		}
		seen[song] = true
		return true
	}
	per := make([][]deezer.Track, len(p.artists))
	for i, id := range p.artists {
		for _, t := range p.own[id] {
			if firstTime(t) {
				per[i] = append(per[i], t)
			}
		}
		top := tops[i]
		rnd.Shuffle(len(top), func(a, b int) { top[a], top[b] = top[b], top[a] })
		for _, t := range top {
			if len(per[i]) >= mixPerArtist {
				break
			}
			if firstTime(t) {
				per[i] = append(per[i], t)
			}
		}
	}
	return interleave(per, mixMaxTracks)
}

func interleave(per [][]deezer.Track, max int) []deezer.Track {
	var out []deezer.Track
	seen := map[string]bool{}
	for round := 0; len(out) < max; round++ {
		more := false
		for i := range per {
			if round < len(per[i]) && len(out) < max {
				more = true
				if t := per[i][round]; !seen[t.ID] {
					seen[t.ID] = true
					out = append(out, t)
				}
			}
		}
		if !more {
			break
		}
	}
	return out
}

func (s *Server) handleMixes(w http.ResponseWriter, r *http.Request) {
	plans, err := s.planMixes(r, currentUser(r))
	if err != nil {
		serverError(w, r, "query failed", err)
		return
	}
	mixes := []mix{}
	for _, p := range plans {
		mixes = append(mixes, p.mix)
	}
	writeJSON(w, http.StatusOK, map[string]any{"mixes": mixes})
}

var errNoMix = errors.New("no such mix")

func (s *Server) mixTracks(r *http.Request, userID, id string) (mix, []deezer.Track, error) {
	if !mixIDRe.MatchString(id) {
		return mix{}, nil, errNoMix
	}
	plans, err := s.planMixes(r, userID)
	if err != nil {
		return mix{}, nil, err
	}
	i := slices.IndexFunc(plans, func(p mixPlan) bool { return p.ID == id })
	if i < 0 {
		return mix{}, nil, errNoMix
	}
	p := plans[i]
	tracks := p.tracks
	if p.Kind == "tag" {
		tracks = s.tagMixTracks(p, dailyRand(userID, id, time.Now()))
	}
	tracks = cloneTracks(tracks)
	s.overlayFor(nil, nil, tracks)
	return p.mix, visibleTracks(r, tracks), nil
}

func (s *Server) mixCard(r *http.Request, userID, id string) (mix, bool) {
	if !mixIDRe.MatchString(id) {
		return mix{}, false
	}
	plans, err := s.planMixes(r, userID)
	if err != nil {
		return mix{}, false
	}
	i := slices.IndexFunc(plans, func(p mixPlan) bool { return p.ID == id })
	if i < 0 {
		return mix{}, false
	}
	return plans[i].mix, true
}

func (s *Server) handleMix(w http.ResponseWriter, r *http.Request) {
	m, tracks, err := s.mixTracks(r, currentUser(r), r.PathValue("id"))
	if errors.Is(err, errNoMix) {
		writeError(w, http.StatusNotFound, "mix not found")
		return
	}
	if err != nil {
		serverError(w, r, "query failed", err)
		return
	}
	if tracks == nil {
		tracks = []deezer.Track{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"mix": m, "tracks": tracks})
}
