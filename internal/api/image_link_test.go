package api

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"hash/crc32"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestPublicWebAddress(t *testing.T) {
	cases := []struct {
		network, address string
		allowed          bool
	}{
		{"tcp4", "93.184.215.14:443", true},
		{"tcp4", "93.184.215.14:80", true},
		{"tcp6", "[2606:2800:21f:cb07:6820:80da:af6b:8b2c]:443", true},
		{"tcp4", "93.184.215.14:22", false},
		{"tcp4", "93.184.215.14:5432", false},
		{"tcp4", "127.0.0.1:80", false},
		{"tcp4", "127.1.2.3:443", false},
		{"tcp6", "[::1]:443", false},
		{"tcp4", "0.0.0.0:80", false},
		{"tcp6", "[::]:80", false},
		{"tcp4", "10.0.0.5:443", false},
		{"tcp4", "172.16.3.4:80", false},
		{"tcp4", "192.168.1.1:80", false},
		{"tcp4", "169.254.169.254:80", false},
		{"tcp4", "100.64.0.1:443", false},
		{"tcp4", "198.18.0.1:443", false},
		{"tcp4", "224.0.0.1:80", false},
		{"tcp4", "255.255.255.255:80", false},
		{"tcp6", "[fe80::1%eth0]:443", false},
		{"tcp6", "[fd00::1]:443", false},
		{"tcp6", "[::ffff:127.0.0.1]:443", false},
		{"tcp6", "[::ffff:10.1.1.1]:80", false},
		{"tcp6", "[64:ff9b::a00:1]:443", false},
		{"udp4", "93.184.215.14:443", false},
		{"tcp4", "not-an-ip:443", false},
	}
	for _, c := range cases {
		err := publicWebAddress(c.network, c.address)
		if (err == nil) != c.allowed {
			t.Errorf("%s %s: err = %v, want allowed = %v", c.network, c.address, err, c.allowed)
		}
	}
}

func testPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, w, h))); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func pngClaimingSize(t *testing.T, w, h uint32) []byte {
	t.Helper()
	data := testPNG(t, 8, 8)
	binary.BigEndian.PutUint32(data[16:], w)
	binary.BigEndian.PutUint32(data[20:], h)
	binary.BigEndian.PutUint32(data[29:], crc32.ChecksumIEEE(data[12:29]))
	return data
}

func allowOnly(t *testing.T, srv *httptest.Server) {
	t.Helper()
	allowed := strings.TrimPrefix(srv.URL, "http://")
	t.Cleanup(func() { linkedImageDialCheck = publicWebAddress })
	linkedImageDialCheck = func(network, address string) error {
		if address == allowed {
			return nil
		}
		return publicWebAddress(network, address)
	}
}

func fetchByLink(t *testing.T, router http.Handler, token, link string) *httptest.ResponseRecorder {
	t.Helper()
	body, _ := json.Marshal(map[string]string{"url": link})
	return adminRequest(router, "POST", "/api/images/fetch", token, body, "application/json")
}

func wantLinkStatus(t *testing.T, rec *httptest.ResponseRecorder, want int) {
	t.Helper()
	if rec.Code != want {
		t.Fatalf("status = %d %s, want %d", rec.Code, rec.Body.String(), want)
	}
}

func TestImageFromLink_ReturnsSniffedImage(t *testing.T) {
	_, router, token := newTestRouter(t)
	img := testPNG(t, 120, 90)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		w.Write(img)
	}))
	defer srv.Close()
	allowOnly(t, srv)

	rec := fetchByLink(t, router, token, srv.URL+"/cover.png#frag")
	wantLinkStatus(t, rec, http.StatusOK)
	if ct := rec.Header().Get("Content-Type"); ct != "image/png" {
		t.Errorf("Content-Type = %q, want image/png", ct)
	}
	if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Error("missing nosniff")
	}
	if !bytes.Equal(rec.Body.Bytes(), img) {
		t.Error("body differs from the served image")
	}
}

func TestImageFromLink_NeedsLogin(t *testing.T) {
	_, router, _ := newTestRouter(t)
	rec := fetchByLink(t, router, "", "https://example.com/a.png")
	wantLinkStatus(t, rec, http.StatusUnauthorized)
}

func TestImageFromLink_RefusesOtherSchemes(t *testing.T) {
	_, router, token := newTestRouter(t)
	for _, link := range []string{"file:///etc/passwd", "ftp://example.com/a.png", "gopher://example.com/", "javascript:alert(1)", "//example.com/a.png", "example.com/a.png", "", "http://"} {
		rec := fetchByLink(t, router, token, link)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%q: status = %d, want 400", link, rec.Code)
		}
	}
}

func TestImageFromLink_RefusesLocalAddresses(t *testing.T) {
	_, router, token := newTestRouter(t)
	var hits atomic.Int32
	img := testPNG(t, 10, 10)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Write(img)
	}))
	defer srv.Close()
	port := srv.URL[strings.LastIndex(srv.URL, ":")+1:]

	for _, link := range []string{
		srv.URL + "/a.png",
		"http://localhost:" + port + "/a.png",
		"http://127.0.0.1/a.png",
		"http://169.254.169.254/latest/meta-data/",
		"http://10.0.0.1/a.png",
	} {
		rec := fetchByLink(t, router, token, link)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s: status = %d %s, want 400", link, rec.Code, rec.Body.String())
		}
	}
	if hits.Load() != 0 {
		t.Errorf("a refused address was dialed %d times", hits.Load())
	}
}

func TestImageFromLink_RefusesRedirectToLocalAddress(t *testing.T) {
	_, router, token := newTestRouter(t)
	var hits atomic.Int32
	img := testPNG(t, 10, 10)
	inside := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Write(img)
	}))
	defer inside.Close()
	target := inside.URL
	outside := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target+"/secret.png", http.StatusFound)
	}))
	defer outside.Close()
	allowOnly(t, outside)

	wantLinkStatus(t, fetchByLink(t, router, token, outside.URL+"/a.png"), http.StatusBadRequest)

	target = "http://169.254.169.254"
	wantLinkStatus(t, fetchByLink(t, router, token, outside.URL+"/b.png"), http.StatusBadRequest)

	target = "file:///etc"
	wantLinkStatus(t, fetchByLink(t, router, token, outside.URL+"/c.png"), http.StatusBadRequest)

	if hits.Load() != 0 {
		t.Errorf("the redirect target was dialed %d times", hits.Load())
	}
}

func TestImageFromLink_RefusesWhatIsNotAnImage(t *testing.T) {
	_, router, token := newTestRouter(t)
	var body []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/jpeg")
		w.Write(body)
	}))
	defer srv.Close()
	allowOnly(t, srv)

	for name, b := range map[string][]byte{
		"html":           []byte("<!doctype html><html><body>hi</body></html>"),
		"svg":            []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`),
		"empty":          {},
		"truncated png":  testPNG(t, 10, 10)[:20],
		"huge png sides": pngClaimingSize(t, 30000, 30000),
	} {
		body = b
		if rec := fetchByLink(t, router, token, srv.URL+"/x.jpg"); rec.Code != http.StatusUnsupportedMediaType {
			t.Errorf("%s: status = %d %s, want 415", name, rec.Code, rec.Body.String())
		}
	}
}

func TestImageFromLink_RefusesTooLarge(t *testing.T) {
	_, router, token := newTestRouter(t)
	big := append(testPNG(t, 10, 10), make([]byte, maxImageBytes)...)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Has("chunked") {
			w.Header().Set("Content-Type", "image/png")
			w.WriteHeader(http.StatusOK)
			w.(http.Flusher).Flush()
		}
		w.Write(big)
	}))
	defer srv.Close()
	allowOnly(t, srv)

	wantLinkStatus(t, fetchByLink(t, router, token, srv.URL+"/big.png"), http.StatusRequestEntityTooLarge)
	wantLinkStatus(t, fetchByLink(t, router, token, srv.URL+"/big.png?chunked=1"), http.StatusRequestEntityTooLarge)
}

func TestImageFromLink_GivesUpOnSlowSite(t *testing.T) {
	_, router, token := newTestRouter(t)
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-time.After(5 * time.Second):
		}
	}))
	defer srv.Close()
	defer close(release)
	allowOnly(t, srv)
	linkedImageTimeout = 200 * time.Millisecond
	t.Cleanup(func() { linkedImageTimeout = 15 * time.Second })

	start := time.Now()
	wantLinkStatus(t, fetchByLink(t, router, token, srv.URL+"/slow.png"), http.StatusGatewayTimeout)
	if took := time.Since(start); took > 3*time.Second {
		t.Errorf("took %v", took)
	}
}

func TestImageFromLink_ReportsMissingImage(t *testing.T) {
	_, router, token := newTestRouter(t)
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	allowOnly(t, srv)
	wantLinkStatus(t, fetchByLink(t, router, token, srv.URL+"/gone.png"), http.StatusBadGateway)
}

func TestImageFromLink_DropsCredentialsFromLink(t *testing.T) {
	_, router, token := newTestRouter(t)
	var gotAuth atomic.Bool
	img := testPNG(t, 10, 10)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			gotAuth.Store(true)
		}
		w.Write(img)
	}))
	defer srv.Close()
	allowOnly(t, srv)
	u, _ := url.Parse(srv.URL)
	u.User = url.UserPassword("admin", "secret")
	wantLinkStatus(t, fetchByLink(t, router, token, u.String()+"/a.png"), http.StatusOK)
	if gotAuth.Load() {
		t.Error("credentials from the link were sent")
	}
}
