package app

import (
	"sync"
	"sync/atomic"

	"github.com/SyngUp/amcore-hiro-go/player/audio"

	appui "amdl/apps/desktop/internal/ui"
)

func (a *App) canCaptureSystemAudio() bool { return audio.CanCaptureSystemAudio() }

func (a *App) systemAudioIsTabOnly() bool { return audio.SystemAudioIsTabOnly() }

func (a *App) startAudioCapture(source appui.AudioCaptureSource, onChunk func(pcm []int16, level float32), onError func(msg string)) (func(), error) {
	src := audio.CaptureMic
	if source == appui.AudioCaptureSystem {
		src = audio.CaptureSystem
	}

	type pcmChunk struct {
		pcm   []int16
		level float32
	}
	var (
		stopped  atomic.Bool
		stopOnce sync.Once
		doneCh   = make(chan struct{})
		chunks   = make(chan pcmChunk, 64)
	)
	if onChunk != nil {
		go func() {
			for {
				select {
				case <-doneCh:
					return
				case c := <-chunks:
					if stopped.Load() {
						return
					}
					a.post(func() {
						if !stopped.Load() {
							onChunk(c.pcm, c.level)
						}
					})
				}
			}
		}()
	}

	stopCapture, err := audio.StartCapture(audio.CaptureOptions{
		Source:  src,
		AppName: "AMDL",
		OnChunk: func(pcm []int16, level float32) {
			if stopped.Load() || onChunk == nil {
				return
			}
			select {
			case chunks <- pcmChunk{pcm: pcm, level: level}:
			default:
			}
		},
		OnError: func(err error) {
			if stopped.Load() || onError == nil || err == nil {
				return
			}
			msg := err.Error()
			go a.post(func() {
				if !stopped.Load() {
					onError(msg)
				}
			})
		},
	})
	if err != nil {
		stopped.Store(true)
		close(doneCh)
		return nil, err
	}
	return func() {
		stopOnce.Do(func() {
			stopped.Store(true)
			close(doneCh)
			stopCapture()
		})
	}, nil
}
