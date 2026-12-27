package media

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"

	"amdl/internal/applemusic"
	"amdl/internal/config"
	"amdl/internal/flacprobe"
	"amdl/internal/limits"
	"amdl/internal/outputrule"

	ammp4 "github.com/SyngUp/amcore-hiro-go/mp4"
)

const (
	// flacMaxMetadataBlockBytes is the 24-bit payload length ceiling imposed by
	// RFC 9639 §8.1 on every FLAC metadata block (including METADATA_BLOCK_PICTURE).
	flacMaxMetadataBlockBytes = 0xFFFFFF // 16,777,215 bytes (~16 MiB)

	// flacBlockType constants from RFC 9639 Table 1.
	flacBlockStreamInfo    = 0
	flacBlockPadding       = 1
	flacBlockSeekTable     = 3
	flacBlockVorbisComment = 4
	flacBlockPicture       = 6

	// flacDefaultPaddingBytes reserves 16 KiB of trailing PADDING right after
	// VORBIS_COMMENT (mirroring AMDL's 16 KiB faststart MP4 free box) so
	// subsequent lyrics refreshes rewrite tags in place without copying audio.
	flacDefaultPaddingBytes = 16 << 10

	// flacVendorString is written into the VORBIS_COMMENT vendor field.
	flacVendorString = "amdl"

	// flacMaxSeekPoints bounds the pre-reserved SEEKTABLE placeholder size.
	flacMaxSeekPoints = 2048

	// flacPictureTypeFrontCover is RFC 9639 picture type 3 ("Cover (front)").
	flacPictureTypeFrontCover = 3

	// flacSeekPointPlaceholder marks an unused 18-byte SEEKTABLE entry.
	flacSeekPointPlaceholder = ^uint64(0)
)

// flacTag is a single KEY=VALUE pair in a FLAC VORBIS_COMMENT block.
type flacTag struct {
	Key   string
	Value string
}

// flacTranscodeResult summarizes one ALAC-to-FLAC conversion.
type flacTranscodeResult struct {
	SampleRate       int
	BitDepth         int
	Channels         int
	TotalSamples     uint64
	CoverSkippedSize int            // >0 when cover exceeded flacMaxMetadataBlockBytes and was omitted
	Loudness         *trackLoudness // populated when measureReplayGain was enabled on a mono/stereo track
}

// flacMetadataBlock describes one parsed metadata block in a FLAC file.
type flacMetadataBlock struct {
	typ         byte
	isLast      bool
	headerStart int64
	payloadOff  int64
	payloadLen  int64
}

// isFLACFilePath reports whether path carries the .flac extension.
func isFLACFilePath(path string) bool {
	return strings.EqualFold(filepath.Ext(path), ".flac")
}

// isFLACMagic checks whether the first 4 bytes of path are "fLaC".
func isFLACMagic(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	var magic [4]byte
	if _, err := io.ReadFull(f, magic[:]); err != nil {
		return false
	}
	return string(magic[:]) == "fLaC"
}

// alacToFLACChannelOrder maps RFC 9639 §9.1.3 FLAC channel indices to source
// ALAC channel indices (Apple ALAC default element order). Returns ok=false for
// layouts that have no lossless standard RFC 9639 mapping (such as 4-channel
// ALAC C/L/R/Cs vs. FLAC quad FL/FR/BL/BR) so callers reject rather than swap
// speakers silently.
func alacToFLACChannelOrder(channels int) ([]int, bool) {
	switch channels {
	case 1:
		return []int{0}, true
	case 2:
		return []int{0, 1}, true
	case 3:
		// ALAC: C, L, R -> FLAC: L, R, C
		return []int{1, 2, 0}, true
	case 5:
		// ALAC: C, L, R, Ls, Rs -> FLAC: FL, FR, FC, BL, BR
		return []int{1, 2, 0, 3, 4}, true
	case 6:
		// ALAC 5.1: C, L, R, Ls, Rs, LFE -> FLAC 5.1: FL, FR, FC, LFE, BL, BR
		return []int{1, 2, 0, 5, 3, 4}, true
	case 7:
		// ALAC 6.1: C, L, R, Ls, Rs, Cs, LFE -> FLAC 6.1: FL, FR, FC, LFE, BC, SL, SR
		return []int{1, 2, 0, 6, 5, 3, 4}, true
	case 8:
		// ALAC 7.1: C, L, R, Ls, Rs, Rls, Rrs, LFE -> FLAC 7.1: FL, FR, FC, LFE, BL, BR, SL, SR
		return []int{1, 2, 0, 7, 5, 6, 3, 4}, true
	default:
		return nil, false
	}
}

func readFLACStreamInfo(path string) (flacprobe.Info, error) {
	f, err := os.Open(path)
	if err != nil {
		return flacprobe.Info{}, err
	}
	defer f.Close()
	stat, err := f.Stat()
	if err != nil {
		return flacprobe.Info{}, err
	}
	return flacprobe.Read(f, stat.Size())
}

// buildFLACTags maps an Apple Music song and embedded LRC lyrics into standard
// Vorbis Comments matching AMDL's MP4 tagging (internal/media/mp4.go).
func buildFLACTags(cfg config.DownloadConfig, song applemusic.Song, lyrics string) []flacTag {
	return buildFLACTagsWithExtras(cfg, song, lyrics, "")
}

func buildFLACTagsWithExtras(cfg config.DownloadConfig, song applemusic.Song, lyrics, alacBroken string) []flacTag {
	return buildFLACTagsWithRules(cfg, nil, song, lyrics, tagRuleRuntime{alacBroken: alacBroken})
}

func buildFLACTagsWithRules(cfg config.DownloadConfig, rules *outputrule.Pipeline, song applemusic.Song, lyrics string, rt tagRuleRuntime) []flacTag {
	ts := applyOutputRulesToTagSet(rules, cfg, song, rt)

	tags := make([]flacTag, 0, 32+len(ts.Custom))
	add := func(k, v string) {
		if v != "" {
			tags = append(tags, flacTag{Key: k, Value: v})
		}
	}
	addInt := func(k string, n int) {
		if n > 0 {
			tags = append(tags, flacTag{Key: k, Value: strconv.Itoa(n)})
		}
	}

	add("TITLE", ts.Title)
	add("ARTIST", ts.Artist)
	add("ALBUM", ts.Album)
	add("ALBUMARTIST", ts.AlbumArtist)
	add("COMPOSER", ts.Composer)
	add("GENRE", ts.Genre)
	addInt("TRACKNUMBER", song.TrackNumber)
	addInt("TRACKTOTAL", song.TrackCount)
	addInt("DISCNUMBER", song.DiscNumber)
	addInt("DISCTOTAL", song.DiscCount)
	add("DATE", ts.Date)
	add("COPYRIGHT", ts.Copyright)
	add("LABEL", ts.Get("LABEL"))
	add("PUBLISHER", ts.Publisher)
	add("PERFORMER", ts.Get("PERFORMER"))
	add("RELEASETIME", ts.Get("RELEASETIME"))
	add("ISRC", ts.Get("ISRC"))
	add("UPC", ts.Get("UPC"))

	// Sort tags (matching mp4.go)
	add("TITLESORT", ts.TitleSort)
	add("ARTISTSORT", ts.ArtistSort)
	add("ALBUMSORT", ts.AlbumSort)
	add("ALBUMARTISTSORT", ts.AlbumArtistSort)
	add("COMPOSERSORT", ts.ComposerSort)

	// Multi-value artist arrays (MusicBrainz Picard / Navidrome standard:
	// repeated ARTISTS and ALBUMARTISTS Vorbis Comments when >1 entry).
	addMultiFLACTags(&tags, "ARTISTS", song.Artists)
	addMultiFLACTags(&tags, "ALBUMARTISTS", song.AlbumArtists)

	// iTunes / Apple Music catalog identifiers & advisory.
	switch song.ContentRating {
	case "explicit":
		add("ITUNESADVISORY", "1")
	case "clean":
		add("ITUNESADVISORY", "2")
	}
	add("ITUNESALBUMID", song.AlbumID)
	add("ITUNESARTISTID", song.ArtistID)
	add("ITUNESCATALOGID", song.ID)
	if song.IsCompilation {
		add("COMPILATION", "1")
	}

	add(flacALACBrokenKey, rt.alacBroken)
	add(flacALACRepairedKey, rt.alacRepaired)
	// Emit any additional custom Vorbis Comments added by processing rules
	// (e.g. ROONTRACKTAG, ORIGINALDATE, ORIGALBUM) in deterministic order.
	baseCustom := map[string]bool{
		"LABEL": true, "PERFORMER": true, "RELEASETIME": true,
		"ISRC": true, "UPC": true, flacALACBrokenKey: true, flacALACRepairedKey: true,
	}
	for _, k := range sortedCustomKeys(ts.Custom) {
		upper := strings.ToUpper(strings.TrimSpace(k))
		if upper == "" || baseCustom[upper] {
			continue
		}
		add(upper, ts.Custom[k])
	}
	add("LYRICS", lyrics)
	return slices.DeleteFunc(tags, func(t flacTag) bool {
		return slices.Contains(cfg.DisabledTags, t.Key)
	})
}

func addMultiFLACTags(tags *[]flacTag, key string, values []string) {
	var clean []string
	for _, v := range values {
		if v = strings.TrimSpace(v); v != "" {
			clean = append(clean, v)
		}
	}
	if len(clean) <= 1 {
		return
	}
	for _, v := range clean {
		*tags = append(*tags, flacTag{Key: key, Value: v})
	}
}

// isValidVorbisCommentFieldName reports whether key satisfies RFC 9639 §8.6
// (non-empty printable ASCII 0x20..0x7E excluding '=' 0x3D).
func isValidVorbisCommentFieldName(key string) bool {
	if key == "" {
		return false
	}
	for i := 0; i < len(key); i++ {
		b := key[i]
		if b < 0x20 || b > 0x7e || b == '=' {
			return false
		}
	}
	return true
}

// encodeVorbisCommentPayload encodes a FLAC VORBIS_COMMENT block body.
func encodeVorbisCommentPayload(vendor string, tags []flacTag) ([]byte, error) {
	if vendor == "" {
		vendor = flacVendorString
	}
	var buf bytes.Buffer
	_ = binary.Write(&buf, binary.LittleEndian, uint32(len(vendor)))
	buf.WriteString(vendor)
	_ = binary.Write(&buf, binary.LittleEndian, uint32(len(tags)))
	for _, tag := range tags {
		if !isValidVorbisCommentFieldName(tag.Key) {
			return nil, fmt.Errorf("invalid FLAC VORBIS_COMMENT field name %q", tag.Key)
		}
		entry := tag.Key + "=" + tag.Value
		_ = binary.Write(&buf, binary.LittleEndian, uint32(len(entry)))
		buf.WriteString(entry)
	}
	if buf.Len() > flacMaxMetadataBlockBytes {
		return nil, fmt.Errorf("flac VORBIS_COMMENT block exceeds 16 MiB limit (%d bytes)", buf.Len())
	}
	return buf.Bytes(), nil
}

// parseVorbisCommentPayload decodes a FLAC VORBIS_COMMENT block body into its
// vendor string and ordered key/value pairs.
func parseVorbisCommentPayload(data []byte) (vendor string, tags []flacTag, err error) {
	if len(data) < 8 {
		return "", nil, errors.New("truncated VORBIS_COMMENT block")
	}
	vendorLen := binary.LittleEndian.Uint32(data[0:4])
	off := 4
	if uint64(vendorLen) > uint64(len(data)-off-4) {
		return "", nil, errors.New("invalid VORBIS_COMMENT vendor length")
	}
	vendor = string(data[off : off+int(vendorLen)])
	off += int(vendorLen)
	count := binary.LittleEndian.Uint32(data[off : off+4])
	off += 4
	if count > 1<<20 || uint64(count)*4 > uint64(len(data)-off) {
		return "", nil, errors.New("invalid VORBIS_COMMENT count")
	}
	tags = make([]flacTag, 0, count)
	for range count {
		if len(data)-off < 4 {
			return "", nil, errors.New("truncated VORBIS_COMMENT entry length")
		}
		n := binary.LittleEndian.Uint32(data[off : off+4])
		off += 4
		if uint64(n) > uint64(len(data)-off) {
			return "", nil, errors.New("truncated VORBIS_COMMENT entry")
		}
		entry := string(data[off : off+int(n)])
		off += int(n)
		k, v, ok := strings.Cut(entry, "=")
		if !ok {
			continue
		}
		tags = append(tags, flacTag{Key: k, Value: v})
	}
	return vendor, tags, nil
}

// encodeFLACPicturePayload builds a FLAC METADATA_BLOCK_PICTURE payload for
// front cover artwork. If the encoded block would exceed RFC 9639's 24-bit
// block length ceiling (16,777,215 bytes), it returns (nil, true, nil) so the
// caller can skip embedding and emit a warning.
func encodeFLACPicturePayload(cover []byte) (payload []byte, oversized bool, err error) {
	if len(cover) == 0 {
		return nil, false, nil
	}
	const desc = ""
	mime := detectImageMIME(cover)
	mimeLen := len(mime)
	if mimeLen == 0 {
		mimeLen = len("image/jpeg")
	}
	totalLen := 32 + mimeLen + len(desc) + len(cover)
	if totalLen > flacMaxMetadataBlockBytes {
		return nil, true, nil
	}
	if mime == "" {
		return nil, false, nil
	}

	var width, height, depth, colors uint32
	if cfg, _, decErr := image.DecodeConfig(bytes.NewReader(cover)); decErr == nil {
		width = uint32(cfg.Width)
		height = uint32(cfg.Height)
		depth, colors = flacPictureColorMetrics(mime, cover, cfg.ColorModel)
	}

	buf := make([]byte, 0, totalLen)
	buf = binary.BigEndian.AppendUint32(buf, flacPictureTypeFrontCover)
	buf = binary.BigEndian.AppendUint32(buf, uint32(len(mime)))
	buf = append(buf, mime...)
	buf = binary.BigEndian.AppendUint32(buf, uint32(len(desc)))
	buf = append(buf, desc...)
	buf = binary.BigEndian.AppendUint32(buf, width)
	buf = binary.BigEndian.AppendUint32(buf, height)
	buf = binary.BigEndian.AppendUint32(buf, depth)
	buf = binary.BigEndian.AppendUint32(buf, colors)
	buf = binary.BigEndian.AppendUint32(buf, uint32(len(cover)))
	buf = append(buf, cover...)
	return buf, false, nil
}

func flacPictureColorMetrics(mime string, cover []byte, m color.Model) (depth, colors uint32) {
	if mime == "image/png" {
		return pngIHDRColorMetrics(cover, m)
	}
	switch p := m.(type) {
	case color.Palette:
		return 24, uint32(len(p))
	}
	switch m {
	case color.GrayModel:
		return 8, 0
	case color.Gray16Model:
		return 16, 0
	case color.YCbCrModel:
		return 24, 0
	case color.RGBAModel:
		if mime == "image/jpeg" {
			return 24, 0
		}
		return 32, 0
	case color.NRGBAModel, color.CMYKModel, color.NYCbCrAModel:
		return 32, 0
	case color.RGBA64Model, color.NRGBA64Model:
		return 64, 0
	default:
		// RFC 9639 §8.8: unknown depth/colors MUST be set to 0.
		return 0, 0
	}
}

func pngIHDRColorMetrics(cover []byte, m color.Model) (depth, colors uint32) {
	if len(cover) < 26 || binary.BigEndian.Uint32(cover[8:12]) < 13 || string(cover[12:16]) != "IHDR" {
		return 0, 0
	}
	bd := uint32(cover[24])
	switch cover[25] {
	case 0: // Grayscale
		if bd == 1 || bd == 2 || bd == 4 || bd == 8 || bd == 16 {
			return bd, 0
		}
	case 2: // Truecolor RGB
		if bd == 8 || bd == 16 {
			return 3 * bd, 0
		}
	case 3: // Indexed-color (libFLAC picture.c reports 24-bit PLTE entry depth + palette length)
		if bd == 1 || bd == 2 || bd == 4 || bd == 8 {
			var n uint32
			if p, ok := m.(color.Palette); ok {
				n = uint32(len(p))
			}
			return 24, n
		}
	case 4: // Grayscale + Alpha
		if bd == 8 || bd == 16 {
			return 2 * bd, 0
		}
	case 6: // Truecolor + Alpha (RGBA)
		if bd == 8 || bd == 16 {
			return 4 * bd, 0
		}
	}
	return 0, 0
}

func detectImageMIME(data []byte) string {
	if len(data) >= 8 && bytes.Equal(data[:8], []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}) {
		return "image/png"
	}
	if len(data) >= 3 && data[0] == 0xFF && data[1] == 0xD8 && data[2] == 0xFF {
		return "image/jpeg"
	}
	if len(data) >= 6 && (bytes.Equal(data[:6], []byte("GIF87a")) || bytes.Equal(data[:6], []byte("GIF89a"))) {
		return "image/gif"
	}
	if len(data) >= 2 && data[0] == 'B' && data[1] == 'M' {
		return "image/bmp"
	}
	return ""
}

func writeFLACBlockHeader(w io.Writer, blockType byte, isLast bool, payloadLen int) error {
	var hdr [4]byte
	hdr[0] = blockType & 0x7f
	if isLast {
		hdr[0] |= 0x80
	}
	hdr[1] = byte(payloadLen >> 16)
	hdr[2] = byte(payloadLen >> 8)
	hdr[3] = byte(payloadLen)
	_, err := w.Write(hdr[:])
	return err
}

// transcodeALACToFLAC decodes all ALAC packets from srcM4APath in pure Go
// (via amcore-hiro-go's ALACDecoder), encodes them into a single-pass native
// FLAC file at dstFLACPath (via go-flac/pcm.FrameEncoder) with SEEKTABLE,
// optional METADATA_BLOCK_PICTURE, VORBIS_COMMENT, and 16 KiB trailing PADDING,
// then back-patches the finalized STREAMINFO (exact TotalSamples + MD5) and
// SEEKTABLE in place.
const alacSeqReadBufSize = 512 << 10

var alacReadBufPool = sync.Pool{
	New: func() any {
		b := make([]byte, alacSeqReadBufSize)
		return &b
	},
}

// seqWindowReader batches sequential sample reads over an io.ReaderAt so
// transcoding an ALAC mdat (thousands of small packets) issues ~50-100 reads
// instead of one pread syscall per packet. Non-sequential jumps transparently
// refill the window at the requested offset.
type seqWindowReader struct {
	r     io.ReaderAt
	buf   []byte
	start int64
	end   int64
}

func (w *seqWindowReader) readPacket(off int64, size int, scratch *[]byte) ([]byte, error) {
	if size <= 0 {
		return nil, nil
	}
	if off >= w.start && off+int64(size) <= w.end {
		s := off - w.start
		return w.buf[s : s+int64(size)], nil
	}
	if size > len(w.buf) {
		if cap(*scratch) < size {
			*scratch = make([]byte, size)
		}
		pkt := (*scratch)[:size]
		if _, err := w.r.ReadAt(pkt, off); err != nil {
			return nil, err
		}
		return pkt, nil
	}
	n, err := w.r.ReadAt(w.buf, off)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	if n < size {
		return nil, io.ErrUnexpectedEOF
	}
	w.start = off
	w.end = off + int64(n)
	return w.buf[:size], nil
}

func transcodeALACToFLAC(
	ctx context.Context,
	srcM4APath string,
	dstFLACPath string,
	compressionLevel int,
	tags []flacTag,
	cover []byte,
) (flacTranscodeResult, error) {
	return transcodeALACToFLACWithOptions(ctx, srcM4APath, nil, dstFLACPath, compressionLevel, tags, cover, false)
}

func transcodeALACToFLACWithLayout(
	ctx context.Context,
	srcM4APath string,
	preLayout *ammp4.MP4Layout,
	dstFLACPath string,
	compressionLevel int,
	tags []flacTag,
	cover []byte,
) (flacTranscodeResult, error) {
	return transcodeALACToFLACWithOptions(ctx, srcM4APath, preLayout, dstFLACPath, compressionLevel, tags, cover, false)
}

func transcodeALACToFLACWithOptions(
	ctx context.Context,
	srcM4APath string,
	preLayout *ammp4.MP4Layout,
	dstFLACPath string,
	compressionLevel int,
	tags []flacTag,
	cover []byte,
	measureReplayGain bool,
) (flacTranscodeResult, error) {
	if err := ctx.Err(); err != nil {
		return flacTranscodeResult{}, err
	}

	srcFile, err := os.Open(srcM4APath)
	if err != nil {
		return flacTranscodeResult{}, fmt.Errorf("open source ALAC: %w", err)
	}
	defer srcFile.Close()

	layout := preLayout
	if layout == nil {
		srcStat, err := srcFile.Stat()
		if err != nil {
			return flacTranscodeResult{}, fmt.Errorf("stat source ALAC: %w", err)
		}
		parsed, err := ammp4.InspectMP4Layout(srcFile, srcStat.Size())
		if err != nil {
			return flacTranscodeResult{}, fmt.Errorf("inspect source ALAC layout: %w", err)
		}
		layout = &parsed
	}
	var alacTrack *ammp4.SoundTrackInfo
	for i := range layout.Tracks {
		if layout.Tracks[i].Format == "alac" && layout.Tracks[i].ALAC != nil {
			alacTrack = &layout.Tracks[i]
			break
		}
	}
	if alacTrack == nil {
		return flacTranscodeResult{}, errors.New("source M4A contains no ALAC track")
	}

	params := *alacTrack.ALAC
	sampleRate := int(params.SampleRate)
	if sampleRate <= 0 {
		// Fall back to sample rate reader if cookie lacked the trailing rate field.
		if info := readAdoptedAudioInfo(srcM4APath); info.sampleRate > 0 {
			sampleRate = info.sampleRate
		}
	}
	if sampleRate <= 0 {
		return flacTranscodeResult{}, errors.New("source ALAC track reports no sample rate")
	}
	estSeconds := int(uint64(len(alacTrack.Samples)) * uint64(params.MaxSamplesPerFrame) / uint64(sampleRate))
	writer, err := newFLACStreamWriter(flacStreamConfig{
		dstPath:           dstFLACPath,
		alacParams:        params,
		sampleRate:        sampleRate,
		compressionLevel:  compressionLevel,
		estSeconds:        estSeconds,
		tags:              tags,
		cover:             cover,
		syncOnClose:       true,
		measureReplayGain: measureReplayGain,
	})
	if err != nil {
		return flacTranscodeResult{}, err
	}
	defer writer.Abort()

	readBufPtr := alacReadBufPool.Get().(*[]byte)
	defer alacReadBufPool.Put(readBufPtr)
	seqReader := seqWindowReader{r: srcFile, buf: *readBufPtr}

	var (
		pktBuf      []byte
		batchData   []byte
		batchPkts   = make([][]byte, 0, flacBatchChunkPackets)
		batchStarts = make([]int, 0, flacBatchChunkPackets)
		batchLens   = make([]int, 0, flacBatchChunkPackets)
		batchBase   int
	)
	flushBatch := func() error {
		if len(batchLens) == 0 {
			return nil
		}
		batchPkts = batchPkts[:0]
		for j, sz := range batchLens {
			start := batchStarts[j]
			batchPkts = append(batchPkts, batchData[start:start+sz])
		}
		err := writer.WriteALACPackets(ctx, batchPkts, batchBase, config.MaxParallelDecrypts)
		batchData = batchData[:0]
		batchStarts = batchStarts[:0]
		batchLens = batchLens[:0]
		return err
	}

	for i, loc := range alacTrack.Samples {
		if i&31 == 0 {
			if err := ctx.Err(); err != nil {
				return flacTranscodeResult{}, err
			}
		}
		if loc.Size <= 0 {
			continue
		}
		pkt, err := seqReader.readPacket(loc.Offset, loc.Size, &pktBuf)
		if err != nil {
			return flacTranscodeResult{}, fmt.Errorf("read ALAC sample %d: %w", i, err)
		}
		if len(batchLens) == 0 {
			batchBase = i
		}
		off := len(batchData)
		batchData = append(batchData, pkt...)
		batchStarts = append(batchStarts, off)
		batchLens = append(batchLens, len(pkt))
		if len(batchLens) >= flacBatchChunkPackets {
			if err := flushBatch(); err != nil {
				return flacTranscodeResult{}, err
			}
		}
	}
	if err := flushBatch(); err != nil {
		return flacTranscodeResult{}, err
	}

	return writer.Finalize()
}

// packInterleavedLE packs planar int32 channel buffers into little-endian
// interleaved PCM bytes expected by go-flac/pcm.FrameEncoder, reordering source
// ALAC channels according to chanOrder (FLAC RFC 9639 §9.1.3).
func packInterleavedLE(dst []byte, chans [][]int32, chanOrder []int, n, bytesPerSample int) {
	if n <= 0 {
		return
	}
	chCount := len(chanOrder)
	switch {
	case chCount == 2 && bytesPerSample == 2 && chanOrder[0] == 0 && chanOrder[1] == 1:
		l, r := chans[0][:n], chans[1][:n]
		_ = dst[n*4-1]
		_ = r[n-1]
		off := 0
		for i := 0; i < n; i++ {
			lv, rv := l[i], r[i]
			dst[off] = byte(lv)
			dst[off+1] = byte(lv >> 8)
			dst[off+2] = byte(rv)
			dst[off+3] = byte(rv >> 8)
			off += 4
		}
	case chCount == 2 && bytesPerSample == 3 && chanOrder[0] == 0 && chanOrder[1] == 1:
		l, r := chans[0][:n], chans[1][:n]
		_ = dst[n*6-1]
		_ = r[n-1]
		off := 0
		for i := 0; i < n; i++ {
			lv, rv := l[i], r[i]
			dst[off] = byte(lv)
			dst[off+1] = byte(lv >> 8)
			dst[off+2] = byte(lv >> 16)
			dst[off+3] = byte(rv)
			dst[off+4] = byte(rv >> 8)
			dst[off+5] = byte(rv >> 16)
			off += 6
		}
	case chCount == 1 && bytesPerSample == 2 && chanOrder[0] == 0:
		l := chans[0][:n]
		off := 0
		for i := 0; i < n; i++ {
			lv := l[i]
			dst[off] = byte(lv)
			dst[off+1] = byte(lv >> 8)
			off += 2
		}
	case chCount == 1 && bytesPerSample == 3 && chanOrder[0] == 0:
		l := chans[0][:n]
		off := 0
		for i := 0; i < n; i++ {
			lv := l[i]
			dst[off] = byte(lv)
			dst[off+1] = byte(lv >> 8)
			dst[off+2] = byte(lv >> 16)
			off += 3
		}
	default:
		off := 0
		for i := 0; i < n; i++ {
			for _, srcCh := range chanOrder {
				v := chans[srcCh][i]
				for b := 0; b < bytesPerSample; b++ {
					dst[off] = byte(v >> uint(b*8))
					off++
				}
			}
		}
	}
}

func readFLACMetadataBlocks(r io.ReaderAt, size int64) ([]flacMetadataBlock, int64, error) {
	var blocks []flacMetadataBlock
	off, err := flacprobe.Walk(r, size, func(typ byte, last bool, start, length int64) {
		blocks = append(blocks, flacMetadataBlock{typ: typ, isLast: last, headerStart: start, payloadOff: start + 4, payloadLen: length})
	})
	return blocks, off, err
}

// readFLACLyrics reads the LYRICS Vorbis Comment from a FLAC file without
// touching audio frames or artwork.
func readFLACLyrics(path string) (string, bool) {
	lyrics, ok, _ := readFLACLyricsAndCount(path)
	return lyrics, ok
}

func readFLACLyricsAndCount(path string) (string, bool, int) {
	f, err := os.Open(path)
	if err != nil {
		return "", false, 0
	}
	defer f.Close()
	stat, err := f.Stat()
	if err != nil {
		return "", false, 0
	}
	blocks, _, err := readFLACMetadataBlocks(f, stat.Size())
	if err != nil {
		return "", false, 0
	}
	vcCount := 0
	lyrics := ""
	hasLyrics := false
	for _, b := range blocks {
		if b.typ != flacBlockVorbisComment {
			continue
		}
		vcCount++
		payload := make([]byte, b.payloadLen)
		if _, err := io.ReadFull(io.NewSectionReader(f, b.payloadOff, b.payloadLen), payload); err != nil {
			return "", false, 0
		}
		_, tags, err := parseVorbisCommentPayload(payload)
		if err != nil {
			return "", false, 0
		}
		if !hasLyrics {
			for _, tag := range tags {
				if strings.EqualFold(tag.Key, "LYRICS") {
					lyrics = tag.Value
					hasLyrics = true
					break
				}
			}
		}
	}
	if vcCount == 0 {
		return "", false, 0
	}
	return lyrics, true, vcCount
}

// rewriteFLACLyrics replaces the LYRICS Vorbis Comment in path while keeping
// every other tag, picture block, seektable, and audio frame untouched.
// Concurrent writes to path are serialized via processOutputLocks.
func rewriteFLACLyrics(ctx context.Context, path, lyrics string, streamLimit *limits.Semaphore) error {
	unlock, err := processOutputLocks.acquireContext(ctx, path)
	if err != nil {
		return err
	}
	defer unlock()
	_, err = rewriteFLACLyricsLocked(ctx, path, lyrics, streamLimit)
	return err
}

// rewriteFLACLyricsLocked requires the caller to hold processOutputLocks for path.
func rewriteFLACLyricsLocked(ctx context.Context, path, lyrics string, streamLimit *limits.Semaphore) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if existing, ok, vcCount := readFLACLyricsAndCount(path); ok && vcCount == 1 && existing == lyrics {
		return false, ctx.Err()
	}
	var updates []flacTag
	if lyrics != "" {
		updates = []flacTag{{Key: "LYRICS", Value: lyrics}}
	}
	err := patchFLACVorbisCommentsLocked(ctx, path, updates, []string{"LYRICS"}, streamLimit)
	return err == nil, err
}

func patchFLACReplayGain(ctx context.Context, path string, rg replayGainTags, streamLimit *limits.Semaphore) error {
	updates := rg.flacTags()
	if len(updates) == 0 {
		return nil
	}
	return patchFLACVorbisComments(ctx, path, updates, nil, streamLimit)
}

// patchFLACReplayGainLocked requires the caller to hold processOutputLocks for path.
func patchFLACReplayGainLocked(ctx context.Context, path string, rg replayGainTags, streamLimit *limits.Semaphore) error {
	updates := rg.flacTags()
	if len(updates) == 0 {
		return nil
	}
	return patchFLACVorbisCommentsLocked(ctx, path, updates, nil, streamLimit)
}

// flacCommentWindow prefers the small, contiguous comment + padding slot.
// TagLib can put PICTURE between them. If needed, include intervening blocks
// in the edit, counting only the bytes freed by the comment and padding.
// A non-empty remainder must fit at least one four-byte PADDING header.
func flacCommentWindow(blocks []flacMetadataBlock, vcIdx, payloadLen int) ([]flacMetadataBlock, int64) {
	if vcIdx < 0 || vcIdx >= len(blocks) {
		return nil, 0
	}
	// If duplicate VORBIS_COMMENT blocks exist (non-conformant stream), fall
	// back to the atomic full-metadata rewrite so duplicates are consolidated
	// cleanly instead of mismatching in-place window accounting.
	for i, b := range blocks {
		if i != vcIdx && b.typ == flacBlockVorbisComment {
			return nil, 0
		}
	}
	end := vcIdx + 1
	left := blocks[vcIdx].payloadLen - int64(payloadLen)
	fits := func() bool { return left == 0 || left >= 4 }
	for i := end; i < len(blocks); i++ {
		if blocks[i].typ == flacBlockPadding {
			left += 4 + blocks[i].payloadLen
			end = i + 1
		} else if fits() {
			break
		}
	}
	if fits() {
		return blocks[vcIdx:end], left
	}
	// Less common: an editor has left padding before the comment too.
	for i := vcIdx - 1; i >= 0; i-- {
		if blocks[i].typ == flacBlockPadding {
			left += 4 + blocks[i].payloadLen
			if fits() {
				return blocks[i:end], left
			}
		}
	}
	return nil, 0
}

// rewriteFLACCommentWindow reassembles one bounded metadata span without
// reading or copying audio. Keep opaque blocks verbatim and in relative order,
// then place the comment next to the remaining padding for the next edit.
func rewriteFLACCommentWindow(ctx context.Context, f *os.File, window []flacMetadataBlock, payload []byte, padding int64) error {
	first, last := window[0].headerStart, window[len(window)-1]
	original := make([]byte, last.payloadOff+last.payloadLen-first)
	if _, err := f.ReadAt(original, first); err != nil {
		return err
	}
	out := bytes.NewBuffer(make([]byte, 0, len(original)))
	for _, b := range window {
		if b.typ != flacBlockPadding && b.typ != flacBlockVorbisComment {
			out.Write(original[b.headerStart-first : b.payloadOff+b.payloadLen-first])
		}
	}
	if err := writeFLACBlockHeader(out, flacBlockVorbisComment, last.isLast && padding == 0, len(payload)); err != nil {
		return err
	}
	out.Write(payload)
	if padding > 0 {
		if err := writeFLACBlockHeader(out, flacBlockPadding, last.isLast, int(padding-4)); err != nil {
			return err
		}
		if err := writeZeroBytes(out, padding-4); err != nil {
			return err
		}
	}
	if out.Len() != len(original) {
		return errors.New("flac: inconsistent comment window size")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if _, err := f.WriteAt(out.Bytes(), first); err != nil {
		if _, restoreErr := f.WriteAt(original, first); restoreErr != nil {
			return errors.Join(err, fmt.Errorf("restore FLAC metadata: %w", restoreErr))
		}
		return err
	}
	return nil
}

// patchFLACVorbisComments upserts updates and removes removeKeys (matched
// case-insensitively) inside the FLAC file's VORBIS_COMMENT block, serializing
// concurrent writers to path through processOutputLocks.
func patchFLACVorbisComments(ctx context.Context, path string, updates []flacTag, removeKeys []string, streamLimit *limits.Semaphore) error {
	unlock, err := processOutputLocks.acquireContext(ctx, path)
	if err != nil {
		return err
	}
	defer unlock()
	return patchFLACVorbisCommentsLocked(ctx, path, updates, removeKeys, streamLimit)
}

// patchFLACVorbisCommentsLocked performs the FLAC metadata edit assuming the
// caller already holds processOutputLocks for path.
func patchFLACVorbisCommentsLocked(ctx context.Context, path string, updates []flacTag, removeKeys []string, streamLimit *limits.Semaphore) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	lstat, err := os.Lstat(path)
	if err != nil {
		return err
	}
	isSymlink := lstat.Mode()&os.ModeSymlink != 0

	openFlags := os.O_RDWR
	if isSymlink {
		openFlags = os.O_RDONLY
	}
	f, err := os.OpenFile(path, openFlags, 0)
	if err != nil {
		return err
	}
	fileClosed := false
	defer func() {
		if !fileClosed {
			_ = f.Close()
		}
	}()

	stat, err := f.Stat()
	if err != nil {
		return err
	}
	blocks, audioStart, err := readFLACMetadataBlocks(f, stat.Size())
	if err != nil {
		return fmt.Errorf("parse FLAC metadata: %w", err)
	}

	vcIdx := -1
	vendor := ""
	var tags []flacTag
	for i, b := range blocks {
		if b.typ != flacBlockVorbisComment {
			continue
		}
		if vcIdx < 0 {
			vcIdx = i
		}
		payload := make([]byte, b.payloadLen)
		if _, err := io.ReadFull(io.NewSectionReader(f, b.payloadOff, b.payloadLen), payload); err != nil {
			return err
		}
		v, parsed, err := parseVorbisCommentPayload(payload)
		if err != nil {
			return err
		}
		if vendor == "" && v != "" {
			vendor = v
		}
		tags = append(tags, parsed...)
	}
	if vendor == "" {
		vendor = flacVendorString
	}

	replaceSet := make(map[string]bool, len(updates)+len(removeKeys))
	for _, k := range removeKeys {
		replaceSet[strings.ToUpper(strings.TrimSpace(k))] = true
	}
	for _, u := range updates {
		replaceSet[strings.ToUpper(strings.TrimSpace(u.Key))] = true
	}

	// Replace targeted entries while preserving all other comments in order.
	updated := make([]flacTag, 0, len(tags)+len(updates))
	for _, tag := range tags {
		if replaceSet[strings.ToUpper(strings.TrimSpace(tag.Key))] {
			continue
		}
		updated = append(updated, tag)
	}
	for _, u := range updates {
		if u.Key != "" && u.Value != "" {
			updated = append(updated, u)
		}
	}
	newVCPayload, err := encodeVorbisCommentPayload(vendor, updated)
	if err != nil {
		return err
	}

	if window, padding := flacCommentWindow(blocks, vcIdx, len(newVCPayload)); !isSymlink && len(window) > 0 {
		last := window[len(window)-1]
		if last.payloadOff+last.payloadLen-window[0].headerStart <= maxSingleWriteHeadSlotBytes {
			if err := rewriteFLACCommentWindow(ctx, f, window, newVCPayload, padding); err != nil {
				return err
			}
			fileClosed = true
			return f.Close()
		}
	}

	// Stage larger edits atomically. Preserve the frame offset when possible,
	// even when a large picture exceeds the single-write budget.
	if streamLimit != nil {
		release, acqErr := streamLimit.Acquire(ctx)
		if acqErr != nil {
			return acqErr
		}
		defer release()
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	tmp, err := os.CreateTemp(filepath.Dir(path), stagingPattern(path))
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanupTmp := true
	defer func() {
		if cleanupTmp {
			_ = os.Remove(tmpPath)
		}
	}()

	bw := bufio.NewWriterSize(tmp, progressiveMuxWriteBufSize)
	if _, err := bw.WriteString("fLaC"); err != nil {
		_ = tmp.Close()
		return err
	}
	copyBuf := make([]byte, progressiveMuxWriteBufSize)
	// Preserve all non-VORBIS_COMMENT, non-PADDING blocks in original order.
	padding := -int64(4 + len(newVCPayload))
	for _, b := range blocks {
		if b.typ == flacBlockVorbisComment || b.typ == flacBlockPadding {
			padding += 4 + b.payloadLen
			continue
		}
		if err := writeFLACBlockHeader(bw, b.typ, false, int(b.payloadLen)); err != nil {
			_ = tmp.Close()
			return err
		}
		if _, err := copyWithContext(ctx, bw, io.NewSectionReader(f, b.payloadOff, b.payloadLen), copyBuf); err != nil {
			_ = tmp.Close()
			return err
		}
	}
	if padding != 0 && padding < 4 {
		padding = 4 + flacDefaultPaddingBytes
	}
	if err := writeFLACBlockHeader(bw, flacBlockVorbisComment, padding == 0, len(newVCPayload)); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := bw.Write(newVCPayload); err != nil {
		_ = tmp.Close()
		return err
	}
	if padding > 0 {
		// On this fresh file the following audio write materializes the
		// zero-filled hole, even for several very large PADDING blocks.
		if err := writeFLACPaddingSpan(bw, tmp, padding, true, stat.Size() > audioStart); err != nil {
			_ = tmp.Close()
			return err
		}
	}
	// Stream original audio frames verbatim.
	if _, err := copyWithContext(ctx, bw, io.NewSectionReader(f, audioStart, stat.Size()-audioStart), copyBuf); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := bw.Flush(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(stat.Mode().Perm()); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	fileClosed = true
	if err := f.Close(); err != nil {
		return err
	}
	if err := replaceFile(ctx, tmpPath, path); err != nil {
		return err
	}
	cleanupTmp = false
	return nil
}

const maxSingleWriteHeadSlotBytes = 4 << 20

var zeroPadBuf [32 << 10]byte

func writeZeroBytes(w io.Writer, n int64) error {
	for n > 0 {
		step := min(n, int64(len(zeroPadBuf)))
		if _, err := w.Write(zeroPadBuf[:step]); err != nil {
			return err
		}
		n -= step
	}
	return nil
}

func copyWithContext(ctx context.Context, dst io.Writer, src io.Reader, buf []byte) (int64, error) {
	var written int64
	for {
		if err := ctx.Err(); err != nil {
			return written, err
		}
		nr, rerr := src.Read(buf)
		if nr > 0 {
			if err := ctx.Err(); err != nil {
				return written, err
			}
			nw, werr := dst.Write(buf[:nr])
			if nw > 0 {
				written += int64(nw)
			}
			if werr != nil {
				return written, werr
			}
			if nr != nw {
				return written, io.ErrShortWrite
			}
		}
		if rerr != nil {
			if errors.Is(rerr, io.EOF) {
				return written, nil
			}
			return written, rerr
		}
	}
}
