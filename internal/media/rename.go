package media

import (
	"context"
	"os"
	"time"
)

func replaceFile(ctx context.Context, src, dst string) error {
	return renameReplaceWith(ctx, src, dst, nil)
}

// rename is a single OS attempt, never a nested retry loop. The commit
// tests substitute only the first move to exercise the cross-volume path.
func renameReplaceWith(ctx context.Context, src, dst string, rename func(string, string) error) error {
	if rename == nil {
		rename = os.Rename
	}
	delay := time.Millisecond
	for attempt := 0; ; attempt++ {
		// A timer and cancellation can become ready together. Once the OS
		// succeeds the file is visible, so a late cancel cannot undo it.
		if err := ctx.Err(); err != nil {
			return err
		}
		err := rename(src, dst)
		if err == nil || attempt >= 5 || !isTransientReplaceError(err) {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(delay):
		}
		delay *= 2
	}
}
