package cache

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

var policy = Policy{TTL: 20 * time.Second}

func TestReusesValuesUntilTheyExpire(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := New(10)
		var loads atomic.Int32
		load := func() (int32, error) { return loads.Add(1), nil }

		for range 3 {
			if got, _ := Get(t.Context(), c, "k", policy, load); got != 1 {
				t.Fatalf("got %d, want the first load", got)
			}
		}

		time.Sleep(21 * time.Second)
		if got, _ := Get(t.Context(), c, "k", policy, load); got != 2 {
			t.Fatalf("got %d, want a reload", got)
		}
	})
}

func TestConcurrentCallersShareOneLoad(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := New(10)
		var loads atomic.Int32
		var wg sync.WaitGroup
		for range 10 {
			wg.Go(func() {
				Get(context.Background(), c, "k", policy, func() (int, error) {
					loads.Add(1)
					time.Sleep(time.Second)
					return 1, nil
				})
			})
		}
		wg.Wait()

		if got := loads.Load(); got != 1 {
			t.Fatalf("got %d loads, want 1", got)
		}
	})
}

func TestNeverCachesFailures(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := New(10)
		if _, err := Get(t.Context(), c, "k", policy, func() (int, error) { return 0, errors.New("down") }); err == nil {
			t.Fatal("want an error")
		}
		if got, err := Get(t.Context(), c, "k", policy, func() (int, error) { return 7, nil }); err != nil || got != 7 {
			t.Fatalf("got %d, %v", got, err)
		}
	})
}

func TestServesStaleWhileRefreshing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := New(10)
		policy := Policy{TTL: 20 * time.Second, Stale: time.Minute}
		Get(t.Context(), c, "k", policy, func() (int, error) { return 1, nil })

		time.Sleep(21 * time.Second)
		got, err := Get(t.Context(), c, "k", policy, func() (int, error) { return 2, nil })
		if err != nil || got != 1 {
			t.Fatalf("got %d, %v, want the stale value", got, err)
		}

		synctest.Wait()
		if got, _ := Get(t.Context(), c, "k", policy, func() (int, error) { return 3, nil }); got != 2 {
			t.Fatalf("got %d, want the refreshed value", got)
		}
	})
}

func TestStaleValuesRunOutWhenRefreshKeepsFailing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := New(10)
		policy := Policy{TTL: 20 * time.Second, Stale: time.Minute}
		failing := func() (int, error) { return 0, errors.New("down") }
		Get(t.Context(), c, "k", policy, func() (int, error) { return 1, nil })

		time.Sleep(79 * time.Second)
		if got, err := Get(t.Context(), c, "k", policy, failing); err != nil || got != 1 {
			t.Fatalf("got %d, %v, want the stale value at 79s", got, err)
		}

		time.Sleep(2 * time.Second)
		if _, err := Get(t.Context(), c, "k", policy, failing); err == nil {
			t.Fatal("want the failure once the stale limit has passed")
		}
	})
}

func TestEvictsTheOldestEntry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := New(2)
		for i := range 3 {
			Get(t.Context(), c, fmt.Sprint(i), policy, func() (int, error) { return i, nil })
		}

		if !c.Due("0", 0) {
			t.Fatal("oldest entry should be gone")
		}
		if c.Due("2", 0) {
			t.Fatal("newest entry should be kept")
		}
	})
}

func TestWaitingCallerCanGiveUp(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := New(10)
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()

		_, err := Get(ctx, c, "k", policy, func() (int, error) {
			time.Sleep(time.Minute)
			return 1, nil
		})
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("got %v", err)
		}
		synctest.Wait()
		time.Sleep(time.Minute)
	})
}
