//go:build js

package app

import (
	"context"
	"io"
	"os"
	"path/filepath"

	"github.com/SyngUp/amcore-hiro-go/player"
	"github.com/SyngUp/amcore-hiro-go/recognize"

	appui "amdl/apps/desktop/internal/ui"
	"amdl/apps/desktop/locales"
)

// Web Audio requires a complete encoded buffer.
const maxRecognizeFileBytes = recognize.MaxAudioFileBytes

func (a *App) browserRecognizeFile(name string, data []byte) appui.RecognizeFile {
	return a.recognizeFile(name, int64(len(data)), func(ctx context.Context) ([]int16, error) {
		return player.DecodeClipTo16k(ctx, name, data)
	})
}

func (a *App) pickRecognizeFile(done appui.RecognizeFileReady) {
	if done == nil {
		return
	}
	a.pickBinaryFile(
		".m4a,.mp3,.flac,.wav,.ogg,.opus,.aac,.mp4,.webm,.mov,audio/*,video/mp4,video/webm",
		locales.CloudReadFailed(),
		validateRecognizeFile,
		func(name string, data []byte, msg string) {
			if msg != "" {
				done(appui.RecognizeFile{}, msg)
				return
			}
			done(a.browserRecognizeFile(name, data), "")
		},
	)
}

func (a *App) readRecognizePath(path string, done appui.RecognizeFileReady) {
	if done == nil {
		return
	}
	go func() {
		fail := func(msg string) { a.post(func() { done(appui.RecognizeFile{}, msg) }) }
		f, err := os.Open(path)
		if err != nil {
			fail(locales.CloudReadFailed())
			return
		}
		defer f.Close()
		info, err := f.Stat()
		if err != nil {
			fail(locales.CloudReadFailed())
			return
		}
		name := filepath.Base(path)
		if msg := validateRecognizeFile(name, info.Size()); msg != "" {
			fail(msg)
			return
		}
		raw, err := io.ReadAll(io.LimitReader(f, maxRecognizeFileBytes+1))
		if err != nil {
			fail(locales.CloudReadFailed())
			return
		}
		if msg := validateRecognizeFile(name, int64(len(raw))); msg != "" {
			fail(msg)
			return
		}
		a.post(func() { done(a.browserRecognizeFile(name, raw), "") })
	}()
}
