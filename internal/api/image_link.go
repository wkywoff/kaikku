package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const (
	maxLinkURL          = 4096
	maxLinkedImageSide  = 8000
	maxLinkRedirects    = 3
	linkedImageAccepted = "image/webp,image/png,image/jpeg,image/gif;q=0.9,*/*;q=0.5"
)

var (
	linkedImageTimeout   = 15 * time.Second
	linkedImageDialCheck = publicWebAddress
)

var (
	errLinkRefused  = errors.New("this address is not allowed")
	errLinkNotImage = errors.New("the link is not a JPEG, PNG, GIF or WebP image")
	errLinkTooLarge = errors.New("the image is larger than 4 MB")
	errLinkStatus   = errors.New("the site did not return the image")
)

var linkedImageTypes = map[string]bool{
	"image/jpeg": true,
	"image/png":  true,
	"image/gif":  true,
	"image/webp": true,
}

var webPorts = map[string]bool{"80": true, "443": true}

var nonPublicPrefixes = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("64:ff9b::/96"),
	netip.MustParsePrefix("64:ff9b:1::/48"),
	netip.MustParsePrefix("2001::/23"),
	netip.MustParsePrefix("2001:db8::/32"),
	netip.MustParsePrefix("2002::/16"),
}

func publicWebAddress(network, address string) error {
	if network != "tcp4" && network != "tcp6" && network != "tcp" {
		return errLinkRefused
	}
	host, port, err := net.SplitHostPort(address)
	if err != nil || !webPorts[port] {
		return errLinkRefused
	}
	ip, err := netip.ParseAddr(host)
	if err != nil {
		return errLinkRefused
	}
	ip = ip.Unmap().WithZone("")
	if !ip.IsGlobalUnicast() || ip.IsPrivate() {
		return errLinkRefused
	}
	for _, p := range nonPublicPrefixes {
		if p.Contains(ip) {
			return errLinkRefused
		}
	}
	return nil
}

var linkClient = &http.Client{
	Transport: &http.Transport{
		Proxy: nil,
		DialContext: (&net.Dialer{
			Timeout: 5 * time.Second,
			Control: func(network, address string, _ syscall.RawConn) error {
				return linkedImageDialCheck(network, address)
			},
		}).DialContext,
		TLSHandshakeTimeout:    5 * time.Second,
		ResponseHeaderTimeout:  10 * time.Second,
		MaxResponseHeaderBytes: 64 << 10,
		MaxIdleConns:           4,
		IdleConnTimeout:        30 * time.Second,
	},
	CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) > maxLinkRedirects {
			return errLinkStatus
		}
		if !webURL(req.URL) {
			return errLinkRefused
		}
		return nil
	},
}

func webURL(u *url.URL) bool {
	return (u.Scheme == "http" || u.Scheme == "https") && u.Hostname() != ""
}

func fetchLinkedImage(ctx context.Context, link string) ([]byte, string, error) {
	ctx, cancel := context.WithTimeout(ctx, linkedImageTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, link, nil)
	if err != nil {
		return nil, "", errLinkRefused
	}
	req.Header.Set("Accept", linkedImageAccepted)
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; kaikku)")
	resp, err := linkClient.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, "", errLinkStatus
	}
	if resp.ContentLength > maxImageBytes {
		return nil, "", errLinkTooLarge
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxImageBytes+1))
	if err != nil {
		return nil, "", err
	}
	if len(data) > maxImageBytes {
		return nil, "", errLinkTooLarge
	}
	kind, err := sniffImage(data)
	if err != nil {
		return nil, "", err
	}
	return data, kind, nil
}

func sniffImage(data []byte) (string, error) {
	kind := http.DetectContentType(data)
	if !linkedImageTypes[kind] {
		return "", errLinkNotImage
	}
	if kind == "image/webp" {
		return kind, nil
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > maxLinkedImageSide || cfg.Height > maxLinkedImageSide {
		return "", errLinkNotImage
	}
	return kind, nil
}

func linkFetchStatus(err error) (int, string) {
	switch {
	case errors.Is(err, errLinkRefused):
		return http.StatusBadRequest, errLinkRefused.Error()
	case errors.Is(err, errLinkNotImage):
		return http.StatusUnsupportedMediaType, errLinkNotImage.Error()
	case errors.Is(err, errLinkTooLarge):
		return http.StatusRequestEntityTooLarge, errLinkTooLarge.Error()
	case errors.Is(err, context.DeadlineExceeded), isTimeout(err):
		return http.StatusGatewayTimeout, "the site took too long to answer"
	case errors.Is(err, errLinkStatus):
		return http.StatusBadGateway, errLinkStatus.Error()
	default:
		return http.StatusBadGateway, "could not load the image"
	}
}

func isTimeout(err error) bool {
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}

func (s *Server) handleImageFromLink(w http.ResponseWriter, r *http.Request) {
	var req struct {
		URL string `json:"url"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request")
		return
	}
	link := strings.TrimSpace(req.URL)
	u, err := url.Parse(link)
	if err != nil || len(link) > maxLinkURL || !webURL(u) {
		writeError(w, http.StatusBadRequest, "the link must start with http:// or https://")
		return
	}
	u.User = nil
	u.Fragment = ""
	data, kind, err := fetchLinkedImage(r.Context(), u.String())
	if err != nil {
		status, msg := linkFetchStatus(err)
		writeError(w, status, msg)
		return
	}
	w.Header().Set("Content-Type", kind)
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Write(data)
}
