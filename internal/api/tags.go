package api

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/lib/pq"
)

type artistTag struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

var tagSpaces = regexp.MustCompile(`[\s_]+`)

func normalizeTag(s string) string {
	s = strings.ToLower(strings.TrimSpace(tagSpaces.ReplaceAllString(s, " ")))
	switch s {
	case "hip hop", "hiphop":
		return "hip-hop"
	case "rnb", "r and b", "r'n'b":
		return "r&b"
	}
	return s
}

func (s *Server) tagsOf(ids []string) (map[string][]artistTag, error) {
	out := map[string][]artistTag{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := s.DB.Query(`SELECT deezer_id, tags FROM artist_tags WHERE deezer_id = ANY($1)`, pq.Array(ids))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var raw []byte
		var tags []artistTag
		if rows.Scan(&id, &raw) == nil && json.Unmarshal(raw, &tags) == nil {
			out[id] = tags
		}
	}
	return out, rows.Err()
}

func (s *Server) artistTags(id string) (tags []artistTag, custom bool) {
	var raw []byte
	err := s.DB.QueryRow(`SELECT tags, custom FROM artist_tags WHERE deezer_id = $1`, id).Scan(&raw, &custom)
	if err == nil && json.Unmarshal(raw, &tags) == nil {
		return tags, custom
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		log.Printf("tags of %s: %v", id, err)
	}
	return []artistTag{}, false
}

func tagNames(tags []artistTag) []string {
	out := []string{}
	for _, t := range tags {
		if len(out) < artistPageTags {
			out = append(out, t.Name)
		}
	}
	return out
}

func (s *Server) handlePutArtistTags(w http.ResponseWriter, r *http.Request) {
	id, ok := s.bioEditor(w, r)
	if !ok {
		return
	}
	var req struct {
		Tags []string `json:"tags"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "tags are required")
		return
	}
	tags := []artistTag{}
	seen := map[string]bool{}
	for _, raw := range req.Tags {
		n := normalizeTag(raw)
		if n == "" || seen[n] {
			continue
		}
		if utf8.RuneCountInString(n) > 40 {
			writeError(w, http.StatusBadRequest, "a genre is up to 40 characters")
			return
		}
		seen[n] = true
		tags = append(tags, artistTag{Name: n, Count: max(100-20*len(tags), 20)})
	}
	if len(tags) > artistPageTags {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("up to %d genres", artistPageTags))
		return
	}
	var name sql.NullString
	if a, err := s.catalogArtist(id); err == nil && a.Name != "" {
		name = sql.NullString{String: a.Name, Valid: true}
	}
	js, _ := json.Marshal(tags)
	if _, err := s.DB.Exec(
		`INSERT INTO artist_tags (deezer_id, tags, name, custom) VALUES ($1, $2, $3, true)
		 ON CONFLICT (deezer_id) DO UPDATE SET tags = EXCLUDED.tags, name = COALESCE(EXCLUDED.name, artist_tags.name),
		        custom = true, updated_at = now()`, id, js, name); err != nil {
		serverError(w, r, "could not save", err)
		return
	}
	s.forgetGenres()
	writeJSON(w, http.StatusOK, map[string]any{"tags": tagNames(tags), "tags_custom": true})
}

func (s *Server) handleDeleteArtistTags(w http.ResponseWriter, r *http.Request) {
	id, ok := s.bioEditor(w, r)
	if !ok {
		return
	}
	if _, err := s.DB.Exec(`DELETE FROM artist_tags WHERE deezer_id = $1`, id); err != nil {
		serverError(w, r, "could not reset", err)
		return
	}
	s.loadFactsSoon(id)
	s.forgetGenres()
	tags, _ := s.artistTags(id)
	writeJSON(w, http.StatusOK, map[string]any{"tags": tagNames(tags), "tags_custom": false})
}

func (s *Server) forgetGenres() {
	s.cache.forget(mixesKeys)
	s.cache.forget("genres:")
	s.cache.forget("genre:")
}
