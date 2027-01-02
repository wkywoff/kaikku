package api

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

type uploadRoute struct {
	method, path string
	limit        int64
}

func uploadRoutes(t *testing.T) []uploadRoute {
	t.Helper()
	src, err := os.ReadFile("router.go")
	if err != nil {
		t.Fatal(err)
	}
	limits := map[string]int64{
		"audio": maxAudioUpload, "picture": maxImageUpload, "cover": maxImageUpload, "header": headerRules.maxBytes, "cookies": maxCookiesUpload,
	}
	var routes []uploadRoute
	for _, m := range regexp.MustCompile(`"(PUT|POST) (/api/[^"]+/(audio|picture|cover|header|cookies))"`).FindAllStringSubmatch(string(src), -1) {
		routes = append(routes, uploadRoute{m[1], strings.ReplaceAll(m[2], "{id}", "12"), limits[m[3]]})
	}
	if len(routes) < 9 {
		t.Fatalf("only %d upload routes found: %+v", len(routes), routes)
	}
	return routes
}

func TestUploadRoutesTakeTheirWholeLimit(t *testing.T) {
	for _, route := range uploadRoutes(t) {
		size := min(route.limit, 3<<20)
		var got int64
		h := limitBodies(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { got, _ = io.Copy(io.Discard, r.Body) }))
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(route.method, route.path, bytes.NewReader(make([]byte, size))))
		if got != size {
			t.Errorf("%s %s: the API reads %d of %d bytes", route.method, route.path, got, size)
		}
	}
}

type nginxLocation struct {
	kind, pattern string
	maxBody       int64
	readTimeout   int
}

func nginxLocations(t *testing.T) (locations []nginxLocation, fallback int64) {
	t.Helper()
	conf, err := os.ReadFile("../../docker/nginx.conf.template")
	if err != nil {
		t.Fatal(err)
	}
	size := func(block string) int64 {
		m := regexp.MustCompile(`client_max_body_size (\d+)m;`).FindStringSubmatch(block)
		if m == nil {
			return 0
		}
		n, _ := strconv.ParseInt(m[1], 10, 64)
		return n << 20
	}
	head, _, _ := strings.Cut(string(conf), "location ")
	fallback = size(head)
	for _, m := range regexp.MustCompile(`(?s)\n  location (= |~ )?(\S+) \{\n(.*?)\n  \}`).FindAllStringSubmatch(string(conf), -1) {
		l := nginxLocation{kind: strings.TrimSpace(m[1]), pattern: m[2], maxBody: size(m[3]), readTimeout: 60}
		if l.maxBody == 0 {
			l.maxBody = fallback
		}
		if wait := regexp.MustCompile(`proxy_read_timeout (\d+)s;`).FindStringSubmatch(m[3]); wait != nil {
			l.readTimeout, _ = strconv.Atoi(wait[1])
		}
		locations = append(locations, l)
	}
	return locations, fallback
}

func nginxServes(locations []nginxLocation, path string) (best nginxLocation) {
	for _, l := range locations {
		switch {
		case l.kind == "=" && path == l.pattern:
			return l
		case l.kind == "" && strings.HasPrefix(path, l.pattern) && len(l.pattern) > len(best.pattern):
			best = l
		}
	}
	for _, l := range locations {
		if l.kind == "~" && regexp.MustCompile(l.pattern).MatchString(path) {
			return l
		}
	}
	return best
}

func TestNginxLetsUploadsThrough(t *testing.T) {
	locations, fallback := nginxLocations(t)
	if len(locations) < 10 || fallback != 1<<20 {
		t.Fatalf("%d locations, %d bytes by default", len(locations), fallback)
	}
	for _, route := range uploadRoutes(t) {
		if l := nginxServes(locations, route.path); l.maxBody < route.limit {
			t.Errorf("%s %s: nginx stops at %d MB, the API takes %d MB", route.method, route.path, l.maxBody>>20, route.limit>>20)
		}
	}
	slow := int((slotWait + audioUploadTimeout).Seconds())
	for _, path := range []string{
		"/api/tracks/deezer/12/audio", "/api/albums/deezer/12/tracklist/audio", "/api/uploads/releases/k12/audio", "/api/uploads/tracks/k12/audio",
		"/api/albums/deezer/12/tracklist/youtube", "/api/uploads/releases/k12/youtube", "/api/uploads/tracks/k12/youtube", "/api/uploads/youtube",
	} {
		if l := nginxServes(locations, path); l.readTimeout < slow {
			t.Errorf("%s: nginx waits %d s, the API can take %d", path, l.readTimeout, slow)
		}
	}
}

func TestNginxLetsPlayersOnOtherSitesReadAudio(t *testing.T) {
	conf, err := os.ReadFile("../../docker/nginx.conf.template")
	if err != nil {
		t.Fatal(err)
	}
	allowed := regexp.MustCompile(`(?m)^map \$uri \$kaikku_allow_origin \{\n  default +"";\n  ~(\S+) +"\*";\n\}$`).FindSubmatch(conf)
	if allowed == nil || !bytes.Contains(conf, []byte("\n  add_header Access-Control-Allow-Origin $kaikku_allow_origin always;\n")) {
		t.Fatal("nginx doesn't say which answers other sites may read")
	}
	for path, want := range map[string]bool{"/media/a.m4a": true, "/media/uploads/a.m4a": true, "/": false, "/index.html": false, "/api/me": false} {
		if got := regexp.MustCompile(string(allowed[1])).MatchString(path); got != want {
			t.Errorf("%s: open to other sites %v, want %v", path, got, want)
		}
	}
}

func TestNginxLetsAppsReorderLongPlaylists(t *testing.T) {
	conf, err := os.ReadFile("../../docker/nginx.conf.template")
	if err != nil {
		t.Fatal(err)
	}
	buffer := regexp.MustCompile(`(?m)^  large_client_header_buffers \d+ (\d+)k;$`).FindSubmatch(conf)
	if buffer == nil {
		t.Fatal("nginx cuts addresses at 8 KB")
	}
	limit, _ := strconv.Atoi(string(buffer[1]))
	address := "GET /rest/updatePlaylist.view?" + strings.Repeat("x", 300)
	for i := range 1000 {
		address += "&songIndexToRemove=" + strconv.Itoa(i) + "&songIdToAdd=t" + strconv.Itoa(3_000_000_000+i)
	}
	if len(address) > limit<<10 {
		t.Errorf("moving a song in a playlist of 1000 takes %d bytes, nginx allows %d", len(address), limit<<10)
	}
}
