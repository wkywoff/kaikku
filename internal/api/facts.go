package api

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode"

	"kaikku/internal/deezer"
	"kaikku/internal/musicbrainz"
	"kaikku/internal/safe"
)

const (
	factsEvery       = 15 * time.Minute
	factsFirstPass   = 30 * time.Second
	factsBatch       = 40
	factsPasses      = 10
	factsTimeout     = 90 * time.Second
	isrcTracks       = 5
	isrcVotes        = 2
	nameSearchLimit  = 10
	nameCandidates   = 3
	nameMinScore     = 90
	tagsPerArtist    = 6
	genreShareOfLead = 5
)

type artistFacts struct {
	Kind    string `json:"kind,omitempty"`
	Country string `json:"country,omitempty"`
	Place   string `json:"place,omitempty"`
	Began   string `json:"began,omitempty"`
	Ended   string `json:"ended,omitempty"`
}

type factsRow struct {
	kind, country, placeEN, placeRU, began, ended string
}

func (s *Server) storedFacts(id, lang string) (facts *artistFacts, known bool) {
	var found bool
	var r factsRow
	err := s.DB.QueryRow(
		`SELECT mbid IS NOT NULL, kind, country, place_en, place_ru, began, ended FROM artist_facts WHERE deezer_id = $1`, id,
	).Scan(&found, &r.kind, &r.country, &r.placeEN, &r.placeRU, &r.began, &r.ended)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false
	}
	if err != nil {
		log.Printf("facts of %s: %v", id, err)
		return nil, false
	}
	if !found {
		return nil, true
	}
	place := r.placeEN
	if lang == "ru" && r.placeRU != "" {
		place = r.placeRU
	}
	return &artistFacts{Kind: r.kind, Country: r.country, Place: place, Began: r.began, Ended: r.ended}, true
}

func (s *Server) loadFactsSoon(id string) {
	if s.MusicBrainz == nil || !validDeezerID(id) {
		return
	}
	if _, busy := s.factsLoading.LoadOrStore(id, true); busy {
		return
	}
	s.inBackground(func() {
		defer s.factsLoading.Delete(id)
		a, err := s.catalogArtist(id)
		if err != nil || a.Name == "" {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), factsTimeout)
		defer cancel()
		if err := s.fetchFacts(ctx, id, a.Name); err != nil {
			log.Printf("facts of %s: %v", id, err)
		}
	})
}

func (s *Server) fetchFacts(ctx context.Context, id, name string) error {
	mbid, err := s.matchArtist(ctx, id, name)
	if err != nil {
		return err
	}
	var r factsRow
	tags := []artistTag{}
	if mbid != "" {
		a, err := s.MusicBrainz.Artist(ctx, mbid)
		if err != nil {
			return err
		}
		if r, err = s.factsOf(ctx, a); err != nil {
			return err
		}
		tags = genreTags(a.Genres)
	}
	if _, err := s.DB.Exec(
		`INSERT INTO artist_facts (deezer_id, mbid, kind, country, place_en, place_ru, began, ended)
		 VALUES ($1, NULLIF($2, '')::uuid, $3, $4, $5, $6, $7, $8)
		 ON CONFLICT (deezer_id) DO UPDATE SET mbid = EXCLUDED.mbid, kind = EXCLUDED.kind, country = EXCLUDED.country,
		        place_en = EXCLUDED.place_en, place_ru = EXCLUDED.place_ru, began = EXCLUDED.began, ended = EXCLUDED.ended,
		        checked_at = now()`,
		id, mbid, r.kind, r.country, r.placeEN, r.placeRU, r.began, r.ended); err != nil {
		return err
	}
	js, _ := json.Marshal(tags)
	_, err = s.DB.Exec(
		`INSERT INTO artist_tags (deezer_id, tags, name) VALUES ($1, $2, $3)
		 ON CONFLICT (deezer_id) DO UPDATE SET tags = EXCLUDED.tags, name = EXCLUDED.name, updated_at = now()
		 WHERE NOT artist_tags.custom`, id, js, name)
	return err
}

func (s *Server) factsOf(ctx context.Context, a *musicbrainz.Artist) (factsRow, error) {
	r := factsRow{kind: artistKind(a.Type), country: countryCode(a.Country), began: lifeDate(a.LifeSpan.Begin), ended: lifeDate(a.LifeSpan.End)}
	if r.country == "" && a.BeginArea != nil {
		r.country = countryCode(a.BeginArea.CountryCode())
	}
	area := placeArea(a)
	if area == nil {
		return r, nil
	}
	p, err := s.placeOf(ctx, area)
	if err != nil {
		return factsRow{}, err
	}
	r.placeEN, r.placeRU = p.en, p.ru
	if p.country != "" || area == a.BeginArea {
		r.country = p.country
	}
	return r, nil
}

func placeArea(a *musicbrainz.Artist) *musicbrainz.Area {
	for _, area := range []*musicbrainz.Area{a.BeginArea, a.Area} {
		if area == nil {
			continue
		}
		if area.ID == "" || len(area.Countries) > 0 {
			continue
		}
		return area
	}
	return nil
}

type place struct{ en, ru, country string }

const placeParentHops = 5

func (s *Server) placeOf(ctx context.Context, area *musicbrainz.Area) (place, error) {
	if v, ok := s.places.Load(area.ID); ok {
		return v.(place), nil
	}
	d, err := s.MusicBrainz.AreaDetails(ctx, area.ID)
	if err != nil {
		return place{}, err
	}
	country, parent := d.CountryCode(), d.Parent
	for hops := 0; country == "" && parent != nil && hops < placeParentHops; hops++ {
		if country = parent.CountryCode(); country != "" {
			break
		}
		up, err := s.MusicBrainz.AreaDetails(ctx, parent.ID)
		if err != nil {
			return place{}, err
		}
		country, parent = up.CountryCode(), up.Parent
	}
	p := place{en: cmp.Or(d.Names["en"], d.Name, area.Name), ru: d.Names["ru"], country: countryCode(country)}
	s.places.Store(area.ID, p)
	return p, nil
}

func artistKind(t string) string {
	switch t {
	case "Person", "Character":
		return "person"
	case "Group", "Orchestra", "Choir":
		return "group"
	}
	return ""
}

var notCountries = map[string]bool{"XW": true, "XE": true}

func countryCode(c string) string {
	if len(c) != 2 || notCountries[c] || strings.ToUpper(c) != c {
		return ""
	}
	return c
}

var lifeDatePattern = regexp.MustCompile(`^\d{4}(-\d{2}){0,2}$`)

func lifeDate(d string) string {
	if !lifeDatePattern.MatchString(d) {
		return ""
	}
	return d
}

func genreTags(genres []musicbrainz.Genre) []artistTag {
	sorted := slices.Clone(genres)
	sort.SliceStable(sorted, func(i, j int) bool {
		if sorted[i].Count != sorted[j].Count {
			return sorted[i].Count > sorted[j].Count
		}
		return sorted[i].Name < sorted[j].Name
	})
	out := []artistTag{}
	if len(sorted) == 0 || sorted[0].Count <= 0 {
		return out
	}
	lead := sorted[0].Count
	floor := (lead + genreShareOfLead - 1) / genreShareOfLead
	seen := map[string]bool{}
	for _, g := range sorted {
		if g.Count < floor || len(out) == tagsPerArtist {
			break
		}
		n := normalizeTag(g.Name)
		if n == "" || len(n) > 40 || seen[n] {
			continue
		}
		seen[n] = true
		out = append(out, artistTag{Name: n, Count: max(100*g.Count/lead, 1)})
	}
	return out
}

func (s *Server) matchArtist(ctx context.Context, id, name string) (string, error) {
	want := matchKey(name)
	if want == "" {
		return "", nil
	}
	mbid, err := s.matchByISRC(ctx, id, want)
	if err != nil || mbid != "" {
		return mbid, err
	}
	return s.matchByName(ctx, id, name, want)
}

func (s *Server) matchByISRC(ctx context.Context, id, want string) (string, error) {
	top, err := s.artistTop(id)
	if err != nil {
		return "", err
	}
	votes := map[string]int{}
	for _, t := range top[:min(len(top), isrcTracks)] {
		isrc, err := s.trackISRC(t)
		if err != nil {
			return "", err
		}
		if isrc == "" {
			continue
		}
		recordings, err := s.MusicBrainz.ISRCCredits(ctx, isrc)
		if err != nil {
			return "", err
		}
		seen := map[string]bool{}
		for _, credits := range recordings {
			for _, c := range credits {
				if !seen[c.ID] && matchKey(c.Name) == want {
					seen[c.ID] = true
					votes[c.ID]++
				}
			}
		}
		if best, n := leader(votes); n >= isrcVotes {
			return best, nil
		}
	}
	best, _ := leader(votes)
	return best, nil
}

func (s *Server) trackISRC(t deezer.Track) (string, error) {
	if t.ISRC != "" || isLocalID(t.ID) {
		return t.ISRC, nil
	}
	full, err := s.Deezer.GetTrack(t.ID)
	if goneFromDeezer(err) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return full.ISRC, nil
}

func leader(votes map[string]int) (string, int) {
	best, most, tied := "", 0, false
	for id, n := range votes {
		switch {
		case n > most:
			best, most, tied = id, n, false
		case n == most:
			tied = true
		}
	}
	if tied {
		return "", 0
	}
	return best, most
}

func (s *Server) matchByName(ctx context.Context, id, name, want string) (string, error) {
	candidates, err := s.MusicBrainz.SearchArtists(ctx, name, nameSearchLimit)
	if err != nil {
		return "", err
	}
	var named []string
	for _, c := range candidates {
		if len(named) == nameCandidates {
			break
		}
		if c.Score >= nameMinScore && (matchKey(c.Name) == want || slices.ContainsFunc(c.Aliases, func(a string) bool { return matchKey(a) == want })) {
			named = append(named, c.ID)
		}
	}
	if len(named) == 0 {
		return "", nil
	}
	albums, err := s.artistDiscography(id)
	if err != nil {
		return "", err
	}
	titles := map[string]bool{}
	for _, a := range albums {
		for _, k := range titleKeys(a.Title) {
			titles[k] = true
		}
	}
	var hits []string
	for _, mbid := range named {
		groups, err := s.MusicBrainz.ReleaseGroupTitles(ctx, mbid)
		if err != nil {
			return "", err
		}
		if slices.ContainsFunc(groups, func(t string) bool {
			return slices.ContainsFunc(titleKeys(t), func(k string) bool { return titles[k] })
		}) {
			hits = append(hits, mbid)
		}
	}
	if len(hits) == 1 {
		return hits[0], nil
	}
	return "", nil
}

var plainLetters = map[rune]string{
	'à': "a", 'á': "a", 'â': "a", 'ã': "a", 'ä': "a", 'å': "a", 'ā': "a", 'ă': "a", 'ą': "a",
	'ç': "c", 'ć': "c", 'č': "c", 'ď': "d", 'đ': "d",
	'è': "e", 'é': "e", 'ê': "e", 'ë': "e", 'ē': "e", 'ė': "e", 'ę': "e", 'ě': "e",
	'ì': "i", 'í': "i", 'î': "i", 'ï': "i", 'ī': "i", 'į': "i", 'ı': "i",
	'ł': "l", 'ľ': "l", 'ĺ': "l", 'ñ': "n", 'ń': "n", 'ň': "n",
	'ò': "o", 'ó': "o", 'ô': "o", 'õ': "o", 'ö': "o", 'ø': "o", 'ō': "o", 'ő': "o",
	'ŕ': "r", 'ř': "r", 'ś': "s", 'š': "s", 'ş': "s", 'ș': "s", 'ß': "ss", 'ť': "t", 'ţ': "t", 'ț': "t",
	'ù': "u", 'ú': "u", 'û': "u", 'ü': "u", 'ū': "u", 'ů': "u", 'ű': "u", 'ų': "u",
	'ý': "y", 'ÿ': "y", 'ź': "z", 'ż': "z", 'ž': "z", 'æ': "ae", 'œ': "oe",
	'ё': "е",
}

func matchKey(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if plain, ok := plainLetters[r]; ok {
			b.WriteString(plain)
		} else if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

var (
	titleEdition = regexp.MustCompile(`\s*[(\[][^()\[\]]*[)\]]\s*$`)
	titleFormat  = regexp.MustCompile(`(?i)\s+-\s+(ep|single)$`)
)

func titleKeys(title string) []string {
	bare := titleFormat.ReplaceAllString(title, "")
	for {
		shorter := titleEdition.ReplaceAllString(bare, "")
		if shorter == bare || shorter == "" {
			break
		}
		bare = shorter
	}
	var out []string
	for _, k := range []string{matchKey(title), matchKey(bare)} {
		if k != "" && !slices.Contains(out, k) {
			out = append(out, k)
		}
	}
	return out
}

func (s *Server) StartArtistFacts(ctx context.Context) {
	if s.MusicBrainz == nil {
		return
	}
	go func() {
		t := time.NewTimer(factsFirstPass)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
			safe.Run("artist facts", func() { s.factsForListenedArtists(ctx) })
			t.Reset(factsEvery)
		}
	}()
}

func (s *Server) factsForListenedArtists(ctx context.Context) {
	for range factsPasses {
		if full := s.factsBatch(ctx); !full {
			return
		}
	}
}

func (s *Server) factsBatch(ctx context.Context) bool {
	rows, err := s.DB.Query(`
		SELECT id, max(name) FROM (
			SELECT meta->>'artist_id' AS id, meta->>'artist' AS name FROM plays WHERE played_at > now() - interval '180 days'
			UNION ALL SELECT meta->>'artist_id', meta->>'artist' FROM liked_tracks
			UNION ALL SELECT deezer_id, meta->>'name' FROM followed_artists
			UNION ALL SELECT deezer_id, name FROM artist_tags WHERE NOT custom) x
		 WHERE id ~ '^[1-9][0-9]*$' AND COALESCE(name, '') <> ''
		   AND NOT EXISTS (
		       SELECT 1 FROM artist_facts f WHERE f.deezer_id = x.id
		          AND f.checked_at > now() - CASE WHEN f.mbid IS NULL THEN interval '14 days' ELSE interval '60 days' END)
		 GROUP BY id
		 ORDER BY random()
		 LIMIT $1`, factsBatch)
	if err != nil {
		log.Printf("artist facts: %v", err)
		return false
	}
	type artist struct{ id, name string }
	var todo []artist
	for rows.Next() {
		var a artist
		if rows.Scan(&a.id, &a.name) == nil {
			todo = append(todo, a)
		}
	}
	closeRows("artist facts", rows)
	for _, a := range todo {
		if ctx.Err() != nil {
			return false
		}
		if _, busy := s.factsLoading.LoadOrStore(a.id, true); busy {
			continue
		}
		cctx, cancel := context.WithTimeout(ctx, factsTimeout)
		err := s.fetchFacts(cctx, a.id, a.name)
		cancel()
		s.factsLoading.Delete(a.id)
		if goneFromDeezer(err) {
			s.rememberNoFacts(a.id)
			continue
		}
		if err != nil {
			log.Printf("artist facts: %s (%s): %v (next pass later)", a.id, a.name, err)
			return false
		}
	}
	return len(todo) == factsBatch
}

func (s *Server) rememberNoFacts(id string) {
	if _, err := s.DB.Exec(
		`INSERT INTO artist_facts (deezer_id) VALUES ($1)
		 ON CONFLICT (deezer_id) DO UPDATE SET checked_at = now()`, id); err != nil {
		log.Printf("facts of %s: %v", id, err)
	}
}

func goneFromDeezer(err error) bool {
	var apiErr *deezer.APIError
	return errors.As(err, &apiErr) && apiErr.NotFound()
}
