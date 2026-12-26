package media

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"amdl/internal/applemusic"
	"amdl/internal/config"
	"amdl/internal/domain"
	"amdl/internal/wrapper"
	mp4ff "github.com/Eyevinn/mp4ff/mp4"
	ammp4 "github.com/SyngUp/amcore-hiro-go/mp4"
)

func generateFragmentedALAC(t testing.TB, seconds string, sampleRate int, sampleFmt string, fragDuration string) []byte {
	t.Helper()
	args := []string{
		"-nostdin", "-y", "-v", "error",
		"-f", "lavfi", "-i", fmt.Sprintf("anoisesrc=d=%s:a=0.3:r=%d", seconds, sampleRate),
		"-ac", "2", "-sample_fmt", sampleFmt, "-c:a", "alac",
		"-f", "mp4", "-movflags", "frag_keyframe+empty_moov+default_base_moof",
	}
	if fragDuration != "" {
		args = append(args, "-frag_duration", fragDuration)
	}
	key := fmt.Sprintf("frag-alac-%s-%d-%s-%s", seconds, sampleRate, sampleFmt, fragDuration)
	return cachedFFmpegFixture(t, key, ".m4a", args...)
}

func decodePCMBytes(t testing.TB, path string, extraArgs ...string) []byte {
	t.Helper()
	args := []string{"-nostdin", "-v", "error"}
	args = append(args, extraArgs...)
	args = append(args, "-i", path, "-f", "s32le", "-c:a", "pcm_s32le", "pipe:1")
	out, err := exec.Command("ffmpeg", args...).Output()
	if err != nil {
		t.Fatalf("decode PCM from %s: %v", path, err)
	}
	if len(out) == 0 {
		t.Fatalf("decoded 0 PCM bytes from %s", path)
	}
	return out
}

func decodePCMSHA256(t testing.TB, path string, extraArgs ...string) [32]byte {
	t.Helper()
	return sha256.Sum256(decodePCMBytes(t, path, extraArgs...))
}

func cencKeySourceForFixture(t testing.TB, key []byte) ammp4.KeySource {
	t.Helper()
	dec, err := ammp4.NewCENCDecrypter(key)
	if err != nil {
		t.Fatal(err)
	}
	return func(int, bool) (ammp4.SampleDecrypter, error) { return dec, nil }
}

func TestALACProgressiveMuxBitExactParity(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not available")
	}
	key := make([]byte, 16)
	iv := make([]byte, 8)
	kid := mp4ff.UUID(make([]byte, 16))
	for _, b := range [][]byte{key, iv, kid} {
		if _, err := rand.Read(b); err != nil {
			t.Fatal(err)
		}
	}

	cases := []struct {
		name         string
		sampleRate   int
		bitDepth     int
		sampleFmt    string
		duration     string
		fragDuration string
	}{
		{name: "44.1k-16bit-single", sampleRate: 44100, bitDepth: 16, sampleFmt: "s16p", duration: "2"},
		{name: "44.1k-16bit-multi", sampleRate: 44100, bitDepth: 16, sampleFmt: "s16p", duration: "3", fragDuration: "500000"},
		{name: "48k-24bit-multi", sampleRate: 48000, bitDepth: 24, sampleFmt: "s32p", duration: "3", fragDuration: "500000"},
		{name: "96k-24bit-hires", sampleRate: 96000, bitDepth: 24, sampleFmt: "s32p", duration: "2", fragDuration: "500000"},
		{name: "192k-24bit-hires", sampleRate: 192000, bitDepth: 24, sampleFmt: "s32p", duration: "2", fragDuration: "500000"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			plain := generateFragmentedALAC(t, tc.duration, tc.sampleRate, tc.sampleFmt, tc.fragDuration)
			fixture := buildEncryptedFixture(t, plain, key, iv, kid)
			keyOf := cencKeySourceForFixture(t, key)

			tmp := t.TempDir()
			plainPath := filepath.Join(tmp, "plain-source.m4a")
			purePath := filepath.Join(tmp, "pure-go.m4a")
			if err := os.WriteFile(plainPath, plain, 0o644); err != nil {
				t.Fatal(err)
			}

			pureProc := newMP4Processor(config.Default())

			afterInputCalled := false
			res, err := pureProc.decryptToFlatAudioFile(context.Background(), bytes.NewReader(fixture.raw), purePath, keyOf, decryptToFlatOptions{
				verifyInline: true,
				afterInput:   func() { afterInputCalled = true },
			})
			if err != nil {
				t.Fatalf("decryptToFlatAudioFile: %v", err)
			}
			if !afterInputCalled {
				t.Fatal("afterInput hook was not called")
			}
			if !res.check.verified || res.check.err != nil || res.check.repairedPackets != 0 {
				t.Fatalf("unexpected inline check result: %+v", res.check)
			}

			if err := ammp4.VerifyMP4FileLayout(context.Background(), purePath); err != nil {
				t.Fatalf("VerifyMP4FileLayout(pure-go): %v", err)
			}
			if err := ffmpegDecodeVerify(context.Background(), purePath); err != nil {
				t.Fatalf("golden ffmpeg decode check(pure-go): %v", err)
			}

			// Compare against the unencrypted ground-truth source (ffmpeg 6.1's
			// pipe remuxer can drop the trailing partial frame on 192 kHz ALAC).
			wantPCM := decodePCMSHA256(t, plainPath)
			gotPCM := decodePCMSHA256(t, purePath)
			if gotPCM != wantPCM {
				t.Fatalf("PCM SHA-256 mismatch: got %x, want %x", gotPCM, wantPCM)
			}

			// Verify random-access seeking parity (stts/stsc/stsz/stco accuracy).
			wantSeekPCM := decodePCMSHA256(t, plainPath, "-ss", "1.0")
			gotSeekPCM := decodePCMSHA256(t, purePath, "-ss", "1.0")
			if gotSeekPCM != wantSeekPCM {
				t.Fatalf("seeked PCM SHA-256 mismatch: got %x, want %x", gotSeekPCM, wantSeekPCM)
			}

			// Verify header-only container inspection matches native codec/rate/bit-depth.
			info := readAdoptedAudioInfo(purePath)
			if info.codec != "alac" || info.sampleRate != tc.sampleRate || info.bitDepth != tc.bitDepth {
				t.Fatalf("readAdoptedAudioInfo = %+v, want codec=alac rate=%d depth=%d", info, tc.sampleRate, tc.bitDepth)
			}

			// Verify tail-moov fast tagging + cnID + multi-value ARTISTS + cover + readback.
			cover := []byte{0xff, 0xd8, 0xff, 0xe0, 0x00, 0x10, 'J', 'F', 'I', 'F', 0x00, 0x01, 0x01, 0x00, 0x00, 0x01, 0x00, 0x01, 0x00, 0x00, 0xff, 0xd9}
			song := applemusic.Song{
				ID:          "123456789",
				Name:        "Pure Go Track",
				ArtistName:  "Primary Artist",
				Artists:     []string{"Primary Artist", "Featured Artist"},
				AlbumName:   "Pure Go Album",
				TrackNumber: 1,
				TrackCount:  10,
			}
			if err := pureProc.writeMetadata(context.Background(), purePath, song, "[00:00.50]hello", cover); err != nil {
				t.Fatalf("writeMetadata on pure-go M4A: %v", err)
			}
			tags := readTestMP4Tags(t, purePath)
			if tags.Title != song.Name || tags.Album != song.AlbumName || tags.Lyrics != "[00:00.50]hello" || len(tags.Pictures) != 1 {
				t.Fatalf("unexpected tags after writeMetadata: title=%q album=%q lyrics=%q pics=%d",
					tags.Title, tags.Album, tags.Lyrics, len(tags.Pictures))
			}
			if gotCNID := readMP4CatalogID(purePath); gotCNID != 123456789 {
				t.Fatalf("cnID = %d, want 123456789", gotCNID)
			}
			// PCM must remain bit-exact after tail-moov tagging.
			afterTagPCM := decodePCMSHA256(t, purePath)
			if afterTagPCM != wantPCM {
				t.Fatalf("post-tag PCM SHA-256 mismatch: got %x, want %x", afterTagPCM, wantPCM)
			}
		})
	}
}

func stripMoovUdtaForTest(t testing.TB, raw []byte) []byte {
	t.Helper()
	f, err := mp4ff.DecodeFile(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("DecodeFile before stripping udta: %v", err)
	}
	children := f.Init.Moov.Children[:0]
	for _, child := range f.Init.Moov.Children {
		if child.Type() != "udta" {
			children = append(children, child)
		}
	}
	f.Init.Moov.Children = children
	var out bytes.Buffer
	if err := f.Encode(&out); err != nil {
		t.Fatalf("encode stream without udta: %v", err)
	}
	return out.Bytes()
}

func TestALACProgressiveMuxAddsMetadataShellWhenInitLacksUdta(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not available")
	}
	plain := stripMoovUdtaForTest(t, generateFragmentedALAC(t, "2", 44100, "s16p", "500000"))

	tmp := t.TempDir()
	outPath := filepath.Join(tmp, "no-input-udta.m4a")
	proc := newMP4Processor(config.Default())
	res, err := proc.decryptToFlatAudioFile(context.Background(), bytes.NewReader(plain), outPath, identityKeySource, decryptToFlatOptions{
		verifyInline: true,
	})
	if err != nil {
		t.Fatalf("decryptToFlatAudioFile: %v", err)
	}
	if !res.check.verified || res.check.err != nil {
		t.Fatalf("unexpected result: %+v", res)
	}

	f, err := os.Open(outPath)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := mp4ff.DecodeFile(f)
	_ = f.Close()
	if err != nil {
		t.Fatalf("DecodeFile(output): %v", err)
	}
	var udta *mp4ff.UdtaBox
	for _, child := range decoded.Moov.Children {
		if box, ok := child.(*mp4ff.UdtaBox); ok {
			udta = box
		}
	}
	if udta == nil {
		t.Fatal("output moov has no udta metadata shell")
	}
	var meta *mp4ff.MetaBox
	for _, child := range udta.Children {
		if box, ok := child.(*mp4ff.MetaBox); ok {
			meta = box
		}
	}
	if meta == nil {
		t.Fatal("output moov.udta has no meta box")
	}
	hasIlst := false
	for _, child := range meta.Children {
		if child.Type() == "ilst" {
			hasIlst = true
		}
	}
	if !hasIlst {
		t.Fatal("output moov.udta.meta has no ilst box")
	}

	song := applemusic.Song{ID: "1490555703", Name: "nameless story", ArtistName: "岸田教団&THE明星ロケッツ", AlbumName: "nameless story EP", TrackNumber: 1}
	if err := proc.writeMetadata(context.Background(), outPath, song, "[00:01.00]hello", nil); err != nil {
		t.Fatalf("writeMetadata on output whose input init lacked udta: %v", err)
	}
	tags := readTestMP4Tags(t, outPath)
	if tags.Title != song.Name || tags.Lyrics != "[00:01.00]hello" {
		t.Fatalf("unexpected tags: title=%q lyrics=%q", tags.Title, tags.Lyrics)
	}
}

// appleShapeInitForTest rewrites an ffmpeg-made fragmented ALAC stream's init
// segment into the shape Apple Music serves (seen on live 16/44.1, 24/48,
// 24/96 and 24/192 downloads): moov.udta holds only a "swre" box with no meta,
// and the AudioSampleEntry declares 16 bits and, above 65535 Hz, 1 Hz. The
// ffmpeg-made fixture instead carries udta.meta.ilst(©too) and the real values.
func appleShapeInitForTest(t testing.TB, raw []byte, sampleRate int) []byte {
	t.Helper()
	f, err := mp4ff.DecodeFile(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("DecodeFile: %v", err)
	}
	swreRaw := append([]byte{0, 0, 0, 20, 's', 'w', 'r', 'e'}, []byte("U\xc41.25.36.42")...)
	swre, err := mp4ff.DecodeBox(0, bytes.NewReader(swreRaw))
	if err != nil {
		t.Fatalf("decode swre: %v", err)
	}
	udta := &mp4ff.UdtaBox{}
	udta.AddChild(swre)
	children := f.Init.Moov.Children[:0]
	for _, child := range f.Init.Moov.Children {
		if child.Type() != "udta" {
			children = append(children, child)
		}
	}
	f.Init.Moov.Children = append(children, udta)
	entry := f.Init.Moov.Traks[0].Mdia.Minf.Stbl.Stsd.Children[0].(*mp4ff.AudioSampleEntryBox)
	entry.SampleSize = 16
	entry.SampleRate = uint16(sampleRate)
	if sampleRate > 65535 {
		entry.SampleRate = 1
	}
	var out bytes.Buffer
	if err := f.Encode(&out); err != nil {
		t.Fatalf("encode Apple-shaped stream: %v", err)
	}
	return out.Bytes()
}

func TestALACProgressiveMuxAppleShapedInit(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not available")
	}
	cases := []struct {
		name       string
		sampleRate int
		bitDepth   int
		sampleFmt  string
		wantRate   uint16
	}{
		{name: "44.1k-16bit", sampleRate: 44100, bitDepth: 16, sampleFmt: "s16p", wantRate: 44100},
		{name: "48k-24bit", sampleRate: 48000, bitDepth: 24, sampleFmt: "s32p", wantRate: 48000},
		{name: "88.2k-24bit", sampleRate: 88200, bitDepth: 24, sampleFmt: "s32p", wantRate: 44100},
		{name: "96k-24bit", sampleRate: 96000, bitDepth: 24, sampleFmt: "s32p", wantRate: 48000},
		{name: "176.4k-24bit", sampleRate: 176400, bitDepth: 24, sampleFmt: "s32p", wantRate: 44100},
		{name: "192k-24bit", sampleRate: 192000, bitDepth: 24, sampleFmt: "s32p", wantRate: 48000},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			raw := generateFragmentedALAC(t, "2", tc.sampleRate, tc.sampleFmt, "500000")
			plain := appleShapeInitForTest(t, raw, tc.sampleRate)
			tmp := t.TempDir()
			srcPath := filepath.Join(tmp, "source.m4a")
			outPath := filepath.Join(tmp, "apple-shaped.m4a")
			if err := os.WriteFile(srcPath, raw, 0o644); err != nil {
				t.Fatal(err)
			}
			proc := newMP4Processor(config.Default())
			res, err := proc.decryptToFlatAudioFile(context.Background(), bytes.NewReader(plain), outPath, identityKeySource, decryptToFlatOptions{
				verifyInline: true,
			})
			if err != nil {
				t.Fatalf("decryptToFlatAudioFile: %v", err)
			}
			if !res.check.verified || res.check.err != nil {
				t.Fatalf("unexpected result: %+v", res)
			}

			f, err := os.Open(outPath)
			if err != nil {
				t.Fatal(err)
			}
			decoded, err := mp4ff.DecodeFile(f)
			_ = f.Close()
			if err != nil {
				t.Fatalf("DecodeFile(output): %v", err)
			}
			entry := decoded.Moov.Traks[0].Mdia.Minf.Stbl.Stsd.Children[0].(*mp4ff.AudioSampleEntryBox)
			if int(entry.SampleSize) != tc.bitDepth || entry.SampleRate != tc.wantRate {
				t.Fatalf("sample entry = %d bits / %d Hz, want %d / %d (ffmpeg remux parity)", entry.SampleSize, entry.SampleRate, tc.bitDepth, tc.wantRate)
			}
			var types []string
			for _, child := range decoded.Moov.Children {
				if udta, ok := child.(*mp4ff.UdtaBox); ok {
					for _, c := range udta.Children {
						types = append(types, c.Type())
					}
				}
			}
			if strings.Join(types, ",") != "swre,meta" {
				t.Fatalf("output udta children = %v, want [swre meta]", types)
			}

			song := applemusic.Song{ID: "123456789", Name: "Apple Shaped", ArtistName: "Artist", AlbumName: "Album", TrackNumber: 1}
			if err := proc.writeMetadata(context.Background(), outPath, song, "[00:00.50]hello", nil); err != nil {
				t.Fatalf("writeMetadata: %v", err)
			}
			tags := readTestMP4Tags(t, outPath)
			if tags.Title != song.Name || tags.Lyrics != "[00:00.50]hello" {
				t.Fatalf("unexpected tags: title=%q lyrics=%q", tags.Title, tags.Lyrics)
			}
			if info := readAdoptedAudioInfo(outPath); info.sampleRate != tc.sampleRate || info.bitDepth != tc.bitDepth {
				t.Fatalf("readAdoptedAudioInfo = %+v, want rate=%d depth=%d", info, tc.sampleRate, tc.bitDepth)
			}
			if got, want := decodePCMSHA256(t, outPath), decodePCMSHA256(t, srcPath); got != want {
				t.Fatalf("PCM SHA-256 mismatch: got %x, want %x", got, want)
			}
		})
	}
}

func TestALACProgressiveMuxInlineTerminatorRepair(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not available")
	}
	plain := generateFragmentedALAC(t, "4", 48000, "s32p", "1000000")

	// Decode the fragmented stream, find a middle ALAC packet, and clear its
	// 3-bit TYPE_END (0b111) terminator to reproduce the malformed-packet defect.
	f, err := mp4ff.DecodeFile(bytes.NewReader(plain))
	if err != nil {
		t.Fatalf("DecodeFile: %v", err)
	}
	alacEntry := f.Init.Moov.Traks[0].Mdia.Minf.Stbl.Stsd.Children[0].(*mp4ff.AudioSampleEntryBox)
	params := testALACParamsFromEntry(t, alacEntry)
	trex := f.Init.Moov.Mvex.Trexs[0]

	var frags []*mp4ff.Fragment
	for _, seg := range f.Segments {
		frags = append(frags, seg.Fragments...)
	}
	midFrag := frags[len(frags)/2]
	full, err := midFrag.GetFullSamples(trex)
	if err != nil || len(full) == 0 {
		t.Fatalf("GetFullSamples: %v (n=%d)", err, len(full))
	}
	targetIdx := len(full) / 2
	// Locate target sample inside midFrag.Mdat.Data.
	offsetInMdat := 0
	for i := 0; i < targetIdx; i++ {
		offsetInMdat += len(full[i].Data)
	}
	pkt := midFrag.Mdat.Data[offsetInMdat : offsetInMdat+len(full[targetIdx].Data)]
	bodyEnd := ammp4.FindALACBodyEndBit(pkt, params)
	if bodyEnd < 0 || !ammp4.HasALACEndTag(pkt, bodyEnd) {
		t.Fatalf("sample has no clean END tag to corrupt (bodyEnd=%d)", bodyEnd)
	}
	// Reference PCM from clean input before corrupting.
	tmp := t.TempDir()
	cleanPath := filepath.Join(tmp, "clean.m4a")
	if err := os.WriteFile(cleanPath, plain, 0o644); err != nil {
		t.Fatal(err)
	}
	wantPCM := decodePCMSHA256(t, cleanPath)

	for bit := bodyEnd; bit < bodyEnd+3; bit++ {
		pkt[bit/8] &^= 1 << uint(7-(bit&7))
	}
	var broken bytes.Buffer
	if err := f.Encode(&broken); err != nil {
		t.Fatalf("encode broken fragmented stream: %v", err)
	}

	outPath := filepath.Join(tmp, "repaired-inline.m4a")
	cfg := config.Default()
	proc := newMP4Processor(cfg)

	res, err := proc.decryptToFlatAudioFile(context.Background(), bytes.NewReader(broken.Bytes()), outPath, identityKeySource, decryptToFlatOptions{
		verifyInline: true,
	})
	if err != nil {
		t.Fatalf("decryptToFlatAudioFile: %v", err)
	}
	if !res.check.verified || res.check.err != nil {
		t.Fatalf("unexpected result: %+v", res)
	}
	if res.check.repairedPackets != 1 {
		t.Fatalf("repairedPackets = %d, want 1", res.check.repairedPackets)
	}
	if err := ammp4.VerifyMP4FileLayout(context.Background(), outPath); err != nil {
		t.Fatalf("VerifyMP4FileLayout after inline repair: %v", err)
	}
	if err := ffmpegDecodeVerify(context.Background(), outPath); err != nil {
		t.Fatalf("golden ffmpeg decode after inline repair: %v", err)
	}
	if gotPCM := decodePCMSHA256(t, outPath); gotPCM != wantPCM {
		t.Fatalf("repaired PCM SHA-256 = %x, want %x", gotPCM, wantPCM)
	}

	// Verify finalizeTrackOutput emits EventALACRepaired and skips disk re-read.
	cfg.Download.DownloadsDir = filepath.Join(tmp, "dl")
	cfg.Download.TempDir = tmp
	cfg.Download.CheckIntegrity = true
	cfg.Download.EmbedCover = false
	d := newTestDownloader(&Downloader{cfg: cfg, mp4: proc})
	reporter := &recordingReporter{}
	checkCopy := res.check
	staged := stagedFile{path: outPath, inlineCheck: &checkCopy}
	item := &domain.JobItem{ID: "item-1", Codec: "alac"}
	finalPath := filepath.Join(cfg.Download.DownloadsDir, "01. Repaired.m4a")
	if err := d.finalizeTrackOutput(context.Background(), sidecarOnlyMedia{realMedia{d: d}}, trackOutput{
		job: domain.Job{ID: "job-1"}, item: item, reporter: reporter,
		song:  applemusic.Song{ID: "1", Name: "Repaired", ArtistName: "Artist", AlbumName: "Album"},
		codec: "alac", quality: "24-bit/48 kHz", staged: staged, outPath: finalPath,
		labels: enhancedOutputLabels, allowALACRepair: true,
	}, func(domain.ItemStatus, string, func(*domain.ItemProgress)) {}); err != nil {
		t.Fatalf("finalizeTrackOutput: %v", err)
	}
	repairedEvents := 0
	for _, ev := range reporter.events {
		if ev.Type == domain.EventALACRepaired {
			repairedEvents++
			var p struct {
				Patched int `json:"patched_packets"`
			}
			if err := json.Unmarshal(ev.Payload, &p); err != nil || p.Patched != 1 {
				t.Fatalf("EventALACRepaired payload = %s, want patched_packets=1", ev.Payload)
			}
		}
	}
	if repairedEvents != 1 {
		t.Fatalf("EventALACRepaired count = %d, want 1", repairedEvents)
	}
}

func TestALACProgressiveMuxCo64Encoding(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not available")
	}
	plain := generateFragmentedALAC(t, "2", 48000, "s32p", "500000")
	tmp := t.TempDir()
	refPath := filepath.Join(tmp, "ref.m4a")
	co64Path := filepath.Join(tmp, "co64.m4a")
	if err := os.WriteFile(refPath, plain, 0o644); err != nil {
		t.Fatal(err)
	}

	proc := newMP4Processor(config.Default())

	res, err := proc.decryptToFlatAudioFile(context.Background(), bytes.NewReader(plain), co64Path, identityKeySource, decryptToFlatOptions{
		verifyInline: true,
		forceCo64:    true,
	})
	if err != nil {
		t.Fatalf("decryptToFlatAudioFile(co64): %v", err)
	}
	if !res.check.verified || res.check.err != nil {
		t.Fatalf("unexpected co64 result: %+v", res)
	}

	f, err := os.Open(co64Path)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := mp4ff.DecodeFile(f)
	_ = f.Close()
	if err != nil {
		t.Fatalf("DecodeFile(co64): %v", err)
	}
	stbl := decoded.Moov.Traks[0].Mdia.Minf.Stbl
	if stbl.Co64 == nil || stbl.Stco != nil {
		t.Fatalf("expected co64 without stco, got co64=%v stco=%v", stbl.Co64 != nil, stbl.Stco != nil)
	}
	if err := ammp4.VerifyMP4FileLayout(context.Background(), co64Path); err != nil {
		t.Fatalf("VerifyMP4FileLayout(co64): %v", err)
	}
	if err := ffmpegDecodeVerify(context.Background(), co64Path); err != nil {
		t.Fatalf("golden ffmpeg decode check(co64): %v", err)
	}
	if got, want := decodePCMSHA256(t, co64Path), decodePCMSHA256(t, refPath); got != want {
		t.Fatalf("co64 PCM mismatch: got %x, want %x", got, want)
	}
	if got, want := decodePCMSHA256(t, co64Path, "-ss", "1.0"), decodePCMSHA256(t, refPath, "-ss", "1.0"); got != want {
		t.Fatalf("co64 seeked PCM mismatch: got %x, want %x", got, want)
	}
}

func TestProgressiveMuxExtendedContainerLayouts(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not available")
	}
	proc := newMP4Processor(config.Default())

	t.Run("multi-entry edit list", func(t *testing.T) {
		t.Parallel()
		alacRaw := generateFragmentedALAC(t, "1", 44100, "s16p", "")
		f, err := mp4ff.DecodeFile(bytes.NewReader(alacRaw))
		if err != nil {
			t.Fatal(err)
		}
		edts := &mp4ff.EdtsBox{}
		edts.AddChild(&mp4ff.ElstBox{Entries: []mp4ff.ElstEntry{
			{SegmentDuration: 1000, MediaTime: -1, MediaRateInteger: 1},
			{SegmentDuration: 44100, MediaTime: 0, MediaRateInteger: 1},
		}})
		f.Init.Moov.Traks[0].AddChild(edts)
		var withEdts bytes.Buffer
		if err := f.Encode(&withEdts); err != nil {
			t.Fatal(err)
		}
		outPath := filepath.Join(t.TempDir(), "edts-purego.m4a")
		res, err := proc.decryptToFlatAudioFile(context.Background(), bytes.NewReader(withEdts.Bytes()), outPath, identityKeySource, decryptToFlatOptions{
			verifyInline: true,
		})
		if err != nil {
			t.Fatalf("decryptToFlatAudioFile(edts): %v", err)
		}
		if !res.check.verified || res.check.err != nil {
			t.Fatalf("unexpected inline check: %+v", res.check)
		}
		outFile, err := os.Open(outPath)
		if err != nil {
			t.Fatal(err)
		}
		decoded, err := mp4ff.DecodeFile(outFile)
		_ = outFile.Close()
		if err != nil {
			t.Fatalf("DecodeFile: %v", err)
		}
		outEdts := decoded.Moov.Traks[0].Edts
		if outEdts == nil || len(outEdts.Elst) != 1 || len(outEdts.Elst[0].Entries) != 2 {
			t.Fatalf("expected 2 elst entries in output, got %+v", outEdts)
		}
		if decoded.Moov.Mvhd.Duration != 45100 {
			t.Fatalf("mvhd duration = %d, want 45100", decoded.Moov.Mvhd.Duration)
		}
		if err := ffmpegDecodeVerify(context.Background(), outPath); err != nil {
			t.Fatalf("edts output invalid: %v", err)
		}
	})

	t.Run("non-roll stbl sample group", func(t *testing.T) {
		t.Parallel()
		aacRaw := fragmentedAAC(t, "1")
		f, err := mp4ff.DecodeFile(bytes.NewReader(aacRaw))
		if err != nil {
			t.Fatal(err)
		}
		f.Init.Moov.Traks[0].Mdia.Minf.Stbl.AddChild(&mp4ff.SgpdBox{
			Version:       1,
			GroupingType:  "rap ",
			DefaultLength: 1,
			SampleGroupEntries: []mp4ff.SampleGroupEntry{
				&mp4ff.RapSampleGroupEntry{NumLeadingSamplesKnown: 0, NumLeadingSamples: 0},
			},
		})
		var withSgpd bytes.Buffer
		if err := f.Encode(&withSgpd); err != nil {
			t.Fatal(err)
		}
		outPath := filepath.Join(t.TempDir(), "sgpd-purego.m4a")
		if _, err := proc.decryptToFlatAudioFile(context.Background(), bytes.NewReader(withSgpd.Bytes()), outPath, identityKeySource, decryptToFlatOptions{
			verifyInline: false,
		}); err != nil {
			t.Fatalf("decryptToFlatAudioFile(sgpd): %v", err)
		}
		outFile, err := os.Open(outPath)
		if err != nil {
			t.Fatal(err)
		}
		decoded, err := mp4ff.DecodeFile(outFile)
		_ = outFile.Close()
		if err != nil {
			t.Fatalf("DecodeFile: %v", err)
		}
		outStbl := decoded.Moov.Traks[0].Mdia.Minf.Stbl
		if len(outStbl.Sgpds) != 1 || outStbl.Sgpds[0].GroupingType != "rap " {
			t.Fatalf("expected preserved rap sgpd, got %+v", outStbl.Sgpds)
		}
		if err := ffmpegDecodeVerify(context.Background(), outPath); err != nil {
			t.Fatalf("sgpd output invalid: %v", err)
		}
	})

	t.Run("unsupported non-audio handler returns error", func(t *testing.T) {
		t.Parallel()
		alacRaw := generateFragmentedALAC(t, "1", 44100, "s16p", "")
		f, err := mp4ff.DecodeFile(bytes.NewReader(alacRaw))
		if err != nil {
			t.Fatal(err)
		}
		f.Init.Moov.Traks[0].Mdia.Hdlr.HandlerType = "vide"
		var bad bytes.Buffer
		if err := f.Encode(&bad); err != nil {
			t.Fatal(err)
		}
		outPath := filepath.Join(t.TempDir(), "vide-unsupported.m4a")
		_, err = proc.decryptToFlatAudioFile(context.Background(), bytes.NewReader(bad.Bytes()), outPath, identityKeySource, decryptToFlatOptions{})
		if err == nil || !strings.Contains(err.Error(), "non-audio handler") {
			t.Fatalf("err = %v, want non-audio handler error", err)
		}
	})
}

func TestALACProgressiveMuxWrongKeyRefreshesViaPlausibility(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not available")
	}
	plain := generateFragmentedALAC(t, "2", 44100, "s16p", "500000")
	// Simulate FairPlay CBCS-like per-sample XOR encryption so realMedia.decrypt
	// can exercise wrapper.Key + InvalidateKey end-to-end.
	f, err := mp4ff.DecodeFile(bytes.NewReader(plain))
	if err != nil {
		t.Fatal(err)
	}
	const xorKey byte = 0x5a
	for _, seg := range f.Segments {
		for _, frag := range seg.Fragments {
			for i := range frag.Mdat.Data {
				frag.Mdat.Data[i] ^= xorKey
			}
		}
	}
	var encrypted bytes.Buffer
	if err := f.Encode(&encrypted); err != nil {
		t.Fatal(err)
	}

	tmp := t.TempDir()
	cleanPath := filepath.Join(tmp, "clean.m4a")
	if err := os.WriteFile(cleanPath, plain, 0o644); err != nil {
		t.Fatal(err)
	}
	wantPCM := decodePCMSHA256(t, cleanPath)

	var (
		invalidated []string
		keyCalls    int
	)
	cfg := config.Default()
	cfg.Download.CheckIntegrity = true
	d := newTestDownloader(&Downloader{
		cfg: cfg,
		mp4: newMP4Processor(cfg),
		wrapper: fakeDownloaderWrapper{
			invalidateKey: func(uri string) { invalidated = append(invalidated, uri) },
			key: func(context.Context, string, string) (wrapper.SampleDecrypter, error) {
				keyCalls++
				if keyCalls == 1 {
					// Stale/wrong key leaves garbage bytes.
					return xorSampleDecrypter{mask: 0x11}, nil
				}
				return xorSampleDecrypter{mask: xorKey}, nil
			},
		},
	})
	stagedPath := filepath.Join(tmp, "refreshed.m4a")
	var gotCheck inlineAudioCheck
	err = (realMedia{d: d}).decrypt(context.Background(), decryptRequest{
		codec:  "alac",
		songID: "song-1",
		input:  bytes.NewReader(encrypted.Bytes()),
		size:   int64(encrypted.Len()),
		staged: stagedFile{path: stagedPath},
		keys:   []string{"skd://stale-key"},
	}, decryptHooks{
		inlineChecked: func(c inlineAudioCheck) { gotCheck = c },
	})
	if err != nil {
		t.Fatalf("realMedia.decrypt with stale key: %v", err)
	}
	if len(invalidated) != 1 || invalidated[0] != "skd://stale-key" || keyCalls != 2 {
		t.Fatalf("invalidated=%v keyCalls=%d, want 1 invalidation and 2 key calls", invalidated, keyCalls)
	}
	if !gotCheck.verified || gotCheck.err != nil {
		t.Fatalf("gotCheck = %+v, want verified with nil err", gotCheck)
	}
	if gotPCM := decodePCMSHA256(t, stagedPath); gotPCM != wantPCM {
		t.Fatalf("refreshed PCM mismatch: got %x, want %x", gotPCM, wantPCM)
	}
}

type xorSampleDecrypter struct{ mask byte }

func (x xorSampleDecrypter) DecryptSample(sample []byte) {
	for i := range sample {
		sample[i] ^= x.mask
	}
}

func TestALACProgressiveMuxCorruptPacketSurfacesInlineError(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not available")
	}
	plain := generateFragmentedALAC(t, "2", 48000, "s32p", "1000000")
	f, err := mp4ff.DecodeFile(bytes.NewReader(plain))
	if err != nil {
		t.Fatal(err)
	}
	// Overwrite the second fragment's mdat payload with 0x40 (element tag 2,
	// invalid in ALAC) so FindALACBodyEndBit returns -1 ("does not parse").
	frags := f.Segments[0].Fragments
	if len(frags) < 2 {
		t.Fatalf("need >=2 fragments, got %d", len(frags))
	}
	for i := range frags[1].Mdat.Data {
		frags[1].Mdat.Data[i] = 0x40
	}
	var corrupt bytes.Buffer
	if err := f.Encode(&corrupt); err != nil {
		t.Fatal(err)
	}

	tmp := t.TempDir()
	outPath := filepath.Join(tmp, "corrupt.m4a")
	cfg := config.Default()
	proc := newMP4Processor(cfg)

	res, err := proc.decryptToFlatAudioFile(context.Background(), bytes.NewReader(corrupt.Bytes()), outPath, identityKeySource, decryptToFlatOptions{
		verifyInline: true,
	})
	if err != nil {
		t.Fatalf("decryptToFlatAudioFile(corrupt): %v", err)
	}
	if !res.check.verified || res.check.err == nil {
		t.Fatalf("expected inline parse error, got %+v", res)
	}
	if !strings.Contains(res.check.err.Error(), "does not parse") {
		t.Fatalf("inline error = %v, want 'does not parse'", res.check.err)
	}

	// realMedia.verify must surface the inline error directly without
	// re-reading the file from disk.
	d := newTestDownloader(&Downloader{cfg: cfg, mp4: proc})
	checkCopy := res.check
	verifyErr := (realMedia{d: d}).verify(context.Background(), stagedFile{
		path:        filepath.Join(tmp, "does-not-exist.m4a"),
		inlineCheck: &checkCopy,
	})
	if verifyErr == nil || verifyErr.Error() != res.check.err.Error() {
		t.Fatalf("verify = %v, want %v", verifyErr, res.check.err)
	}
}

func TestALACQuickVerifyChecksContainerLayoutAfterInlinePass(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not available")
	}
	plain := generateFragmentedALAC(t, "2", 48000, "s32p", "500000")
	tmp := t.TempDir()
	outPath := filepath.Join(tmp, "pure-go.m4a")
	cfg := config.Default()
	proc := newMP4Processor(cfg)

	res, err := proc.decryptToFlatAudioFile(context.Background(), bytes.NewReader(plain), outPath, identityKeySource, decryptToFlatOptions{
		verifyInline: true,
	})
	if err != nil {
		t.Fatalf("decryptToFlatAudioFile: %v", err)
	}
	if !res.check.verified || res.check.err != nil || res.check.sampleCount == 0 {
		t.Fatalf("unexpected inline check result: %+v", res.check)
	}

	d := newTestDownloader(&Downloader{cfg: cfg, mp4: proc})
	media := realMedia{d: d}

	// Intact container passes header-only layout check.
	okCheck := res.check
	if err := media.verify(context.Background(), stagedFile{path: outPath, inlineCheck: &okCheck}); err != nil {
		t.Fatalf("verify on intact file: %v", err)
	}

	// Sample-count mismatch between inline muxer accounting and on-disk moov is caught.
	wrongCount := res.check
	wrongCount.sampleCount++
	if err := media.verify(context.Background(), stagedFile{path: outPath, inlineCheck: &wrongCount}); err == nil || !strings.Contains(err.Error(), "muxed") {
		t.Fatalf("verify with wrong sampleCount = %v, want sample count mismatch", err)
	}

	// Corrupted stco chunk offset pointing outside mdat is caught even when inline check passed.
	f, err := os.Open(outPath)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := mp4ff.DecodeFile(f)
	_ = f.Close()
	if err != nil {
		t.Fatalf("DecodeFile: %v", err)
	}
	decoded.Moov.Traks[0].Mdia.Minf.Stbl.Stco.ChunkOffset[0] = 0x7fffffff
	badOffsetPath := filepath.Join(tmp, "bad-offset.m4a")
	badFile, err := os.Create(badOffsetPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := decoded.Encode(badFile); err != nil {
		_ = badFile.Close()
		t.Fatal(err)
	}
	if err := badFile.Close(); err != nil {
		t.Fatal(err)
	}
	if err := media.verify(context.Background(), stagedFile{path: badOffsetPath, inlineCheck: &okCheck}); err == nil || (!strings.Contains(err.Error(), "lies outside the media data") && !strings.Contains(err.Error(), "exceeds file size")) {
		t.Fatalf("verify with out-of-bounds stco = %v, want out-of-bounds error", err)
	}

	// Truncated container is caught on disk even when inline check passed.
	raw, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatal(err)
	}
	truncPath := filepath.Join(tmp, "truncated.m4a")
	if err := os.WriteFile(truncPath, raw[:len(raw)-32], 0o644); err != nil {
		t.Fatal(err)
	}
	if err := media.verify(context.Background(), stagedFile{path: truncPath, inlineCheck: &okCheck}); err == nil {
		t.Fatal("verify passed on truncated file")
	}
}

func BenchmarkALACFlattenAndQuickVerify(b *testing.B) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		b.Skip("ffmpeg not available")
	}
	plain := generateFragmentedALAC(b, strconv.Itoa(12), 48000, "s32p", "1000000")
	tmp := b.TempDir()
	proc := newMP4Processor(config.Default())
	ctx := context.Background()

	b.Run("ffmpeg+diskQuickVerify", func(b *testing.B) {
		outPath := filepath.Join(tmp, "bench-ffmpeg.m4a")
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			if err := ffmpegFlattenPipe(ctx, outPath, func(dst io.Writer) error {
				return ammp4.DecryptStream(ctx, bytes.NewReader(plain), dst, identityKeySource, ammp4.StreamOptions{
					Mode: ammp4.OutputPassthrough,
				})
			}); err != nil {
				b.Fatal(err)
			}
			if err := proc.checkIntegrityQuick(ctx, outPath); err != nil {
				b.Fatal(err)
			}
		}
	})

	b.Run("pureGo+inlineVerify", func(b *testing.B) {
		outPath := filepath.Join(tmp, "bench-purego.m4a")
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			res, err := proc.decryptToFlatAudioFile(ctx, bytes.NewReader(plain), outPath, identityKeySource, decryptToFlatOptions{
				verifyInline: true,
			})
			if err != nil {
				b.Fatal(err)
			}
			if !res.check.verified || res.check.err != nil {
				b.Fatalf("unexpected result: %+v", res)
			}
		}
	})
}

func generateFragmentedAudio(t testing.TB, encoder string, movflags string, duration string, fragDuration string) []byte {
	t.Helper()
	args := []string{
		"-nostdin", "-y", "-v", "error",
		"-f", "lavfi", "-i", "sine=frequency=440:duration=" + duration,
		"-c:a", encoder, "-f", "mp4",
		"-movflags", movflags,
	}
	if fragDuration != "" {
		args = append(args, "-frag_duration", fragDuration)
	}
	key := fmt.Sprintf("frag-audio-%s-%s-%s-%s", encoder, movflags, duration, fragDuration)
	return cachedFFmpegFixture(t, key, ".m4a", args...)
}

func TestProgressiveMuxAllAudioCodecsParity(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not available")
	}
	key := make([]byte, 16)
	iv := make([]byte, 8)
	kid := mp4ff.UUID(make([]byte, 16))
	for _, b := range [][]byte{key, iv, kid} {
		if _, err := rand.Read(b); err != nil {
			t.Fatal(err)
		}
	}

	cases := []struct {
		name         string
		encoder      string
		wantCodec    string
		movflags     string
		duration     string
		fragDuration string
	}{
		{name: "aac-single", encoder: "aac", wantCodec: "mp4a", movflags: "frag_keyframe+empty_moov+default_base_moof", duration: "2"},
		{name: "aac-multi", encoder: "aac", wantCodec: "mp4a", movflags: "frag_keyframe+empty_moov+default_base_moof", duration: "3", fragDuration: "500000"},
		{name: "ec3-single", encoder: "eac3", wantCodec: "ec-3", movflags: "frag_keyframe+empty_moov+default_base_moof+delay_moov", duration: "2"},
		{name: "ec3-multi", encoder: "eac3", wantCodec: "ec-3", movflags: "frag_keyframe+empty_moov+default_base_moof+delay_moov", duration: "3", fragDuration: "500000"},
		{name: "ac3-single", encoder: "ac3", wantCodec: "ac-3", movflags: "frag_keyframe+empty_moov+default_base_moof+delay_moov", duration: "2"},
		{name: "ac3-multi", encoder: "ac3", wantCodec: "ac-3", movflags: "frag_keyframe+empty_moov+default_base_moof+delay_moov", duration: "3", fragDuration: "500000"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			plain := generateFragmentedAudio(t, tc.encoder, tc.movflags, tc.duration, tc.fragDuration)
			fixture := buildEncryptedFixture(t, plain, key, iv, kid)
			keyOf := cencKeySourceForFixture(t, key)

			tmp := t.TempDir()
			refPath := filepath.Join(tmp, "ffmpeg-ref.m4a")
			purePath := filepath.Join(tmp, "pure-go.m4a")

			if err := ffmpegFlattenPipe(context.Background(), refPath, func(dst io.Writer) error {
				return ammp4.DecryptStream(context.Background(), bytes.NewReader(fixture.raw), dst, keyOf, ammp4.StreamOptions{
					Mode: ammp4.OutputPassthrough,
				})
			}); err != nil {
				t.Fatalf("ffmpeg reference flatten: %v", err)
			}

			pureProc := newMP4Processor(config.Default())
			var afterCalled bool
			res, err := pureProc.decryptToFlatAudioFile(context.Background(), bytes.NewReader(fixture.raw), purePath, keyOf, decryptToFlatOptions{
				verifyInline: false,
				afterInput:   func() { afterCalled = true },
			})
			if err != nil {
				t.Fatalf("decryptToFlatAudioFile(%s): %v", tc.name, err)
			}
			if !afterCalled {
				t.Fatal("afterInput hook was not called")
			}
			if res.codec != tc.wantCodec {
				t.Fatalf("codec = %q, want %q", res.codec, tc.wantCodec)
			}

			raw, err := os.ReadFile(purePath)
			if err != nil {
				t.Fatal(err)
			}
			if len(raw) < 12 || string(raw[8:12]) != "M4A " {
				t.Fatalf("ftyp major_brand = %q, want \"M4A \"", raw[:min(len(raw), 12)])
			}
			if err := ammp4.VerifyMP4FileLayout(context.Background(), purePath); err != nil {
				t.Fatalf("VerifyMP4FileLayout: %v", err)
			}
			if err := ffmpegDecodeVerify(context.Background(), purePath); err != nil {
				t.Fatalf("golden ffmpeg decode check failed: %v", err)
			}

			// Tagging via writeMetadata (fast tail-moov path) must work without ffmpeg.
			song := applemusic.Song{
				ID: "149257852", Name: "Parity " + tc.name, ArtistName: "Test Artist",
				AlbumName: "Test Album", AlbumID: "149257850", ArtistID: "123456", TrackNumber: 1,
			}
			if err := pureProc.writeMetadata(context.Background(), purePath, song, "[00:00.00]Hello", nil); err != nil {
				t.Fatalf("writeMetadata(%s): %v", tc.name, err)
			}
			tags := readTestMP4Tags(t, purePath)
			if tags.Title != song.Name || tags.Artist != song.ArtistName || tags.Lyrics != "[00:00.00]Hello" {
				t.Fatalf("round-tripped tags mismatch: %+v", tags)
			}
			if got := readMP4CatalogID(purePath); got != 149257852 {
				t.Fatalf("cnID = %d, want 149257852", got)
			}
			if err := ffmpegDecodeVerify(context.Background(), purePath); err != nil {
				t.Fatalf("golden ffmpeg decode check failed after tagging: %v", err)
			}

			// Verify bit-exact coded samples and durations against the unencrypted
			// fragmented source (lossless stream copy, including the final partial
			// frame's duration which ffmpeg's pipe remux drops on EC-3/AC-3).
			plainPath := filepath.Join(tmp, "plain-src.m4a")
			if err := os.WriteFile(plainPath, plain, 0o644); err != nil {
				t.Fatal(err)
			}
			gotSamples, wantSamples := readAudioSamples(t, purePath), readAudioSamples(t, plainPath)
			if len(gotSamples) != len(wantSamples) || len(wantSamples) == 0 {
				t.Fatalf("%s sample count = %d, want %d", tc.name, len(gotSamples), len(wantSamples))
			}
			for i := range wantSamples {
				if gotSamples[i].dur != wantSamples[i].dur || !bytes.Equal(gotSamples[i].data, wantSamples[i].data) {
					t.Fatalf("%s sample %d differs: got %d bytes/dur %d, want %d bytes/dur %d",
						tc.name, i, len(gotSamples[i].data), gotSamples[i].dur, len(wantSamples[i].data), wantSamples[i].dur)
				}
			}
			if tc.wantCodec == "mp4a" {
				if got, want := decodePCMSHA256(t, purePath), decodePCMSHA256(t, refPath); got != want {
					t.Fatalf("PCM SHA256 mismatch for %s: got %x, want %x", tc.name, got, want)
				}
			} else {
				// For EC-3/AC-3, pure-Go preserves both the priming media_time
				// and the final frame's partial stts duration while ffmpeg's
				// pipe-copy drops both. Depending on ffmpeg version, the decoder
				// trims leading priming alone (ffmpeg 6) or both priming and
				// trailing partial-frame padding (ffmpeg 8/9). Either way every
				// decoded sample must match refPCM starting at priming.
				purePCM := decodePCMBytes(t, purePath)
				refPCM := decodePCMBytes(t, refPath)
				outF, err := os.Open(purePath)
				if err != nil {
					t.Fatal(err)
				}
				decOut, err := mp4ff.DecodeFile(outF)
				_ = outF.Close()
				if err != nil {
					t.Fatal(err)
				}
				mdhdDur := decOut.Moov.Traks[0].Mdia.Mdhd.Duration
				var priming uint64
				if edts := decOut.Moov.Traks[0].Edts; edts != nil && len(edts.Elst) > 0 && len(edts.Elst[0].Entries) > 0 {
					priming = uint64(edts.Elst[0].Entries[0].MediaTime)
				}
				start := int(priming * 4)
				wantTrimmedLen := int((mdhdDur - priming) * 4)
				wantFullLen := len(refPCM) - start
				if len(purePCM) != wantTrimmedLen && len(purePCM) != wantFullLen {
					t.Fatalf("%s PCM length = %d bytes, want %d (trimmed) or %d (full after priming=%d)",
						tc.name, len(purePCM), wantTrimmedLen, wantFullLen, priming)
				}
				if !bytes.Equal(purePCM, refPCM[start:start+len(purePCM)]) {
					t.Fatalf("%s PCM (%d bytes) does not match refPCM[%d:%d]",
						tc.name, len(purePCM), start, start+len(purePCM))
				}
			}
		})
	}
}

func TestProgressiveMuxEditListPriming(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not available")
	}

	cases := []struct {
		name           string
		encoder        string
		movflags       string
		movieTimescale uint32 // 0 keeps default
		priming        int64
	}{
		{name: "aac-2112-same-timescale", encoder: "aac", movflags: "frag_keyframe+empty_moov+default_base_moof", movieTimescale: 0, priming: 2112},
		{name: "aac-2112-movie-1000", encoder: "aac", movflags: "frag_keyframe+empty_moov+default_base_moof", movieTimescale: 1000, priming: 2112},
		{name: "ec3-3072-movie-1000", encoder: "eac3", movflags: "frag_keyframe+empty_moov+default_base_moof+delay_moov", movieTimescale: 1000, priming: 3072},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			raw := generateFragmentedAudio(t, tc.encoder, tc.movflags, "2", "500000")
			f, err := mp4ff.DecodeFile(bytes.NewReader(raw))
			if err != nil {
				t.Fatal(err)
			}
			if tc.movieTimescale > 0 {
				f.Init.Moov.Mvhd.Timescale = tc.movieTimescale
			}
			trak := f.Init.Moov.Traks[0]
			// Replace or add an Apple-style fMP4 priming placeholder edit list (segment_duration=0).
			var kept []mp4ff.Box
			for _, c := range trak.Children {
				if c.Type() != "edts" {
					kept = append(kept, c)
				}
			}
			trak.Children = kept
			trak.Edts = nil
			edts := &mp4ff.EdtsBox{}
			edts.AddChild(&mp4ff.ElstBox{Entries: []mp4ff.ElstEntry{{
				SegmentDuration:  0,
				MediaTime:        tc.priming,
				MediaRateInteger: 1,
			}}})
			trak.AddChild(edts)

			var withEdts bytes.Buffer
			if err := f.Encode(&withEdts); err != nil {
				t.Fatal(err)
			}

			tmp := t.TempDir()
			purePath := filepath.Join(tmp, "pure-edts.m4a")
			refPath := filepath.Join(tmp, "ref-edts.m4a")

			if _, err := newMP4Processor(config.Default()).decryptToFlatAudioFile(context.Background(), bytes.NewReader(withEdts.Bytes()), purePath, identityKeySource, decryptToFlatOptions{
				verifyInline: false,
			}); err != nil {
				t.Fatalf("decryptToFlatAudioFile: %v", err)
			}

			outFile, err := os.Open(purePath)
			if err != nil {
				t.Fatal(err)
			}
			decoded, err := mp4ff.DecodeFile(outFile)
			_ = outFile.Close()
			if err != nil {
				t.Fatalf("DecodeFile: %v", err)
			}
			outTrak := decoded.Moov.Traks[0]
			if outTrak.Edts == nil || len(outTrak.Edts.Elst) != 1 || len(outTrak.Edts.Elst[0].Entries) != 1 {
				t.Fatalf("expected single elst entry in output, got %+v", outTrak.Edts)
			}
			elstEntry := outTrak.Edts.Elst[0].Entries[0]
			mdhdDur := outTrak.Mdia.Mdhd.Duration
			mdhdTS := uint64(outTrak.Mdia.Mdhd.Timescale)
			mvhdTS := uint64(decoded.Moov.Mvhd.Timescale)
			if mvhdTS != mdhdTS {
				t.Fatalf("mvhd timescale = %d, want sample-exact mdhd timescale %d", mvhdTS, mdhdTS)
			}
			wantSegDur := mdhdDur - uint64(tc.priming)
			if elstEntry.MediaTime != tc.priming {
				t.Fatalf("elst MediaTime = %d, want %d", elstEntry.MediaTime, tc.priming)
			}
			if elstEntry.SegmentDuration != wantSegDur {
				t.Fatalf("elst SegmentDuration = %d, want %d (mdhdDur=%d mdhdTS=%d mvhdTS=%d)",
					elstEntry.SegmentDuration, wantSegDur, mdhdDur, mdhdTS, mvhdTS)
			}
			if outTrak.Tkhd.Duration != wantSegDur || decoded.Moov.Mvhd.Duration != wantSegDur {
				t.Fatalf("tkhd=%d mvhd=%d, want %d", outTrak.Tkhd.Duration, decoded.Moov.Mvhd.Duration, wantSegDur)
			}

			if err := ffmpegFlattenPipe(context.Background(), refPath, func(dst io.Writer) error {
				return ammp4.DecryptStream(context.Background(), bytes.NewReader(withEdts.Bytes()), dst, identityKeySource, ammp4.StreamOptions{
					Mode: ammp4.OutputPassthrough,
				})
			}); err != nil {
				t.Fatalf("ffmpeg reference flatten: %v", err)
			}
			if err := ffmpegDecodeVerify(context.Background(), purePath); err != nil {
				t.Fatalf("golden ffmpeg decode check failed: %v", err)
			}
			if tc.encoder == "aac" {
				if got, want := decodePCMSHA256(t, purePath), decodePCMSHA256(t, refPath); got != want {
					t.Fatalf("PCM mismatch with priming edit list: got %x, want %x", got, want)
				}
			} else {
				// ffmpeg pipe-copy drops EC-3 priming media_time and final
				// partial frame duration; depending on ffmpeg version, decoding
				// trims leading priming alone (ffmpeg 6) or both priming and
				// trailing partial-frame padding (ffmpeg 8/9). Verify every
				// decoded sample matches refPCM starting at tc.priming.
				purePCM := decodePCMBytes(t, purePath)
				refPCM := decodePCMBytes(t, refPath)
				start := int(tc.priming * 4)
				wantTrimmedLen := int((mdhdDur - uint64(tc.priming)) * 4)
				wantFullLen := len(refPCM) - start
				if len(purePCM) != wantTrimmedLen && len(purePCM) != wantFullLen {
					t.Fatalf("EC-3 priming PCM length = %d bytes, want %d (trimmed) or %d (full after priming=%d)",
						len(purePCM), wantTrimmedLen, wantFullLen, tc.priming)
				}
				if !bytes.Equal(purePCM, refPCM[start:start+len(purePCM)]) {
					t.Fatalf("EC-3 priming PCM (%d bytes) differs from refPCM[%d:%d]",
						len(purePCM), start, start+len(purePCM))
				}
			}
		})
	}

	t.Run("elst-v1-upgrade-on-64bit-duration", func(t *testing.T) {
		t.Parallel()
		raw := generateFragmentedAudio(t, "aac", "frag_keyframe+empty_moov+default_base_moof", "1", "")
		f, err := mp4ff.DecodeFile(bytes.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}
		largeDur := uint64(math.MaxUint32) + 42
		edts := &mp4ff.EdtsBox{}
		edts.AddChild(&mp4ff.ElstBox{Version: 1, Entries: []mp4ff.ElstEntry{{
			SegmentDuration:  largeDur,
			MediaTime:        2112,
			MediaRateInteger: 1,
		}}})
		f.Init.Moov.Traks[0].AddChild(edts)
		var buf bytes.Buffer
		if err := f.Encode(&buf); err != nil {
			t.Fatal(err)
		}
		tmp := t.TempDir()
		outPath := filepath.Join(tmp, "elst-v1.m4a")
		if _, err := newMP4Processor(config.Default()).decryptToFlatAudioFile(context.Background(), bytes.NewReader(buf.Bytes()), outPath, identityKeySource, decryptToFlatOptions{
			verifyInline: false,
		}); err != nil {
			t.Fatalf("decryptToFlatAudioFile(elst v1): %v", err)
		}
		outFile, err := os.Open(outPath)
		if err != nil {
			t.Fatal(err)
		}
		decoded, err := mp4ff.DecodeFile(outFile)
		_ = outFile.Close()
		if err != nil {
			t.Fatal(err)
		}
		elst := decoded.Moov.Traks[0].Edts.Elst[0]
		if elst.Version != 1 || elst.Entries[0].SegmentDuration != largeDur {
			t.Fatalf("elst = v%d dur=%d, want v1 dur=%d", elst.Version, elst.Entries[0].SegmentDuration, largeDur)
		}
	})
}

func TestProgressiveMuxRollSampleGroups(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not available")
	}

	t.Run("init-sgpd-and-fragment-sbgp", func(t *testing.T) {
		t.Parallel()
		raw := generateFragmentedAudio(t, "aac", "frag_keyframe+empty_moov+default_base_moof", "2", "500000")
		f, err := mp4ff.DecodeFile(bytes.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}
		stbl := f.Init.Moov.Traks[0].Mdia.Minf.Stbl
		stbl.AddChild(&mp4ff.SgpdBox{
			Version:       1,
			GroupingType:  "roll",
			DefaultLength: 2,
			SampleGroupEntries: []mp4ff.SampleGroupEntry{
				&mp4ff.RollSampleGroupEntry{RollDistance: -1},
			},
		})
		totalSamples := uint32(0)
		for _, seg := range f.Segments {
			for _, frag := range seg.Fragments {
				traf := frag.Moof.Trafs[0]
				cnt := uint32(len(traf.Truns[0].Samples))
				totalSamples += cnt
				sbgp := &mp4ff.SbgpBox{
					GroupingType:            "roll",
					SampleCounts:            []uint32{cnt},
					GroupDescriptionIndices: []uint32{1},
				}
				_ = traf.AddChild(sbgp)
				if traf.Truns[0].HasDataOffset() {
					traf.Truns[0].DataOffset += int32(sbgp.Size())
				}
			}
		}
		var buf bytes.Buffer
		if err := f.Encode(&buf); err != nil {
			t.Fatal(err)
		}

		tmp := t.TempDir()
		outPath := filepath.Join(tmp, "roll-init.m4a")
		if _, err := newMP4Processor(config.Default()).decryptToFlatAudioFile(context.Background(), bytes.NewReader(buf.Bytes()), outPath, identityKeySource, decryptToFlatOptions{
			verifyInline: false,
		}); err != nil {
			t.Fatalf("decryptToFlatAudioFile(roll init): %v", err)
		}

		outFile, err := os.Open(outPath)
		if err != nil {
			t.Fatal(err)
		}
		decoded, err := mp4ff.DecodeFile(outFile)
		_ = outFile.Close()
		if err != nil {
			t.Fatal(err)
		}
		outStbl := decoded.Moov.Traks[0].Mdia.Minf.Stbl
		if len(outStbl.Sgpds) != 1 || outStbl.Sgpds[0].GroupingType != "roll" || len(outStbl.Sgpds[0].SampleGroupEntries) != 1 {
			t.Fatalf("unexpected output sgpds: %+v", outStbl.Sgpds)
		}
		if len(outStbl.Sbgps) != 1 || outStbl.Sbgps[0].GroupingType != "roll" ||
			len(outStbl.Sbgps[0].SampleCounts) != 1 || outStbl.Sbgps[0].SampleCounts[0] != totalSamples ||
			outStbl.Sbgps[0].GroupDescriptionIndices[0] != 1 {
			t.Fatalf("unexpected RLE output sbgps: %+v (want single run of %d -> 1)", outStbl.Sbgps, totalSamples)
		}
		if err := ffmpegDecodeVerify(context.Background(), outPath); err != nil {
			t.Fatalf("golden ffmpeg decode check failed: %v", err)
		}
	})

	t.Run("fragment-local-sgpd-dedup", func(t *testing.T) {
		t.Parallel()
		raw := generateFragmentedAudio(t, "aac", "frag_keyframe+empty_moov+default_base_moof", "2", "500000")
		f, err := mp4ff.DecodeFile(bytes.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}
		totalSamples := uint32(0)
		for _, seg := range f.Segments {
			for _, frag := range seg.Fragments {
				traf := frag.Moof.Trafs[0]
				cnt := uint32(len(traf.Truns[0].Samples))
				totalSamples += cnt
				sgpd := &mp4ff.SgpdBox{
					Version:       1,
					GroupingType:  "roll",
					DefaultLength: 2,
					SampleGroupEntries: []mp4ff.SampleGroupEntry{
						&mp4ff.RollSampleGroupEntry{RollDistance: -1},
					},
				}
				sbgp := &mp4ff.SbgpBox{
					GroupingType:            "roll",
					SampleCounts:            []uint32{cnt},
					GroupDescriptionIndices: []uint32{0x10000 + 1},
				}
				_ = traf.AddChild(sgpd)
				_ = traf.AddChild(sbgp)
				if traf.Truns[0].HasDataOffset() {
					traf.Truns[0].DataOffset += int32(sgpd.Size() + sbgp.Size())
				}
			}
		}
		var buf bytes.Buffer
		if err := f.Encode(&buf); err != nil {
			t.Fatal(err)
		}

		tmp := t.TempDir()
		outPath := filepath.Join(tmp, "roll-frag-local.m4a")
		if _, err := newMP4Processor(config.Default()).decryptToFlatAudioFile(context.Background(), bytes.NewReader(buf.Bytes()), outPath, identityKeySource, decryptToFlatOptions{
			verifyInline: false,
		}); err != nil {
			t.Fatalf("decryptToFlatAudioFile(roll frag-local): %v", err)
		}

		outFile, err := os.Open(outPath)
		if err != nil {
			t.Fatal(err)
		}
		decoded, err := mp4ff.DecodeFile(outFile)
		_ = outFile.Close()
		if err != nil {
			t.Fatal(err)
		}
		outStbl := decoded.Moov.Traks[0].Mdia.Minf.Stbl
		if len(outStbl.Sgpds) != 1 || len(outStbl.Sgpds[0].SampleGroupEntries) != 1 {
			t.Fatalf("expected deduplicated single roll sgpd entry, got %+v", outStbl.Sgpds)
		}
		if len(outStbl.Sbgps) != 1 || len(outStbl.Sbgps[0].SampleCounts) != 1 ||
			outStbl.Sbgps[0].SampleCounts[0] != totalSamples || outStbl.Sbgps[0].GroupDescriptionIndices[0] != 1 {
			t.Fatalf("unexpected deduplicated sbgps: %+v (want %d -> 1)", outStbl.Sbgps, totalSamples)
		}
		if err := ffmpegDecodeVerify(context.Background(), outPath); err != nil {
			t.Fatalf("golden ffmpeg decode check failed: %v", err)
		}
	})
}

func TestProgressiveMuxFaststartHeadReserveAndOverflowFallback(t *testing.T) {
	t.Parallel()
	raw := generateFragmentedAudio(t, "aac", "frag_keyframe+empty_moov+default_base_moof", "2", "500000")
	// Encode a real valid JPEG so ffmpegDecodeVerify validates both audio and
	// embedded artwork streams cleanly.
	img := image.NewRGBA(image.Rect(0, 0, 128, 128))
	for y := 0; y < 128; y++ {
		for x := 0; x < 128; x++ {
			img.SetRGBA(x, y, color.RGBA{R: uint8(x * 2), G: uint8(y * 2), B: 180, A: 255})
		}
	}
	var coverBuf bytes.Buffer
	if err := jpeg.Encode(&coverBuf, img, &jpeg.Options{Quality: 95}); err != nil {
		t.Fatalf("encode test cover jpeg: %v", err)
	}
	cover := coverBuf.Bytes()
	song := applemusic.Song{
		ID:          "149257852",
		Name:        "Faststart Song",
		ArtistName:  "Artist",
		AlbumName:   "Album",
		TrackNumber: 1,
		TrackCount:  10,
	}
	cfg := config.Default()
	cfg.Download.EmbedCover = true
	proc := newMP4Processor(cfg)

	t.Run("head-reserve-hit-zero-copy-tag", func(t *testing.T) {
		t.Parallel()
		outPath := filepath.Join(t.TempDir(), "faststart-hit.m4a")
		if _, err := proc.decryptToFlatAudioFile(context.Background(), bytes.NewReader(raw), outPath, identityKeySource, decryptToFlatOptions{
			verifyInline: true,
			headReserveHint: &headReserveHint{
				durationMS:  2000,
				hasLyrics:   true,
				embedCover:  true,
				embedLyrics: true,
				coverBytes:  len(cover),
			},
		}); err != nil {
			t.Fatalf("decryptToFlatAudioFile: %v", err)
		}

		// Untagged output already places moov before mdat with trailing free padding.
		preRaw, err := os.ReadFile(outPath)
		if err != nil {
			t.Fatal(err)
		}
		preBoxes, err := readTopLevelMP4Boxes(bytes.NewReader(preRaw), int64(len(preRaw)))
		if err != nil {
			t.Fatal(err)
		}
		tagPaddingSize(t, preRaw, preBoxes)
		preInfo := snapshotFileInfo(t, outPath)

		// Tagging must reuse the reserved head slot in place (same inode, untouched mdat).
		if err := proc.writeMetadata(context.Background(), outPath, song, "[00:00.50]Hello", cover); err != nil {
			t.Fatalf("writeMetadata: %v", err)
		}
		postInfo, err := os.Stat(outPath)
		if err != nil {
			t.Fatal(err)
		}
		if !os.SameFile(preInfo, postInfo) {
			t.Fatal("writeMetadata replaced file inode instead of zero-copy head in-place update")
		}
		postRaw, err := os.ReadFile(outPath)
		if err != nil {
			t.Fatal(err)
		}
		postBoxes, err := readTopLevelMP4Boxes(bytes.NewReader(postRaw), int64(len(postRaw)))
		if err != nil {
			t.Fatal(err)
		}
		if got := tagPaddingSize(t, postRaw, postBoxes); got < faststartFreePaddingBytes || got > 28<<10 {
			t.Fatalf("post-tag free padding = %d, want [%d, %d]", got, faststartFreePaddingBytes, 28<<10)
		}
		if postBoxes[2].start != preBoxes[2].start || !bytes.Equal(postRaw[postBoxes[2].start:], preRaw[preBoxes[2].start:]) {
			t.Fatal("zero-copy head tagging modified mdat bytes")
		}
		if err := checkMP4ContainerLayout(outPath, 0); err != nil {
			t.Fatalf("checkMP4ContainerLayout: %v", err)
		}
		if err := ffmpegDecodeVerify(context.Background(), outPath); err != nil {
			t.Fatalf("ffmpegDecodeVerify: %v", err)
		}
	})

	t.Run("tiny-head-reserve-overflows-to-tail-then-streams-faststart", func(t *testing.T) {
		t.Parallel()
		outPath := filepath.Join(t.TempDir(), "faststart-overflow.m4a")
		if _, err := proc.decryptToFlatAudioFile(context.Background(), bytes.NewReader(raw), outPath, identityKeySource, decryptToFlatOptions{
			verifyInline: true,
			headReserve:  64, // intentionally smaller than untagged moov
		}); err != nil {
			t.Fatalf("decryptToFlatAudioFile(overflow): %v", err)
		}

		preRaw, err := os.ReadFile(outPath)
		if err != nil {
			t.Fatal(err)
		}
		preBoxes, err := readTopLevelMP4Boxes(bytes.NewReader(preRaw), int64(len(preRaw)))
		if err != nil {
			t.Fatal(err)
		}
		if len(preBoxes) != 4 || preBoxes[0].typ != "ftyp" || preBoxes[1].typ != "free" || preBoxes[2].typ != "mdat" || preBoxes[3].typ != "moov" {
			t.Fatalf("overflow pre-tag boxes = %+v, want [ftyp free mdat moov]", preBoxes)
		}

		// Tagging must stream-remux with a fresh nested 16 KiB reserve.
		if err := proc.writeMetadata(context.Background(), outPath, song, "[00:00.50]Hello", cover); err != nil {
			t.Fatalf("writeMetadata(overflow): %v", err)
		}
		postRaw, err := os.ReadFile(outPath)
		if err != nil {
			t.Fatal(err)
		}
		postBoxes, err := readTopLevelMP4Boxes(bytes.NewReader(postRaw), int64(len(postRaw)))
		if err != nil {
			t.Fatal(err)
		}
		if got := tagPaddingSize(t, postRaw, postBoxes); got != faststartFreePaddingBytes {
			t.Fatalf("free padding = %d, want %d", got, faststartFreePaddingBytes)
		}
		if err := checkMP4ContainerLayout(outPath, 0); err != nil {
			t.Fatalf("checkMP4ContainerLayout: %v", err)
		}
		if err := ffmpegDecodeVerify(context.Background(), outPath); err != nil {
			t.Fatalf("ffmpegDecodeVerify: %v", err)
		}
	})
}
