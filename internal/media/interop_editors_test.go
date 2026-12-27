package media

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"amdl/internal/applemusic"
	"amdl/internal/config"
)

// TestThirdPartyTagEditors runs only under make media-interop. Missing tools
// must fail that target rather than making a release check silently pass.
func TestThirdPartyTagEditors(t *testing.T) {
	t.Parallel()
	if os.Getenv("AMDL_MEDIA_INTEROP") != "1" {
		t.Skip("use make media-interop with the external tools installed")
	}
	for _, tool := range []string{"ffmpeg", "ffprobe", "flac", "metaflac"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Fatal(err)
		}
	}
	pyBin, pyPrefix, err := resolveInteropPython(t.Context(), exec.LookPath, probeInteropPython)
	if err != nil {
		t.Fatal(err)
	}

	// Noise keeps the file large enough that neither editor shrinks the
	// 16 KiB reserve under its small-file padding policy.
	dir := t.TempDir()
	m4a, flac := filepath.Join(dir, "probe.m4a"), filepath.Join(dir, "probe.flac")
	interopCommand(t, "ffmpeg", "-nostdin", "-v", "error", "-f", "lavfi", "-i",
		"anoisesrc=r=48000:d=24:seed=42", "-ac", "2", "-c:a", "alac", "-sample_fmt", "s16p",
		"-movflags", "+faststart", m4a)
	song := applemusic.Song{
		ID: "1234567", AlbumID: "4294967297", ArtistID: "7654321",
		Name: "音楽 — Café", ArtistName: "A & B, C", Artists: []string{"A & B", "C"},
		AlbumName: "Interop", AlbumArtist: "Various Artists", IsCompilation: true,
		ContentRating: "explicit", RecordLabel: "Example Label",
		TrackNumber: 7, TrackCount: 12, DiscNumber: 2, DiscCount: 3,
	}
	cfg := config.Default()
	cfg.Download.EmbedCover = true
	cover := makeTestJPEG(t, 48, 48)
	const (
		initial    = "[00:00.00]A"
		alacBroken = "result=damaged; noEnd=1; hidden=1; oversize=0; frames=10; escapes=2; format=16/48000; bad=#0@0.000:noEnd,#1@0.085:hidden; endTagRepair=on; checked=2026-12-15T20:55:00Z; by=amdl"
	)
	if err := newMP4Processor(cfg).writeMetadataWithExtras(t.Context(), m4a, song, initial, cover, replayGainTags{}, alacBroken); err != nil {
		t.Fatal(err)
	}
	if _, err := transcodeALACToFLAC(t.Context(), m4a, flac, 5, buildFLACTagsWithExtras(cfg.Download, song, initial, alacBroken), cover); err != nil {
		t.Fatal(err)
	}
	if interopPCM(t, m4a) != interopPCM(t, flac) {
		t.Fatal("ALAC and FLAC decoded to different PCM")
	}
	for _, path := range []string{m4a, flac} {
		t.Run(filepath.Base(path), func(t *testing.T) { checkTagEditors(t, path, true, pyBin, pyPrefix) })
	}
	t.Run("large-padding", func(t *testing.T) {
		// More than two 24-bit block lengths of slack after a real edit.
		for range 3 {
			interopCommand(t, "metaflac", "--add-padding=11534336", flac)
		}
		offset, audio := interopAudio(t, flac)
		if err := rewriteFLACLyrics(t.Context(), flac, "X", nil); err != nil {
			t.Fatal(err)
		}
		if pos, digest := interopAudio(t, flac); pos != offset || audio != digest {
			t.Fatalf("audio offset %d -> %d, payload unchanged: %t", offset, pos, digest == audio)
		}
		interopCommand(t, "flac", "--warnings-as-errors", "-st", flac)
	})

	// Optional real downloads. Process one disposable copy at a time to keep
	// disk use bounded. No external editor ever receives the source path.
	root := os.Getenv("AMDL_MEDIA_SAMPLES")
	if root == "" {
		return
	}
	if !filepath.IsAbs(root) {
		t.Fatal("AMDL_MEDIA_SAMPLES must be an absolute directory")
	}
	count := 0
	err = filepath.WalkDir(root, func(src string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		ext := strings.ToLower(filepath.Ext(src))
		if entry.IsDir() || !entry.Type().IsRegular() || (ext != ".m4a" && ext != ".flac") {
			return nil
		}
		count++
		t.Run(filepath.Base(src), func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "copy"+ext)
			if _, _, err := copyIntoPlace(t.Context(), src, path, commitFileOps{}); err != nil {
				t.Fatal(err)
			}
			checkTagEditors(t, path, false, pyBin, pyPrefix)
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if count == 0 {
		t.Fatal("no M4A or FLAC samples found")
	}
}

func interopCommand(t *testing.T, name string, args ...string) string {
	t.Helper()
	var stderr bytes.Buffer
	cmd := exec.CommandContext(t.Context(), name, args...)
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("%s: %v\n%s\n%s", name, err, out, &stderr)
	}
	if stderr.Len() > 0 {
		// FFmpeg can log a decode error and still exit successfully.
		if name == "ffmpeg" {
			t.Fatalf("ffmpeg -v error: %s", &stderr)
		}
		t.Logf("%s: %s", name, &stderr)
	}
	return strings.TrimSpace(string(out))
}

func interopPCM(t *testing.T, path string) string {
	t.Helper()
	return interopCommand(t, "ffmpeg", "-nostdin", "-v", "error", "-xerror", "-abort_on", "empty_output", "-err_detect", "explode",
		"-i", path, "-map", "0:a:0", "-c:a", "pcm_s32le", "-f", "hash", "-hash", "sha256", "-")
}

func interopAudio(t *testing.T, path string) (int64, [sha256.Size]byte) {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		t.Fatal(err)
	}
	var start, end int64
	if isFLACFilePath(path) {
		_, start, err = readFLACMetadataBlocks(f, fi.Size())
		end = fi.Size()
	} else {
		var boxes []topLevelMP4Box
		boxes, err = readTopLevelMP4Boxes(f, fi.Size())
		for _, b := range boxes {
			if b.typ == "mdat" {
				if start != 0 {
					t.Fatal("multiple mdat boxes")
				}
				start, end = b.start+b.headerSize, b.start+b.size
			}
		}
	}
	if err != nil || start == 0 || end <= start {
		t.Fatalf("invalid audio payload [%d,%d): %v", start, end, err)
	}
	h := sha256.New()
	if n, err := io.Copy(h, io.NewSectionReader(f, start, end-start)); err != nil || n != end-start {
		t.Fatalf("hashing audio: read %d bytes: %v", n, err)
	}
	return start, [sha256.Size]byte(h.Sum(nil))
}

func probeInteropPython(ctx context.Context, bin string) error {
	var stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, bin, "-c", "import taglib, mutagen")
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg != "" {
			return fmt.Errorf("%s: %w (%s)", bin, err, msg)
		}
		return fmt.Errorf("%s: %w", bin, err)
	}
	return nil
}

// resolveInteropPython prefers python3 when pytaglib and mutagen are already
// importable, and falls back to an isolated uv environment when uv is on PATH.
func resolveInteropPython(
	ctx context.Context,
	lookPath func(string) (string, error),
	probe func(context.Context, string) error,
) (string, []string, error) {
	var pyErr error
	if pyBin, err := lookPath("python3"); err == nil {
		if err := probe(ctx, pyBin); err == nil {
			return "python3", nil, nil
		} else {
			pyErr = err
		}
	} else {
		pyErr = err
	}
	if _, err := lookPath("uv"); err == nil {
		return "uv", []string{"run", "-q", "--no-project", "--with", "pytaglib", "--with", "mutagen", "python3"}, nil
	}
	return "", nil, fmt.Errorf("python3 lacks pytaglib/mutagen (%w) and uv is not installed; install pytaglib and mutagen in a venv or install uv", pyErr)
}

func TestResolveInteropPython(t *testing.T) {
	t.Parallel()
	notFound := errors.New("not found")
	missingMod := errors.New("No module named 'taglib'")
	wantUV := []string{"run", "-q", "--no-project", "--with", "pytaglib", "--with", "mutagen", "python3"}

	t.Run("system python with packages", func(t *testing.T) {
		bin, prefix, err := resolveInteropPython(t.Context(),
			func(name string) (string, error) {
				if name == "python3" {
					return "/usr/bin/python3", nil
				}
				return "", notFound
			},
			func(context.Context, string) error { return nil },
		)
		if err != nil || bin != "python3" || len(prefix) != 0 {
			t.Fatalf("got (%q, %v, %v), want (python3, nil, nil)", bin, prefix, err)
		}
	})

	t.Run("fallback to uv when modules missing", func(t *testing.T) {
		bin, prefix, err := resolveInteropPython(t.Context(),
			func(name string) (string, error) { return "/usr/bin/" + name, nil },
			func(context.Context, string) error { return missingMod },
		)
		if err != nil || bin != "uv" || !reflect.DeepEqual(prefix, wantUV) {
			t.Fatalf("got (%q, %v, %v), want (uv, %v, nil)", bin, prefix, err, wantUV)
		}
	})

	t.Run("fallback to uv when python3 missing", func(t *testing.T) {
		bin, prefix, err := resolveInteropPython(t.Context(),
			func(name string) (string, error) {
				if name == "uv" {
					return "/usr/bin/uv", nil
				}
				return "", notFound
			},
			func(context.Context, string) error {
				t.Fatal("probe should not run when python3 is absent")
				return nil
			},
		)
		if err != nil || bin != "uv" || !reflect.DeepEqual(prefix, wantUV) {
			t.Fatalf("got (%q, %v, %v), want (uv, %v, nil)", bin, prefix, err, wantUV)
		}
	})

	t.Run("error when both python modules and uv unavailable", func(t *testing.T) {
		_, _, err := resolveInteropPython(t.Context(),
			func(name string) (string, error) {
				if name == "python3" {
					return "/usr/bin/python3", nil
				}
				return "", notFound
			},
			func(context.Context, string) error { return missingMod },
		)
		if err == nil || !strings.Contains(err.Error(), "uv is not installed") {
			t.Fatalf("got err=%v, want missing uv guidance", err)
		}
	})
}

func checkTagEditors(t *testing.T, path string, fixture bool, pyBin string, pyPrefix []string) {
	t.Helper()
	offset, audio := interopAudio(t, path)
	pcm := interopPCM(t, path)
	check := func(stage string) {
		t.Helper()
		pos, digest := interopAudio(t, path)
		if pos != offset || digest != audio {
			t.Fatalf("%s: audio offset %d -> %d, payload unchanged: %t", stage, offset, pos, digest == audio)
		}
	}
	edit := func(stage, lyrics string) string {
		t.Helper()
		args := make([]string, 0, len(pyPrefix)+5)
		args = append(args, pyPrefix...)
		args = append(args, "testdata/tag_editors.py", path, stage, lyrics)
		if fixture {
			args = append(args, "--fixture")
		}
		return interopCommand(t, pyBin, args...)
	}
	// Each editor reads the previous writer's additions. Compare independent
	// snapshots of the untargeted tags and the embedded image bytes.
	original := edit("taglib", "")
	check("TagLib")
	for _, step := range []struct{ reader, lyrics string }{
		{"mutagen", "[00:01.00]互換 — first edit"},
		{"verify", "[00:02.00]second edit"},
	} {
		var err error
		if isFLACFilePath(path) {
			err = rewriteFLACLyrics(t.Context(), path, step.lyrics, nil)
		} else {
			err = writeMP4LyricsWithLimit(t.Context(), path, step.lyrics, nil)
		}
		if err != nil {
			t.Fatal(err)
		}
		check("AMDL before " + step.reader)
		if got := edit(step.reader, step.lyrics); got != original {
			t.Fatalf("%s: unrelated metadata changed\nbefore: %s\nafter: %s", step.reader, original, got)
		}
		check(step.reader)
	}
	if isFLACFilePath(path) {
		interopCommand(t, "flac", "--warnings-as-errors", "-st", path)
	}
	if interopPCM(t, path) != pcm {
		t.Fatal("decoded PCM changed after tag edits")
	}
}
