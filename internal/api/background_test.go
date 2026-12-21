package api

import (
	"context"
	"testing"
	"time"
)

func TestInPasses(t *testing.T) {
	for name, tc := range map[string]struct{ full, want int }{
		"stops after a batch that is not full": {full: 2, want: 3},
		"stops after the last pass":            {full: 99, want: 5},
	} {
		calls := 0
		inPasses(context.Background(), "test", 5, func(context.Context) bool {
			calls++
			return calls <= tc.full
		})
		if calls != tc.want {
			t.Errorf("%s: %d batches, want %d", name, calls, tc.want)
		}
	}
}

func TestEvery_RunsUntilTheServerStops(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	runs := 0
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		every(ctx, time.Millisecond, time.Millisecond, func() {
			runs++
			inPasses(ctx, "test", 1, func(context.Context) bool {
				if runs == 3 {
					cancel()
				}
				panic("a batch that fails")
			})
		})
	}()
	select {
	case <-stopped:
	case <-time.After(10 * time.Second):
		t.Fatal("still running after the server stopped")
	}
	if runs < 3 {
		t.Errorf("%d runs, want it to go on after a panic", runs)
	}
}
