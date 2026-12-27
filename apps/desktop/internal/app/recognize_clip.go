package app

import (
	"context"
	"errors"
	"path/filepath"
	"strings"

	"github.com/SyngUp/amcore-hiro-go/player"

	appui "amdl/apps/desktop/internal/ui"
	"amdl/apps/desktop/locales"
)

func validateRecognizeFile(name string, size int64) string {
	if size > maxRecognizeFileBytes {
		return locales.RecognizeFileTooLarge(maxRecognizeFileBytes >> 20)
	}
	if size <= 0 {
		return locales.RecognizeInvalidFile()
	}
	switch strings.ToLower(filepath.Ext(name)) {
	case ".m4a", ".mp3", ".flac", ".wav", ".ogg", ".opus", ".aac", ".mp4", ".webm", ".mov":
		return ""
	default:
		return locales.RecognizeInvalidFile()
	}
}

// Delay opening the file until the UI accepts this selection and supplies
// its cancellation context. A superseded picker never starts decoding.
func (a *App) recognizeFile(name string, size int64, decode func(context.Context) ([]int16, error)) appui.RecognizeFile {
	return appui.RecognizeFile{Name: name, Size: size, Decode: func(ctx context.Context, done func([]int16, string)) {
		go decodeRecognizeClip(ctx, decode, a.post, done)
	}}
}

// decodeRecognizeClip runs on the decode worker. Check cancellation on
// both sides of the UI queue: some codecs finish after the user leaves.
func decodeRecognizeClip(ctx context.Context, decode func(context.Context) ([]int16, error), post func(func()), done func(pcm []int16, err string)) {
	if ctx.Err() != nil || done == nil {
		return
	}
	pcm, err := decode(ctx)
	if ctx.Err() != nil {
		return
	}
	post(func() {
		if ctx.Err() != nil {
			return
		}
		switch {
		case err == nil:
			done(pcm, "")
		case errors.Is(err, player.ErrUnsupportedClipFormat):
			done(nil, locales.RecognizeInvalidFile())
		case errors.Is(err, player.ErrStreamChanged):
			done(nil, locales.CloudReadFailed())
		default:
			done(nil, err.Error())
		}
	})
}
