//go:build !windows

package media

import (
	"errors"
	"syscall"
)

func isCrossDeviceRenameError(err error) bool {
	return errors.Is(err, syscall.EXDEV)
}

func isTransientReplaceError(error) bool { return false }
