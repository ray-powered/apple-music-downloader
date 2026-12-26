package media

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestIsCrossDeviceRenameError(t *testing.T) {
	t.Parallel()

	linkEXDEV := &os.LinkError{Op: "rename", Old: "a", New: "b", Err: syscall.EXDEV}
	if !isCrossDeviceRenameError(linkEXDEV) {
		t.Fatalf("isCrossDeviceRenameError(%v) = false, want true", linkEXDEV)
	}
	if isCrossDeviceRenameError(nil) {
		t.Fatal("isCrossDeviceRenameError(nil) = true, want false")
	}
	if isCrossDeviceRenameError(os.ErrPermission) {
		t.Fatal("isCrossDeviceRenameError(os.ErrPermission) = true, want false")
	}
	if isCrossDeviceRenameError(&os.LinkError{Op: "rename", Old: "a", New: "b", Err: os.ErrNotExist}) {
		t.Fatal("isCrossDeviceRenameError(ENOENT) = true, want false")
	}
}

func TestFinalizeToOutputWithRenameFallbackAndPropagate(t *testing.T) {
	t.Parallel()

	t.Run("cross-device rename falls back to copyIntoPlace", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		src := filepath.Join(dir, "flat-123.m4a")
		dst := filepath.Join(dir, "out", "01. Track.m4a")
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			t.Fatal(err)
		}
		want := []byte("cross-device fallback payload")
		if err := os.WriteFile(src, want, 0o600); err != nil {
			t.Fatal(err)
		}
		_, err := commitToOutput(t.Context(), src, dst, nil, func(oldPath, newPath string) error {
			return &os.LinkError{Op: "rename", Old: oldPath, New: newPath, Err: syscall.EXDEV}
		}, nil)
		if err != nil {
			t.Fatalf("commitToOutput: %v", err)
		}
		got, err := os.ReadFile(dst)
		if err != nil {
			t.Fatalf("read dst: %v", err)
		}
		if string(got) != string(want) {
			t.Fatalf("dst content = %q, want %q", got, want)
		}
	})

	t.Run("non-cross-device rename error is returned directly", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		src := filepath.Join(dir, "flat-456.m4a")
		dst := filepath.Join(dir, "out", "02. Track.m4a")
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(src, []byte("payload"), 0o600); err != nil {
			t.Fatal(err)
		}
		boom := &os.LinkError{Op: "rename", Old: src, New: dst, Err: os.ErrPermission}
		_, err := commitToOutput(t.Context(), src, dst, nil, func(string, string) error {
			return boom
		}, nil)
		if !errors.Is(err, os.ErrPermission) {
			t.Fatalf("commitToOutput err = %v, want os.ErrPermission", err)
		}
		if _, statErr := os.Stat(dst); !errors.Is(statErr, os.ErrNotExist) {
			t.Fatalf("dst should not exist after non-cross-device rename failure, stat err = %v", statErr)
		}
	})
}
