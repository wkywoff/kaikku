package api

import (
	"iter"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"kaikku/internal/deezer"
)

const (
	isrcTracks      = 5
	isrcVotes       = 2
	isrcAlbums      = 10
	nameSearchLimit = 10
	nameCandidates  = 3
)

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

func (s *Server) isrcsOf(tracks []deezer.Track) iter.Seq2[string, error] {
	return func(yield func(string, error) bool) {
		for _, t := range tracks {
			isrc, err := s.trackISRC(t)
			if (isrc != "" || err != nil) && !yield(isrc, err) {
				return
			}
		}
	}
}

func (s *Server) artistISRCs(id string) iter.Seq2[string, error] {
	return func(yield func(string, error) bool) {
		seen := map[string]bool{}
		offer := func(tracks []deezer.Track) (more bool) {
			for isrc, err := range s.isrcsOf(tracks) {
				if seen[isrc] {
					continue
				}
				if !yield(isrc, err) || err != nil {
					return false
				}
				if seen[isrc] = true; len(seen) == isrcTracks {
					return false
				}
			}
			return true
		}
		top, err := s.artistTop(id)
		if err != nil {
			yield("", err)
			return
		}
		if !offer(top) || len(seen) >= isrcVotes {
			return
		}
		albums, err := s.artistDiscography(id)
		if err != nil {
			yield("", err)
			return
		}
		for _, album := range albums[:min(len(albums), isrcAlbums)] {
			tracks, err := s.Deezer.GetAlbumTracks(&album, 1)
			if err != nil && !goneFromDeezer(err) {
				yield("", err)
				return
			}
			if !offer(tracks[:min(len(tracks), 1)]) {
				return
			}
		}
	}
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

func (s *Server) pickByReleases(id string, candidates []string, releasesOf func(candidate string) ([]string, error)) (string, error) {
	if len(candidates) == 0 {
		return "", nil
	}
	albums, err := s.artistDiscography(id)
	if err != nil {
		return "", err
	}
	released := map[string]bool{}
	for _, a := range albums {
		for _, k := range titleKeys(a.Title) {
			released[k] = true
		}
	}
	shared := func(title string) bool {
		return slices.ContainsFunc(titleKeys(title), func(k string) bool { return released[k] })
	}
	var hits []string
	for _, candidate := range candidates {
		titles, err := releasesOf(candidate)
		if err != nil {
			return "", err
		}
		if slices.ContainsFunc(titles, shared) {
			hits = append(hits, candidate)
		}
	}
	if len(hits) != 1 {
		return "", nil
	}
	return hits[0], nil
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
