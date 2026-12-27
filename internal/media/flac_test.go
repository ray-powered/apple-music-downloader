package media

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"amdl/internal/applemusic"
	"amdl/internal/config"

	flacpcm "github.com/tphakala/go-flac/pcm"
)

func TestTranscodeALACToFLACRoundTrip(t *testing.T) {
	t.Parallel()
	ffmpegPath, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not found on PATH; skipping ALAC-to-FLAC reference round-trip")
	}

	coverJPEG := makeTestJPEG(t, 64, 64)

	cases := []struct {
		name       string
		sampleRate int
		channels   int
		bitDepth   int
		level      int
	}{
		{"16bit_44k1_stereo_L5", 44100, 2, 16, 5},
		{"24bit_96k_stereo_L5", 96000, 2, 24, 5},
		{"24bit_192k_stereo_L8", 192000, 2, 24, 8},
		{"16bit_44k1_mono_L0", 44100, 1, 16, 0},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			wavPath := filepath.Join(dir, "in.wav")
			m4aPath := filepath.Join(dir, "in.m4a")
			flacPath := filepath.Join(dir, "out.flac")

			frames := tc.sampleRate / 2
			if frames < 5000 {
				frames = 5000
			}
			wantPCM := synthFLACTestPCM(frames, tc.channels, tc.bitDepth)
			if err := writeFLACTestWAV(wavPath, tc.sampleRate, tc.channels, tc.bitDepth, wantPCM); err != nil {
				t.Fatalf("write wav: %v", err)
			}

			sampleFmt := "s16p"
			if tc.bitDepth == 24 {
				sampleFmt = "s32p"
			}
			if out, err := exec.Command(ffmpegPath, "-v", "error", "-y", "-i", wavPath, "-c:a", "alac", "-sample_fmt", sampleFmt, m4aPath).CombinedOutput(); err != nil {
				t.Fatalf("ffmpeg alac encode: %v (%s)", err, string(out))
			}

			song := applemusic.Song{
				ID:            "1234567890",
				Name:          "Test Track",
				ArtistName:    "Artist A & Artist B",
				Artists:       []string{"Artist A", "Artist B"},
				AlbumName:     "Test Album",
				AlbumArtist:   "Artist A & Artist B",
				AlbumArtists:  []string{"Artist A", "Artist B"},
				ComposerName:  "Composer One",
				GenreNames:    []string{"Electronic"},
				TrackNumber:   3,
				TrackCount:    12,
				DiscNumber:    1,
				DiscCount:     2,
				AlbumRelease:  "2026-04-01",
				ReleaseDate:   "2026-04-01T00:00:00Z",
				Copyright:     "℗ 2026 Test Label",
				RecordLabel:   "Test Label",
				ISRC:          "USTEST2600001",
				UPC:           "190296384646",
				ContentRating: "explicit",
				AlbumID:       "987654321",
				ArtistID:      "555555",
			}
			cfg := config.Default().Download
			cfg.ArtistSeparator = "; "
			tags := buildFLACTags(cfg, song, "[00:01.00]Hello FLAC")

			res, err := transcodeALACToFLAC(context.Background(), m4aPath, flacPath, tc.level, tags, coverJPEG)
			if err != nil {
				t.Fatalf("transcodeALACToFLAC: %v", err)
			}
			if res.SampleRate != tc.sampleRate || res.BitDepth != tc.bitDepth || res.Channels != tc.channels {
				t.Fatalf("result format = %+v, want %dHz/%dbit/%dch", res, tc.sampleRate, tc.bitDepth, tc.channels)
			}
			if int(res.TotalSamples) != frames {
				t.Fatalf("TotalSamples = %d, want %d", res.TotalSamples, frames)
			}
			if res.CoverSkippedSize != 0 {
				t.Fatalf("unexpected CoverSkippedSize = %d", res.CoverSkippedSize)
			}

			// 1. Verify header-only STREAMINFO parser.
			si, err := readFLACStreamInfo(flacPath)
			if err != nil {
				t.Fatalf("readFLACStreamInfo: %v", err)
			}
			if si.SampleRate != tc.sampleRate || si.BitsPerSample != tc.bitDepth || si.Channels != tc.channels || int(si.TotalSamples) != frames {
				t.Fatalf("STREAMINFO = %+v, want %dHz/%dbit/%dch/%d", si, tc.sampleRate, tc.bitDepth, tc.channels, frames)
			}

			// 2. Verify FLAC decodes bit-identically with MD5 verification via go-flac/pcm.
			f, err := os.Open(flacPath)
			if err != nil {
				t.Fatalf("open flac: %v", err)
			}
			decodedPCM, _, err := flacpcm.DecodeInterleaved(f)
			_ = f.Close()
			if err != nil {
				t.Fatalf("go-flac DecodeInterleaved (including MD5 check): %v", err)
			}
			bytesPerSample := tc.bitDepth / 8
			wantInterleaved := make([]byte, frames*tc.channels*bytesPerSample)
			ident := make([]int, tc.channels)
			for ch := range tc.channels {
				ident[ch] = ch
			}
			packInterleavedLE(wantInterleaved, wantPCM, ident, frames, bytesPerSample)
			if !bytes.Equal(decodedPCM, wantInterleaved) {
				t.Fatalf("decoded FLAC PCM differs from source ALAC PCM")
			}

			// 3. Verify ffmpeg decodes FLAC with zero errors/warnings.
			if out, err := exec.Command(ffmpegPath, "-v", "error", "-i", flacPath, "-f", "null", "-").CombinedOutput(); err != nil || len(out) > 0 {
				t.Fatalf("ffmpeg decode check failed: err=%v out=%q", err, string(out))
			}

			// 4. Verify Vorbis Comments (including multi-value ARTISTS/ALBUMARTISTS & LYRICS) and PICTURE block.
			f2, err := os.Open(flacPath)
			if err != nil {
				t.Fatalf("reopen flac: %v", err)
			}
			st2, _ := f2.Stat()
			blocks, _, err := readFLACMetadataBlocks(f2, st2.Size())
			if err != nil {
				_ = f2.Close()
				t.Fatalf("readFLACMetadataBlocks: %v", err)
			}
			var gotPic, gotVC, gotPad, gotSeek bool
			var gotTags []flacTag
			for _, b := range blocks {
				switch b.typ {
				case flacBlockSeekTable:
					gotSeek = true
				case flacBlockPicture:
					gotPic = true
				case flacBlockPadding:
					gotPad = true
				case flacBlockVorbisComment:
					gotVC = true
					raw := make([]byte, b.payloadLen)
					_, _ = f2.ReadAt(raw, b.payloadOff)
					_, gotTags, err = parseVorbisCommentPayload(raw)
					if err != nil {
						_ = f2.Close()
						t.Fatalf("parseVorbisCommentPayload: %v", err)
					}
				}
			}
			_ = f2.Close()
			if !gotSeek || !gotPic || !gotVC || !gotPad {
				t.Fatalf("missing expected blocks: seek=%v pic=%v vc=%v pad=%v", gotSeek, gotPic, gotVC, gotPad)
			}
			var gotArtists []string
			for _, tag := range gotTags {
				if tag.Key == "ARTISTS" {
					gotArtists = append(gotArtists, tag.Value)
				}
			}
			if !reflect.DeepEqual(gotArtists, []string{"Artist A", "Artist B"}) {
				t.Fatalf("ARTISTS = %v, want [Artist A Artist B]", gotArtists)
			}
			lyrics, ok := readFLACLyrics(flacPath)
			if !ok || lyrics != "[00:01.00]Hello FLAC" {
				t.Fatalf("readFLACLyrics = (%q, %v), want ([00:01.00]Hello FLAC, true)", lyrics, ok)
			}
		})
	}
}

func TestFLACCoverExceeds16MiBSkipped(t *testing.T) {
	t.Parallel()
	oversized := make([]byte, flacMaxMetadataBlockBytes+1024)
	payload, skipped, err := encodeFLACPicturePayload(oversized)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !skipped || payload != nil {
		t.Fatalf("expected oversized cover to be skipped cleanly, got skipped=%v len=%d", skipped, len(payload))
	}
}

func TestRewriteFLACLyricsInPlaceAndOverflow(t *testing.T) {
	t.Parallel()
	ffmpegPath, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not found on PATH")
	}

	dir := t.TempDir()
	wavPath := filepath.Join(dir, "in.wav")
	m4aPath := filepath.Join(dir, "in.m4a")
	flacPath := filepath.Join(dir, "out.flac")

	pcm := synthFLACTestPCM(5000, 2, 16)
	if err := writeFLACTestWAV(wavPath, 44100, 2, 16, pcm); err != nil {
		t.Fatalf("write wav: %v", err)
	}
	if out, err := exec.Command(ffmpegPath, "-v", "error", "-y", "-i", wavPath, "-c:a", "alac", m4aPath).CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg alac: %v (%s)", err, string(out))
	}

	tags := []flacTag{{Key: "TITLE", Value: "Lyrics Test"}, {Key: "LYRICS", Value: "[00:01.00]v1"}}
	if _, err := transcodeALACToFLAC(context.Background(), m4aPath, flacPath, 5, tags, makeTestJPEG(t, 32, 32)); err != nil {
		t.Fatalf("transcode: %v", err)
	}

	// Capture initial file size: in-place rewrite inside 16 KiB PADDING must not change file size!
	stBefore, err := os.Stat(flacPath)
	if err != nil {
		t.Fatalf("stat before: %v", err)
	}

	// 1. In-place lyrics rewrite (fits inside 16 KiB padding).
	if err := rewriteFLACLyrics(context.Background(), flacPath, "[00:02.00]v2 updated in place", nil); err != nil {
		t.Fatalf("in-place rewriteFLACLyrics: %v", err)
	}
	stAfterInPlace, err := os.Stat(flacPath)
	if err != nil {
		t.Fatalf("stat after in-place: %v", err)
	}
	if stAfterInPlace.Size() != stBefore.Size() {
		t.Fatalf("in-place rewrite changed file size: %d -> %d", stBefore.Size(), stAfterInPlace.Size())
	}
	if got, ok := readFLACLyrics(flacPath); !ok || got != "[00:02.00]v2 updated in place" {
		t.Fatalf("lyrics after in-place = (%q, %v)", got, ok)
	}

	// 2. Overflow lyrics rewrite (> 20 KiB, exceeds 16 KiB padding -> streaming fallback).
	bigLyrics := strings.Repeat("[00:10.00]Overflowing lyrics line for streaming rewrite test.\n", 400)
	if err := rewriteFLACLyrics(context.Background(), flacPath, bigLyrics, nil); err != nil {
		t.Fatalf("overflow rewriteFLACLyrics: %v", err)
	}
	if got, ok := readFLACLyrics(flacPath); !ok || got != bigLyrics {
		t.Fatalf("lyrics after overflow mismatch (len got=%d want=%d)", len(got), len(bigLyrics))
	}

	// Verify audio still decodes cleanly with MD5 verification after both rewrites.
	f, err := os.Open(flacPath)
	if err != nil {
		t.Fatalf("open after rewrites: %v", err)
	}
	defer f.Close()
	if _, _, err := flacpcm.DecodeInterleaved(f); err != nil {
		t.Fatalf("FLAC integrity failed after lyrics rewrites: %v", err)
	}
}

func TestCancelledFLACCommentWindowPreservesTrack(t *testing.T) {
	t.Parallel()
	fixture, _ := newLyricsRefreshFixture(t, "flac")
	f, err := os.OpenFile(fixture.outPath, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	blocks, _, err := readFLACMetadataBlocks(f, int64(len(fixture.old[fixture.outPath])))
	if err != nil {
		t.Fatal(err)
	}
	update, err := encodeVorbisCommentPayload("test", []flacTag{{Key: "LYRICS", Value: "new tag"}})
	if err != nil {
		t.Fatal(err)
	}
	comment := slices.IndexFunc(blocks, func(b flacMetadataBlock) bool { return b.typ == flacBlockVorbisComment })
	window, padding := flacCommentWindow(blocks, comment, len(update))
	if len(window) == 0 {
		t.Fatal("fixture must allow an in-place update")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel() // The tag was prepared, but no bytes were written yet.
	if err := rewriteFLACCommentWindow(ctx, f, window, update, padding); !errors.Is(err, context.Canceled) {
		t.Fatalf("in-place update after cancellation: %v", err)
	}
	fixture.assertFolder(t, fixture.old)
}

func TestFLACCommentGrowthAcrossPicture(t *testing.T) {
	t.Parallel()
	// TagLib moves VORBIS_COMMENT before the first PICTURE and pads the tail.
	// Include an opaque APPLICATION block so a successful edit can't silently
	// discard or reinterpret metadata between the comment and the padding.
	picture, _, err := encodeFLACPicturePayload(makeTestJPEG(t, 16, 16))
	if err != nil {
		t.Fatal(err)
	}
	vendor := "external vendor"
	tags := []flacTag{{Key: "CUSTOM", Value: "keep me"}}
	comment, err := encodeVorbisCommentPayload(vendor, tags)
	if err != nil {
		t.Fatal(err)
	}
	lyrics := "[00:00.00]互換"
	growth := 4 + len("LYRICS=") + len(lyrics)
	for _, tc := range []struct {
		name      string
		extra     int
		largeHead bool
		split     bool
	}{
		{name: "spare", extra: 64},
		{name: "exact"},
		{name: "too-short-for-header", extra: 3},
		{name: "header-only", extra: 4},
		{name: "distributed", split: true},
		{name: "over-write-limit", extra: 64, largeHead: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var src bytes.Buffer
			src.WriteString("fLaC")
			block := func(kind byte, last bool, data []byte) {
				t.Helper()
				if err := writeFLACBlockHeader(&src, kind, last, len(data)); err != nil {
					t.Fatal(err)
				}
				src.Write(data)
			}
			app := []byte("test\x00\xff")
			if tc.largeHead {
				app = append(app, make([]byte, maxSingleWriteHeadSlotBytes)...)
			}
			block(flacBlockStreamInfo, false, make([]byte, 34))
			tail := growth + tc.extra
			if tc.split {
				block(flacBlockPadding, false, make([]byte, 4))
				block(flacBlockPadding, false, make([]byte, 4))
				tail -= 16
			}
			block(flacBlockVorbisComment, false, comment)
			block(flacBlockPicture, false, picture)
			block(2, false, app) // APPLICATION
			block(flacBlockPadding, true, make([]byte, tail-4))
			audioStart := src.Len()
			src.WriteString("untouched frame bytes")
			path := filepath.Join(t.TempDir(), "edited.flac")
			if err := os.WriteFile(path, src.Bytes(), 0o600); err != nil {
				t.Fatal(err)
			}
			before := snapshotFileInfo(t, path)
			if err := rewriteFLACLyrics(t.Context(), path, lyrics, nil); err != nil {
				t.Fatal(err)
			}
			after, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			padding := tc.extra
			wantStart := audioStart
			if padding > 0 && padding < 4 {
				padding = 4 + flacDefaultPaddingBytes
				wantStart += padding - tc.extra
			}
			wantInPlace := !tc.largeHead && wantStart == audioStart
			if os.SameFile(before, after) != wantInPlace {
				t.Errorf("in-place edit = %t, want %t", !wantInPlace, wantInPlace)
			}
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			blocks, off, err := readFLACMetadataBlocks(bytes.NewReader(data), int64(len(data)))
			if err != nil {
				t.Fatal(err)
			}
			if off != int64(wantStart) || !bytes.Equal(data[off:], src.Bytes()[audioStart:]) {
				t.Fatalf("unexpected audio offset or bytes (offset %d, want %d)", off, wantStart)
			}
			wantComment, err := encodeVorbisCommentPayload(vendor, append(tags, flacTag{Key: "LYRICS", Value: lyrics}))
			if err != nil {
				t.Fatal(err)
			}
			want := map[byte][]byte{flacBlockPicture: picture, 2: app, flacBlockVorbisComment: wantComment}
			if padding > 0 {
				want[flacBlockPadding] = make([]byte, padding-4)
			}
			for _, b := range blocks[1:] {
				if payload, ok := want[b.typ]; !ok || !bytes.Equal(payload, data[b.payloadOff:b.payloadOff+b.payloadLen]) {
					t.Fatalf("unexpected metadata block or payload of type %d", b.typ)
				}
				delete(want, b.typ)
			}
			if len(want) != 0 {
				t.Fatalf("lost %d metadata blocks", len(want))
			}
		})
	}
}

func TestFLACPathsAndResetRetarget(t *testing.T) {
	t.Parallel()
	cfg := config.Default()
	cfg.Download.DownloadsDir = "/music"
	cfg.Download.LosslessFormat = config.LosslessFormatFLAC
	cfg.Download.LibraryPathFormat = "library/{AlbumArtist}/{AlbumName}/{SongNumber:02d}. {SongName} [{Codec}]"

	song := applemusic.Song{
		ID: "1", Name: "Nikes", ArtistName: "Frank Ocean", AlbumName: "Blonde", AlbumArtist: "Frank Ocean", TrackNumber: 1,
	}
	album := applemusic.Collection{ID: "a1", Name: "Blonde", Artist: "Frank Ocean", Tracks: []applemusic.Song{song}}
	p := libraryPlacement{Album: album, Index: 1, Number: 1}

	if got := libraryTrackPathFor(cfg, p, "alac", "24-bit/96 kHz"); got != filepath.Join("/music", "library", "Frank Ocean", "Blonde", "01. Nikes [FLAC].flac") {
		t.Fatalf("ALAC->FLAC path = %q", got)
	}
	if got := libraryTrackPathFor(cfg, p, "aac", "256Kbps"); got != filepath.Join("/music", "library", "Frank Ocean", "Blonde", "01. Nikes [AAC].m4a") {
		t.Fatalf("AAC fallback path = %q, want .m4a", got)
	}
	if got := lyricsSidecarPath("/music/01. Nikes.flac", "lrc"); got != "/music/01. Nikes.lrc" {
		t.Fatalf("lyricsSidecarPath(.flac, lrc) = %q", got)
	}
	if got := lyricsSidecarPath("/music/01. Nikes.flac", "ttml"); got != "/music/01. Nikes.ttml" {
		t.Fatalf("lyricsSidecarPath(.flac, ttml) = %q", got)
	}

	// Extra quality suffix off a .flac main path must strip .flac cleanly.
	cfg.Download.LibraryPathFormat = "library/{AlbumArtist}/{AlbumName}/{SongNumber:02d}. {SongName}"
	extraTarget := trackTarget{collectionType: applemusic.TypeAlbum, extra: true, mainPath: "/music/library/Frank Ocean/Blonde/01. Nikes.flac"}
	if got := extraTarget.outputPath(cfg, song, "ec3", "768Kbps"); filepath.ToSlash(got) != "/music/library/Frank Ocean/Blonde/01. Nikes [EC3 768Kbps].m4a" {
		t.Fatalf("extra ec3 off .flac main = %q", got)
	}

	// Resetting a previously completed .m4a slot under lossless_format=flac
	// retargets the extension to .flac while keeping folder and stem intact.
	resetTarget := trackTarget{
		collectionType: applemusic.TypeAlbum,
		fixedPath:      "/music/library/Frank Ocean/Blonde/01. Nikes.m4a",
		replace:        true,
	}
	if got := resetTarget.outputPath(cfg, song, "alac", "24-bit/96 kHz"); got != "/music/library/Frank Ocean/Blonde/01. Nikes.flac" {
		t.Fatalf("reset retarget .m4a -> .flac = %q", got)
	}
	// Non-replacing fixedPath stays pinned to the existing file.
	pinnedTarget := trackTarget{
		collectionType: applemusic.TypeAlbum,
		fixedPath:      "/music/library/Frank Ocean/Blonde/01. Nikes.m4a",
		replace:        false,
	}
	if got := pinnedTarget.outputPath(cfg, song, "alac", "24-bit/96 kHz"); got != "/music/library/Frank Ocean/Blonde/01. Nikes.m4a" {
		t.Fatalf("non-replacing fixedPath changed = %q", got)
	}
}

func TestReadAdoptedAudioInfoFLAC(t *testing.T) {
	t.Parallel()
	ffmpegPath, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not found on PATH")
	}
	dir := t.TempDir()
	wavPath := filepath.Join(dir, "in.wav")
	m4aPath := filepath.Join(dir, "in.m4a")
	flacPath := filepath.Join(dir, "out.flac")
	if err := writeFLACTestWAV(wavPath, 96000, 2, 24, synthFLACTestPCM(5000, 2, 24)); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(ffmpegPath, "-v", "error", "-y", "-i", wavPath, "-c:a", "alac", "-sample_fmt", "s32p", m4aPath).CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg alac: %v (%s)", err, string(out))
	}
	if _, err := transcodeALACToFLAC(context.Background(), m4aPath, flacPath, 5, nil, nil); err != nil {
		t.Fatalf("transcode: %v", err)
	}
	info := readAdoptedAudioInfo(flacPath)
	if info.entry != "flac" || info.codec != "flac" || info.bitDepth != 24 || info.sampleRate != 96000 || info.quality != "24-bit/96 kHz" {
		t.Fatalf("readAdoptedAudioInfo(flac) = %+v", info)
	}
	if codec, same := adoptedCodec(info.entry, "alac"); codec != "flac" || !same {
		t.Fatalf("adoptedCodec(flac, alac) = (%q, %v), want (flac, true)", codec, same)
	}
}

func makeTestJPEG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{R: uint8(x * 4), G: uint8(y * 4), B: 180, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 85}); err != nil {
		t.Fatalf("encode jpeg: %v", err)
	}
	return buf.Bytes()
}

func synthFLACTestPCM(frames, channels, bitDepth int) [][]int32 {
	out := make([][]int32, channels)
	for ch := range out {
		out[ch] = make([]int32, frames)
	}
	maxVal := float64((int64(1) << (bitDepth - 1)) - 2)
	for i := 0; i < frames; i++ {
		t := float64(i) / 44100.0
		for ch := 0; ch < channels; ch++ {
			freq := 330.0 + float64(ch)*165.0 + 200.0*t
			out[ch][i] = int32(math.Round(0.7 * math.Sin(2*math.Pi*freq*t) * maxVal))
		}
	}
	return out
}

func writeFLACTestWAV(path string, sampleRate, channels, bitDepth int, pcm [][]int32) error {
	bytesPerSample := bitDepth / 8
	frames := len(pcm[0])
	dataSize := frames * channels * bytesPerSample
	var buf bytes.Buffer
	buf.Grow(44 + dataSize)
	buf.WriteString("RIFF")
	_ = binary.Write(&buf, binary.LittleEndian, uint32(36+dataSize))
	buf.WriteString("WAVEfmt ")
	_ = binary.Write(&buf, binary.LittleEndian, uint32(16))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(1))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(channels))
	_ = binary.Write(&buf, binary.LittleEndian, uint32(sampleRate))
	_ = binary.Write(&buf, binary.LittleEndian, uint32(sampleRate*channels*bytesPerSample))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(channels*bytesPerSample))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(bitDepth))
	buf.WriteString("data")
	_ = binary.Write(&buf, binary.LittleEndian, uint32(dataSize))
	interleaved := make([]byte, dataSize)
	ident := make([]int, channels)
	for ch := range channels {
		ident[ch] = ch
	}
	packInterleavedLE(interleaved, pcm, ident, frames, bytesPerSample)
	buf.Write(interleaved)
	return os.WriteFile(path, buf.Bytes(), 0o644)
}

func TestTranscodeALACToFLAC51ChannelOrder(t *testing.T) {
	t.Parallel()
	ffmpegPath, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not found on PATH")
	}

	dir := t.TempDir()
	wavPath := filepath.Join(dir, "51.wav")
	alacPath := filepath.Join(dir, "51.m4a")
	flacPath := filepath.Join(dir, "51.flac")

	// Generate 6 distinct per-channel waveforms (FL, FR, FC, LFE, BL, BR).
	pcm := synthFLACTestPCM(4096, 6, 16)
	if err := writeFLACTestWAV(wavPath, 48000, 6, 16, pcm); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(ffmpegPath, "-v", "error", "-y", "-i", wavPath, "-channel_layout", "5.1", "-c:a", "alac", alacPath).CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg 5.1 alac: %v (%s)", err, string(out))
	}
	if _, err := transcodeALACToFLAC(context.Background(), alacPath, flacPath, 5, nil, nil); err != nil {
		t.Fatalf("transcodeALACToFLAC 5.1: %v", err)
	}

	// Decode both source ALAC and output FLAC with ffmpeg's reference decoders
	// and verify bit-for-bit equality across all 6 speaker channels.
	alacRaw, err := exec.Command(ffmpegPath, "-v", "error", "-i", alacPath, "-f", "s16le", "-acodec", "pcm_s16le", "pipe:1").Output()
	if err != nil {
		t.Fatalf("ffmpeg decode alac 5.1: %v", err)
	}
	flacRaw, err := exec.Command(ffmpegPath, "-v", "error", "-i", flacPath, "-f", "s16le", "-acodec", "pcm_s16le", "pipe:1").Output()
	if err != nil {
		t.Fatalf("ffmpeg decode flac 5.1: %v", err)
	}
	if !bytes.Equal(alacRaw, flacRaw) {
		t.Fatalf("5.1 channel order/PCM mismatch vs ffmpeg reference (alac=%d bytes, flac=%d bytes)", len(alacRaw), len(flacRaw))
	}
}

type countingReaderAt struct {
	data  []byte
	reads int
}

func (c *countingReaderAt) ReadAt(p []byte, off int64) (int, error) {
	c.reads++
	if off < 0 || off >= int64(len(c.data)) {
		return 0, io.EOF
	}
	n := copy(p, c.data[off:])
	if n < len(p) {
		return n, io.EOF
	}
	return n, nil
}

func TestSeqWindowReader(t *testing.T) {
	t.Parallel()
	data := make([]byte, 4096)
	for i := range data {
		data[i] = byte(i*31 + 7)
	}
	src := &countingReaderAt{data: data}
	w := seqWindowReader{r: src, buf: make([]byte, 256)}
	var scratch []byte

	// 1. Sequential packets batch into ~16 ReadAt calls instead of 128.
	for off := int64(0); off < int64(len(data)); off += 32 {
		pkt, err := w.readPacket(off, 32, &scratch)
		if err != nil {
			t.Fatalf("readPacket(%d, 32): %v", off, err)
		}
		if !bytes.Equal(pkt, data[off:off+32]) {
			t.Fatalf("mismatch at offset %d", off)
		}
	}
	if src.reads != 16 {
		t.Fatalf("sequential ReadAt count = %d, want 16", src.reads)
	}

	// 2. Non-sequential backward jump refills window cleanly.
	pkt, err := w.readPacket(100, 40, &scratch)
	if err != nil || !bytes.Equal(pkt, data[100:140]) {
		t.Fatalf("backward jump mismatch: err=%v", err)
	}

	// 3. Packet larger than window falls back to direct ReadAt into scratch.
	big, err := w.readPacket(512, 600, &scratch)
	if err != nil || !bytes.Equal(big, data[512:1112]) {
		t.Fatalf("oversized packet mismatch: err=%v", err)
	}

	// 4. Short read past EOF returns io.ErrUnexpectedEOF.
	if _, err := w.readPacket(int64(len(data)-8), 16, &scratch); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("short EOF read err = %v, want io.ErrUnexpectedEOF", err)
	}
}

func TestPatchFLACConsolidatesDuplicateVorbisCommentBlocksWithoutDroppingTags(t *testing.T) {
	t.Parallel()

	vc1, err := encodeVorbisCommentPayload("vendor-one", []flacTag{
		{Key: "TITLE", Value: "Dual Block Track"},
		{Key: "LYRICS", Value: "[00:01.00]old-lyrics"},
		{Key: "REPLAYGAIN_TRACK_GAIN", Value: "-1.00 dB"},
	})
	if err != nil {
		t.Fatal(err)
	}
	vc2, err := encodeVorbisCommentPayload("vendor-two", []flacTag{
		{Key: "CUSTOM", Value: "KEEP_ME"},
		{Key: "ARTISTS", Value: "Artist Two"},
		{Key: "LYRICS", Value: "[00:01.00]stale-dup-lyrics"},
	})
	if err != nil {
		t.Fatal(err)
	}
	audioTail := []byte("untouched-flac-audio-frames")

	buildDupFLAC := func(t *testing.T) string {
		t.Helper()
		var src bytes.Buffer
		src.WriteString("fLaC")
		writeBlock := func(kind byte, last bool, data []byte) {
			t.Helper()
			if err := writeFLACBlockHeader(&src, kind, last, len(data)); err != nil {
				t.Fatal(err)
			}
			src.Write(data)
		}
		writeBlock(flacBlockStreamInfo, false, make([]byte, 34))
		writeBlock(flacBlockVorbisComment, false, vc1)
		writeBlock(flacBlockVorbisComment, false, vc2)
		writeBlock(flacBlockPadding, true, make([]byte, 512))
		src.Write(audioTail)
		p := filepath.Join(t.TempDir(), "dup_vc.flac")
		if err := os.WriteFile(p, src.Bytes(), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}

	assertConsolidated := func(t *testing.T, path string) (string, []flacTag) {
		t.Helper()
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		blocks, audioOff, err := readFLACMetadataBlocks(bytes.NewReader(raw), int64(len(raw)))
		if err != nil {
			t.Fatalf("readFLACMetadataBlocks: %v", err)
		}
		if !bytes.Equal(raw[audioOff:], audioTail) {
			t.Fatal("audio frames were modified during duplicate VORBIS_COMMENT consolidation")
		}
		vcCount := 0
		var vendor string
		var tags []flacTag
		for _, b := range blocks {
			if b.typ != flacBlockVorbisComment {
				continue
			}
			vcCount++
			var perr error
			vendor, tags, perr = parseVorbisCommentPayload(raw[b.payloadOff : b.payloadOff+b.payloadLen])
			if perr != nil {
				t.Fatalf("parseVorbisCommentPayload: %v", perr)
			}
		}
		if vcCount != 1 {
			t.Fatalf("VORBIS_COMMENT block count = %d, want 1", vcCount)
		}
		return vendor, tags
	}

	t.Run("RewriteLyricsPreservesSecondBlockTags", func(t *testing.T) {
		t.Parallel()
		path := buildDupFLAC(t)
		const wantLyrics = "[00:02.00]updated-lyrics"
		if err := rewriteFLACLyrics(t.Context(), path, wantLyrics, nil); err != nil {
			t.Fatalf("rewriteFLACLyrics: %v", err)
		}
		vendor, tags := assertConsolidated(t, path)
		if vendor != "vendor-one" {
			t.Fatalf("vendor = %q, want vendor-one", vendor)
		}
		want := []flacTag{
			{Key: "TITLE", Value: "Dual Block Track"},
			{Key: "REPLAYGAIN_TRACK_GAIN", Value: "-1.00 dB"},
			{Key: "CUSTOM", Value: "KEEP_ME"},
			{Key: "ARTISTS", Value: "Artist Two"},
			{Key: "LYRICS", Value: wantLyrics},
		}
		if !reflect.DeepEqual(tags, want) {
			t.Fatalf("merged tags = %+v, want %+v", tags, want)
		}
	})

	t.Run("PatchReplayGainPreservesSecondBlockTags", func(t *testing.T) {
		t.Parallel()
		path := buildDupFLAC(t)
		rg := replayGainTags{TrackGain: "-6.50 dB", TrackPeak: "0.875000"}
		if err := patchFLACReplayGain(t.Context(), path, rg, nil); err != nil {
			t.Fatalf("patchFLACReplayGain: %v", err)
		}
		_, tags := assertConsolidated(t, path)
		gotMap := map[string]string{}
		for _, tag := range tags {
			gotMap[tag.Key] = tag.Value
		}
		if gotMap["CUSTOM"] != "KEEP_ME" || gotMap["TITLE"] != "Dual Block Track" ||
			gotMap["ARTISTS"] != "Artist Two" || gotMap["REPLAYGAIN_TRACK_GAIN"] != "-6.50 dB" ||
			gotMap["REPLAYGAIN_TRACK_PEAK"] != "0.875000" {
			t.Fatalf("merged ReplayGain tags missing expected entries: %+v", tags)
		}
	})
}

func TestConcurrentFLACReplayGainAndLyricsPreserveAllTags(t *testing.T) {
	t.Parallel()
	picture, _, err := encodeFLACPicturePayload(makeTestJPEG(t, 16, 16))
	if err != nil {
		t.Fatal(err)
	}
	comment, err := encodeVorbisCommentPayload("vendor", []flacTag{{Key: "CUSTOM", Value: "keep-me"}})
	if err != nil {
		t.Fatal(err)
	}
	app := []byte("opaque-application-payload")

	var src bytes.Buffer
	src.WriteString("fLaC")
	writeBlock := func(kind byte, last bool, data []byte) {
		t.Helper()
		if err := writeFLACBlockHeader(&src, kind, last, len(data)); err != nil {
			t.Fatal(err)
		}
		src.Write(data)
	}
	writeBlock(flacBlockStreamInfo, false, make([]byte, 34))
	writeBlock(flacBlockVorbisComment, false, comment)
	writeBlock(flacBlockPicture, false, picture)
	writeBlock(2, false, app)
	writeBlock(flacBlockPadding, true, make([]byte, 4096))
	audioStart := src.Len()
	audioTail := []byte("untouched-flac-audio-frames")
	src.Write(audioTail)

	path := filepath.Join(t.TempDir(), "concurrent.flac")
	if err := os.WriteFile(path, src.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}

	const iters = 40
	errCh := make(chan error, 2)
	var start, wg sync.WaitGroup
	start.Add(1)
	wg.Add(2)

	go func() {
		defer wg.Done()
		start.Wait()
		for i := range iters {
			rg := replayGainTags{
				AlbumGain: fmt.Sprintf("-%d.00 dB", i),
				AlbumPeak: "0.950000",
			}
			if err := patchFLACReplayGain(t.Context(), path, rg, nil); err != nil {
				errCh <- fmt.Errorf("patchFLACReplayGain[%d]: %w", i, err)
				return
			}
		}
	}()
	go func() {
		defer wg.Done()
		start.Wait()
		for i := range iters {
			lyrics := fmt.Sprintf("[00:%02d.00]concurrent-lyrics-%d", i%60, i)
			if err := rewriteFLACLyrics(t.Context(), path, lyrics, nil); err != nil {
				errCh <- fmt.Errorf("rewriteFLACLyrics[%d]: %w", i, err)
				return
			}
		}
	}()

	start.Done()
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatal(err)
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	blocks, off, err := readFLACMetadataBlocks(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatalf("FLAC metadata corrupted after concurrent edits: %v", err)
	}
	if off != int64(audioStart) || !bytes.Equal(data[off:], audioTail) {
		t.Fatalf("audio frames shifted or altered: off=%d want=%d", off, audioStart)
	}
	var gotPic, gotApp []byte
	gotTags := map[string]string{}
	for _, b := range blocks {
		payload := data[b.payloadOff : b.payloadOff+b.payloadLen]
		switch b.typ {
		case flacBlockPicture:
			gotPic = payload
		case 2:
			gotApp = payload
		case flacBlockVorbisComment:
			_, tags, err := parseVorbisCommentPayload(payload)
			if err != nil {
				t.Fatalf("parseVorbisCommentPayload: %v", err)
			}
			for _, tag := range tags {
				gotTags[tag.Key] = tag.Value
			}
		}
	}
	if !bytes.Equal(gotPic, picture) || !bytes.Equal(gotApp, app) {
		t.Fatalf("intervening PICTURE/APPLICATION blocks corrupted")
	}
	wantGain := fmt.Sprintf("-%d.00 dB", iters-1)
	wantLyrics := fmt.Sprintf("[00:%02d.00]concurrent-lyrics-%d", (iters-1)%60, iters-1)
	if gotTags["CUSTOM"] != "keep-me" || gotTags["REPLAYGAIN_ALBUM_GAIN"] != wantGain || gotTags["LYRICS"] != wantLyrics {
		t.Fatalf("lost or stale tags after concurrent edits: got=%v want CUSTOM=keep-me GAIN=%q LYRICS=%q", gotTags, wantGain, wantLyrics)
	}
}
