package spotify

import (
	"net/url"
	"regexp"
	"strings"
)

var idPattern = regexp.MustCompile(`^[0-9A-Za-z]{22}$`)

func ValidID(id string) bool { return idPattern.MatchString(id) }

func idOf(kind, uri string) string {
	id := strings.TrimPrefix(uri, "spotify:"+kind+":")
	if !ValidID(id) {
		return ""
	}
	return id
}

func linkPattern(kind string) *regexp.Regexp {
	return regexp.MustCompile(`(?:open\.spotify\.com/(?:intl-[a-zA-Z-]+/)?` + kind + `/|spotify:` + kind + `:)([0-9A-Za-z]{22})(?:[/?#]|$)`)
}

var artistLink, albumLink = linkPattern("artist"), linkPattern("album")

func idFrom(link string, pattern *regexp.Regexp) (string, bool) {
	link = strings.TrimSpace(link)
	if ValidID(link) {
		return link, true
	}
	if m := pattern.FindStringSubmatch(link); m != nil {
		return m[1], true
	}
	return "", false
}

func ArtistIDFrom(link string) (string, bool) { return idFrom(link, artistLink) }

func AlbumIDFrom(link string) (string, bool) { return idFrom(link, albumLink) }

const maxLinks = 8

func cleanLink(raw string) (string, bool) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil {
		return "", false
	}
	query := url.Values{}
	if id := u.Query().Get("id"); id != "" && strings.HasSuffix(u.Path, "/profile.php") {
		query.Set("id", id)
	}
	u.Scheme, u.RawQuery, u.Fragment = "https", query.Encode(), ""
	return u.String(), true
}
