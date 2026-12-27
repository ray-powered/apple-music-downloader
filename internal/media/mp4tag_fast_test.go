package media

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"amdl/internal/applemusic"
	"amdl/internal/config"
	ammp4 "github.com/SyngUp/amcore-hiro-go/mp4"
)

func metadataHeadSlotTestMP4(payload []byte, freeBytes int) []byte {
	ftyp := mp4Box("ftyp", append([]byte("M4A \x00\x00\x00\x00M4A "), []byte("mp42")...))
	moov0 := metadataTestMoov(len(payload), 0)
	var freeBox []byte
	if freeBytes >= 8 {
		freeBox = mp4Box("free", make([]byte, freeBytes-8))
	}
	mediaOffset := uint32(len(ftyp) + len(moov0) + len(freeBox) + 8)
	moov := metadataTestMoov(len(payload), mediaOffset)
	out := append(append([]byte(nil), ftyp...), moov...)
	if len(freeBox) > 0 {
		out = append(out, freeBox...)
	}
	out = append(out, mp4Box("mdat", payload)...)
	return out
}

func metadataTestMP4(payload []byte, trailingBox bool) []byte {
	ftyp := mp4Box("ftyp", append([]byte("M4A \x00\x00\x00\x00M4A "), []byte("mp42")...))
	mediaOffset := uint32(len(ftyp) + 8)
	mdat := mp4Box("mdat", payload)
	moov := metadataTestMoov(len(payload), mediaOffset)
	out := append(append(ftyp, mdat...), moov...)
	if trailingBox {
		out = append(out, mp4Box("free", []byte("tail"))...)
	}
	return out
}

func metadataTestMoov(sampleSize int, mediaOffset uint32) []byte {
	base := minimalMoov("mp4a", sampleSize, mediaOffset)
	ilst := mp4Box("ilst", nil)
	meta := mp4Box("meta", append(fullBoxHeader(), ilst...))
	udta := mp4Box("udta", meta)
	return mp4Box("moov", append(append([]byte(nil), base[8:]...), udta...))
}

func readTestMP4Tags(t *testing.T, path string) ammp4.TrackTags {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		t.Fatal(err)
	}
	tags, err := ammp4.ReadTags(f, st.Size())
	if err != nil {
		t.Fatal(err)
	}
	return tags
}

func tagPaddingSize(t *testing.T, raw []byte, boxes []topLevelMP4Box) int {
	t.Helper()
	if len(boxes) != 3 || boxes[0].typ != "ftyp" || boxes[1].typ != "moov" || boxes[2].typ != "mdat" {
		t.Fatalf("expected ftyp moov mdat, got %+v", boxes)
	}
	meta := findTestMP4Box(raw, "moov", "udta", "meta")
	if len(meta) < 12 {
		t.Fatal("missing meta")
	}
	r := bytes.NewReader(meta)
	_, end, _, ok, err := findMP4ChildBoxAt(r, 12, int64(len(meta)), "ilst")
	if err != nil || !ok {
		t.Fatalf("missing ilst: %v", err)
	}
	start, stop, _, ok, err := findMP4ChildBoxAt(r, end, int64(len(meta)), "free")
	if err != nil || !ok || start != end {
		t.Fatal("expected free directly after ilst inside meta")
	}
	return int(stop - start)
}

func findTestMP4Box(data []byte, path ...string) []byte {
	if len(path) == 0 {
		return data
	}
	for offset := 0; offset+8 <= len(data); {
		size := int(binary.BigEndian.Uint32(data[offset : offset+4]))
		if size < 8 || offset+size > len(data) {
			return nil
		}
		box := data[offset : offset+size]
		if string(box[4:8]) == path[0] {
			if len(path) == 1 {
				return box
			}
			children := box[8:]
			if path[0] == "meta" {
				if len(children) < 4 {
					return nil
				}
				children = children[4:]
			}
			return findTestMP4Box(children, path[1:]...)
		}
		offset += size
	}
	return nil
}

type rawFreeformAtom struct {
	mean   string
	name   string
	types  []uint32
	values []string
}

func nextTestMP4Box(buf []byte, off, end int) (typ string, boxEnd, hdr int, err error) {
	if off+8 > end {
		return "", 0, 0, errInvalidTopLevelMP4
	}
	size := int(binary.BigEndian.Uint32(buf[off : off+4]))
	typ = string(buf[off+4 : off+8])
	if size == 0 {
		return typ, end, 8, nil
	}
	if size < 8 || off+size > end {
		return "", 0, 0, errInvalidTopLevelMP4
	}
	return typ, off + size, 8, nil
}

func readRawFreeformAtoms(t *testing.T, path string) []rawFreeformAtom {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	ilst := findTestMP4Box(raw, "moov", "udta", "meta", "ilst")
	if len(ilst) < 8 {
		t.Fatalf("missing ilst box in %s", path)
	}
	var atoms []rawFreeformAtom
	for off := 8; off < len(ilst); {
		typ, boxEnd, hdr, err := nextTestMP4Box(ilst, off, len(ilst))
		if err != nil {
			t.Fatalf("parse ilst child at %d: %v", off, err)
		}
		if typ == "----" {
			var atom rawFreeformAtom
			for c := off + hdr; c < boxEnd; {
				ctyp, cend, chdr, err := nextTestMP4Box(ilst, c, boxEnd)
				if err != nil {
					t.Fatalf("parse ---- child at %d: %v", c, err)
				}
				payload := ilst[c+chdr : cend]
				switch ctyp {
				case "mean":
					if len(payload) < 4 {
						t.Fatalf("short mean box: %x", payload)
					}
					atom.mean = string(payload[4:])
				case "name":
					if len(payload) < 4 {
						t.Fatalf("short name box: %x", payload)
					}
					atom.name = string(payload[4:])
				case "data":
					if len(payload) < 8 {
						t.Fatalf("short data box: %x", payload)
					}
					atom.types = append(atom.types, binary.BigEndian.Uint32(payload[:4]))
					atom.values = append(atom.values, string(payload[8:]))
				}
				c = cend
			}
			atoms = append(atoms, atom)
		}
		off = boxEnd
	}
	return atoms
}

func readRawAtomUTF8(t *testing.T, raw []byte, atomType string) string {
	t.Helper()
	box := findTestMP4Box(raw, "moov", "udta", "meta", "ilst", atomType)
	if len(box) < 24 {
		t.Fatalf("missing or short %q atom: %x", atomType, box)
	}
	dataBox := findTestMP4Box(box[8:], "data")
	if len(dataBox) < 16 {
		t.Fatalf("missing or short data box inside %q: %x", atomType, box)
	}
	return string(dataBox[16:])
}

func assertSingleFreeformAtom(t *testing.T, atoms []rawFreeformAtom, name string, want []string) {
	t.Helper()
	var matched []rawFreeformAtom
	for _, a := range atoms {
		if a.name == name {
			matched = append(matched, a)
		}
	}
	if len(want) == 0 {
		if len(matched) != 0 {
			t.Fatalf("found %d %q freeform atom(s) %+v, want none", len(matched), name, matched)
		}
		return
	}
	if len(matched) != 1 {
		t.Fatalf("found %d %q freeform atoms, want exactly 1: %+v", len(matched), name, matched)
	}
	got := matched[0]
	if got.mean != "com.apple.iTunes" {
		t.Fatalf("%q mean = %q, want com.apple.iTunes", name, got.mean)
	}
	if len(got.values) != len(want) {
		t.Fatalf("%q data values = %q, want %q", name, got.values, want)
	}
	for i := range want {
		if got.types[i] != 1 {
			t.Fatalf("%q data[%d] type = %d, want 1 (UTF-8)", name, i, got.types[i])
		}
		if got.values[i] != want[i] {
			t.Fatalf("%q data[%d] = %q, want %q", name, i, got.values[i], want[i])
		}
	}
}

// A lyrics refresh replaces the embedded lyrics while keeping every other tag
// and the media bytes intact.
func TestRewriteLyricsKeepsOtherTags(t *testing.T) {
	t.Parallel()
	payload := bytes.Repeat([]byte("audio-payload-"), 1024)
	path := filepath.Join(t.TempDir(), "01. Song.m4a")
	if err := os.WriteFile(path, metadataTestMP4(payload, false), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := writeMP4Tags(path, ammp4.TrackTags{
		Title:     "Song",
		Lyrics:    "[00:01.00]old",
		CatalogID: 149257852,
		Custom:    map[string]string{"ISRC": "USRC17607839"},
	}); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	cfg.Download.TempDir = t.TempDir()
	d := newTestDownloader(&Downloader{cfg: cfg})
	if _, err := (realMedia{d: d}).rewriteLyrics(context.Background(), path, "[00:01.00]new"); err != nil {
		t.Fatal(err)
	}
	tags := readTestMP4Tags(t, path)
	if tags.Lyrics != "[00:01.00]new" || tags.Title != "Song" || tags.Custom["ISRC"] != "USRC17607839" || tags.CatalogID != 149257852 {
		t.Fatalf("unexpected tags after rewriteLyrics: %+v", tags)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(after, payload) {
		t.Fatal("the media payload changed")
	}
	if entries, _ := os.ReadDir(cfg.Download.TempDir); len(entries) != 0 {
		t.Fatalf("temp dir keeps %d files, want empty", len(entries))
	}
}

func TestWriteMetadataCatalogIDEdgeCases(t *testing.T) {
	t.Parallel()
	p := newMP4Processor(config.Default())
	payload := bytes.Repeat([]byte("audio-payload-"), 128)
	base := metadataTestMP4(payload, false)

	cases := []struct {
		name   string
		songID string
		wantID int32
	}{
		{name: "valid", songID: "149257852", wantID: 149257852},
		{name: "empty", songID: "", wantID: 0},
		{name: "non-numeric", songID: "l.song-1", wantID: 0},
		{name: "int32-overflow", songID: "3000000000", wantID: 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "track.m4a")
			if err := os.WriteFile(path, base, 0o644); err != nil {
				t.Fatal(err)
			}
			song := applemusic.Song{
				ID:          tc.songID,
				Name:        "Test Song",
				ArtistName:  "Test Artist",
				AlbumName:   "Test Album",
				AlbumID:     "100000",
				ArtistID:    "200000",
				TrackNumber: 1,
			}
			if err := p.writeMetadata(context.Background(), path, song, "", nil); err != nil {
				t.Fatalf("writeMetadata: %v", err)
			}
			if got := readMP4CatalogID(path); got != tc.wantID {
				t.Fatalf("readMP4CatalogID = %d, want %d", got, tc.wantID)
			}
			if tc.wantID == 0 {
				raw, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				if cnAtom := findTestMP4Box(raw, "moov", "udta", "meta", "ilst", "cnID"); len(cnAtom) != 0 {
					t.Fatalf("expected cnID atom to be omitted, got %x", cnAtom)
				}
			}
		})
	}
}

func TestWriteMetadataMultiArtistTagsAndSeparator(t *testing.T) {
	t.Parallel()
	payload := bytes.Repeat([]byte("audio-payload-"), 256)
	base := metadataTestMP4(payload, false)

	t.Run("default separator keeps Apple credit and writes multi-data ARTISTS and ALBUMARTISTS", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "track.m4a")
		if err := os.WriteFile(path, base, 0o644); err != nil {
			t.Fatal(err)
		}
		p := newMP4Processor(config.Default())
		song := applemusic.Song{
			ID:           "149257852",
			Name:         "360",
			ArtistName:   "Charli xcx, Robyn & Yung Lean",
			Artists:      []string{"Charli xcx", "Robyn", "Yung Lean"},
			AlbumName:    "Brat",
			AlbumArtist:  "Charli xcx & Robyn",
			AlbumArtists: []string{"Charli xcx", "Robyn"},
			TrackNumber:  1,
		}
		if err := p.writeMetadata(context.Background(), path, song, "[00:01.00]old", nil); err != nil {
			t.Fatalf("writeMetadata: %v", err)
		}
		got := readTestMP4Tags(t, path)
		if got.Artist != "Charli xcx, Robyn & Yung Lean" || got.AlbumArtist != "Charli xcx & Robyn" {
			t.Fatalf("default tags = Artist:%q AlbumArtist:%q", got.Artist, got.AlbumArtist)
		}
		atoms := readRawFreeformAtoms(t, path)
		assertSingleFreeformAtom(t, atoms, "ARTISTS", []string{"Charli xcx", "Robyn", "Yung Lean"})
		assertSingleFreeformAtom(t, atoms, "ALBUMARTISTS", []string{"Charli xcx", "Robyn"})

		// Consecutive lyrics rewrites preserve multi-data atoms and cnID without duplicating values.
		for _, lrc := range []string{"[00:01.00]rev1", "[00:01.00]rev2"} {
			if err := writeMP4Tags(path, ammp4.TrackTags{Lyrics: lrc}); err != nil {
				t.Fatalf("rewrite lyrics %q: %v", lrc, err)
			}
		}
		atomsAfter := readRawFreeformAtoms(t, path)
		assertSingleFreeformAtom(t, atomsAfter, "ARTISTS", []string{"Charli xcx", "Robyn", "Yung Lean"})
		assertSingleFreeformAtom(t, atomsAfter, "ALBUMARTISTS", []string{"Charli xcx", "Robyn"})
		if gotID := readMP4CatalogID(path); gotID != 149257852 {
			t.Fatalf("cnID after lyrics rewrites = %d, want 149257852", gotID)
		}
	})

	t.Run("configured separator formats ©ART and aART while preserving sort and performer", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "track.m4a")
		if err := os.WriteFile(path, base, 0o644); err != nil {
			t.Fatal(err)
		}
		cfg := config.Default()
		cfg.Download.ArtistSeparator = "; "
		p := newMP4Processor(cfg)
		song := applemusic.Song{
			ID:           "149257853",
			Name:         "360",
			ArtistName:   "Charli xcx, Robyn & Yung Lean",
			Artists:      []string{"Charli xcx", "Robyn", "Yung Lean"},
			AlbumName:    "Brat",
			AlbumArtist:  "Charli xcx & Robyn",
			AlbumArtists: []string{"Charli xcx", "Robyn"},
			TrackNumber:  1,
		}
		if err := p.writeMetadata(context.Background(), path, song, "", nil); err != nil {
			t.Fatalf("writeMetadata: %v", err)
		}
		got := readTestMP4Tags(t, path)
		if got.Artist != "Charli xcx; Robyn; Yung Lean" || got.AlbumArtist != "Charli xcx; Robyn" {
			t.Fatalf("formatted tags = Artist:%q AlbumArtist:%q", got.Artist, got.AlbumArtist)
		}
		if got.Custom["PERFORMER"] != "Charli xcx, Robyn & Yung Lean" {
			t.Fatalf("PERFORMER mutated: %q", got.Custom["PERFORMER"])
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if gotSoar := readRawAtomUTF8(t, raw, "soar"); gotSoar != "Charli xcx, Robyn & Yung Lean" {
			t.Fatalf("soar = %q, want original Apple credit", gotSoar)
		}
		if gotSoaa := readRawAtomUTF8(t, raw, "soaa"); gotSoaa != "Charli xcx & Robyn" {
			t.Fatalf("soaa = %q, want original Apple album credit", gotSoaa)
		}
		atoms := readRawFreeformAtoms(t, path)
		assertSingleFreeformAtom(t, atoms, "ARTISTS", []string{"Charli xcx", "Robyn", "Yung Lean"})
		assertSingleFreeformAtom(t, atoms, "ALBUMARTISTS", []string{"Charli xcx", "Robyn"})
	})

	t.Run("full re-tag replaces ARTISTS cleanly without dropping unrelated custom atoms", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "retag.m4a")
		if err := os.WriteFile(path, base, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := writeMP4Tags(path, ammp4.TrackTags{
			Title:       "Seed",
			CatalogID:   999,
			MultiCustom: map[string][]string{"KEEPME": {"v1", "v2"}, "ARTISTS": {"Old1", "Old2", "Old3"}},
		}); err != nil {
			t.Fatalf("seed tags: %v", err)
		}
		p := newMP4Processor(config.Default())
		if err := p.writeMetadata(context.Background(), path, applemusic.Song{
			ID:           "999",
			Name:         "Retagged",
			ArtistName:   "Alpha & Beta",
			Artists:      []string{"Alpha", "Beta"},
			AlbumName:    "Album",
			AlbumArtist:  "Alpha & Beta",
			AlbumArtists: []string{"Alpha", "Beta"},
		}, "", nil); err != nil {
			t.Fatalf("retag 3->2: %v", err)
		}
		atoms := readRawFreeformAtoms(t, path)
		assertSingleFreeformAtom(t, atoms, "ARTISTS", []string{"Alpha", "Beta"})
		assertSingleFreeformAtom(t, atoms, "ALBUMARTISTS", []string{"Alpha", "Beta"})
		assertSingleFreeformAtom(t, atoms, "KEEPME", []string{"v1", "v2"})

		if err := p.writeMetadata(context.Background(), path, applemusic.Song{
			ID:           "999",
			Name:         "Solo",
			ArtistName:   "Alpha",
			Artists:      []string{"Alpha"},
			AlbumName:    "Album",
			AlbumArtist:  "Alpha",
			AlbumArtists: []string{"Alpha"},
		}, "", nil); err != nil {
			t.Fatalf("retag 2->1: %v", err)
		}
		atomsSolo := readRawFreeformAtoms(t, path)
		assertSingleFreeformAtom(t, atomsSolo, "ARTISTS", nil)
		assertSingleFreeformAtom(t, atomsSolo, "ALBUMARTISTS", nil)
		assertSingleFreeformAtom(t, atomsSolo, "KEEPME", []string{"v1", "v2"})
		if gotID := readMP4CatalogID(path); gotID != 999 {
			t.Fatalf("cnID after retags = %d, want 999", gotID)
		}
	})
}

func TestRewriteLyricsSkipsUnchangedTrackAndUpdatesOnChange(t *testing.T) {
	t.Parallel()
	base := metadataTestMP4(bytes.Repeat([]byte("audio-data-"), 4096), false)
	dir := t.TempDir()
	path := filepath.Join(dir, "track.m4a")
	if err := os.WriteFile(path, base, 0o644); err != nil {
		t.Fatal(err)
	}
	const initialLyrics = "[00:01.00]Hello\n[00:02.00]World"
	if err := writeMP4Tags(path, ammp4.TrackTags{Title: "Song", Lyrics: initialLyrics}); err != nil {
		t.Fatal(err)
	}
	if got, ok := readMP4Lyrics(path); !ok || got != initialLyrics {
		t.Fatalf("readMP4Lyrics = (%q, %v), want (%q, true)", got, ok, initialLyrics)
	}

	cfg := config.Default()
	cfg.Download.TempDir = t.TempDir()
	d := newTestDownloader(&Downloader{cfg: cfg})
	m := realMedia{d: d}

	oldTime := time.Now().Add(-10 * time.Second).Truncate(time.Second)
	if err := os.Chtimes(path, oldTime, oldTime); err != nil {
		t.Fatal(err)
	}
	beforeInfo := snapshotFileInfo(t, path)
	if changed, err := m.rewriteLyrics(context.Background(), path, initialLyrics); err != nil || changed {
		t.Fatalf("rewriteLyrics no-op: changed=%v, err=%v", changed, err)
	}
	afterNoop, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(beforeInfo, afterNoop) || !afterNoop.ModTime().Equal(beforeInfo.ModTime()) {
		t.Fatal("rewriteLyrics rewrote the file even though embedded lyrics matched")
	}

	// Small lyrics update fits inside the 16 KiB head free padding (same inode).
	const updatedLyrics = "[00:01.00]Updated\n[00:02.00]Lyrics"
	if changed, err := m.rewriteLyrics(context.Background(), path, updatedLyrics); err != nil || !changed {
		t.Fatalf("rewriteLyrics update: changed=%v, err=%v", changed, err)
	}
	afterUpdate, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(beforeInfo, afterUpdate) {
		t.Fatal("rewriteLyrics unexpectedly replaced file inode instead of using in-place head free padding")
	}
	if got, ok := readMP4Lyrics(path); !ok || got != updatedLyrics {
		t.Fatalf("readMP4Lyrics after update = (%q, %v), want (%q, true)", got, ok, updatedLyrics)
	}
	if gotTitle := readTestMP4Tags(t, path).Title; gotTitle != "Song" {
		t.Fatalf("title after rewriteLyrics = %q, want Song", gotTitle)
	}

	// Oversized lyrics (> 16 KiB padding) stream-remux atomically with refreshed 16 KiB padding.
	hugeLyrics := string(bytes.Repeat([]byte("[00:01.00]Long synced lyric line\n"), 800))
	if changed, err := m.rewriteLyrics(context.Background(), path, hugeLyrics); err != nil || !changed {
		t.Fatalf("rewriteLyrics overflow: changed=%v, err=%v", changed, err)
	}
	afterOverflow, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if os.SameFile(beforeInfo, afterOverflow) {
		t.Fatal("rewriteLyrics overflow unexpectedly kept old inode instead of atomic faststart remux")
	}
	if got, ok := readMP4Lyrics(path); !ok || got != hugeLyrics {
		t.Fatalf("readMP4Lyrics after overflow mismatch (ok=%v len=%d want=%d)", ok, len(got), len(hugeLyrics))
	}
	if gotTitle := readTestMP4Tags(t, path).Title; gotTitle != "Song" {
		t.Fatalf("title after overflow rewriteLyrics = %q, want Song", gotTitle)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	boxes, err := readTopLevelMP4Boxes(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		t.Fatal(err)
	}
	if got := tagPaddingSize(t, raw, boxes); got != faststartFreePaddingBytes {
		t.Fatalf("refreshed free padding = %d, want %d", got, faststartFreePaddingBytes)
	}
}

func TestRewriteLyricsSweepsStaleTrackPartWithoutRemovingSidecarPart(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, "01 Song.m4a")
	payload := bytes.Repeat([]byte("part-cleanup-"), 128)
	if err := os.WriteFile(path, metadataHeadSlotTestMP4(payload, faststartFreePaddingBytes), 0o644); err != nil {
		t.Fatal(err)
	}
	staleTrackPart := filepath.Join(dir, "01 Song.m4a.1234567890.part")
	activeSidecarPart := filepath.Join(dir, "01 Song.lrc.1234567890.part")
	if err := os.WriteFile(staleTrackPart, []byte("orphan"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(activeSidecarPart, []byte("staged-lrc"), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg := config.Default()
	cfg.Download.TempDir = t.TempDir()
	d := newTestDownloader(&Downloader{cfg: cfg})
	m := realMedia{d: d}
	if _, err := m.rewriteLyrics(context.Background(), path, "[00:01.00]Fresh"); err != nil {
		t.Fatalf("rewriteLyrics: %v", err)
	}
	if _, err := os.Stat(staleTrackPart); !os.IsNotExist(err) {
		t.Fatalf("stale track .part was not swept: err=%v", err)
	}
	if _, err := os.Stat(activeSidecarPart); err != nil {
		t.Fatalf("staged sidecar .part was unexpectedly deleted: %v", err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".mp4tag-") {
			t.Fatalf("music library polluted with temp file %s", e.Name())
		}
	}
}

func TestWriteMetadataRespectsContextCancelOnStreamingFaststart(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, "cancel-meta.m4a")
	orig := metadataTestMP4(bytes.Repeat([]byte("meta-cancel-"), 128), false)
	if err := os.WriteFile(path, orig, 0o644); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := newMP4Processor(config.Default()).writeMetadata(ctx, path, applemusic.Song{ID: "123", Name: "Cancelled Track"}, "", nil)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("writeMetadata err = %v, want context.Canceled", err)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(after, orig) {
		t.Fatal("writeMetadata modified file despite canceled context")
	}
}
