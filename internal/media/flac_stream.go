package media

import (
	"bufio"
	"context"
	"crypto/md5"
	"encoding/binary"
	"errors"
	"fmt"
	"hash"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"

	"amdl/internal/limits"

	ammp4 "github.com/SyngUp/amcore-hiro-go/mp4"
	flacpcm "github.com/tphakala/go-flac/pcm"
)

const (
	// flacEncoderBlockSize matches go-flac/pcm's fixed block size (4096 samples),
	// which also aligns 1:1 with Apple Music ALAC's standard 4096-sample frames.
	flacEncoderBlockSize = 4096

	// flacMinStreamInfoBlockSize is the RFC 9639 §8.2 legal minimum block size
	// reported in STREAMINFO (matching go-flac/pcm).
	flacMinStreamInfoBlockSize = 16

	// flacMinPacketsPerWorker is the minimum number of ALAC packets assigned per
	// parallel FLAC encoding worker so goroutine dispatch stays negligible.
	flacMinPacketsPerWorker = 4

	// flacBatchChunkPackets caps how many ALAC packets transcodeALACToFLAC reads
	// and dispatches per parallel wave so memory stays bounded (~4-8 MiB/wave)
	// even on 24-bit/192 kHz Hi-Res tracks.
	flacBatchChunkPackets = 128

	// maxFLACInPlacePaddingBytes caps how much trailing PADDING writeFLACMetadata
	// will keep during an in-place head-slot tag write. Normal head-reserve hits
	// leave ~16-32 KiB; if cover was unexpectedly omitted after reserving several
	// megabytes, falling back to a streaming copy strips the excess slack cleanly.
	maxFLACInPlacePaddingBytes = 256 << 10
)

// activeFLACCompute tracks concurrent FLAC encoding streams so parallel worker
// fan-out shares CPU cores adaptively without oversubscription.
var activeFLACCompute atomic.Int32

var flacBufWriterPool = sync.Pool{
	New: func() any { return bufio.NewWriterSize(nil, progressiveMuxWriteBufSize) },
}

func acquireFLACBufWriter(w io.Writer) *bufio.Writer {
	bw := flacBufWriterPool.Get().(*bufio.Writer)
	bw.Reset(w)
	return bw
}

func releaseFLACBufWriter(bw *bufio.Writer) {
	if bw == nil {
		return
	}
	bw.Reset(nil)
	flacBufWriterPool.Put(bw)
}

func resolveFLACMaxWorkers(requested int) int {
	procs := runtime.GOMAXPROCS(0)
	if procs < 1 {
		procs = 1
	}
	if requested > 0 && requested < procs {
		return requested
	}
	return procs
}

var (
	flacCRC8Table  [256]uint8
	flacCRC16Table [256]uint16
)

func init() {
	for i := range 256 {
		c8 := uint8(i)
		for range 8 {
			if c8&0x80 != 0 {
				c8 = (c8 << 1) ^ 0x07
			} else {
				c8 <<= 1
			}
		}
		flacCRC8Table[i] = c8

		c16 := uint16(i) << 8
		for range 8 {
			if c16&0x8000 != 0 {
				c16 = (c16 << 1) ^ 0x8005
			} else {
				c16 <<= 1
			}
		}
		flacCRC16Table[i] = c16
	}
}

func flacCRC8(p []byte) uint8 {
	var c uint8
	for _, b := range p {
		c = flacCRC8Table[c^b]
	}
	return c
}

func flacCRC16(p []byte) uint16 {
	var c uint16
	for _, b := range p {
		c = (c << 8) ^ flacCRC16Table[byte(c>>8)^b]
	}
	return c
}

func flacUTF8Len(v uint64) int {
	switch {
	case v < 0x80:
		return 1
	case v < 0x800:
		return 2
	case v < 0x10000:
		return 3
	case v < 0x200000:
		return 4
	case v < 0x4000000:
		return 5
	case v < 0x80000000:
		return 6
	default:
		return 7
	}
}

func encodeFLACUTF8(dst []byte, v uint64) int {
	if v < 0x80 {
		dst[0] = byte(v)
		return 1
	}
	n := flacUTF8Len(v)
	lead := byte(0xFF << (8 - uint(n)))
	hi := byte(v >> uint(6*(n-1)))
	dst[0] = lead | (hi &^ lead)
	for i := 1; i < n; i++ {
		shift := uint(6 * (n - 1 - i))
		dst[i] = byte(0x80 | ((v >> shift) & 0x3F))
	}
	return n
}

// rewriteFLACFrameNumber rewrites the UTF-8 coded frame number in a
// fixed-blocksize FLAC frame (RFC 9639 §9.1) from oldNum to newNum, updating
// the header CRC-8 and frame footer CRC-16 while leaving the subframe payload
// untouched. When oldNum == newNum, frame is returned without copying.
func rewriteFLACFrameNumber(frame []byte, oldNum, newNum uint64, dst []byte) ([]byte, error) {
	if oldNum == newNum {
		return frame, nil
	}
	if len(frame) < 8 || frame[0] != 0xFF || frame[1] != 0xF8 {
		return nil, errors.New("flac: unexpected frame sync or variable blocking strategy")
	}
	oldNumLen := flacUTF8Len(oldNum)
	bsCode := frame[2] >> 4
	srCode := frame[2] & 0x0F
	var bsExtLen, srExtLen int
	switch bsCode {
	case 6:
		bsExtLen = 1
	case 7:
		bsExtLen = 2
	}
	switch srCode {
	case 12:
		srExtLen = 1
	case 13, 14:
		srExtLen = 2
	}
	extStart := 4 + oldNumLen
	extEnd := extStart + bsExtLen + srExtLen
	// Header ends at extEnd (CRC-8 at frame[extEnd]), subframe starts at extEnd+1,
	// and frame ends with 2-byte CRC-16.
	if extEnd+3 > len(frame) {
		return nil, errors.New("flac: truncated frame header")
	}

	var numBuf [7]byte
	newNumLen := encodeFLACUTF8(numBuf[:], newNum)
	outLen := len(frame) - oldNumLen + newNumLen
	if cap(dst) < outLen {
		dst = make([]byte, outLen)
	} else {
		dst = dst[:outLen]
	}

	copy(dst[0:4], frame[0:4])
	copy(dst[4:4+newNumLen], numBuf[:newNumLen])
	newExtStart := 4 + newNumLen
	newExtEnd := newExtStart + bsExtLen + srExtLen
	if bsExtLen+srExtLen > 0 {
		copy(dst[newExtStart:newExtEnd], frame[extStart:extEnd])
	}
	dst[newExtEnd] = flacCRC8(dst[:newExtEnd])
	bodyLen := len(frame) - 2 - (extEnd + 1)
	copy(dst[newExtEnd+1:newExtEnd+1+bodyLen], frame[extEnd+1:len(frame)-2])
	crc16 := flacCRC16(dst[:outLen-2])
	binary.BigEndian.PutUint16(dst[outLen-2:outLen], crc16)
	return dst, nil
}

// encodeFLACStreamInfo encodes a canonical 34-byte FLAC STREAMINFO body
// (RFC 9639 §8.2), matching go-flac/pcm's StreamInfoBytes layout bit-for-bit.
func encodeFLACStreamInfo(
	sampleRate, channels, bitDepth int,
	totalSamples uint64,
	minBlock, maxBlock, minFrame, maxFrame int,
	md5Sum []byte,
) [34]byte {
	var body [34]byte
	minB := max(minBlock, flacMinStreamInfoBlockSize)
	maxB := max(maxBlock, flacMinStreamInfoBlockSize)
	if minFrame > 0xFFFFFF {
		minFrame = 0
	}
	if maxFrame > 0xFFFFFF {
		maxFrame = 0
	}
	binary.BigEndian.PutUint16(body[0:2], uint16(minB))
	binary.BigEndian.PutUint16(body[2:4], uint16(maxB))
	body[4] = byte(minFrame >> 16)
	body[5] = byte(minFrame >> 8)
	body[6] = byte(minFrame)
	body[7] = byte(maxFrame >> 16)
	body[8] = byte(maxFrame >> 8)
	body[9] = byte(maxFrame)
	packed := (uint64(sampleRate&0xFFFFF) << 44) |
		(uint64((channels-1)&0x7) << 41) |
		(uint64((bitDepth-1)&0x1F) << 36) |
		(totalSamples & 0xFFFFFFFFF)
	binary.BigEndian.PutUint64(body[10:18], packed)
	if len(md5Sum) == 16 {
		copy(body[18:34], md5Sum)
	}
	return body
}

// estimateFLACHeadReserve sizes the pre-reserved metadata PADDING region placed
// after STREAMINFO+SEEKTABLE during progressive ALAC-to-FLAC streaming so
// writeFLACMetadata can patch PICTURE + VORBIS_COMMENT + trailing PADDING in
// place with zero audio copies.
func estimateFLACHeadReserve(hint *headReserveHint) int64 {
	const (
		baseVorbisBytes    int64 = 4 << 10
		lyricsReserveBytes int64 = 8 << 10
		pictureOverhead    int64 = 256
	)
	total := baseVorbisBytes + flacDefaultPaddingBytes
	if hint != nil {
		if hint.embedLyrics && hint.hasLyrics {
			total += lyricsReserveBytes
		}
		if hint.embedCover && hint.coverBytes > 0 && hint.coverBytes+64 <= flacMaxMetadataBlockBytes {
			total += int64(hint.coverBytes) + pictureOverhead
		}
	}
	// Align to 8 bytes and ensure at least one 4-byte block header + 16 KiB pad.
	total = (total + 7) &^ 7
	minReserve := int64(4 + flacDefaultPaddingBytes)
	if total < minReserve {
		total = minReserve
	}
	return total
}

func estimateFLACSeekTable(estSeconds int, sampleRate int) (maxPoints int, seekInterval uint64) {
	if estSeconds <= 0 {
		estSeconds = 600
	}
	maxPoints = estSeconds + 2
	if maxPoints < 16 {
		maxPoints = 16
	}
	if maxPoints > flacMaxSeekPoints {
		maxPoints = flacMaxSeekPoints
	}
	seekInterval = uint64(sampleRate)
	if estSeconds > maxPoints && maxPoints > 1 {
		seekInterval = uint64(sampleRate) * uint64((estSeconds+maxPoints-1)/maxPoints)
	}
	return maxPoints, seekInterval
}

// writeFLACPaddingSpan writes valid FLAC PADDING blocks totalling
// exactly spanBytes (>= 4). When sparse is true, f is seeked past each PADDING
// payload rather than writing explicit zero bytes (used when opening a fresh
// staging file so the OS zero-fills on demand without upfront disk I/O).
func writeFLACPaddingSpan(bw *bufio.Writer, f *os.File, spanBytes int64, isLast, sparse bool) error {
	if spanBytes < 4 {
		return fmt.Errorf("flac: invalid padding span %d", spanBytes)
	}
	const maxSingleBlock = int64(4 + flacMaxMetadataBlockBytes)
	// Balance the remaining space across the minimum number of blocks.
	// Filling each block to the limit could leave a 1–3 byte final fragment.
	for count := 1 + (spanBytes-1)/maxSingleBlock; count > 0; count-- {
		size := spanBytes / count
		spanBytes -= size
		blockLast := isLast && count == 1
		payloadLen := int(size - 4)
		if err := writeFLACBlockHeader(bw, flacBlockPadding, blockLast, payloadLen); err != nil {
			return err
		}
		if payloadLen == 0 {
			continue
		}
		if sparse {
			if err := bw.Flush(); err != nil {
				return err
			}
			if _, err := f.Seek(int64(payloadLen), io.SeekCurrent); err != nil {
				return err
			}
			bw.Reset(f)
		} else {
			if err := writeZeroBytes(bw, int64(payloadLen)); err != nil {
				return err
			}
		}
	}
	return nil
}

func decodeALACPacketWithFallback(dec *ammp4.ALACDecoder, params ammp4.ALACParams, pkt []byte) ([][]int32, int, error) {
	chans, n, err := dec.DecodePacket(pkt)
	if err != nil {
		// Untouched upstream-damaged ALAC escape frames (alac_escape_repair=none
		// or external files) can lack a canonical TYPE_END terminator; normalize
		// an in-memory copy so decoding succeeds without altering the source .m4a.
		if st := ammp4.InspectALACPacket(pkt, params); st.NeedsRepair() {
			repaired := append([]byte(nil), pkt...)
			if ammp4.PatchALACPacketTerminator(repaired, st.BodyEndBit) {
				chans, n, err = dec.DecodePacket(repaired)
			}
		}
	}
	return chans, n, err
}

type flacStreamConfig struct {
	dstPath          string
	alacParams       ammp4.ALACParams
	sampleRate       int
	compressionLevel int
	estSeconds       int
	// Either headReserveBytes > 0 (streaming progressive mode, tags written
	// later via writeFLACMetadata) OR immediate tags/cover (batch transcode).
	headReserveBytes  int64
	tags              []flacTag
	cover             []byte
	syncOnClose       bool
	measureReplayGain bool
}

type flacEncodedFrame struct {
	offset    int
	length    int
	blockSize int
}

type flacWorkerResult struct {
	dec            *ammp4.ALACDecoder
	enc            *flacpcm.FrameEncoder
	encFrameNum    uint64
	rewriteScratch []byte

	pcmBuf      []byte
	encodedLen  int // prefix of pcmBuf already encoded into frameBuf
	tailPCM     []byte
	frameBuf    []byte
	frames      []flacEncodedFrame
	irregular   bool
	err         error
	failedIndex int
}

type flacStreamWriter struct {
	dstPath          string
	alacParams       ammp4.ALACParams
	sampleRate       int
	bitDepth         int
	channels         int
	bytesPerSample   int
	frameLen         int
	chanOrder        []int
	compressionLevel int
	syncOnClose      bool
	coverSkippedSize int

	dstFile      *os.File
	bw           *bufio.Writer
	seekTableBuf []byte
	maxPoints    int
	seekInterval uint64

	// Running stream state (single source of truth across sequential + parallel batches).
	md5            hash.Hash
	loudness       *loudnessMeter
	audioOffset    uint64
	totalSamples   uint64
	frameNum       uint64
	nextSeekSample uint64
	seekCount      int
	wrote          bool
	minBlock       int
	maxBlock       int
	minFrame       int
	maxFrame       int
	carry          []byte

	// Reusable sequential-path encoder/decoder + buffers.
	seqDec         *ammp4.ALACDecoder
	seqEnc         *flacpcm.FrameEncoder
	seqEncFrameNum uint64
	seqPCMBuf      []byte
	seqJoinBuf     []byte
	rewriteScratch []byte

	// Reusable per-worker result slice for parallel waves.
	workerResults []flacWorkerResult

	closed bool
}

func newFLACStreamWriter(cfg flacStreamConfig) (*flacStreamWriter, error) {
	if cfg.sampleRate <= 0 {
		return nil, errors.New("source ALAC track reports no sample rate")
	}
	bitDepth := int(cfg.alacParams.SampleSize)
	channels := int(cfg.alacParams.Channels)
	chanOrder, ok := alacToFLACChannelOrder(channels)
	if !ok {
		return nil, fmt.Errorf("unsupported ALAC channel layout for FLAC (%d channels)", channels)
	}
	level := cfg.compressionLevel
	if level < 0 {
		level = 0
	} else if level > 8 {
		level = 8
	}

	// Validate decoder & encoder configuration upfront before touching disk.
	seqDec, err := ammp4.NewALACDecoder(cfg.alacParams)
	if err != nil {
		return nil, fmt.Errorf("init ALAC decoder: %w", err)
	}
	seqEnc, err := flacpcm.NewFrameEncoder(flacpcm.Config{
		SampleRate:       cfg.sampleRate,
		BitDepth:         bitDepth,
		Channels:         channels,
		CompressionLevel: level,
		SkipMD5:          true,
	})
	if err != nil {
		return nil, fmt.Errorf("init FLAC frame encoder: %w", err)
	}

	var (
		picPayload       []byte
		vcPayload        []byte
		coverSkippedSize int
	)
	if cfg.headReserveBytes <= 0 {
		var oversized bool
		picPayload, oversized, err = encodeFLACPicturePayload(cfg.cover)
		if err != nil {
			return nil, err
		}
		if oversized {
			coverSkippedSize = len(cfg.cover)
		}
		vcPayload, err = encodeVorbisCommentPayload(flacVendorString, cfg.tags)
		if err != nil {
			return nil, err
		}
	}

	maxPoints, seekInterval := estimateFLACSeekTable(cfg.estSeconds, cfg.sampleRate)
	seekTablePayloadLen := maxPoints * 18
	seekTableBuf := make([]byte, seekTablePayloadLen)
	for i := range maxPoints {
		binary.BigEndian.PutUint64(seekTableBuf[i*18:i*18+8], flacSeekPointPlaceholder)
	}

	dstFile, err := os.OpenFile(cfg.dstPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open destination FLAC: %w", err)
	}
	bw := acquireFLACBufWriter(dstFile)
	fail := func(e error) (*flacStreamWriter, error) {
		releaseFLACBufWriter(bw)
		_ = dstFile.Close()
		return nil, e
	}

	if _, err := bw.WriteString("fLaC"); err != nil {
		return fail(err)
	}
	// 1. STREAMINFO placeholder (offset 4, 4-byte header + 34-byte body).
	if err := writeFLACBlockHeader(bw, flacBlockStreamInfo, false, 34); err != nil {
		return fail(err)
	}
	var zeroStreamInfo [34]byte
	if _, err := bw.Write(zeroStreamInfo[:]); err != nil {
		return fail(err)
	}
	// 2. SEEKTABLE placeholder (offset 42, 4-byte header + maxPoints*18 bytes).
	if err := writeFLACBlockHeader(bw, flacBlockSeekTable, false, seekTablePayloadLen); err != nil {
		return fail(err)
	}
	if _, err := bw.Write(seekTableBuf); err != nil {
		return fail(err)
	}

	if cfg.headReserveBytes > 0 {
		// 3. Pre-reserved PADDING slot for zero-copy head tagging (last metadata block).
		if err := writeFLACPaddingSpan(bw, dstFile, cfg.headReserveBytes, true, true); err != nil {
			return fail(err)
		}
	} else {
		// 3. Optional PICTURE block.
		if len(picPayload) > 0 {
			if err := writeFLACBlockHeader(bw, flacBlockPicture, false, len(picPayload)); err != nil {
				return fail(err)
			}
			if _, err := bw.Write(picPayload); err != nil {
				return fail(err)
			}
		}
		// 4. VORBIS_COMMENT block.
		if err := writeFLACBlockHeader(bw, flacBlockVorbisComment, false, len(vcPayload)); err != nil {
			return fail(err)
		}
		if _, err := bw.Write(vcPayload); err != nil {
			return fail(err)
		}
		// 5. Trailing 16 KiB PADDING block (last metadata block before audio frames).
		if err := writeFLACBlockHeader(bw, flacBlockPadding, true, flacDefaultPaddingBytes); err != nil {
			return fail(err)
		}
		if err := writeZeroBytes(bw, flacDefaultPaddingBytes); err != nil {
			return fail(err)
		}
	}

	bytesPerSample := (bitDepth + 7) / 8
	var meter *loudnessMeter
	if cfg.measureReplayGain && channels >= 1 && channels <= 2 {
		if m, mErr := newLoudnessMeter(cfg.sampleRate, channels, bitDepth); mErr == nil {
			meter = m
		}
	}
	return &flacStreamWriter{
		dstPath:          cfg.dstPath,
		alacParams:       cfg.alacParams,
		sampleRate:       cfg.sampleRate,
		bitDepth:         bitDepth,
		channels:         channels,
		bytesPerSample:   bytesPerSample,
		frameLen:         bytesPerSample * channels,
		chanOrder:        chanOrder,
		compressionLevel: level,
		syncOnClose:      cfg.syncOnClose,
		coverSkippedSize: coverSkippedSize,
		dstFile:          dstFile,
		bw:               bw,
		seekTableBuf:     seekTableBuf,
		maxPoints:        maxPoints,
		seekInterval:     seekInterval,
		md5:              md5.New(),
		loudness:         meter,
		seqDec:           seqDec,
		seqEnc:           seqEnc,
	}, nil
}

func (w *flacStreamWriter) emitEncodedFrame(frame []byte, blockSize int, final bool) error {
	if w.seekCount < w.maxPoints && w.totalSamples >= w.nextSeekSample {
		off := w.seekCount * 18
		binary.BigEndian.PutUint64(w.seekTableBuf[off:off+8], w.totalSamples)
		binary.BigEndian.PutUint64(w.seekTableBuf[off+8:off+16], w.audioOffset)
		binary.BigEndian.PutUint16(w.seekTableBuf[off+16:off+18], uint16(blockSize))
		w.seekCount++
		w.nextSeekSample = w.totalSamples + w.seekInterval
	}
	if _, err := w.bw.Write(frame); err != nil {
		return err
	}
	sz := len(frame)
	w.audioOffset += uint64(sz)
	w.totalSamples += uint64(blockSize)
	w.frameNum++
	if !w.wrote {
		w.minFrame, w.maxFrame, w.minBlock, w.maxBlock, w.wrote = sz, sz, blockSize, blockSize, true
	} else {
		w.minFrame = min(w.minFrame, sz)
		w.maxFrame = max(w.maxFrame, sz)
		if !final {
			w.minBlock = min(w.minBlock, blockSize)
			w.maxBlock = max(w.maxBlock, blockSize)
		}
	}
	return nil
}

// writePCMSequential feeds interleaved LE PCM through w.carry and w.seqEnc in
// exact flacEncoderBlockSize chunks, leaving any trailing < blockBytes in w.carry.
func (w *flacStreamWriter) writePCMSequential(p []byte) error {
	if len(p) == 0 {
		return nil
	}
	blockBytes := flacEncoderBlockSize * w.frameLen
	emitBlock := func(chunk []byte) error {
		w.md5.Write(chunk)
		w.loudness.WriteInterleavedLE(chunk)
		var emitErr error
		_, err := w.seqEnc.Write(chunk, func(frame []byte, blockSize int) error {
			localNum := w.seqEncFrameNum
			w.seqEncFrameNum++
			out, rerr := rewriteFLACFrameNumber(frame, localNum, w.frameNum, w.rewriteScratch)
			if rerr != nil {
				emitErr = rerr
				return rerr
			}
			if cap(out) > cap(w.rewriteScratch) && localNum != w.frameNum {
				w.rewriteScratch = out[:0]
			}
			return w.emitEncodedFrame(out, blockSize, false)
		})
		if err != nil {
			return err
		}
		return emitErr
	}

	if len(w.carry) > 0 {
		need := blockBytes - len(w.carry)
		if len(p) < need {
			w.carry = append(w.carry, p...)
			return nil
		}
		w.seqJoinBuf = append(w.seqJoinBuf[:0], w.carry...)
		w.seqJoinBuf = append(w.seqJoinBuf, p[:need]...)
		if err := emitBlock(w.seqJoinBuf); err != nil {
			return err
		}
		w.carry = w.carry[:0]
		p = p[need:]
	}

	off := 0
	for len(p)-off >= blockBytes {
		if err := emitBlock(p[off : off+blockBytes]); err != nil {
			return err
		}
		off += blockBytes
	}
	if off < len(p) {
		w.carry = append(w.carry[:0], p[off:]...)
	}
	return nil
}

// WriteALACPackets decodes a contiguous slice of ALAC packets and encodes them
// into FLAC frames. When multiple CPU cores are idle (tracked via
// activeDirectCompute) and the batch is large enough, ALAC decode + FLAC frame
// encode + frame-number/CRC rewrite run in parallel across workers while
// keeping output byte-for-byte identical to single-threaded encoding.
func (w *flacStreamWriter) WriteALACPackets(ctx context.Context, packets [][]byte, baseSampleIdx, requestedWorkers int) error {
	if len(packets) == 0 {
		return nil
	}
	// Compact out any zero-length packets so parallel packet indices map 1:1
	// to expected 4096-sample FLAC frame numbers.
	hasEmpty := false
	for _, pkt := range packets {
		if len(pkt) == 0 {
			hasEmpty = true
			break
		}
	}
	if hasEmpty {
		compact := make([][]byte, 0, len(packets))
		for _, pkt := range packets {
			if len(pkt) > 0 {
				compact = append(compact, pkt)
			}
		}
		packets = compact
		if len(packets) == 0 {
			return nil
		}
	}

	active := int(activeFLACCompute.Add(1))
	defer activeFLACCompute.Add(-1)

	maxW := resolveFLACMaxWorkers(requestedWorkers)
	numWorkers := 1
	if len(w.carry) == 0 && maxW > 1 && len(packets) >= flacMinPacketsPerWorker*2 {
		budget := maxW
		if active > 1 {
			budget = max(1, maxW/active)
		}
		numWorkers = min(budget, len(packets)/flacMinPacketsPerWorker)
		if numWorkers < 1 {
			numWorkers = 1
		}
	}

	if numWorkers <= 1 {
		for i, pkt := range packets {
			if i&31 == 0 && ctx != nil {
				if err := ctx.Err(); err != nil {
					return err
				}
			}
			chans, n, err := decodeALACPacketWithFallback(w.seqDec, w.alacParams, pkt)
			if err != nil {
				return fmt.Errorf("decode ALAC sample %d: %w", baseSampleIdx+i, err)
			}
			needBytes := n * w.frameLen
			if cap(w.seqPCMBuf) < needBytes {
				w.seqPCMBuf = make([]byte, needBytes)
			}
			pcmBytes := w.seqPCMBuf[:needBytes]
			packInterleavedLE(pcmBytes, chans, w.chanOrder, n, w.bytesPerSample)
			if err := w.writePCMSequential(pcmBytes); err != nil {
				return fmt.Errorf("encode FLAC frames at ALAC sample %d: %w", baseSampleIdx+i, err)
			}
		}
		return nil
	}

	if cap(w.workerResults) < numWorkers {
		grown := make([]flacWorkerResult, numWorkers)
		copy(grown, w.workerResults)
		w.workerResults = grown
	} else {
		w.workerResults = w.workerResults[:numWorkers]
	}
	for i := range w.workerResults {
		w.workerResults[i].pcmBuf = w.workerResults[i].pcmBuf[:0]
		w.workerResults[i].encodedLen = 0
		w.workerResults[i].tailPCM = nil
		w.workerResults[i].frameBuf = w.workerResults[i].frameBuf[:0]
		w.workerResults[i].frames = w.workerResults[i].frames[:0]
		w.workerResults[i].irregular = false
		w.workerResults[i].err = nil
		w.workerResults[i].failedIndex = 0
	}

	startFrameNum := w.frameNum
	base := len(packets) / numWorkers
	rem := len(packets) % numWorkers

	runWorker := func(worker, start, end int) {
		isLastWorker := worker == numWorkers-1
		w.encodeWorkerSlice(ctx, &w.workerResults[worker], packets, start, end, isLastWorker, startFrameNum+uint64(start))
	}

	var wg sync.WaitGroup
	wg.Add(numWorkers - 1)
	for worker := 1; worker < numWorkers; worker++ {
		start := worker*base + min(worker, rem)
		end := start + base
		if worker < rem {
			end++
		}
		go func(worker, start, end int) {
			defer wg.Done()
			runWorker(worker, start, end)
		}(worker, start, end)
	}

	end0 := base
	if rem > 0 {
		end0++
	}
	runWorker(0, 0, end0)
	wg.Wait()

	anyIrregular := false
	for i := range numWorkers {
		if w.workerResults[i].err != nil {
			if ctx != nil && ctx.Err() != nil {
				return ctx.Err()
			}
			return fmt.Errorf("decode ALAC sample %d: %w", baseSampleIdx+w.workerResults[i].failedIndex, w.workerResults[i].err)
		}
		if w.workerResults[i].irregular {
			anyIrregular = true
		}
	}

	if anyIrregular {
		for i := range numWorkers {
			if err := w.writePCMSequential(w.workerResults[i].pcmBuf); err != nil {
				return fmt.Errorf("encode FLAC frames: %w", err)
			}
		}
		return nil
	}

	for i := range numWorkers {
		res := &w.workerResults[i]
		if res.encodedLen > 0 {
			w.md5.Write(res.pcmBuf[:res.encodedLen])
			w.loudness.WriteInterleavedLE(res.pcmBuf[:res.encodedLen])
		}
		for _, fr := range res.frames {
			if err := w.emitEncodedFrame(res.frameBuf[fr.offset:fr.offset+fr.length], fr.blockSize, false); err != nil {
				return fmt.Errorf("write FLAC frame: %w", err)
			}
		}
	}
	if tail := w.workerResults[numWorkers-1].tailPCM; len(tail) > 0 {
		if err := w.writePCMSequential(tail); err != nil {
			return fmt.Errorf("encode trailing FLAC PCM: %w", err)
		}
	}
	return nil
}

func (w *flacStreamWriter) encodeWorkerSlice(
	ctx context.Context,
	res *flacWorkerResult,
	packets [][]byte,
	start, end int,
	isLastWorker bool,
	baseFrameNum uint64,
) {
	if res.dec == nil {
		dec, err := ammp4.NewALACDecoder(w.alacParams)
		if err != nil {
			res.err = err
			res.failedIndex = start
			return
		}
		res.dec = dec
	}
	if res.enc == nil {
		enc, err := flacpcm.NewFrameEncoder(flacpcm.Config{
			SampleRate:       w.sampleRate,
			BitDepth:         w.bitDepth,
			Channels:         w.channels,
			CompressionLevel: w.compressionLevel,
			SkipMD5:          true,
		})
		if err != nil {
			res.err = err
			res.failedIndex = start
			return
		}
		res.enc = enc
	}
	dec := res.dec
	enc := res.enc

	var (
		waveFrameIdx uint64
		pktCount     = end - start
	)
	blockBytes := flacEncoderBlockSize * w.frameLen
	if cap(res.pcmBuf) < pktCount*blockBytes {
		res.pcmBuf = make([]byte, 0, pktCount*blockBytes)
	}
	if cap(res.frames) < pktCount {
		res.frames = make([]flacEncodedFrame, 0, pktCount)
	}

	for i := start; i < end; i++ {
		if (i-start)&15 == 0 && ctx != nil {
			if err := ctx.Err(); err != nil {
				res.err = err
				res.failedIndex = i
				return
			}
		}
		chans, n, err := decodeALACPacketWithFallback(dec, w.alacParams, packets[i])
		if err != nil {
			res.err = err
			res.failedIndex = i
			return
		}
		needBytes := n * w.frameLen
		pcmStart := len(res.pcmBuf)
		if cap(res.pcmBuf) < pcmStart+needBytes {
			grown := make([]byte, pcmStart+needBytes, max(cap(res.pcmBuf)*2, pcmStart+needBytes))
			copy(grown, res.pcmBuf)
			res.pcmBuf = grown
		} else {
			res.pcmBuf = res.pcmBuf[:pcmStart+needBytes]
		}
		pktPCM := res.pcmBuf[pcmStart : pcmStart+needBytes]
		packInterleavedLE(pktPCM, chans, w.chanOrder, n, w.bytesPerSample)

		if res.irregular {
			continue
		}
		if n == flacEncoderBlockSize {
			targetFrameNum := baseFrameNum + waveFrameIdx
			var emitErr error
			_, err := enc.Write(pktPCM, func(frame []byte, blockSize int) error {
				localFrameNum := res.encFrameNum
				res.encFrameNum++
				out, rerr := rewriteFLACFrameNumber(frame, localFrameNum, targetFrameNum, res.rewriteScratch)
				if rerr != nil {
					emitErr = rerr
					return rerr
				}
				if cap(out) > cap(res.rewriteScratch) && localFrameNum != targetFrameNum {
					res.rewriteScratch = out[:0]
				}
				off := len(res.frameBuf)
				res.frameBuf = append(res.frameBuf, out...)
				res.frames = append(res.frames, flacEncodedFrame{
					offset:    off,
					length:    len(out),
					blockSize: blockSize,
				})
				waveFrameIdx++
				return nil
			})
			if err != nil {
				res.err = err
				res.failedIndex = i
				return
			}
			if emitErr != nil {
				res.err = emitErr
				res.failedIndex = i
				return
			}
			res.encodedLen = len(res.pcmBuf)
		} else if isLastWorker && i == end-1 && n > 0 && n < flacEncoderBlockSize {
			// Trailing short packet (normally the final sample of the track):
			// leave it unencoded in tailPCM for w.carry / Finalize.
			res.tailPCM = pktPCM
		} else {
			// Non-standard packet size mid-stream: abort parallel FLAC encode
			// for this wave and let caller feed all decoded PCM sequentially.
			res.irregular = true
		}
	}
}

func (w *flacStreamWriter) Finalize() (flacTranscodeResult, error) {
	if w.closed {
		return flacTranscodeResult{}, errors.New("flac stream writer already closed")
	}
	if len(w.carry) > 0 {
		if len(w.carry)%w.frameLen != 0 {
			return flacTranscodeResult{}, fmt.Errorf("flac: %d trailing PCM bytes not aligned to sample size %d", len(w.carry), w.frameLen)
		}
		tailEnc, err := flacpcm.NewFrameEncoder(flacpcm.Config{
			SampleRate:       w.sampleRate,
			BitDepth:         w.bitDepth,
			Channels:         w.channels,
			CompressionLevel: w.compressionLevel,
			SkipMD5:          true,
		})
		if err != nil {
			return flacTranscodeResult{}, fmt.Errorf("init final FLAC frame encoder: %w", err)
		}
		w.md5.Write(w.carry)
		w.loudness.WriteInterleavedLE(w.carry)
		if err := tailEnc.EncodeInterleaved(w.carry, func(frame []byte, blockSize int) error {
			out, rerr := rewriteFLACFrameNumber(frame, 0, w.frameNum, w.rewriteScratch)
			if rerr != nil {
				return rerr
			}
			return w.emitEncodedFrame(out, blockSize, true)
		}); err != nil {
			return flacTranscodeResult{}, fmt.Errorf("finalize FLAC stream: %w", err)
		}
		w.carry = w.carry[:0]
	}

	if !w.wrote {
		return flacTranscodeResult{}, errors.New("flac: no audio frames encoded")
	}
	if err := w.bw.Flush(); err != nil {
		return flacTranscodeResult{}, fmt.Errorf("flush FLAC stream: %w", err)
	}

	const (
		streamInfoHeaderOff int64 = 4
		seekTableHeaderOff  int64 = 42
	)
	siBody := encodeFLACStreamInfo(
		w.sampleRate, w.channels, w.bitDepth,
		w.totalSamples,
		w.minBlock, w.maxBlock,
		w.minFrame, w.maxFrame,
		w.md5.Sum(nil),
	)
	if _, err := w.dstFile.WriteAt(siBody[:], streamInfoHeaderOff+4); err != nil {
		return flacTranscodeResult{}, fmt.Errorf("patch FLAC STREAMINFO: %w", err)
	}
	if _, err := w.dstFile.WriteAt(w.seekTableBuf, seekTableHeaderOff+4); err != nil {
		return flacTranscodeResult{}, fmt.Errorf("patch FLAC SEEKTABLE: %w", err)
	}
	if w.syncOnClose {
		if err := w.dstFile.Sync(); err != nil {
			return flacTranscodeResult{}, fmt.Errorf("sync FLAC file: %w", err)
		}
	}
	releaseFLACBufWriter(w.bw)
	w.bw = nil
	err := w.dstFile.Close()
	w.dstFile = nil
	w.closed = true
	if err != nil {
		return flacTranscodeResult{}, fmt.Errorf("close FLAC file: %w", err)
	}
	var measured *trackLoudness
	if w.loudness != nil {
		if l, ok := w.loudness.Result(); ok {
			measured = &l
		}
	}
	return flacTranscodeResult{
		SampleRate:       w.sampleRate,
		BitDepth:         w.bitDepth,
		Channels:         w.channels,
		TotalSamples:     w.totalSamples,
		CoverSkippedSize: w.coverSkippedSize,
		Loudness:         measured,
	}, nil
}

func (w *flacStreamWriter) Abort() {
	if w == nil || w.closed {
		return
	}
	if w.bw != nil {
		releaseFLACBufWriter(w.bw)
		w.bw = nil
	}
	if w.dstFile != nil {
		_ = w.dstFile.Close()
		w.dstFile = nil
	}
	w.closed = true
}

// writeFLACMetadata writes PICTURE (optional) and VORBIS_COMMENT metadata into
// an existing native FLAC file while preserving STREAMINFO, SEEKTABLE, and all
// audio frames verbatim (zero re-encoding).
//
// Fast path: when the trailing metadata region ([PICTURE|VORBIS_COMMENT|PADDING]*)
// right before audioStart fits the new blocks with 0 or 4..maxFLACInPlacePaddingBytes
// bytes of trailing PADDING, it overwrites only that head slot in place (~1-2 ms,
// zero audio reads or copies).
//
// Fallback: streams the updated metadata region (with a fresh 16 KiB PADDING
// block) plus the already-encoded audio frames into a staging file and renames
// atomically.
func writeFLACMetadata(
	ctx context.Context,
	path string,
	tags []flacTag,
	cover []byte,
	streamLimit *limits.Semaphore,
) (coverSkippedSize int, err error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}

	picPayload, oversized, err := encodeFLACPicturePayload(cover)
	if err != nil {
		return 0, err
	}
	if oversized {
		coverSkippedSize = len(cover)
	}
	vcPayload, err := encodeVorbisCommentPayload(flacVendorString, tags)
	if err != nil {
		return 0, err
	}

	lstat, err := os.Lstat(path)
	if err != nil {
		return 0, err
	}
	isSymlink := lstat.Mode()&os.ModeSymlink != 0

	openFlags := os.O_RDWR
	if isSymlink {
		openFlags = os.O_RDONLY
	}
	f, err := os.OpenFile(path, openFlags, 0)
	if err != nil {
		return 0, err
	}
	fileClosed := false
	defer func() {
		if !fileClosed {
			_ = f.Close()
		}
	}()

	stat, err := f.Stat()
	if err != nil {
		return 0, err
	}
	blocks, audioStart, err := readFLACMetadataBlocks(f, stat.Size())
	if err != nil {
		return 0, fmt.Errorf("parse FLAC metadata: %w", err)
	}
	if len(blocks) == 0 || blocks[0].typ != flacBlockStreamInfo {
		return 0, errors.New("parse FLAC metadata: missing STREAMINFO block")
	}

	// Find the suffix of replaceable metadata blocks (PICTURE, VORBIS_COMMENT,
	// PADDING) right before audioStart, ensuring no earlier block is a
	// replaceable type we'd duplicate.
	slotIdx := len(blocks)
	for slotIdx > 1 {
		typ := blocks[slotIdx-1].typ
		if typ == flacBlockPadding || typ == flacBlockVorbisComment || typ == flacBlockPicture {
			slotIdx--
		} else {
			break
		}
	}
	hasEarlierReplaceable := false
	for i := 1; i < slotIdx; i++ {
		typ := blocks[i].typ
		if typ == flacBlockPadding || typ == flacBlockVorbisComment || typ == flacBlockPicture {
			hasEarlierReplaceable = true
			break
		}
	}

	var needed int64
	if len(picPayload) > 0 {
		needed += int64(4 + len(picPayload))
	}
	needed += int64(4 + len(vcPayload))

	if !isSymlink && !hasEarlierReplaceable && slotIdx < len(blocks) {
		slotStart := blocks[slotIdx].headerStart
		slotSize := audioStart - slotStart
		rem := slotSize - needed
		if rem == 0 || (rem >= 4 && rem <= maxFLACInPlacePaddingBytes) {
			if _, err := f.Seek(slotStart, io.SeekStart); err != nil {
				return 0, err
			}
			bw := acquireFLACBufWriter(f)
			var writeErr error
			if len(picPayload) > 0 {
				if err := writeFLACBlockHeader(bw, flacBlockPicture, false, len(picPayload)); err != nil {
					writeErr = err
				} else if _, err := bw.Write(picPayload); err != nil {
					writeErr = err
				}
			}
			if writeErr == nil {
				vcIsLast := rem == 0
				if err := writeFLACBlockHeader(bw, flacBlockVorbisComment, vcIsLast, len(vcPayload)); err != nil {
					writeErr = err
				} else if _, err := bw.Write(vcPayload); err != nil {
					writeErr = err
				}
			}
			if writeErr == nil && rem >= 4 {
				writeErr = writeFLACPaddingSpan(bw, f, rem, true, false)
			}
			if writeErr == nil {
				writeErr = bw.Flush()
			}
			releaseFLACBufWriter(bw)
			if writeErr != nil {
				return 0, writeErr
			}
			fileClosed = true
			return coverSkippedSize, f.Close()
		}
	}

	// Fallback: atomic streaming copy of preserved metadata + new tags/cover +
	// 16 KiB PADDING + already-encoded audio frames verbatim.
	if streamLimit != nil {
		release, acqErr := streamLimit.Acquire(ctx)
		if acqErr != nil {
			return 0, acqErr
		}
		defer release()
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}

	tmp, err := os.CreateTemp(filepath.Dir(path), stagingPattern(path))
	if err != nil {
		return 0, err
	}
	tmpPath := tmp.Name()
	cleanupTmp := true
	defer func() {
		if cleanupTmp {
			_ = os.Remove(tmpPath)
		}
	}()

	bw := acquireFLACBufWriter(tmp)
	failTmp := func(e error) (int, error) {
		releaseFLACBufWriter(bw)
		_ = tmp.Close()
		return 0, e
	}

	if _, err := bw.WriteString("fLaC"); err != nil {
		return failTmp(err)
	}
	copyBuf := make([]byte, progressiveMuxWriteBufSize)
	for _, b := range blocks {
		if b.typ == flacBlockPicture || b.typ == flacBlockVorbisComment || b.typ == flacBlockPadding {
			continue
		}
		if err := writeFLACBlockHeader(bw, b.typ, false, int(b.payloadLen)); err != nil {
			return failTmp(err)
		}
		if _, err := copyWithContext(ctx, bw, io.NewSectionReader(f, b.payloadOff, b.payloadLen), copyBuf); err != nil {
			return failTmp(err)
		}
	}
	if len(picPayload) > 0 {
		if err := writeFLACBlockHeader(bw, flacBlockPicture, false, len(picPayload)); err != nil {
			return failTmp(err)
		}
		if _, err := bw.Write(picPayload); err != nil {
			return failTmp(err)
		}
	}
	if err := writeFLACBlockHeader(bw, flacBlockVorbisComment, false, len(vcPayload)); err != nil {
		return failTmp(err)
	}
	if _, err := bw.Write(vcPayload); err != nil {
		return failTmp(err)
	}
	if err := writeFLACBlockHeader(bw, flacBlockPadding, true, flacDefaultPaddingBytes); err != nil {
		return failTmp(err)
	}
	if err := writeZeroBytes(bw, flacDefaultPaddingBytes); err != nil {
		return failTmp(err)
	}
	if _, err := copyWithContext(ctx, bw, io.NewSectionReader(f, audioStart, stat.Size()-audioStart), copyBuf); err != nil {
		return failTmp(err)
	}
	if err := bw.Flush(); err != nil {
		return failTmp(err)
	}
	releaseFLACBufWriter(bw)
	if err := tmp.Chmod(stat.Mode().Perm()); err != nil {
		_ = tmp.Close()
		return 0, err
	}
	if err := tmp.Close(); err != nil {
		return 0, err
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}

	fileClosed = true
	if err := f.Close(); err != nil {
		return 0, err
	}
	if err := replaceFile(ctx, tmpPath, path); err != nil {
		return 0, err
	}
	cleanupTmp = false
	return coverSkippedSize, nil
}
