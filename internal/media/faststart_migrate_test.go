package media

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestFaststartMigrateTailToGoldenAndIdempotent(t *testing.T) {
	t.Parallel()

	payload := bytes.Repeat([]byte{0xde, 0xad, 0xbe, 0xef}, 4096)
	rawTail := metadataTestMP4(payload, false)

	dir := t.TempDir()
	path := filepath.Join(dir, "01. Track.m4a")
	if err := os.WriteFile(path, rawTail, 0o644); err != nil {
		t.Fatal(err)
	}
	origMod := time.Date(2024, 5, 12, 8, 30, 0, 0, time.UTC)
	if err := os.Chtimes(path, origMod, origMod); err != nil {
		t.Fatal(err)
	}

	probe, err := ProbeFaststart(path)
	if err != nil {
		t.Fatalf("ProbeFaststart: %v", err)
	}
	if probe.Status != FaststartNeedsMigration {
		t.Fatalf("probe.Status = %q, want %q", probe.Status, FaststartNeedsMigration)
	}
	if probe.MdatSize != int64(len(payload)) {
		t.Fatalf("probe.MdatSize = %d, want %d", probe.MdatSize, len(payload))
	}

	res, err := MigrateFileToFaststart(context.Background(), path, FaststartMigrateOptions{
		PreserveModTime: true,
	})
	if err != nil {
		t.Fatalf("MigrateFileToFaststart: %v", err)
	}
	if !res.Migrated || res.Status != FaststartCompliant {
		t.Fatalf("unexpected result: %+v", res)
	}
	if res.NewSize <= res.OldSize {
		t.Fatalf("expected NewSize (%d) > OldSize (%d) due to 16 KiB free slot", res.NewSize, res.OldSize)
	}

	// Verify exact mtime preservation.
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if !st.ModTime().UTC().Equal(origMod) {
		t.Fatalf("ModTime = %v, want %v", st.ModTime().UTC(), origMod)
	}

	// Verify nested tag padding and byte-identical media.
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	boxes, err := readTopLevelMP4Boxes(f, st.Size())
	if err != nil {
		t.Fatalf("readTopLevelMP4Boxes: %v", err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := tagPaddingSize(t, raw, boxes); got != faststartFreePaddingBytes {
		t.Fatalf("free box size = %d, want %d", got, faststartFreePaddingBytes)
	}
	gotPayload := make([]byte, len(payload))
	if _, err := f.ReadAt(gotPayload, boxes[2].start+boxes[2].headerSize); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(gotPayload, payload) {
		t.Fatalf("migrated mdat payload mismatch")
	}

	// Re-running must be a fast idempotent no-op.
	res2, err := MigrateFileToFaststart(context.Background(), path, FaststartMigrateOptions{PreserveModTime: true})
	if err != nil {
		t.Fatalf("second MigrateFileToFaststart: %v", err)
	}
	if res2.Migrated || res2.Status != FaststartCompliant {
		t.Fatalf("second run should be no-op, got %+v", res2)
	}
}

func TestFaststartMigrateUnsupportedGuards(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()

	// 1. Symlink must be skipped without modifying the link or its target.
	t.Run("symlink", func(t *testing.T) {
		target := filepath.Join(dir, "target.m4a")
		if err := os.WriteFile(target, metadataTestMP4(bytes.Repeat([]byte{0x11}, 256), false), 0o644); err != nil {
			t.Fatal(err)
		}
		link := filepath.Join(dir, "link.m4a")
		if err := os.Symlink(target, link); err != nil {
			t.Skipf("symlink unsupported: %v", err)
		}
		probe, err := ProbeFaststart(link)
		if err != nil {
			t.Fatalf("ProbeFaststart(symlink): %v", err)
		}
		if probe.Status != FaststartUnsupported || probe.Reason != "symlink" {
			t.Fatalf("symlink probe = %+v, want unsupported/symlink", probe)
		}
		res, err := MigrateFileToFaststart(context.Background(), link, FaststartMigrateOptions{})
		if err != nil || res.Migrated || res.Status != FaststartUnsupported {
			t.Fatalf("symlink migrate = (%+v, %v), want skipped", res, err)
		}
	})

	// 2. Non-MP4 file.
	nonMP4 := filepath.Join(dir, "notes.m4a")
	if err := os.WriteFile(nonMP4, []byte("not an mp4 file at all"), 0o644); err != nil {
		t.Fatal(err)
	}
	probe, err := ProbeFaststart(nonMP4)
	if err != nil || probe.Status != FaststartUnsupported || probe.Reason != "not_mp4" {
		t.Fatalf("non-mp4 probe = (%+v, %v)", probe, err)
	}

	// 3. Fragmented MP4 (has moof box).
	frag := filepath.Join(dir, "frag.m4a")
	fragBytes := append(metadataTestMP4(bytes.Repeat([]byte{0x22}, 64), false), mp4Box("moof", make([]byte, 16))...)
	if err := os.WriteFile(frag, fragBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	probe, err = ProbeFaststart(frag)
	if err != nil || probe.Status != FaststartUnsupported || probe.Reason != "fragmented" {
		t.Fatalf("fragmented probe = (%+v, %v)", probe, err)
	}

	// 4. Disk space guard aborts cleanly without mutating the source file.
	tail := filepath.Join(dir, "tail.m4a")
	rawTail := metadataTestMP4(bytes.Repeat([]byte{0x33}, 512), false)
	if err := os.WriteFile(tail, rawTail, 0o644); err != nil {
		t.Fatal(err)
	}
	_, err = MigrateFileToFaststart(context.Background(), tail, FaststartMigrateOptions{
		MinFreeSpaceBuffer: 64 << 20,
		FreeSpaceFn:        func(string) (uint64, error) { return 1024, nil },
	})
	if !errors.Is(err, ErrInsufficientDiskSpace) {
		t.Fatalf("expected ErrInsufficientDiskSpace, got %v", err)
	}
	after, err := os.ReadFile(tail)
	if err != nil || !bytes.Equal(after, rawTail) {
		t.Fatalf("source file changed after disk-space abort")
	}

	// 5. Cancelled context aborts before touching file.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := MigrateFileToFaststart(ctx, tail, FaststartMigrateOptions{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
}
