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
	_, err := commitToOutputWithOps(ctx, f.staged, f.outPath, nil, renameReplace, nil, ops)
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
			rename := renameReplace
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
		err := renameReplace(src, dst)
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
