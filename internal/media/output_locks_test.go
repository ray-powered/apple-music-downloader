package media

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"testing/synctest"
)

func TestOutputLockSerializesNormalizedPathsAndReclaimsKey(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, "album", "song.m4a")
		alias := dir + filepath.FromSlash("/album/unused/../song.m4a")
		table := &outputLockTable{}

		unlockFirst, err := table.acquireContext(context.Background(), path)
		if err != nil {
			t.Fatal(err)
		}
		acquired := make(chan func(), 1)
		go func() {
			unlock, acquireErr := table.acquireContext(context.Background(), alias)
			if acquireErr != nil {
				acquired <- nil
				return
			}
			acquired <- unlock
		}()

		synctest.Wait()
		select {
		case unlock := <-acquired:
			if unlock != nil {
				unlock()
			}
			t.Fatal("normalized alias acquired while the first writer still held the lock")
		default:
		}

		unlockFirst()
		synctest.Wait()
		var unlockSecond func()
		select {
		case unlockSecond = <-acquired:
			if unlockSecond == nil {
				t.Fatal("second lock acquisition failed")
			}
		default:
			t.Fatal("second writer did not acquire after release")
		}
		unlockSecond()

		table.mu.Lock()
		entries := len(table.entries)
		table.mu.Unlock()
		if entries != 0 {
			t.Fatalf("lock table retained %d unused keys, want 0", entries)
		}
	})
}

func TestOutputLockWaitHonorsContextCancellation(t *testing.T) {
	t.Parallel()
	table := &outputLockTable{}
	path := filepath.Join(t.TempDir(), "song.m4a")
	unlock, err := table.acquireContext(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := table.acquireContext(ctx, path); !errors.Is(err, context.Canceled) {
		t.Fatalf("acquireContext error = %v, want context canceled", err)
	}

	table.mu.Lock()
	refs := table.entries[mustCanonicalOutputPath(t, path)].refs
	table.mu.Unlock()
	if refs != 1 {
		t.Fatalf("refs after cancelled waiter = %d, want holder only", refs)
	}
}

func mustCanonicalOutputPath(t *testing.T, path string) string {
	t.Helper()
	key, err := canonicalOutputPath(path)
	if err != nil {
		t.Fatal(err)
	}
	return key
}

func TestOutputLockSerializesSymlinkAliases(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	realDir := filepath.Join(dir, "real")
	if err := os.MkdirAll(realDir, 0o755); err != nil {
		t.Fatal(err)
	}
	linkDir := filepath.Join(dir, "link")
	if err := os.Symlink(realDir, linkDir); err != nil {
		if runtime.GOOS == "windows" {
			t.Skipf("symlink unsupported on Windows without privilege: %v", err)
		}
		t.Fatal(err)
	}
	synctest.Test(t, func(t *testing.T) {
		table := &outputLockTable{}
		unlock, err := table.acquireContext(context.Background(), filepath.Join(realDir, "song.m4a"))
		if err != nil {
			t.Fatal(err)
		}
		acquired := make(chan func(), 1)
		go func() {
			second, _ := table.acquireContext(context.Background(), filepath.Join(linkDir, "song.m4a"))
			acquired <- second
		}()
		synctest.Wait()
		select {
		case second := <-acquired:
			second()
			t.Fatal("symlink alias bypassed output lock")
		default:
		}
		unlock()
		synctest.Wait()
		select {
		case second := <-acquired:
			second()
		default:
			t.Fatal("symlink alias did not acquire after release")
		}
	})
}

func TestCanonicalOutputPathDoesNotChangeWhenFileSymlinkIsRemoved(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	target := filepath.Join(dir, "target.m4a")
	if err := os.WriteFile(target, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	outPath := filepath.Join(dir, "song.m4a")
	if err := os.Symlink(target, outPath); err != nil {
		if runtime.GOOS == "windows" {
			t.Skipf("symlink unsupported on Windows without privilege: %v", err)
		}
		t.Fatal(err)
	}
	before, err := canonicalOutputPath(outPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(outPath); err != nil {
		t.Fatal(err)
	}
	after, err := canonicalOutputPath(outPath)
	if err != nil {
		t.Fatal(err)
	}
	if before != after {
		t.Fatalf("output lock key changed after removing final symlink: %q -> %q", before, after)
	}
}
