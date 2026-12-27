//go:build !js

package app

import (
	"context"
	"os"
	"path/filepath"

	"github.com/SyngUp/amcore-hiro-go/player"
	"github.com/egoist/mygo"

	appui "amdl/apps/desktop/internal/ui"
	"amdl/apps/desktop/locales"
)

// Native decoding streams from disk. Leave room for 24-bit/192 kHz tracks
// while bounding work for formats that index the entire container.
const maxRecognizeFileBytes = 512 << 20

func (a *App) pickRecognizeFile(done appui.RecognizeFileReady) {
	if done == nil {
		return
	}
	title := locales.RecognizePickFile()
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent: a.win,
			Title:  title,
			Filters: []mygo.FileFilter{{
				Name:       "Audio & Video Clips",
				Extensions: []string{"m4a", "mp3", "flac", "wav", "aac", "mp4", "mov"},
				MIMETypes:  []string{"audio/*", "video/mp4"},
			}},
		})
		if err != nil {
			a.post(func() { done(appui.RecognizeFile{}, err.Error()) })
			return
		}
		if len(paths) == 0 {
			return
		}
		a.readRecognizePathSync(paths[0], done)
	}()
}

func (a *App) readRecognizePath(path string, done appui.RecognizeFileReady) {
	if done == nil {
		return
	}
	go a.readRecognizePathSync(path, done)
}

func (a *App) readRecognizePathSync(path string, done appui.RecognizeFileReady) {
	file, msg := a.recognizePath(path)
	a.post(func() { done(file, msg) })
}

func (a *App) recognizePath(path string) (appui.RecognizeFile, string) {
	info, err := os.Stat(path)
	if err != nil {
		return appui.RecognizeFile{}, err.Error()
	}
	if !info.Mode().IsRegular() {
		return appui.RecognizeFile{}, locales.RecognizeInvalidFile()
	}
	name := filepath.Base(path)
	if msg := validateRecognizeFile(name, info.Size()); msg != "" {
		return appui.RecognizeFile{}, msg
	}
	return a.recognizeFile(name, info.Size(), func(ctx context.Context) ([]int16, error) {
		f, err := os.Open(path)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		current, err := f.Stat()
		if err != nil {
			return nil, err
		}
		if !os.SameFile(info, current) || info.Size() != current.Size() {
			return nil, player.ErrStreamChanged
		}
		return player.DecodeFileTo16k(ctx, f, current.Size())
	}), ""
}
