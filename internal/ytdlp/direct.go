package ytdlp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type Media struct {
	URL     string
	Headers map[string]string
}

func Resolve(ctx context.Context, videoID string) (*Media, error) {
	if w := warm.Load(); w != nil {
		m, err := w.extract(ctx, videoID)
		if !errors.Is(err, errWarmUnavailable) {
			return m, err
		}
	}
	out, err := ytdlpOutput(ctx, "-j", "--no-warnings", "-f", "140", "https://www.youtube.com/watch?v="+videoID)
	if err != nil {
		return nil, fmt.Errorf("yt-dlp extract: %w", wrapWithStderr(err))
	}
	var info struct {
		URL      string            `json:"url"`
		Protocol string            `json:"protocol"`
		Headers  map[string]string `json:"http_headers"`
	}
	if err := json.Unmarshal(out, &info); err != nil {
		return nil, fmt.Errorf("yt-dlp extract: %w", err)
	}
	return mediaFrom(info.URL, info.Protocol, info.Headers)
}

func mediaFrom(url, protocol string, headers map[string]string) (*Media, error) {
	if url == "" || protocol != "https" {
		return nil, fmt.Errorf("%w (protocol %q)", errNotPlainFile, protocol)
	}
	return &Media{URL: url, Headers: headers}, nil
}

var errNotPlainFile = errors.New("yt-dlp extract: format 140 is not a plain https file")

var (
	errFetch   = errors.New("fetching audio")
	errAnswer  = errors.New("unusable answer")
	errStalled = errors.New("the connection stalled")
)

var httpClient = &http.Client{}

var (
	fetchChunk  int64 = 10 << 20
	fetchIdle         = 10 * time.Second
	fetchPauses       = []time.Duration{0, time.Second, 3 * time.Second}
)

func Fetch(ctx context.Context, client *http.Client, m *Media) (io.ReadCloser, error) {
	f := &rangeFetcher{ctx: ctx, client: client, media: m, size: -1}
	if err := f.next(); err != nil {
		return nil, err
	}
	return f, nil
}

type rangeFetcher struct {
	ctx      context.Context
	client   *http.Client
	media    *Media
	body     io.ReadCloser
	pos      int64
	end      int64
	size     int64
	failures int
}

func (f *rangeFetcher) next() error {
	ctx, cancel := context.WithCancelCause(f.ctx)
	idle := time.AfterFunc(fetchIdle, func() { cancel(errStalled) })
	body, err := f.request(ctx)
	idle.Stop()
	if err != nil {
		err = fmt.Errorf("%w: %w", errFetch, reasonOf(ctx, err))
		cancel(nil)
		return err
	}
	f.body = &timedBody{body, ctx, cancel, idle}
	return nil
}

func (f *rangeFetcher) request(ctx context.Context) (io.ReadCloser, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, f.media.URL, nil)
	if err != nil {
		return nil, err
	}
	for k, v := range f.media.Headers {
		req.Header.Set(k, v)
	}
	last := f.pos + fetchChunk - 1
	if f.size >= 0 {
		last = min(last, f.size-1)
	}
	req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", f.pos, last))
	req.Header.Set("Connection", "close")
	res, err := f.client.Do(req)
	if err != nil {
		var withLink *url.Error
		if errors.As(err, &withLink) {
			err = withLink.Err
		}
		return nil, err
	}
	switch start, end, size, ok := parseContentRange(res.Header.Get("Content-Range")); {
	case res.StatusCode >= http.StatusInternalServerError:
		err = fmt.Errorf("status %d", res.StatusCode)
	case res.StatusCode != http.StatusPartialContent:
		err = fmt.Errorf("%w: status %d", errAnswer, res.StatusCode)
	case !ok || start != f.pos || f.size >= 0 && size != f.size:
		err = fmt.Errorf("%w: Content-Range %q", errAnswer, res.Header.Get("Content-Range"))
	default:
		f.end, f.size = end+1, size
		return res.Body, nil
	}
	res.Body.Close()
	return nil, err
}

type timedBody struct {
	io.ReadCloser
	ctx    context.Context
	cancel context.CancelCauseFunc
	idle   *time.Timer
}

func (b *timedBody) Read(p []byte) (int, error) {
	b.idle.Reset(fetchIdle)
	defer b.idle.Stop()
	n, err := b.ReadCloser.Read(p)
	if err != nil {
		err = reasonOf(b.ctx, err)
	}
	return n, err
}

func (b *timedBody) Close() error {
	b.cancel(nil)
	return b.ReadCloser.Close()
}

func reasonOf(ctx context.Context, err error) error {
	if cause := context.Cause(ctx); cause != nil {
		return cause
	}
	return err
}

func (f *rangeFetcher) Read(p []byte) (int, error) {
	for {
		if f.body == nil {
			if f.size >= 0 && f.pos >= f.size {
				return 0, io.EOF
			}
			if err := f.next(); err != nil {
				if err := f.tryAgain(err); err != nil {
					return 0, err
				}
				continue
			}
		}
		n, err := f.body.Read(p)
		f.pos += int64(n)
		if n > 0 {
			f.failures = 0
		}
		if err != nil {
			f.body.Close()
			f.body = nil
			if f.pos == f.end {
				err = nil
			} else {
				err = f.tryAgain(fmt.Errorf("%w: %w at byte %d of %d", errFetch, err, f.pos, f.size))
			}
		}
		if n > 0 || err != nil {
			return n, err
		}
	}
}

func (f *rangeFetcher) tryAgain(err error) error {
	if f.ctx.Err() != nil || errors.Is(err, errAnswer) || f.failures == len(fetchPauses) {
		return err
	}
	log.Printf("%v, going on from there", err)
	select {
	case <-f.ctx.Done():
		return f.ctx.Err()
	case <-time.After(fetchPauses[f.failures]):
	}
	f.failures++
	return nil
}

func (f *rangeFetcher) Close() error {
	if f.body != nil {
		return f.body.Close()
	}
	return nil
}

func parseContentRange(h string) (start, end, size int64, ok bool) {
	spec, found := strings.CutPrefix(h, "bytes ")
	if !found {
		return 0, 0, 0, false
	}
	rng, total, found := strings.Cut(spec, "/")
	if !found {
		return 0, 0, 0, false
	}
	a, b, found := strings.Cut(rng, "-")
	if !found {
		return 0, 0, 0, false
	}
	var errs [3]error
	start, errs[0] = strconv.ParseInt(a, 10, 64)
	end, errs[1] = strconv.ParseInt(b, 10, 64)
	size, errs[2] = strconv.ParseInt(total, 10, 64)
	if errors.Join(errs[:]...) != nil || start > end || end >= size {
		return 0, 0, 0, false
	}
	return start, end, size, true
}
