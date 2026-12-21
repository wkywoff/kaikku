package api

import (
	"context"
	"time"

	"kaikku/internal/safe"
)

func every(ctx context.Context, first, pause time.Duration, work func()) {
	t := time.NewTimer(first)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		work()
		t.Reset(pause)
	}
}

func inPasses(ctx context.Context, what string, passes int, batch func(context.Context) (more bool)) {
	safe.Run(what, func() {
		for range passes {
			if !batch(ctx) {
				return
			}
		}
	})
}
