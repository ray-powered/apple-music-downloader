package media

import (
	"context"
	"errors"
	"os"
	"syscall"
	"testing"

	"amdl/internal/limits"
)

func TestCommitToOutputExpiredBeforePreparation(t *testing.T) {
	t.Parallel()
	f := newReplaceFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), 0)
	defer cancel()
	synced := false
	ops := commitFileOps{syncFile: func(file *os.File) error {
		synced = true
		return file.Sync()
	}}
	_, err := commitToOutputWithOps(ctx, f.staged, f.outPath, nil, os.Rename, nil, ops)
	if !errors.Is(err, context.DeadlineExceeded) || synced {
		t.Errorf("expired commit: err=%v, synced=%v, want deadline exceeded before sync", err, synced)
	}
	f.assertFolder(t, f.old)
}

func TestCommitToOutputCancelledDuringSync(t *testing.T) {
	t.Parallel()
	for name, crossFS := range map[string]bool{"same filesystem": false, "cross filesystem": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newReplaceFixture(t)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			limit := limits.NewSemaphore(1)
			rename := os.Rename
			if crossFS {
				rename = func(string, string) error { return syscall.EXDEV }
			}
			ops := commitFileOps{syncFile: func(file *os.File) error {
				// On EXDEV, wait until the destination-side copy is on disk.
				err := file.Sync()
				if !crossFS || file.Name() != f.staged {
					cancel()
				}
				return err
			}}
			_, err := commitToOutputWithOps(ctx, f.staged, f.outPath, limit, rename, nil, ops)
			if !errors.Is(err, context.Canceled) {
				t.Errorf("commit after canceled sync = %v, want context.Canceled", err)
			}
			if limit.Load() != 0 {
				t.Error("canceled commit leaked a permit")
			}
			f.assertFolder(t, f.old)
		})
	}
}

func TestCommitToOutputCancellationAfterRenameKeepsSuccess(t *testing.T) {
	t.Parallel()
	f := newReplaceFixture(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	_, err := commitToOutput(ctx, f.staged, f.outPath, nil, func(src, dst string) error {
		err := os.Rename(src, dst)
		cancel()
		return err
	}, nil)
	if err != nil {
		t.Fatalf("commit after successful rename: %v", err)
	}
	got, err := os.ReadFile(f.outPath)
	if err != nil || string(got) != "new audio" {
		t.Fatalf("committed output = %q, %v", got, err)
	}
}

// An unchanged embedded tag is not a commit. Seed a real tagged track
// so cancellation can exercise the no-op fast path for both formats.
func newLyricsRefreshFixture(t *testing.T, format string) (*replaceFixture, *trackRun) {
	t.Helper()
	embed := format != "sidecars"
	if !embed {
		format = "m4a"
	}
	f := newReplaceFixtureFor(t, format)
	f.d.cfg.Download.EmbedLyrics = embed
	r := newOutputRun(f.d, &recordingReporter{}, false)
	r.lyrics = trackLyrics{embedded: "same tag", lrc: "new lrc", ttml: "new ttml"}
	if !embed {
		return f, r
	}
	seed, write := metadataTestMP4([]byte("audio"), false), writeMP4LyricsWithLimit
	if format == "flac" {
		seed, write = buildTinyValidFLACSeed(), rewriteFLACLyrics
	}
	if err := os.WriteFile(f.outPath, seed, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := write(t.Context(), f.outPath, r.lyrics.embedded, nil); err != nil {
		t.Fatal(err)
	}
	audio, err := os.ReadFile(f.outPath)
	if err != nil {
		t.Fatal(err)
	}
	f.old[f.outPath] = string(audio)
	return f, r
}

func TestLyricsOnlyCancellationDuringStagingPreservesSidecars(t *testing.T) {
	t.Parallel()
	for _, format := range []string{"sidecars", "m4a", "flac"} {
		t.Run(format, func(t *testing.T) {
			t.Parallel()
			f, r := newLyricsRefreshFixture(t, format)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			r.media = &tagSpyMedia{mediaBackend: f.media, onStageFile: func(string, []byte) { cancel() }}
			if err := r.writeLyrics(ctx, f.outPath); !errors.Is(err, context.Canceled) {
				t.Errorf("cancelled lyrics refresh returned %v, want context.Canceled", err)
			}
			f.assertFolder(t, f.old)
		})
	}
}

func TestForcedRedownloadCancelledAfterCommitFinishesSidecars(t *testing.T) {
	t.Parallel()
	f := newReplaceFixture(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	f.media.afterCommit = cancel
	if err := f.forcedDownload(t, ctx, noopStage); err != nil || ctx.Err() == nil {
		t.Fatalf("cancel after audio commit: err=%v, ctx.Err()=%v", err, ctx.Err())
	}
	f.assertFolder(t, map[string]string{
		f.outPath:                            "new audio",
		lyricsSidecarPath(f.outPath, "lrc"):  "[00:01.00]new",
		lyricsSidecarPath(f.outPath, "ttml"): "<tt>new</tt>",
	})
}
