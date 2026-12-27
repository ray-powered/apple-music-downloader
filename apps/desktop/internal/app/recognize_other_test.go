//go:build !js

package app

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/SyngUp/amcore-hiro-go/recognize"
)

func TestRecognizeHiResFile(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name     string
		size     int64
		accepted bool
	}{
		{"Hi-Res.FLAC", 158 << 20, true},
		{"track.m4a", 512 << 20, true},
		{"track.wav", (512 << 20) + 1, false},
		{"empty.flac", 0, false},
		{"track.flac.txt", 128 << 20, false},
	} {
		if msg := validateRecognizeFile(tc.name, tc.size); (msg == "") != tc.accepted {
			t.Errorf("%q (%d bytes) accepted=%t, error=%q", tc.name, tc.size, msg == "", msg)
		}
	}
}

func TestRecognizePathDecodesBeyondClipLimit(t *testing.T) {
	t.Parallel()
	// A sparse JUNK chunk places every audio sample past the old byte limit.
	// Reading only the first 64 MiB cannot produce a fingerprint.
	const padding = 65 << 20
	const rate = recognize.TargetSampleRate
	const data = 3 * rate * 2
	const size = 52 + padding + data
	path := filepath.Join(t.TempDir(), "padded.wav")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	header := []byte("RIFF\x00\x00\x00\x00WAVEfmt \x10\x00\x00\x00\x01\x00\x01\x00")
	header = binary.LittleEndian.AppendUint32(header, rate)
	header = binary.LittleEndian.AppendUint32(header, rate*2)
	header = binary.LittleEndian.AppendUint16(header, 2)
	header = binary.LittleEndian.AppendUint16(header, 16)
	header = binary.LittleEndian.AppendUint32(append(header, "JUNK"...), padding)
	binary.LittleEndian.PutUint32(header[4:], size-8)
	if _, err := f.Write(header); err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteAt(binary.LittleEndian.AppendUint32([]byte("data"), data), 44+padding); err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(size); err != nil {
		t.Fatal(err)
	}
	a := &App{headless: newHeadlessLoop(1280, 800, 1)}
	file, msg := a.recognizePath(path)
	if msg != "" || file.Name != filepath.Base(path) || file.Size != size || file.Decode == nil {
		t.Fatalf("selection: %q, size=%d, error=%q", file.Name, file.Size, msg)
	}
	file.Decode(t.Context(), func(pcm []int16, msg string) {
		if msg != "" || len(pcm) != 3*rate {
			t.Errorf("got %d samples, error=%q", len(pcm), msg)
		}
	})
	select {
	case task := <-a.headless.queue:
		task.fn()
	case <-time.After(5 * time.Second):
		t.Fatal("decode did not finish")
	}
}
