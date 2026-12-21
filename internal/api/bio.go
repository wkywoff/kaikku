package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"html"
	"log"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	bioMaxRunes    = 20000
	bioTTL         = 30 * 24 * time.Hour
	bioEmptyTTL    = 7 * 24 * time.Hour
	bioFetchTime   = 15 * time.Second
	artistPageTags = 5
)

type artistBio struct {
	Text   string `json:"text"`
	Source string `json:"source"`
	URL    string `json:"url,omitempty"`
}

func bioLang(r *http.Request) string {
	if r.URL.Query().Get("lang") == "ru" {
		return "ru"
	}
	return "en"
}

func (s *Server) bioOwner(id string) string {
	var owner string
	s.DB.QueryRow(`SELECT coalesce(owner_id::text, '') FROM artists WHERE deezer_id = $1`, id).Scan(&owner)
	return owner
}

func (s *Server) handleArtistBio(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !validCatalogID(id) {
		writeError(w, http.StatusBadRequest, "invalid artist id")
		return
	}
	v := viewerOf(r)
	owner := ""
	if isLocalID(id) {
		owner = s.bioOwner(id)
	}
	lang := bioLang(r)
	facts, known := s.storedFacts(id, lang)
	if !known {
		s.loadFactsSoon(id)
		facts, known = s.storedFacts(id, lang)
	}
	tags, tagsCustom := s.artistTags(id)
	bio := s.artistBio(r.Context(), id, lang)
	writeJSON(w, http.StatusOK, map[string]any{
		"text": bio.Text, "source": bio.Source, "url": bio.URL,
		"editable":      v.editable(owner),
		"tags":          tagNames(tags),
		"tags_custom":   tagsCustom,
		"facts":         facts,
		"facts_pending": !known && s.MusicBrainz != nil && validDeezerID(id),
		"followers":     s.spotifyFollowers(id),
		"links":         s.spotifyLinks(id),
	})
}

func (s *Server) artistBio(ctx context.Context, id, lang string) artistBio {
	b := s.ownOrDeezerBio(ctx, id, lang)
	if b.Text == "" && b.Source != "custom" {
		if fromSpotify, ok := s.spotifyBio(id); ok {
			return fromSpotify
		}
	}
	return b
}

func (s *Server) spotifyBio(id string) (artistBio, bool) {
	if s.Spotify == nil || !validDeezerID(id) {
		return artistBio{}, false
	}
	var spotifyID, text string
	err := s.DB.QueryRow(
		`SELECT spotify_id, biography FROM spotify_artists WHERE deezer_id = $1 AND spotify_id IS NOT NULL AND biography <> ''`, id,
	).Scan(&spotifyID, &text)
	if err != nil {
		if !errors.Is(err, sql.ErrNoRows) {
			log.Printf("bio of %s: spotify: %v", id, err)
		}
		return artistBio{}, false
	}
	if text = bioText(text); text == "" {
		return artistBio{}, false
	}
	return artistBio{Text: text, Source: "spotify", URL: "https://open.spotify.com/artist/" + spotifyID}, true
}

func (s *Server) ownOrDeezerBio(ctx context.Context, id, lang string) artistBio {
	var b artistBio
	var updated time.Time
	err := s.DB.QueryRow(
		`SELECT text, source, url, updated_at FROM artist_bios WHERE deezer_id = $1 AND lang IN ('', $2) ORDER BY lang LIMIT 1`, id, lang,
	).Scan(&b.Text, &b.Source, &b.URL, &updated)
	if err == nil {
		ttl := bioTTL
		if b.Source == "none" {
			ttl = bioEmptyTTL
		}
		if b.Source == "custom" || time.Since(updated) < ttl {
			return b
		}
	} else if !errors.Is(err, sql.ErrNoRows) {
		log.Printf("bio of %s: %v", id, err)
	}
	if isLocalID(id) {
		return artistBio{Source: "none"}
	}
	fresh, ok := s.fetchBio(ctx, id, lang)
	if !ok && fresh.Text == "" {
		if err == nil {
			return b
		}
		return fresh
	}
	if _, err := s.DB.Exec(
		`INSERT INTO artist_bios (deezer_id, lang, text, source, url) VALUES ($1, $2, $3, $4, $5)
		 ON CONFLICT (deezer_id, lang) DO UPDATE SET text = EXCLUDED.text, source = EXCLUDED.source, url = EXCLUDED.url, updated_at = now()`,
		id, lang, fresh.Text, fresh.Source, fresh.URL,
	); err != nil {
		log.Printf("bio of %s: save: %v", id, err)
	}
	return fresh
}

func (s *Server) fetchBio(ctx context.Context, id, lang string) (artistBio, bool) {
	none := artistBio{Source: "none"}
	if s.DeezerSite == nil {
		return none, true
	}
	ctx, cancel := context.WithTimeout(ctx, bioFetchTime)
	defer cancel()
	text, err := s.DeezerSite.ArtistBio(ctx, id, lang)
	if err != nil {
		log.Printf("bio of %s: deezer: %v", id, err)
		return none, false
	}
	if text = bioText(text); text != "" {
		return artistBio{Text: text, Source: "deezer", URL: "https://www.deezer.com/artist/" + id}, true
	}
	return none, true
}

func (s *Server) handlePutArtistBio(w http.ResponseWriter, r *http.Request) {
	id, ok := s.bioEditor(w, r)
	if !ok {
		return
	}
	var req struct {
		Text string `json:"text"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || utf8.RuneCountInString(req.Text) > bioMaxRunes {
		writeError(w, http.StatusBadRequest, "text is up to 20000 characters")
		return
	}
	text := normalizeBio(req.Text)
	if _, err := s.DB.Exec(
		`INSERT INTO artist_bios (deezer_id, lang, text, source) VALUES ($1, '', $2, 'custom')
		 ON CONFLICT (deezer_id, lang) DO UPDATE SET text = EXCLUDED.text, updated_at = now()`, id, text,
	); err != nil {
		serverError(w, r, "could not save", err)
		return
	}
	s.handleArtistBio(w, r)
}

func (s *Server) handleDeleteArtistBio(w http.ResponseWriter, r *http.Request) {
	id, ok := s.bioEditor(w, r)
	if !ok {
		return
	}
	if _, err := s.DB.Exec(`DELETE FROM artist_bios WHERE deezer_id = $1 AND lang = ''`, id); err != nil {
		serverError(w, r, "could not reset", err)
		return
	}
	s.handleArtistBio(w, r)
}

func (s *Server) bioEditor(w http.ResponseWriter, r *http.Request) (string, bool) {
	id := r.PathValue("id")
	if !validCatalogID(id) {
		writeError(w, http.StatusBadRequest, "invalid artist id")
		return "", false
	}
	owner := ""
	if isLocalID(id) {
		if _, err := s.catalogArtist(id); err != nil {
			writeCatalogError(w, "artist lookup failed", err)
			return "", false
		}
		owner = s.bioOwner(id)
	}
	if !viewerOf(r).mayEdit(owner) {
		writeError(w, http.StatusForbidden, "only the artist's creator or an admin can change it")
		return "", false
	}
	return id, true
}

var (
	bioBreak = regexp.MustCompile(`(?i)<br\s*/?>`)
	bioPara  = regexp.MustCompile(`(?i)</p\s*>`)
	bioTag   = regexp.MustCompile(`<[^>]*>`)
	bioBlank = regexp.MustCompile(`\n{3,}`)
)

func bioText(s string) string {
	s = bioBreak.ReplaceAllString(s, "\n")
	s = bioPara.ReplaceAllString(s, "\n\n")
	s = bioTag.ReplaceAllString(s, "")
	return normalizeBio(html.UnescapeString(s))
}

func normalizeBio(s string) string {
	s = strings.NewReplacer("\r\n", "\n", "\r", "\n", " ", " ").Replace(s)
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		lines[i] = strings.TrimRightFunc(l, unicode.IsSpace)
	}
	s = strings.TrimSpace(bioBlank.ReplaceAllString(strings.Join(lines, "\n"), "\n\n"))
	if utf8.RuneCountInString(s) > bioMaxRunes {
		s = string([]rune(s)[:bioMaxRunes])
	}
	return s
}
