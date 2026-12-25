package api

import (
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestCachedSharesLoad(t *testing.T) {
	var c ttlCache
	var loads atomic.Int32
	var wg sync.WaitGroup
	for range 5 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			v, err := cached(&c, "k", time.Hour, func() (int, error) {
				loads.Add(1)
				time.Sleep(50 * time.Millisecond)
				return 7, nil
			})
			if v != 7 || err != nil {
				t.Errorf("got %d %v", v, err)
			}
		}()
	}
	wg.Wait()
	if loads.Load() != 1 {
		t.Errorf("%d loads, want 1", loads.Load())
	}
	cached(&c, "k", time.Hour, func() (int, error) { loads.Add(1); return 0, nil })
	if loads.Load() != 1 {
		t.Error("the shared result was not remembered")
	}
}

func TestCacheForgetsWhatIsStillLoading(t *testing.T) {
	var c ttlCache
	value := func(n int) func() (int, error) { return func() (int, error) { return n, nil } }
	started, release := make(chan struct{}), make(chan struct{})
	first := make(chan int)
	go func() {
		v, _ := cached(&c, "mixes:me", time.Hour, func() (int, error) {
			close(started)
			<-release
			return 1, nil
		})
		first <- v
	}()
	<-started
	c.forget("mixes:")
	second := make(chan int, 1)
	go func() {
		v, _ := cached(&c, "mixes:me", time.Hour, value(2))
		second <- v
	}()
	select {
	case v := <-second:
		if v != 2 {
			t.Errorf("asked after the change and got %d", v)
		}
	case <-time.After(time.Second):
		t.Error("asked after the change and waits for what was loading before it")
	}
	close(release)
	if v := <-first; v != 1 {
		t.Errorf("the first caller got %d", v)
	}
	if v, _ := cached(&c, "mixes:me", time.Hour, value(3)); v != 2 {
		t.Errorf("the old answer replaced the new one: %d", v)
	}
}

func TestCacheFreesWhatHasExpired(t *testing.T) {
	var c ttlCache
	one := func() (int, error) { return 1, nil }
	cached(&c, "old", time.Nanosecond, one)
	cached(&c, "new", time.Hour, one)
	started, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		cached(&c, "loading", time.Hour, func() (int, error) {
			close(started)
			<-release
			return 1, nil
		})
	}()
	<-started
	time.Sleep(time.Millisecond)
	c.sweep()
	if len(c.m) != 2 || c.m["old"] != nil {
		t.Errorf("after the sweep: %d entries, %+v", len(c.m), c.m)
	}
	if !c.sweeping {
		t.Error("the next sweep isn't planned")
	}
	close(release)
	<-done
	if v, ok := peekCached[int](&c, "loading"); !ok || v != 1 {
		t.Error("an entry that was loading during the sweep was lost")
	}
}

func TestCacheKeepsNoFailures(t *testing.T) {
	var c ttlCache
	boom := errors.New("boom")
	if _, err := cached(&c, "k", time.Hour, func() (int, error) { return 0, boom }); !errors.Is(err, boom) {
		t.Errorf("error: %v", err)
	}
	func() {
		defer func() { recover() }()
		cached(&c, "k", time.Hour, func() (int, error) { panic("load") })
	}()
	if v, err := cached(&c, "k", time.Hour, func() (int, error) { return 5, nil }); v != 5 || err != nil {
		t.Errorf("after a failure and a panic: %d %v", v, err)
	}
}
