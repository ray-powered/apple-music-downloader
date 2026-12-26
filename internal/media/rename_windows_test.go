//go:build windows

package media

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"testing/synctest"
	"time"
)

func TestCommitToOutputCancellationDuringRetry(t *testing.T) {
	t.Parallel()
	for _, path := range []string{"forced download", "cross-volume copy"} {
		t.Run(path, func(t *testing.T) {
			t.Parallel()
			f := newReplaceFixture(t)
			// A Windows read handle without FILE_SHARE_DELETE prevents the
			// first replacement. Release it only after cancelling the retry.
			held, err := os.Open(f.outPath)
			if err != nil {
				t.Fatal(err)
			}
			defer held.Close()
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				done := make(chan error, 1)
				go func() {
					if path == "forced download" {
						done <- f.forcedDownload(t, ctx, noopStage)
						return
					}
					// Only the first, cross-volume rename is simulated.
					_, err := commitToOutput(ctx, f.staged, f.outPath, nil, func(string, string) error {
						return errNotSameDevice
					}, nil)
					done <- err
				}()
				synctest.Wait()
				select {
				case err := <-done:
					t.Fatalf("expected a retry with the destination open, got %v", err)
				default:
				}
				atCancel := time.Now()
				cancel()
				if err := held.Close(); err != nil {
					t.Fatal(err)
				}
				if err := <-done; !errors.Is(err, context.Canceled) {
					t.Errorf("cancel during replacement retry: got %v, want context.Canceled", err)
				}
				if waited := time.Since(atCancel); waited != 0 {
					t.Errorf("cancellation waited for the retry timer (%v)", waited)
				}
			})
			f.assertFolder(t, f.old)
		})
	}
}

func TestRenameReplaceRetriesTransientWindowsContention(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		for _, errno := range []syscall.Errno{errAccessDenied, errSharingViolation} {
			calls := 0
			start := time.Now()
			err := renameReplaceWith(t.Context(), "src.part", "dst.m4a", func(oldPath, newPath string) error {
				calls++
				if calls <= 3 {
					return &os.LinkError{Op: "rename", Old: oldPath, New: newPath, Err: errno}
				}
				return nil
			})
			if err != nil || calls != 4 || time.Since(start) != 7*time.Millisecond {
				t.Fatalf("errno=%#x: err=%v calls=%d waited=%v", errno, err, calls, time.Since(start))
			}
		}

		// Persistent permission failure still surfaces after 5 bounded retries.
		calls := 0
		err := renameReplaceWith(t.Context(), "src.part", "dst.m4a", func(oldPath, newPath string) error {
			calls++
			return &os.LinkError{Op: "rename", Old: oldPath, New: newPath, Err: errAccessDenied}
		})
		if !errors.Is(err, errAccessDenied) || calls != 6 {
			t.Fatalf("persistent ERROR_ACCESS_DENIED: err=%v calls=%d, want 6", err, calls)
		}
	})
}

func TestIsCrossDeviceRenameErrorWindows(t *testing.T) {
	t.Parallel()

	// Win32 ERROR_NOT_SAME_DEVICE (17 / 0x11) wrapped in *os.LinkError, matching
	// what MoveFileExW returns when moving between drive letters or volumes.
	notSameDevice := &os.LinkError{
		Op:  "rename",
		Old: `C:\Users\alice\AppData\Local\AMDL\tmp\flat-1.m4a`,
		New: `D:\Music\01. Track.m4a`,
		Err: syscall.Errno(0x11),
	}
	if !isCrossDeviceRenameError(notSameDevice) {
		t.Fatalf("isCrossDeviceRenameError(%v) = false, want true", notSameDevice)
	}

	// Unrelated Win32 errors (e.g. ERROR_FILE_NOT_FOUND = 2) must not trigger copy fallback.
	notFound := &os.LinkError{
		Op:  "rename",
		Old: `C:\missing.m4a`,
		New: `D:\Music\01. Track.m4a`,
		Err: syscall.Errno(0x2),
	}
	if isCrossDeviceRenameError(notFound) {
		t.Fatalf("isCrossDeviceRenameError(%v) = true, want false", notFound)
	}
}

func TestFinalizeToOutputWindowsNotSameDeviceFallback(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	src := filepath.Join(dir, "flat-win.m4a")
	dst := filepath.Join(dir, "out", "01. Track.m4a")
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		t.Fatal(err)
	}
	want := []byte("windows cross-drive payload")
	if err := os.WriteFile(src, want, 0o600); err != nil {
		t.Fatal(err)
	}

	err := finalizeToOutputWithRename(src, dst, nil, func(oldPath, newPath string) error {
		return &os.LinkError{Op: "rename", Old: oldPath, New: newPath, Err: syscall.Errno(0x11)}
	})
	if err != nil {
		t.Fatalf("finalizeToOutputWithRename with ERROR_NOT_SAME_DEVICE: %v", err)
	}
	got, err := os.ReadFile(dst)
	if err != nil {
		t.Fatalf("read dst: %v", err)
	}
	if string(got) != string(want) {
		t.Fatalf("dst content = %q, want %q", got, want)
	}
}
