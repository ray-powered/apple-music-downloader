package media

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
	"unicode/utf8"

	"amdl/internal/applemusic"
	"amdl/internal/config"
	"amdl/internal/domain"
	"amdl/internal/jobs"
)

// On Windows os.Stat may look up the file ID lazily, after the path has
// been replaced. Snapshot the ID now and release the handle before writing.
func snapshotFileInfo(t *testing.T, path string) os.FileInfo {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	info, err := f.Stat()
	if closeErr := f.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	if err != nil {
		t.Fatal(err)
	}
	return info
}

func TestHandleExistingOutputAdoptsOrReplaces(t *testing.T) {
	t.Parallel()
	newExisting := func(t *testing.T) string {
		t.Helper()
		outPath := filepath.Join(t.TempDir(), "track.m4a")
		if err := os.WriteFile(outPath, []byte("existing"), 0o644); err != nil {
			t.Fatal(err)
		}
		return outPath
	}
	cfg := config.Default()
	cfg.Download.TempDir = t.TempDir()

	t.Run("a file at the target is adopted", func(t *testing.T) {
		d := newTestDownloader(&Downloader{cfg: cfg})
		reporter := &recordingReporter{}
		outPath := newExisting(t)
		run := newOutputRun(d, reporter, false)
		skip, err := run.handleExistingOutput(context.Background(), outPath)
		if err != nil || !skip {
			t.Fatalf("skip = %v, err = %v, want skip without error", skip, err)
		}
		if run.item.Status != domain.ItemSkipped || run.item.FileSize != int64(len("existing")) {
			t.Fatalf("item = %q, %d bytes, want skipped with the file's size", run.item.Status, run.item.FileSize)
		}
		if _, statErr := os.Stat(outPath); statErr != nil {
			t.Fatalf("existing file was touched: %v", statErr)
		}
	})

	t.Run("a slot done before redownloads and keeps the old file until it is replaced", func(t *testing.T) {
		d := newTestDownloader(&Downloader{cfg: cfg})
		reporter := &recordingReporter{}
		outPath := newExisting(t)
		run := newOutputRun(d, reporter, true)
		skip, err := run.handleExistingOutput(context.Background(), outPath)
		if err != nil || skip {
			t.Fatalf("skip = %v, err = %v, want a download without error", skip, err)
		}
		if got, readErr := os.ReadFile(outPath); readErr != nil || string(got) != "existing" {
			t.Fatalf("old output = %q (err %v), want it kept until the new copy replaces it", got, readErr)
		}
	})
}

func TestExistingOutputIsRecordedAbsolute(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	if err := os.WriteFile("track.m4a", []byte("existing"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	cfg.Download.TempDir = t.TempDir()
	d := newTestDownloader(&Downloader{cfg: cfg})
	run := newOutputRun(d, &recordingReporter{}, false)
	if _, err := run.handleExistingOutput(context.Background(), "track.m4a"); err != nil {
		t.Fatal(err)
	}
	// The stored path, not only the API's view of it, is absolute: the
	// next start may run from another directory.
	if !filepath.IsAbs(run.item.OutputPath) || filepath.Base(run.item.OutputPath) != "track.m4a" {
		t.Fatalf("OutputPath = %q, want the file's absolute path", run.item.OutputPath)
	}
}

func TestWriteFileAtomicLeavesOnlyTheFinishedFile(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, "cover.jpg")
	if err := os.WriteFile(path, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := writeFileAtomic(t.Context(), path, []byte("new cover")); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil || string(got) != "new cover" {
		t.Fatalf("cover = %q (err %v), want the new bytes", got, err)
	}
	assertMode0644(t, path)
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("directory holds %d entries, want only the cover", len(entries))
	}

	// A write that cannot be renamed into place (the target is a directory)
	// fails and leaves no temp file behind.
	blocked := filepath.Join(dir, "artist.jpg")
	if err := os.Mkdir(blocked, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := writeFileAtomic(t.Context(), blocked, []byte("x")); err == nil {
		t.Fatal("writing over a directory succeeded")
	}
	entries, _ = os.ReadDir(dir)
	if len(entries) != 2 {
		t.Fatalf("directory holds %v after a failed write, want no leftover temp file", entries)
	}
}

func TestLyricsSidecarsAreWrittenNextToTheTrack(t *testing.T) {
	t.Parallel()
	cfg := config.Default()
	cfg.Download.LyricsFiles = []string{"lrc", "ttml"}
	cfg.Download.CheckIntegrity = false
	d := newTestDownloader(&Downloader{cfg: cfg})
	staged := filepath.Join(t.TempDir(), "flat.m4a")
	if err := os.WriteFile(staged, []byte("tagged audio"), 0o600); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "Album", "01. Song.m4a")
	err := d.finalizeTrackOutput(context.Background(), sidecarOnlyMedia{realMedia{d: d}}, trackOutput{
		item: &domain.JobItem{ID: "item-1"}, song: applemusic.Song{Name: "Song"}, codec: "aac",
		lyrics: trackLyrics{lrc: "[00:01.00]line", ttml: "<tt/>"}, staged: stagedFile{path: staged}, outPath: out, labels: enhancedOutputLabels,
	}, noopStage)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(filepath.Join(filepath.Dir(out), "01. Song.ttml")); err != nil || string(got) != "<tt/>" {
		t.Fatalf("ttml sidecar = %q (err %v), want the TTML next to the track", got, err)
	}
	if got, err := os.ReadFile(filepath.Join(filepath.Dir(out), "01. Song.lrc")); err != nil || string(got) != "[00:01.00]line" {
		t.Fatalf("lrc sidecar = %q (err %v), want the LRC next to the track", got, err)
	}
	if got, err := os.ReadFile(out); err != nil || string(got) != "tagged audio" {
		t.Fatalf("track = %q (err %v), want the committed staged file", got, err)
	}
}

// With embed_lyrics off the tag gets no lyrics, even while a sidecar is written.
func TestEmbedLyricsOffKeepsLyricsOutOfTheTag(t *testing.T) {
	t.Parallel()
	cfg := config.Default()
	cfg.Download.EmbedLyrics = false
	cfg.Download.LyricsFiles = []string{"lrc"}
	cfg.Download.CheckIntegrity = false
	d := newTestDownloader(&Downloader{cfg: cfg})
	staged := filepath.Join(t.TempDir(), "flat.m4a")
	if err := os.WriteFile(staged, []byte("tagged audio"), 0o600); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "Album", "01. Song.m4a")
	media := &tagRecordingMedia{realMedia: realMedia{d: d}}
	err := d.finalizeTrackOutput(context.Background(), media, trackOutput{
		item: &domain.JobItem{ID: "item-1"}, song: applemusic.Song{Name: "Song"}, codec: "aac",
		lyrics: trackLyrics{embedded: "must not be tagged", lrc: "[00:01.00]line", ttml: "<tt/>"}, staged: stagedFile{path: staged}, outPath: out, labels: enhancedOutputLabels,
	}, noopStage)
	if err != nil {
		t.Fatal(err)
	}
	if !media.tagged || media.taggedLyrics != "" {
		t.Fatalf("tag called = %v with lyrics %q, want a tag without lyrics", media.tagged, media.taggedLyrics)
	}
	if got, err := os.ReadFile(filepath.Join(filepath.Dir(out), "01. Song.lrc")); err != nil || string(got) != "[00:01.00]line" {
		t.Fatalf("lrc sidecar = %q (err %v), want it written", got, err)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(out), "01. Song.ttml")); !os.IsNotExist(err) {
		t.Fatalf("ttml sidecar stat err = %v, want none when lyrics_files lacks ttml", err)
	}
}

// sidecarOnlyMedia skips tagging, which needs a real MP4.
type sidecarOnlyMedia struct{ realMedia }

// tagRecordingMedia records what tagging was asked to embed instead of
// tagging, which needs a real MP4.
type tagRecordingMedia struct {
	realMedia
	tagged       bool
	taggedLyrics string
}

func (m *tagRecordingMedia) tag(_ context.Context, _ stagedFile, _ applemusic.Song, lyrics string, _ []byte) error {
	m.tagged, m.taggedLyrics = true, lyrics
	return nil
}

func (sidecarOnlyMedia) tag(context.Context, stagedFile, applemusic.Song, string, []byte) error {
	return nil
}

func noopStage(domain.ItemStatus, string, func(*domain.ItemProgress)) {}

// overwriteDownload runs the output steps of a download that finds a file at
// its target in a slot that was never done, with download.overwrite_existing
// on: the existing check, then finalize, then the sweep after a failure.
func (f *replaceFixture) overwriteDownload(t *testing.T) error {
	t.Helper()
	f.d.cfg.Download.OverwriteExisting = true
	run := newOutputRun(f.d, &recordingReporter{}, false)
	skip, err := run.handleExistingOutput(context.Background(), f.outPath)
	if err != nil || skip {
		t.Fatalf("handleExistingOutput = skip %v, err %v, want a replacing download", skip, err)
	}
	item := run.item
	err = f.d.finalizeTrackOutput(context.Background(), f.media, trackOutput{
		item: &item, song: applemusic.Song{Name: "Song"}, codec: "alac",
		lyrics: trackLyrics{lrc: "[00:01.00]new", ttml: "<tt>new</tt>"}, staged: stagedFile{path: f.staged}, outPath: f.outPath, labels: enhancedOutputLabels,
	}, noopStage)
	if err != nil {
		f.media.discardOutput(f.outPath)
	}
	return err
}

// With overwrite_existing on, a file found at the target is replaced, with
// its sidecars, once the new copy is complete; a download that fails first
// leaves it byte-identical.
func TestOverwriteExistingReplacesAFoundFile(t *testing.T) {
	t.Parallel()
	t.Run("success", func(t *testing.T) {
		f := newReplaceFixture(t)
		if err := f.overwriteDownload(t); err != nil {
			t.Fatal(err)
		}
		f.assertFolder(t, map[string]string{
			f.outPath:                            "new audio",
			lyricsSidecarPath(f.outPath, "lrc"):  "[00:01.00]new",
			lyricsSidecarPath(f.outPath, "ttml"): "<tt>new</tt>",
		})
	})
	t.Run("failure", func(t *testing.T) {
		f := newReplaceFixture(t)
		f.media.commitErr = errors.New("disk full")
		if err := f.overwriteDownload(t); err == nil {
			t.Fatal("download succeeded, want the injected failure")
		}
		f.assertFolder(t, f.old)
	})
}

func TestFinalizeToOutputSameFilesystemRenames(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	src := filepath.Join(dir, "flat-123.m4a")
	dst := filepath.Join(dir, "sub", "Song.m4a")
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		t.Fatal(err)
	}
	want := []byte("finished tagged audio")
	// Staging uses os.CreateTemp (0600); write src with that mode so the test
	// proves finalizeToOutput upgrades the finished file to world-readable 0644.
	if err := os.WriteFile(src, want, 0o600); err != nil {
		t.Fatal(err)
	}

	if err := finalizeToOutput(t.Context(), src, dst, nil); err != nil {
		t.Fatalf("finalizeToOutput: %v", err)
	}
	got, err := os.ReadFile(dst)
	if err != nil {
		t.Fatalf("read dst: %v", err)
	}
	if string(got) != string(want) {
		t.Fatalf("dst content = %q, want %q", got, want)
	}
	// A same-filesystem finalize is a rename, so the staged source is consumed.
	if _, err := os.Stat(src); !os.IsNotExist(err) {
		t.Fatalf("src still present after rename (err=%v)", err)
	}
	assertMode0644(t, dst)
}

func TestCopyIntoPlaceLeavesCompleteFileAndKeepsSource(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	src := filepath.Join(dir, "flat-abc.m4a")
	dst := filepath.Join(dir, "out", "Track.m4a")
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		t.Fatal(err)
	}
	want := []byte("cross-device payload")
	if err := os.WriteFile(src, want, 0o644); err != nil {
		t.Fatal(err)
	}

	// copyIntoPlace is the cross-filesystem branch of finalizeToOutput; exercise
	// it directly (a real EXDEV needs two filesystems).
	if _, _, err := copyIntoPlace(t.Context(), src, dst, commitFileOps{}); err != nil {
		t.Fatalf("copyIntoPlace: %v", err)
	}
	got, err := os.ReadFile(dst)
	if err != nil {
		t.Fatalf("read dst: %v", err)
	}
	if string(got) != string(want) {
		t.Fatalf("dst content = %q, want %q", got, want)
	}
	// The intermediate staging file must be gone (renamed into place), not
	// orphaned. Its name carries a per-call uniquifier, so scan for the suffix
	// rather than stat'ing one fixed name.
	entries, err := os.ReadDir(filepath.Dir(dst))
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasSuffix(entry.Name(), partSuffix) {
			t.Fatalf("staging file %s still present after copyIntoPlace", entry.Name())
		}
	}
	// The copy path leaves the source for the caller's temp cleanup to remove.
	if _, err := os.Stat(src); err != nil {
		t.Fatalf("src should remain after copy, got err=%v", err)
	}
}

func TestCopyIntoPlaceWithSizePreservesModeAndExactByteCount(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	src := filepath.Join(dir, "flat-xyz.m4a")
	dst := filepath.Join(dir, "out", "Track.m4a")
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		t.Fatal(err)
	}
	want := bytes.Repeat([]byte("audio-frame-"), 1024)
	if err := os.WriteFile(src, want, 0o600); err != nil {
		t.Fatal(err)
	}
	written, chmodDone, err := copyIntoPlace(t.Context(), src, dst, commitFileOps{})
	if err != nil {
		t.Fatalf("copyIntoPlaceWithSize: %v", err)
	}
	if written != int64(len(want)) {
		t.Fatalf("written = %d, want %d", written, len(want))
	}
	if runtime.GOOS != "windows" && !chmodDone {
		t.Fatalf("expected fchmod on open staging handle to succeed")
	}
	assertMode0644(t, dst)
}

func TestRemoveStagedFilePartsBatchSweepsMultipleTracks(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	t1 := filepath.Join(dir, "01. One.m4a")
	t2 := filepath.Join(dir, "02. Two.m4a")
	bystander := filepath.Join(dir, "03. Three.m4a.1111111111"+partSuffix)
	orphans := []string{
		t1 + partSuffix,
		t1 + ".1234567890" + partSuffix,
		t2 + ".9876543210" + partSuffix,
	}
	for _, p := range append([]string{t1, t2, bystander}, orphans...) {
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	removeStagedFilePartsBatch([]string{t1, t2})
	for _, p := range orphans {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Fatalf("orphan %s survived batch sweep", filepath.Base(p))
		}
	}
	for _, p := range []string{t1, t2, bystander} {
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("kept file %s removed by batch sweep: %v", filepath.Base(p), err)
		}
	}
}

// TestCopyIntoPlaceConcurrentWritersToSameDestination is the regression test for
// the shared staging file. It drives copyIntoPlace directly rather than through
// ProcessJob: the collision needs two writers inside the EXDEV branch aimed at
// one destination, and reaching that through the public path would mean two
// filesystems plus defeating processOutputLocks, which serialises same-output
// writers in-process. copyIntoPlace is the unit that owns the staging name, so
// that is where the invariant is tested.
//
// With the staging name fixed at dst+".part" every writer truncates the same
// file: the finished dst ends up a mix of two payloads, or the second rename
// fails with ENOENT because the first already moved the shared file away.
func TestCopyIntoPlaceConcurrentWritersToSameDestination(t *testing.T) {
	t.Parallel()
	const (
		writers = 6
		rounds  = 3
		// Large enough that the copies genuinely overlap rather than each
		// finishing inside the goroutine-start jitter.
		payloadSize = 2 << 20
	)
	payloads := make([][]byte, writers)
	for i := range payloads {
		payloads[i] = bytes.Repeat([]byte{byte('A' + i)}, payloadSize)
	}

	for round := range rounds {
		dir := t.TempDir()
		dst := filepath.Join(dir, "out", "Track.m4a")
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			t.Fatal(err)
		}
		srcs := make([]string, writers)
		for i := range srcs {
			srcs[i] = filepath.Join(dir, fmt.Sprintf("flat-%d.m4a", i))
			if err := os.WriteFile(srcs[i], payloads[i], 0o644); err != nil {
				t.Fatal(err)
			}
		}

		errs := make([]error, writers)
		var start, done sync.WaitGroup
		start.Add(1)
		done.Add(writers)
		for i := range writers {
			go func() {
				defer done.Done()
				start.Wait()
				_, _, errs[i] = copyIntoPlace(t.Context(), srcs[i], dst, commitFileOps{})
			}()
		}
		start.Done()
		done.Wait()

		for i, err := range errs {
			if err != nil {
				t.Fatalf("round %d: writer %d: copyIntoPlace: %v", round, i, err)
			}
		}
		got, err := os.ReadFile(dst)
		if err != nil {
			t.Fatalf("round %d: read dst: %v", round, err)
		}
		// Whichever writer renamed last wins, but the winner's bytes must be all
		// that is there — no truncation, no interleaving.
		winner := -1
		for i, want := range payloads {
			if bytes.Equal(got, want) {
				winner = i
				break
			}
		}
		if winner < 0 {
			t.Fatalf("round %d: dst is not any single writer's payload: %d bytes, first byte %q, distinct bytes %q",
				round, len(got), firstByte(got), distinctBytes(got))
		}
		// Every staging file must have been renamed away or removed; none may be
		// left behind in the destination directory.
		entries, err := os.ReadDir(filepath.Dir(dst))
		if err != nil {
			t.Fatal(err)
		}
		for _, entry := range entries {
			if strings.HasSuffix(entry.Name(), partSuffix) {
				t.Fatalf("round %d: staging file %s left behind", round, entry.Name())
			}
		}
	}
}

func firstByte(b []byte) string {
	if len(b) == 0 {
		return ""
	}
	return string(b[:1])
}

func distinctBytes(b []byte) string {
	var seen [256]bool
	out := make([]byte, 0, 8)
	for _, c := range b {
		if !seen[c] {
			seen[c] = true
			out = append(out, c)
			if len(out) == cap(out) {
				break
			}
		}
	}
	return string(out)
}

// A per-call uniquifier makes the staging name longer than the output name, so
// it must not push a name that only just fits past the filesystem's per-component
// limit — that would fail the download after everything else had succeeded.
func TestStagingNameFitsFilesystemLimit(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, base string }{
		{"ascii", strings.Repeat("x", 400) + ".m4a"},
		// Multi-byte, to prove the trim lands on a rune boundary: APFS rejects
		// filenames that are not valid UTF-8.
		{"multibyte", strings.Repeat("é", 200) + ".m4a"},
		{"short", "Track.m4a"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			prefix := stagingPrefix(filepath.Join("/downloads", "album", tc.base))
			// stagingPattern's "*" is replaced by os.CreateTemp with 10 digits.
			longest := len(prefix) + 10 + len(partSuffix)
			if longest > maxStagingNameLen {
				t.Fatalf("staging name can reach %d bytes, limit is %d", longest, maxStagingNameLen)
			}
			if !utf8.ValidString(prefix) {
				t.Fatalf("staging prefix %q is not valid UTF-8", prefix)
			}
			if !strings.HasSuffix(stagingPattern(filepath.Join("/x", tc.base)), "*"+partSuffix) {
				t.Fatal("staging pattern lost its uniquifier or suffix")
			}
		})
	}
}

// The deterministic half of the same regression: the staging name must not be
// derived from the destination alone. A file already sitting at dst+".part" —
// another writer's in-flight staging file — must be neither truncated nor
// renamed away by this copy. Single-goroutine, so it pins the naming rule
// without depending on scheduling.
func TestCopyIntoPlaceDoesNotClaimTheDestinationDerivedName(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	src := filepath.Join(dir, "flat.m4a")
	if err := os.WriteFile(src, []byte("this writer's payload"), 0o644); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(dir, "Track.m4a")
	inFlight := dst + partSuffix
	const otherBytes = "another writer's bytes"
	if err := os.WriteFile(inFlight, []byte(otherBytes), 0o644); err != nil {
		t.Fatal(err)
	}

	if _, _, err := copyIntoPlace(t.Context(), src, dst, commitFileOps{}); err != nil {
		t.Fatalf("copyIntoPlace: %v", err)
	}

	got, err := os.ReadFile(inFlight)
	if err != nil {
		t.Fatalf("copyIntoPlace consumed the destination-derived staging name: %v", err)
	}
	if string(got) != otherBytes {
		t.Fatalf("copyIntoPlace wrote through the destination-derived staging name: %q", got)
	}
	if body, err := os.ReadFile(dst); err != nil || string(body) != "this writer's payload" {
		t.Fatalf("dst = %q (err=%v), want this writer's payload", body, err)
	}
}

func TestCleanupFailedOutputSweepsStagedParts(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	outPath := filepath.Join(dir, "song.m4a")
	removed := []string{
		// Orphan from a build predating the uniquifier.
		outPath + partSuffix,
		outPath + ".1234567890" + partSuffix,
		outPath + ".987654321" + partSuffix,
		filepath.Join(dir, "song.lrc.1234567890"+partSuffix),
	}
	kept := []string{
		// The finished track and its sidecars are not staging files.
		outPath,
		filepath.Join(dir, "song.lrc"),
		filepath.Join(dir, "song.ttml"),
		// A different track downloading concurrently into the same album folder.
		filepath.Join(dir, "other.m4a.1234567890"+partSuffix),
		filepath.Join(dir, "song.m4a.other.m4a"),
		// Not a staging name copyIntoPlace can produce: the uniquifier is the
		// digit run os.CreateTemp writes, so anything else is left alone.
		outPath + ".notauniquifier" + partSuffix,
	}
	for _, path := range append(append([]string{}, removed...), kept...) {
		if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
			t.Fatalf("write %s: %v", path, err)
		}
	}

	cleanupFailedOutput(outPath)

	for _, path := range removed {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("%s still exists after cleanupFailedOutput", filepath.Base(path))
		}
	}
	for _, path := range kept {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("%s should have survived cleanupFailedOutput: %v", filepath.Base(path), err)
		}
	}
}

// safeName leaves "[" and "]" in place, so a bracketed title is a real output
// name — and one filepath.Glob would read as a character class.
func TestCleanupFailedOutputHandlesGlobMetacharactersInTitle(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	outPath := filepath.Join(dir, "Song [Live].m4a")
	staged := outPath + ".1234567890" + partSuffix
	// A glob built from the bracketed name would match this instead.
	bystander := filepath.Join(dir, "Song L.m4a.1234567890"+partSuffix)
	for _, path := range []string{staged, bystander} {
		if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	cleanupFailedOutput(outPath)

	if _, err := os.Stat(staged); !os.IsNotExist(err) {
		t.Fatalf("own staging file survived (err=%v)", err)
	}
	if _, err := os.Stat(bystander); err != nil {
		t.Fatalf("another track's staging file was removed: %v", err)
	}
}

func assertMode0644(t *testing.T, path string) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat %s: %v", path, err)
	}
	if runtime.GOOS == "windows" {
		return
	}
	if perm := info.Mode().Perm(); perm != 0o644 {
		t.Fatalf("%s mode = %o, want 0644", path, perm)
	}
}

// replaceMedia fails the stage a test names, on top of the real backend.
type replaceMedia struct {
	realMedia
	tagErr, commitErr error
	afterCommit       func()
}

func (m replaceMedia) tag(context.Context, stagedFile, applemusic.Song, string, []byte) error {
	return m.tagErr
}

func (m replaceMedia) commit(ctx context.Context, staged stagedFile, outPath string) (int64, error) {
	if m.commitErr != nil {
		return 0, m.commitErr
	}
	size, err := m.realMedia.commit(ctx, staged, outPath)
	if err == nil && m.afterCommit != nil {
		m.afterCommit()
	}
	return size, err
}

// replaceFixture is a library folder holding one finished track with both
// lyrics sidecars, and a forced download of that track ready to finalize.
type replaceFixture struct {
	d       *Downloader
	media   replaceMedia
	outPath string
	staged  string
	old     map[string]string
}

func newReplaceFixture(t *testing.T) *replaceFixture {
	t.Helper()
	return newReplaceFixtureFor(t, "m4a")
}

func newReplaceFixtureFor(t *testing.T, ext string) *replaceFixture {
	t.Helper()
	cfg := config.Default()
	cfg.Download.LyricsFiles = []string{"lrc", "ttml"}
	cfg.Download.CheckIntegrity = false
	cfg.Download.TempDir = t.TempDir()
	d := newTestDownloader(&Downloader{cfg: cfg})
	dir := filepath.Join(t.TempDir(), "Album")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	f := &replaceFixture{d: d, media: replaceMedia{realMedia: realMedia{d: d}}, outPath: filepath.Join(dir, "01. Song."+ext)}
	f.old = map[string]string{
		f.outPath:                            "old audio",
		lyricsSidecarPath(f.outPath, "lrc"):  "[00:01.00]old",
		lyricsSidecarPath(f.outPath, "ttml"): "<tt>old</tt>",
	}
	for path, body := range f.old {
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	f.staged = filepath.Join(t.TempDir(), "flat."+ext)
	if err := os.WriteFile(f.staged, []byte("new audio"), 0o600); err != nil {
		t.Fatal(err)
	}
	return f
}

// forcedDownload runs the output steps of a forced re-download: the existing
// check, then finalize, then the sweep the retry path runs after a failure.
func (f *replaceFixture) forcedDownload(t *testing.T, ctx context.Context, set publishStage) error {
	t.Helper()
	run := newOutputRun(f.d, &recordingReporter{}, true)
	skip, err := run.handleExistingOutput(ctx, f.outPath)
	if err != nil || skip {
		t.Fatalf("handleExistingOutput = skip %v, err %v, want a replacing download", skip, err)
	}
	item := run.item
	err = f.d.finalizeTrackOutput(ctx, f.media, trackOutput{
		item: &item, song: applemusic.Song{Name: "Song"}, codec: "alac",
		lyrics: trackLyrics{lrc: "[00:01.00]new", ttml: "<tt>new</tt>"}, staged: stagedFile{path: f.staged}, outPath: f.outPath, labels: enhancedOutputLabels,
	}, set)
	if err != nil {
		f.media.discardOutput(f.outPath)
	}
	return err
}

// assertFolder checks that the folder holds exactly want, byte for byte: the
// track and its sidecars and no staging leftovers.
func (f *replaceFixture) assertFolder(t *testing.T, want map[string]string) {
	t.Helper()
	entries, err := os.ReadDir(filepath.Dir(f.outPath))
	if err != nil {
		t.Fatal(err)
	}
	var names, wantNames []string
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	for path := range want {
		wantNames = append(wantNames, filepath.Base(path))
	}
	slices.Sort(names)
	slices.Sort(wantNames)
	if !slices.Equal(names, wantNames) {
		t.Fatalf("folder holds %v, want %v", names, wantNames)
	}
	for path, body := range want {
		if got, err := os.ReadFile(path); err != nil || string(got) != body {
			t.Fatalf("%s = %q (err %v), want %q", filepath.Base(path), got, err, body)
		}
	}
}

// A forced re-download that fails before its commit leaves the track and its
// sidecars byte-identical, whichever stage fails.
func TestForcedRedownloadThatFailsKeepsTheOldFiles(t *testing.T) {
	t.Parallel()
	for name, fail := range map[string]func(*replaceFixture){
		"tagging": func(f *replaceFixture) { f.media.tagErr = errors.New("tag failed") },
		"commit":  func(f *replaceFixture) { f.media.commitErr = errors.New("disk full") },
	} {
		t.Run(name, func(t *testing.T) {
			f := newReplaceFixture(t)
			fail(f)
			if err := f.forcedDownload(t, t.Context(), noopStage); err == nil {
				t.Fatal("forced download succeeded, want the injected failure")
			}
			f.assertFolder(t, f.old)
		})
	}
}

func TestForcedRedownloadCancelledBeforeCommitKeepsTheOldFiles(t *testing.T) {
	t.Parallel()
	f := newReplaceFixture(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var progress domain.ItemProgress
	err := f.forcedDownload(t, ctx, func(_ domain.ItemStatus, _ string, update func(*domain.ItemProgress)) {
		if update != nil {
			update(&progress)
		}
		if progress.Tagged {
			cancel()
		}
	})
	if !progress.Tagged || !errors.Is(err, context.Canceled) {
		t.Errorf("cancel after tagging: tagged=%v, error=%v, want context.Canceled", progress.Tagged, err)
	}
	f.assertFolder(t, f.old)
}

// A forced re-download that succeeds replaces the track and both sidecars and
// leaves no staging file.
func TestForcedRedownloadReplacesTheOldFiles(t *testing.T) {
	t.Parallel()
	f := newReplaceFixture(t)
	if err := f.forcedDownload(t, t.Context(), noopStage); err != nil {
		t.Fatal(err)
	}
	f.assertFolder(t, map[string]string{
		f.outPath:                            "new audio",
		lyricsSidecarPath(f.outPath, "lrc"):  "[00:01.00]new",
		lyricsSidecarPath(f.outPath, "ttml"): "<tt>new</tt>",
	})
	assertMode0644(t, f.outPath)
	assertMode0644(t, lyricsSidecarPath(f.outPath, "lrc"))
}

// The sweep a retry runs after a failed attempt never removes a finished track
// or its sidecars.
func TestFailureSweepKeepsAFinishedTrack(t *testing.T) {
	t.Parallel()
	f := newReplaceFixture(t)
	f.media.discardOutput(f.outPath)
	f.assertFolder(t, f.old)
}

func TestCommitToOutputSameFSChmodBeforeRename(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	src := filepath.Join(dir, "staged.m4a")
	dst := filepath.Join(dir, "01. Track.m4a")
	if err := os.WriteFile(src, []byte("audio-data"), 0o600); err != nil {
		t.Fatal(err)
	}
	var modeAtRename os.FileMode
	_, err := commitToOutput(t.Context(), src, dst, nil, func(oldPath, newPath string) error {
		info, statErr := os.Stat(oldPath)
		if statErr != nil {
			return statErr
		}
		modeAtRename = info.Mode().Perm()
		return os.Rename(oldPath, newPath)
	}, nil)
	if err != nil {
		t.Fatalf("commitToOutput: %v", err)
	}
	if runtime.GOOS != "windows" && modeAtRename != 0o644 {
		t.Fatalf("src mode at rename = %o, want 0644 (must chmod before exposing dst)", modeAtRename)
	}
	assertMode0644(t, dst)
}

func TestCommitToOutputSyncAndNonFatalChmodBeforeRename(t *testing.T) {
	t.Parallel()

	t.Run("same-FS syncs before rename and ignores non-fatal chmod errors", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		src := filepath.Join(dir, "staged.m4a")
		dst := filepath.Join(dir, "01. SMB.m4a")
		if err := os.WriteFile(src, []byte("smb-audio"), 0o600); err != nil {
			t.Fatal(err)
		}

		var events []string
		ops := commitFileOps{
			chmodFile: func(*os.File, os.FileMode) error {
				events = append(events, "fchmod")
				return syscall.EPERM
			},
			chmodPath: func(string, os.FileMode) error {
				events = append(events, "chmod")
				return syscall.EPERM
			},
			syncFile: func(f *os.File) error {
				events = append(events, "sync")
				return f.Sync()
			},
		}
		_, err := commitToOutputWithOps(t.Context(), src, dst, nil, func(oldPath, newPath string) error {
			events = append(events, "rename")
			return os.Rename(oldPath, newPath)
		}, nil, ops)
		if err != nil {
			t.Fatalf("commitToOutputWithOps failed on non-fatal chmod: %v", err)
		}
		wantOrder := []string{"fchmod", "chmod", "sync", "rename"}
		if !slices.Equal(events, wantOrder) {
			t.Fatalf("event order = %v, want %v (no post-rename chmod)", events, wantOrder)
		}
		got, err := os.ReadFile(dst)
		if err != nil || string(got) != "smb-audio" {
			t.Fatalf("dst = (%q, %v), want smb-audio", got, err)
		}
	})

	t.Run("same-FS sync failure aborts before exposing dst", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		src := filepath.Join(dir, "staged.m4a")
		dst := filepath.Join(dir, "01. NeverExposed.m4a")
		if err := os.WriteFile(src, []byte("audio"), 0o600); err != nil {
			t.Fatal(err)
		}
		renamed := false
		ops := commitFileOps{
			syncFile: func(*os.File) error { return syscall.EIO },
		}
		_, err := commitToOutputWithOps(t.Context(), src, dst, nil, func(oldPath, newPath string) error {
			renamed = true
			return os.Rename(oldPath, newPath)
		}, nil, ops)
		if !errors.Is(err, syscall.EIO) {
			t.Fatalf("commitToOutputWithOps err = %v, want EIO", err)
		}
		if renamed {
			t.Fatal("rename ran despite pre-rename sync failure")
		}
		if _, statErr := os.Stat(dst); !os.IsNotExist(statErr) {
			t.Fatalf("dst should not exist after sync failure: %v", statErr)
		}
	})

	t.Run("cross-FS ignores non-fatal chmod before rename without post-rename failure", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		src := filepath.Join(dir, "staged.m4a")
		dst := filepath.Join(dir, "01. CrossFS.m4a")
		if err := os.WriteFile(src, []byte("cross-audio"), 0o600); err != nil {
			t.Fatal(err)
		}
		var chmodTargetPaths []string
		ops := commitFileOps{
			chmodFile: func(*os.File, os.FileMode) error { return syscall.EPERM },
			chmodPath: func(p string, _ os.FileMode) error {
				chmodTargetPaths = append(chmodTargetPaths, p)
				return syscall.EPERM
			},
		}
		written, err := commitToOutputWithOps(t.Context(), src, dst, nil, func(string, string) error {
			return &os.LinkError{Op: "rename", Old: src, New: dst, Err: syscall.EXDEV}
		}, nil, ops)
		if err != nil {
			t.Fatalf("cross-FS commitToOutputWithOps failed on non-fatal chmod: %v", err)
		}
		if written != int64(len("cross-audio")) {
			t.Fatalf("written = %d, want %d", written, len("cross-audio"))
		}
		for _, p := range chmodTargetPaths {
			if p == dst {
				t.Fatalf("cross-FS commitToOutput called chmod on committed dst %q after rename", dst)
			}
		}
		got, err := os.ReadFile(dst)
		if err != nil || string(got) != "cross-audio" {
			t.Fatalf("dst = (%q, %v), want cross-audio", got, err)
		}
	})
}

func TestRemoveSupersededOutputPathSerializesWithOutputLocksAndNoDeadlock(t *testing.T) {
	t.Parallel()

	t.Run("waits for oldPath lock before removing old file and live part file", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		oldM4A := filepath.Join(dir, "01. Track.m4a")
		newFLAC := filepath.Join(dir, "01. Track.flac")
		livePart := oldM4A + ".1234567890" + partSuffix
		orphanPart := oldM4A + ".9999999999" + partSuffix
		for path, body := range map[string]string{
			oldM4A:     "old-alac",
			newFLAC:    "new-flac",
			livePart:   "live-staging",
			orphanPart: "orphan-staging",
		} {
			if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
		}

		expectedOld := snapshotSupersededFile(oldM4A)
		if expectedOld == nil {
			t.Fatal("expected non-nil snapshot for oldM4A")
		}

		unlockOld, err := processOutputLocks.acquireContext(t.Context(), oldM4A)
		if err != nil {
			t.Fatal(err)
		}

		done := make(chan error, 1)
		go func() {
			done <- removeSupersededOutputPath(t.Context(), oldM4A, expectedOld, newFLAC)
		}()

		select {
		case err := <-done:
			unlockOld()
			t.Fatalf("removeSupersededOutputPath bypassed oldPath output lock (err=%v)", err)
		case <-time.After(50 * time.Millisecond):
		}

		// While the concurrent writer holds oldPath's lock, both oldPath and its
		// live staging file MUST remain untouched.
		if got, err := os.ReadFile(livePart); err != nil || string(got) != "live-staging" {
			unlockOld()
			t.Fatalf("live .part file was swept while oldPath lock was held: (%q, %v)", got, err)
		}
		if _, err := os.Stat(oldM4A); err != nil {
			unlockOld()
			t.Fatalf("oldPath was removed while lock was held: %v", err)
		}

		// Concurrent writer finishes its staging file and releases the lock.
		if err := os.Remove(livePart); err != nil {
			unlockOld()
			t.Fatal(err)
		}
		unlockOld()

		if err := <-done; err != nil {
			t.Fatalf("removeSupersededOutputPath: %v", err)
		}
		if _, err := os.Stat(oldM4A); !os.IsNotExist(err) {
			t.Fatalf("oldPath survived after lock release: err=%v", err)
		}
		if _, err := os.Stat(orphanPart); !os.IsNotExist(err) {
			t.Fatalf("orphan .part survived after lock release: err=%v", err)
		}
		if got, err := os.ReadFile(newFLAC); err != nil || string(got) != "new-flac" {
			t.Fatalf("newPath damaged: (%q, %v)", got, err)
		}
	})

	t.Run("preserves concurrently-written copyIntoPlace replacement at oldPath", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		oldM4A := filepath.Join(dir, "01. Track.m4a")
		newFLAC := filepath.Join(dir, "01. Track.flac")
		replacementSrc := filepath.Join(t.TempDir(), "staged-replacement.m4a")
		siblingPart := oldM4A + ".7777777777" + partSuffix
		for path, body := range map[string]string{
			oldM4A:         "old-alac",
			newFLAC:        "new-flac",
			replacementSrc: "concurrent-replacement-alac",
		} {
			if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
		}

		// Snapshot oldPath BEFORE committing newPath, as codec_attempt/upload/mv do.
		expectedOld := snapshotSupersededFile(oldM4A)
		if expectedOld == nil {
			t.Fatal("expected non-nil snapshot for oldM4A")
		}

		// Concurrent writer holds oldPath's output lock and replaces oldPath via
		// copyIntoPlace while removeSupersededOutputPath waits on the lock.
		unlockOld, err := processOutputLocks.acquireContext(t.Context(), oldM4A)
		if err != nil {
			t.Fatal(err)
		}

		done := make(chan error, 1)
		go func() {
			done <- removeSupersededOutputPath(t.Context(), oldM4A, expectedOld, newFLAC)
		}()

		select {
		case err := <-done:
			unlockOld()
			t.Fatalf("removeSupersededOutputPath bypassed oldPath output lock (err=%v)", err)
		case <-time.After(50 * time.Millisecond):
		}

		if _, _, err := copyIntoPlace(t.Context(), replacementSrc, oldM4A, commitFileOps{}); err != nil {
			unlockOld()
			t.Fatalf("copyIntoPlace replacement: %v", err)
		}
		if err := os.WriteFile(siblingPart, []byte("keep-sibling-part"), 0o644); err != nil {
			unlockOld()
			t.Fatal(err)
		}
		unlockOld()

		if err := <-done; err != nil {
			t.Fatalf("removeSupersededOutputPath: %v", err)
		}
		got, err := os.ReadFile(oldM4A)
		if err != nil || string(got) != "concurrent-replacement-alac" {
			t.Fatalf("concurrent replacement at oldPath was clobbered or deleted: (%q, %v)", got, err)
		}
		if gotPart, err := os.ReadFile(siblingPart); err != nil || string(gotPart) != "keep-sibling-part" {
			t.Fatalf("sibling .part was swept despite mismatched oldPath identity: (%q, %v)", gotPart, err)
		}
		if gotNew, err := os.ReadFile(newFLAC); err != nil || string(gotNew) != "new-flac" {
			t.Fatalf("newPath damaged: (%q, %v)", gotNew, err)
		}
	})

	t.Run("re-verifies newPath exists and skips same-path aliases and nil snapshot", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		oldM4A := filepath.Join(dir, "01. Keep.m4a")
		missingFLAC := filepath.Join(dir, "01. Keep.flac")
		if err := os.WriteFile(oldM4A, []byte("keep-me"), 0o644); err != nil {
			t.Fatal(err)
		}
		expectedOld := snapshotSupersededFile(oldM4A)
		if err := removeSupersededOutputPath(t.Context(), oldM4A, expectedOld, missingFLAC); err != nil {
			t.Fatalf("removeSupersededOutputPath(missing newPath): %v", err)
		}
		if got, err := os.ReadFile(oldM4A); err != nil || string(got) != "keep-me" {
			t.Fatalf("oldPath removed despite missing newPath: (%q, %v)", got, err)
		}
		// Same canonical path must be a no-op.
		if err := removeSupersededOutputPath(t.Context(), oldM4A, expectedOld, oldM4A); err != nil {
			t.Fatalf("removeSupersededOutputPath(same path): %v", err)
		}
		if _, err := os.Stat(oldM4A); err != nil {
			t.Fatalf("same-path call deleted file: %v", err)
		}
		// Nil snapshot (oldPath did not exist before commit) must never delete a file created later.
		if err := os.WriteFile(missingFLAC, []byte("new-flac"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := removeSupersededOutputPath(t.Context(), oldM4A, nil, missingFLAC); err != nil {
			t.Fatalf("removeSupersededOutputPath(nil expectedOld): %v", err)
		}
		if got, err := os.ReadFile(oldM4A); err != nil || string(got) != "keep-me" {
			t.Fatalf("oldPath removed despite nil expectedOld snapshot: (%q, %v)", got, err)
		}
	})

	t.Run("bidirectional concurrent removals never deadlock under race", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		pathA := filepath.Join(dir, "01. Song.flac")
		pathB := filepath.Join(dir, "01. Song.m4a")
		if err := os.WriteFile(pathA, []byte("a"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(pathB, []byte("b"), 0o644); err != nil {
			t.Fatal(err)
		}
		infoA := snapshotSupersededFile(pathA)
		infoB := snapshotSupersededFile(pathB)

		const rounds = 20
		var wg sync.WaitGroup
		for range 2 {
			wg.Add(2)
			go func() {
				defer wg.Done()
				for range rounds {
					_ = removeSupersededOutputPath(t.Context(), pathB, infoB, pathA)
				}
			}()
			go func() {
				defer wg.Done()
				for range rounds {
					_ = removeSupersededOutputPath(t.Context(), pathA, infoA, pathB)
				}
			}()
		}
		wg.Wait()
	})

	t.Run("reportSlot serializes cross-extension replaceOldPath cleanup via processOutputLocks", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		oldM4A := filepath.Join(dir, "01. Reset.m4a")
		newFLAC := filepath.Join(dir, "01. Reset.flac")
		livePart := oldM4A + ".5555555555" + partSuffix
		for path, body := range map[string]string{
			oldM4A:   "old",
			newFLAC:  "new",
			livePart: "live",
		} {
			if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
		}

		cfg := config.Default()
		cfg.Download.TempDir = t.TempDir()
		d := newTestDownloader(&Downloader{cfg: cfg})
		run := d.newTrackRun(
			domain.Job{ID: "job-reset-lock"},
			domain.JobItem{ID: "item-1", Status: domain.ItemCompleted, OutputPath: newFLAC, Codec: "flac", FileSize: 3},
			applemusic.Song{ID: "s1", Name: "Reset"},
			trackTarget{},
			nil,
			&recordingReporter{},
		)
		run.slot = &jobs.PlannedSlot{FileKey: domain.FileKey{OwnerKind: domain.ResourceAlbum, OwnerID: "alb-1", SongID: "s1", Slot: domain.SlotMain}}
		run.record = &detachTestRecordReporter{}
		run.replaceOldPath = oldM4A
		run.replaceOldInfo = snapshotSupersededFile(oldM4A)

		unlockOld, err := processOutputLocks.acquireContext(t.Context(), oldM4A)
		if err != nil {
			t.Fatal(err)
		}

		done := make(chan struct{})
		go func() {
			defer close(done)
			run.reportSlot(t.Context(), nil)
		}()

		select {
		case <-done:
			unlockOld()
			t.Fatal("reportSlot deleted replaceOldPath without acquiring processOutputLocks")
		case <-time.After(50 * time.Millisecond):
		}

		if _, err := os.Stat(livePart); err != nil {
			unlockOld()
			t.Fatalf("reportSlot swept live .part while oldPath lock was held: %v", err)
		}
		unlockOld()

		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatal("reportSlot did not complete after lock release")
		}
		if _, err := os.Stat(oldM4A); !os.IsNotExist(err) {
			t.Fatalf("oldM4A remained after reportSlot cleanup: %v", err)
		}
		if _, err := os.Stat(livePart); !os.IsNotExist(err) {
			t.Fatalf("part file remained after reportSlot cleanup: %v", err)
		}
		if _, err := os.Stat(newFLAC); err != nil {
			t.Fatalf("newFLAC disappeared: %v", err)
		}
	})

	t.Run("reset snapshots fixedPathInfo before download so concurrent copyIntoPlace survives", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		oldM4A := filepath.Join(dir, "01. ResetMidFlight.m4a")
		newFLAC := filepath.Join(dir, "01. ResetMidFlight.flac")
		if err := os.WriteFile(oldM4A, []byte("original-old-m4a"), 0o644); err != nil {
			t.Fatal(err)
		}

		cfg := config.Default()
		cfg.Download.TempDir = t.TempDir()
		d := newTestDownloader(&Downloader{cfg: cfg})
		run := d.newTrackRun(
			domain.Job{ID: "job-reset-snapshot"},
			domain.JobItem{ID: "item-1", Status: domain.ItemCompleted, OutputPath: newFLAC, Codec: "flac", FileSize: 8},
			applemusic.Song{ID: "s1", Name: "ResetMidFlight"},
			trackTarget{fixedPath: oldM4A, replace: true},
			nil,
			&recordingReporter{},
		)
		if run.target.fixedPathInfo == nil {
			t.Fatal("newTrackRun did not snapshot fixedPathInfo at reset start")
		}

		// Simulate another independent task replacing oldM4A via copyIntoPlace
		// while this reset run is still downloading the new .flac file.
		replacementSrc := filepath.Join(t.TempDir(), "fresh.m4a")
		if err := os.WriteFile(replacementSrc, []byte("concurrent-fresh-m4a-payload"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, _, err := copyIntoPlace(t.Context(), replacementSrc, oldM4A, commitFileOps{}); err != nil {
			t.Fatalf("copyIntoPlace: %v", err)
		}
		if err := os.WriteFile(newFLAC, []byte("new-flac"), 0o644); err != nil {
			t.Fatal(err)
		}

		run.finishSupersededOutput(t.Context(), run.target.fixedPath, run.target.fixedPathInfo, newFLAC)

		got, err := os.ReadFile(oldM4A)
		if err != nil {
			t.Fatalf("concurrent replacement at oldM4A was deleted: %v", err)
		}
		if string(got) != "concurrent-fresh-m4a-payload" {
			t.Fatalf("oldM4A content = %q, want concurrent-fresh-m4a-payload", got)
		}
	})
}
