package media

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"

	"amdl/internal/applemusic"
)

// writeMP3Tags prepends an ID3v2.3 tag built from Apple's authoritative track
// metadata and optional cover image to an MP3 file, replacing any existing
// leading ID3v2 header while preserving all MPEG audio frames verbatim.
func writeMP3Tags(ctx context.Context, path string, song applemusic.Song, cover []byte, disabled []string) error {
	var body bytes.Buffer
	addText := func(key, frameID, val string) {
		val = strings.TrimSpace(val)
		if val == "" || slices.Contains(disabled, key) {
			return
		}
		writeID3v23TextFrame(&body, frameID, val)
	}

	addText("TITLE", "TIT2", song.Name)
	addText("ARTIST", "TPE1", song.ArtistName)
	addText("ALBUM", "TALB", song.AlbumName)
	addText("ALBUMARTIST", "TPE2", song.AlbumArtist)
	addText("COMPOSER", "TCOM", song.ComposerName)
	addText("GENRE", "TCON", applemusic.PrimaryGenre(song.GenreNames))
	addText("COPYRIGHT", "TCOP", song.Copyright)
	addText("PUBLISHER", "TPUB", song.RecordLabel)

	if song.TrackNumber > 0 && !slices.Contains(disabled, "TRACKNUMBER") {
		trck := strconv.Itoa(song.TrackNumber)
		if song.TrackCount > 0 && !slices.Contains(disabled, "TRACKTOTAL") {
			trck = fmt.Sprintf("%d/%d", song.TrackNumber, song.TrackCount)
		}
		writeID3v23TextFrame(&body, "TRCK", trck)
	}
	if song.DiscNumber > 0 && !slices.Contains(disabled, "DISCNUMBER") {
		tpos := strconv.Itoa(song.DiscNumber)
		if song.DiscCount > 0 && !slices.Contains(disabled, "DISCTOTAL") {
			tpos = fmt.Sprintf("%d/%d", song.DiscNumber, song.DiscCount)
		}
		writeID3v23TextFrame(&body, "TPOS", tpos)
	}
	if date := strings.TrimSpace(song.ReleaseDate); date != "" && !slices.Contains(disabled, "DATE") {
		if len(date) >= 4 && isASCIIYear(date[:4]) {
			writeID3v23TextFrame(&body, "TYER", date[:4])
		}
	}
	if len(cover) > 0 {
		writeID3v23APICFrame(&body, cover)
	}
	if body.Len() == 0 {
		return nil
	}

	src, err := os.Open(path)
	if err != nil {
		return err
	}
	defer src.Close()
	fi, err := src.Stat()
	if err != nil {
		return err
	}
	fileSize := fi.Size()

	// Skip any existing structurally valid leading ID3v2 tag before copying MPEG
	// audio frames. Reject out-of-bounds ID3 lengths so audio frames can never
	// be silently truncated to zero bytes.
	var hdr [10]byte
	if n, _ := io.ReadFull(src, hdr[:]); n == 10 && hdr[0] == 'I' && hdr[1] == 'D' && hdr[2] == '3' {
		tagEnd, ok := parseID3v2TotalSize(hdr[:])
		if !ok || tagEnd >= fileSize {
			return fmt.Errorf("invalid leading ID3v2 header (size=%d file=%d)", tagEnd, fileSize)
		}
		if _, err := src.Seek(tagEnd, io.SeekStart); err != nil {
			return err
		}
	} else {
		if _, err := src.Seek(0, io.SeekStart); err != nil {
			return err
		}
	}

	tmp, err := os.CreateTemp(filepath.Dir(path), ".mp3tag-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		_ = tmp.Close()
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	var tagHdr [10]byte
	copy(tagHdr[:3], "ID3")
	tagHdr[3] = 3 // ID3v2.3.0
	tagHdr[4] = 0
	tagHdr[5] = 0
	putSynchsafe32(tagHdr[6:10], uint32(body.Len()))
	if _, err := tmp.Write(tagHdr[:]); err != nil {
		return err
	}
	if _, err := tmp.Write(body.Bytes()); err != nil {
		return err
	}
	copied, err := io.Copy(tmp, src)
	if err != nil {
		return err
	}
	if copied == 0 {
		return fmt.Errorf("mp3 contains no audio payload after ID3v2 header")
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	_ = src.Close()
	if err := replaceFile(ctx, tmpPath, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}

// parseID3v2TotalSize validates a 10-byte ID3v2 header (v2.2/2.3/2.4) and
// returns header + tag body + optional v2.4 footer length.
func parseID3v2TotalSize(hdr []byte) (int64, bool) {
	if len(hdr) < 10 || hdr[0] != 'I' || hdr[1] != 'D' || hdr[2] != '3' {
		return 0, false
	}
	if hdr[3] < 2 || hdr[3] > 4 || hdr[4] != 0 {
		return 0, false
	}
	if (hdr[6]|hdr[7]|hdr[8]|hdr[9])&0x80 != 0 {
		return 0, false
	}
	tagSize := int64(hdr[6])<<21 | int64(hdr[7])<<14 | int64(hdr[8])<<7 | int64(hdr[9])
	total := int64(10) + tagSize
	if hdr[3] == 4 && (hdr[5]&0x10) != 0 {
		total += 10
	}
	return total, true
}

// probeMP3File validates that path is a genuine MPEG Audio Layer III file
// (skipping any valid bounded ID3v2 tag and rejecting AAC ADTS 0xFF 0xF1/0xF9),
// returning its sample rate and frame bitrate in bps.
func probeMP3File(path string, fileSize int64) (sampleRate, bitrate int, ok bool) {
	f, err := os.Open(path)
	if err != nil {
		return 0, 0, false
	}
	defer f.Close()
	if fileSize <= 0 {
		if fi, serr := f.Stat(); serr == nil {
			fileSize = fi.Size()
		}
	}
	return probeMP3Reader(f, fileSize)
}

func probeMP3Reader(r io.ReadSeeker, fileSize int64) (sampleRate, bitrate int, ok bool) {
	if fileSize < 4 {
		return 0, 0, false
	}
	var start int64
	var hdr [10]byte
	n, _ := io.ReadFull(r, hdr[:])
	if n >= 3 && hdr[0] == 'I' && hdr[1] == 'D' && hdr[2] == '3' {
		tagEnd, valid := parseID3v2TotalSize(hdr[:n])
		if !valid || tagEnd >= fileSize {
			return 0, 0, false
		}
		start = tagEnd
	}
	if _, err := r.Seek(start, io.SeekStart); err != nil {
		return 0, 0, false
	}
	// Scan up to 16 KiB after any ID3v2 tag for a valid MPEG Layer III frame header.
	var scan [16384]byte
	rn, _ := io.ReadFull(r, scan[:])
	buf := scan[:rn]
	for i := 0; i+4 <= len(buf); i++ {
		if buf[i] != 0xFF || (buf[i+1]&0xE0) != 0xE0 {
			continue
		}
		version := (buf[i+1] >> 3) & 0x03 // 0=MPEG2.5, 2=MPEG2, 3=MPEG1
		layer := (buf[i+1] >> 1) & 0x03   // 1=Layer III
		brIdx := (buf[i+2] >> 4) & 0x0F
		srIdx := (buf[i+2] >> 2) & 0x03
		if version == 0x01 || layer != 0x01 || brIdx == 0 || brIdx == 0x0F || srIdx == 0x03 {
			continue
		}
		sr := mp3SampleRate(version, srIdx)
		br := mp3BitrateKbps(version, brIdx) * 1000
		if sr > 0 && br > 0 {
			return sr, br, true
		}
	}
	return 0, 0, false
}

func mp3SampleRate(version, srIdx byte) int {
	switch version {
	case 3: // MPEG-1
		return [...]int{44100, 48000, 32000}[srIdx]
	case 2: // MPEG-2
		return [...]int{22050, 24000, 16000}[srIdx]
	case 0: // MPEG-2.5
		return [...]int{11025, 12000, 8000}[srIdx]
	default:
		return 0
	}
}

func mp3BitrateKbps(version, brIdx byte) int {
	if version == 3 { // MPEG-1 Layer III
		return [...]int{0, 32, 40, 48, 56, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320}[brIdx]
	}
	// MPEG-2 / 2.5 Layer III
	return [...]int{0, 8, 16, 24, 32, 40, 48, 56, 64, 80, 96, 112, 128, 144, 160}[brIdx]
}

func writeID3v23TextFrame(dst *bytes.Buffer, frameID, val string) {
	u16 := utf16.Encode([]rune(val))
	payloadLen := 1 + 2 + len(u16)*2 // encoding(0x01) + UTF-16LE BOM + UTF-16LE code units
	dst.WriteString(frameID)
	var sizeAndFlags [6]byte
	binary.BigEndian.PutUint32(sizeAndFlags[0:4], uint32(payloadLen))
	dst.Write(sizeAndFlags[:])
	dst.Write([]byte{0x01, 0xFF, 0xFE})
	for _, r := range u16 {
		var b [2]byte
		binary.LittleEndian.PutUint16(b[:], r)
		dst.Write(b[:])
	}
}

func writeID3v23APICFrame(dst *bytes.Buffer, cover []byte) {
	mime := "image/jpeg"
	if len(cover) >= 8 && string(cover[:8]) == "\x89PNG\r\n\x1a\n" {
		mime = "image/png"
	}
	// encoding(0x00 latin-1) + mime + 0x00 + pictureType(0x03 front cover) + empty desc(0x00) + image bytes
	payloadLen := 1 + len(mime) + 1 + 1 + 1 + len(cover)
	dst.WriteString("APIC")
	var sizeAndFlags [6]byte
	binary.BigEndian.PutUint32(sizeAndFlags[0:4], uint32(payloadLen))
	dst.Write(sizeAndFlags[:])
	dst.WriteByte(0x00)
	dst.WriteString(mime)
	dst.WriteByte(0x00)
	dst.WriteByte(0x03) // Cover (front)
	dst.WriteByte(0x00) // empty description
	dst.Write(cover)
}

func putSynchsafe32(dst []byte, v uint32) {
	dst[0] = byte((v >> 21) & 0x7F)
	dst[1] = byte((v >> 14) & 0x7F)
	dst[2] = byte((v >> 7) & 0x7F)
	dst[3] = byte(v & 0x7F)
}

func isASCIIYear(s string) bool {
	if len(s) != 4 {
		return false
	}
	for i := range 4 {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}
