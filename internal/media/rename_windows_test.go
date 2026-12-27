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

// A Windows read handle without FILE_SHARE_DELETE prevents replacement.
// Release it only after the caller cancels during the retry timer.
func cancelDuringWindowsRetry(t *testing.T, path string, publish func(context.Context) error) error {
	t.Helper()
	held, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	var result error
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		done := make(chan error, 1)
		go func() { done <- publish(ctx) }()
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
		result = <-done
		if waited := time.Since(atCancel); errors.Is(result, context.Canceled) && waited != 0 {
			t.Errorf("cancellation waited for the retry timer (%v)", waited)
		}
	})
	return result
}

func TestCommitToOutputCancellationDuringRetry(t *testing.T) {
	t.Parallel()
	for _, path := range []string{"forced download", "cross-volume copy"} {
		t.Run(path, func(t *testing.T) {
			t.Parallel()
			f := newReplaceFixture(t)
			err := cancelDuringWindowsRetry(t, f.outPath, func(ctx context.Context) error {
				if path == "forced download" {
					return f.forcedDownload(t, ctx, noopStage)
				}
				// Only the initial cross-volume error is simulated.
				_, err := commitToOutput(ctx, f.staged, f.outPath, nil, func(string, string) error {
					return errNotSameDevice
				}, nil)
				return err
			})
			if !errors.Is(err, context.Canceled) {
				t.Errorf("cancel during replacement retry: got %v, want context.Canceled", err)
			}
			f.assertFolder(t, f.old)
		})
	}
}

func TestLyricsOnlyCancellationDuringRetry(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, format, blocked string }{
		{"lrc", "sidecars", "lrc"},
		{"ttml", "sidecars", "ttml"},
		{"unchanged_m4a", "m4a", "lrc"},
		{"unchanged_flac", "flac", "lrc"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f, r := newLyricsRefreshFixture(t, tc.format)
			err := cancelDuringWindowsRetry(t, lyricsSidecarPath(f.outPath, tc.blocked), func(ctx context.Context) error {
				return r.writeLyrics(ctx, f.outPath)
			})
			if tc.blocked == "lrc" {
				if !errors.Is(err, context.Canceled) {
					t.Errorf("cancel before first sidecar: got %v, want context.Canceled", err)
				}
				f.assertFolder(t, f.old)
				return
			}
			// LRC is already visible when TTML blocks. Finish both.
			if err != nil {
				t.Fatal(err)
			}
			f.assertFolder(t, map[string]string{
				f.outPath:                            "old audio",
				lyricsSidecarPath(f.outPath, "lrc"):  "new lrc",
				lyricsSidecarPath(f.outPath, "ttml"): "new ttml",
			})
		})
	}
}

func TestLyricsOnlyCancellationAfterEmbeddedCommit(t *testing.T) {
	t.Parallel()
	for _, format := range []string{"m4a", "flac"} {
		t.Run(format, func(t *testing.T) {
			t.Parallel()
			f, r := newLyricsRefreshFixture(t, format)
			r.lyrics.embedded = "updated tag"
			err := cancelDuringWindowsRetry(t, lyricsSidecarPath(f.outPath, "lrc"), func(ctx context.Context) error {
				return r.writeLyrics(ctx, f.outPath)
			})
			if err != nil {
				t.Fatal(err)
			}
			read := readMP4Lyrics
			if format == "flac" {
				read = readFLACLyrics
			}
			if tag, ok := read(f.outPath); !ok || tag != r.lyrics.embedded {
				t.Fatalf("embedded lyrics = %q, ok=%v", tag, ok)
			}
			for _, kind := range []string{"lrc", "ttml"} {
				got, err := os.ReadFile(lyricsSidecarPath(f.outPath, kind))
				if err != nil || string(got) != r.lyrics.sidecar(kind) {
					t.Errorf("sidecar %s = %q, err=%v", kind, got, err)
				}
			}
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

	_, err := commitToOutput(t.Context(), src, dst, nil, func(oldPath, newPath string) error {
		return &os.LinkError{Op: "rename", Old: oldPath, New: newPath, Err: syscall.Errno(0x11)}
	}, nil)
	if err != nil {
		t.Fatalf("commitToOutput with ERROR_NOT_SAME_DEVICE: %v", err)
	}
	got, err := os.ReadFile(dst)
	if err != nil {
		t.Fatalf("read dst: %v", err)
	}
	if string(got) != string(want) {
		t.Fatalf("dst content = %q, want %q", got, want)
	}
}
