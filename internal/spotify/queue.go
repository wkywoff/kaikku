package spotify

import (
	"context"
	"net/http"
	"strconv"
	"time"
)

const (
	quickGap  = 200 * time.Millisecond
	busyPause = 30 * time.Second
)

type interactiveKey struct{}

func Interactive(ctx context.Context) context.Context {
	return context.WithValue(ctx, interactiveKey{}, true)
}

func isInteractive(ctx context.Context) bool {
	v, _ := ctx.Value(interactiveKey{}).(bool)
	return v
}

func latest(times ...time.Time) time.Time {
	out := times[0]
	for _, t := range times[1:] {
		if t.After(out) {
			out = t
		}
	}
	return out
}

func (c *Client) wait(ctx context.Context) error {
	c.mu.Lock()
	if deadline, ok := ctx.Deadline(); ok && c.pauseUntil.After(deadline) {
		c.mu.Unlock()
		return &StatusError{Code: http.StatusTooManyRequests}
	}
	now := time.Now()
	var at time.Time
	if isInteractive(ctx) {
		at = latest(now, c.lastQuick.Add(min(c.gap, quickGap)), c.pauseUntil)
		c.lastQuick = at
		c.next = latest(c.next, at.Add(c.gap))
	} else {
		at = latest(now, c.next, c.pauseUntil)
		c.next = at.Add(c.gap)
	}
	c.mu.Unlock()
	if at.Equal(now) {
		return nil
	}
	t := time.NewTimer(at.Sub(now))
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func (c *Client) backOff(resp *http.Response) {
	pause := busyPause
	if s, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil && s > 0 {
		pause = time.Duration(s) * time.Second
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	until := time.Now().Add(pause)
	c.pauseUntil = latest(c.pauseUntil, until)
	c.next = latest(c.next, until)
}
