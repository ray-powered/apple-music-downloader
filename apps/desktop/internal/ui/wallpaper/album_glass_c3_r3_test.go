package wallpaper

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"
	"time"
)

// TestAstraR3_3_ConcurrentAbandonedInflightBounded reproduces R3-3:
// Rapidly starting and abandoning 256 concurrently blocked fetches must keep
// wc.inflight strictly bounded (<= wallpaperCacheKeep) at all times and cancel
// evicted abandoned requests cleanly.
func TestAstraR3_3_ConcurrentAbandonedInflightBounded(t *testing.T) {
	t.Parallel()

	wc := NewCache()
	release := make(chan struct{})
	var canceled atomic.Int32
	t.Cleanup(func() { close(release) })

	for i := range 256 {
		key := fmt.Sprintf("album:https://example.invalid/r3-3-blocked-%d.png", i)
		if i > 0 {
			prevKey := fmt.Sprintf("album:https://example.invalid/r3-3-blocked-%d.png", i-1)
			wc.ClearError(prevKey)
		}
		wc.GetEntry(key, func(ctx context.Context, _ string) ([]byte, error) {
			select {
			case <-ctx.Done():
				canceled.Add(1)
				return nil, ctx.Err()
			case <-release:
				return nil, context.DeadlineExceeded
			}
		}, key, false, nil)

		wc.Mu.Lock()
		nInflight := len(wc.Inflight)
		wc.Mu.Unlock()
		if nInflight > WallpaperCacheKeep {
			t.Fatalf("after %d concurrent blocked abandoned switches: inflight=%d > cap %d", i+1, nInflight, WallpaperCacheKeep)
		}
	}

	// Evicted abandoned requests should have had their contexts canceled.
	deadline := time.Now().Add(2 * time.Second)
	for canceled.Load() < 256-WallpaperCacheKeep && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if got := canceled.Load(); got < int32(256-WallpaperCacheKeep) {
		t.Fatalf("expected >= %d evicted abandoned requests to cancel via ctx, got %d", 256-WallpaperCacheKeep, got)
	}
}

// TestAstraR3_4_LastErrEvictionIsTrueLRU reproduces R3-4:
// Filling lastErr to wallpaperCacheKeep (16), repeatedly hitting the oldest
// key 0 (10 times), and inserting a 17th error must evict the cold LRU key 1
// while keeping hot key 0 cached.
func TestAstraR3_4_LastErrEvictionIsTrueLRU(t *testing.T) {
	t.Parallel()

	wc := NewCache()
	failFetch := func(context.Context, string) ([]byte, error) {
		return nil, context.DeadlineExceeded
	}
	insertErr := func(i int) string {
		key := fmt.Sprintf("album:https://example.invalid/r3-4-err-%d.png", i)
		done := make(chan struct{}, 1)
		wc.GetEntry(key, failFetch, key, false, func() {
			select {
			case done <- struct{}{}:
			default:
			}
		})
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			t.Fatalf("error fetch %d timed out", i)
		}
		return key
	}

	keys := make([]string, WallpaperCacheKeep+1)
	for i := range WallpaperCacheKeep {
		keys[i] = insertErr(i)
	}

	// Repeatedly hit oldest key 0 -> promotes key 0 to MRU.
	for range 10 {
		if _, errText := wc.GetEntry(keys[0], failFetch, keys[0], false, nil); errText == "" {
			t.Fatalf("expected cached error hit on key 0")
		}
	}

	// Insert 17th failing key -> must evict cold key 1, NOT hot key 0.
	keys[WallpaperCacheKeep] = insertErr(WallpaperCacheKeep)

	if _, err0 := wc.GetCached(keys[0]); err0 == "" {
		t.Fatalf("hot key 0 was evicted (FIFO behavior instead of LRU)")
	}
	if _, err1 := wc.GetCached(keys[1]); err1 != "" {
		t.Fatalf("cold LRU key 1 survived eviction with err=%q (expected eviction)", err1)
	}
}
