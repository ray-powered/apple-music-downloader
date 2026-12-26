package media

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/SyngUp/amcore-hiro-go/cdnhttp"
	"github.com/SyngUp/amcore-hiro-go/hls"
	ammp4 "github.com/SyngUp/amcore-hiro-go/mp4"
	"github.com/SyngUp/amcore-hiro-go/subtitles"

	"amdl/internal/logging"
	"amdl/internal/mvstream"
)

// extractMVSubtitles collects subtitle/closed-caption tracks for a downloaded
// HLS music video: first from in-stream clcp/c608 or H.264/HEVC SEI captions
// inside the decrypted video file (zero extra network), then from any external
// #EXT-X-MEDIA TYPE=SUBTITLES WebVTT renditions declared in master.
func (d *Downloader) extractMVSubtitles(
	ctx context.Context,
	master *hls.MasterPlaylist,
	variant hls.VideoVariant,
	videoDecPath string,
) []subtitles.Track {
	var (
		tracks      []subtitles.Track
		mediaOrigin *time.Duration
	)

	if videoDecPath != "" {
		if f, err := os.Open(videoDecPath); err == nil {
			if orig, ok := subtitles.MP4PresentationOrigin(f); ok {
				o := orig
				mediaOrigin = &o
			}
			extracted, exErr := subtitles.ExtractFromMP4(f)
			_ = f.Close()
			if exErr != nil {
				logging.FromContext(ctx, d.logger).Warn("extract MV in-stream captions failed", "error", exErr)
			} else if len(extracted) > 0 {
				tracks = append(tracks, subtitles.AnnotateClosedCaptionTracks(extracted, master, variant.ClosedCaptions)...)
			}
		}
	}

	if master != nil {
		subs := master.SubtitleRenditions(variant.Subtitles)
		if len(subs) == 0 {
			subs = master.SubtitleRenditions("")
		}
		for _, rend := range subs {
			if ctx.Err() != nil {
				break
			}
			cues, err := d.fetchHLSWebVTTTrack(ctx, rend.URI, mediaOrigin)
			if err != nil {
				logging.FromContext(ctx, d.logger).Warn("fetch MV WebVTT subtitle rendition failed", "uri", rend.URI, "error", err)
				continue
			}
			if len(cues) == 0 {
				continue
			}
			tracks = append(tracks, subtitles.Track{
				Language: rend.Language,
				Name:     rend.Name,
				Kind:     subtitles.KindWebVTT,
				Forced:   rend.Forced,
				Cues:     cues,
			})
		}
	}

	return tracks
}

type subtitleRoundTripFunc func(*http.Request) (*http.Response, error)

func (f subtitleRoundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func (d *Downloader) fetchHLSWebVTTTrack(ctx context.Context, playlistURL string, mediaOrigin *time.Duration) (cues []subtitles.Cue, err error) {
	fg := mvstream.HTTPClientFromContext(ctx)
	var (
		rangeMu     sync.Mutex
		rangeHC     *http.Client
		rangeFinish func(cdnhttp.DownloadResult, error)
		rangeBytes  atomic.Int64
	)
	defer func() {
		rangeMu.Lock()
		finish := rangeFinish
		rangeMu.Unlock()
		if finish != nil {
			n := rangeBytes.Load()
			if ctx.Err() != nil {
				finish(cdnhttp.DownloadResult{Written: n, Total: n}, context.Canceled)
			} else {
				finish(cdnhttp.DownloadResult{Written: n, Total: n}, err)
			}
		}
	}()

	segClient := &http.Client{
		Transport: subtitleRoundTripFunc(func(req *http.Request) (*http.Response, error) {
			if req.Method == http.MethodGet && req.Header.Get("Range") == "" {
				body, err := d.fetchMVPlaylistText(req.Context(), req.URL.String())
				if err != nil {
					return nil, err
				}
				return &http.Response{
					StatusCode:    http.StatusOK,
					Status:        "200 OK",
					Header:        make(http.Header),
					Body:          io.NopCloser(strings.NewReader(body)),
					ContentLength: int64(len(body)),
					Request:       req,
				}, nil
			}
			hc := fg
			if hc == nil {
				rangeMu.Lock()
				if rangeHC == nil {
					rangeHC, rangeFinish = d.beginHLSStreamTransfer(req.URL.String())
				}
				hc = rangeHC
				rangeMu.Unlock()
			}
			if hc == nil {
				hc = http.DefaultClient
			}
			bounded := *hc
			if bounded.Timeout <= 0 || bounded.Timeout > playlistRequestTimeout {
				bounded.Timeout = playlistRequestTimeout
			}
			outReq := req.Clone(req.Context())
			outReq.RequestURI = ""
			resp, err := bounded.Do(outReq)
			if err != nil {
				return nil, err
			}
			if resp.ContentLength > 0 {
				rangeBytes.Add(resp.ContentLength)
			}
			return resp, nil
		}),
	}

	return subtitles.FetchHLSWebVTTWithOptions(ctx, playlistURL, subtitles.WebVTTFetchOptions{
		HTTPClient:    segClient,
		FetchPlaylist: d.fetchMVPlaylistText,
		WebVTT:        subtitles.WebVTTOptions{MediaOrigin: mediaOrigin},
	})
}

func toMP4SubtitleInputs(tracks []subtitles.Track) []ammp4.SubtitleTrackInput {
	if len(tracks) == 0 {
		return nil
	}
	out := make([]ammp4.SubtitleTrackInput, 0, len(tracks))
	for _, tr := range tracks {
		if len(tr.Cues) == 0 {
			continue
		}
		cues := make([]ammp4.SubtitleCue, len(tr.Cues))
		for i, c := range tr.Cues {
			cues[i] = ammp4.SubtitleCue{Start: c.Start, End: c.End, Text: c.Text}
		}
		out = append(out, ammp4.SubtitleTrackInput{
			Language: tr.Language,
			Name:     tr.Name,
			Forced:   tr.Forced,
			Cues:     cues,
		})
	}
	return out
}

type sidecarBlob struct {
	path string
	data []byte
}

func mvSubtitleSidecarBlobs(outPath string, tracks []subtitles.Track, formats []string) []sidecarBlob {
	if outPath == "" || len(tracks) == 0 || len(formats) == 0 {
		return nil
	}
	wantSRT := slices.Contains(formats, "srt")
	wantVTT := slices.Contains(formats, "vtt")
	if !wantSRT && !wantVTT {
		return nil
	}
	base := strings.TrimSuffix(outPath, filepath.Ext(outPath))
	usedSuffix := make(map[string]int, len(tracks))
	blobs := make([]sidecarBlob, 0, len(tracks)*2)
	for i, tr := range tracks {
		if len(tr.Cues) == 0 {
			continue
		}
		stem := base
		if i > 0 {
			lang := strings.ToLower(strings.TrimSpace(tr.Language))
			if lang == "" {
				lang = fmt.Sprintf("track%d", i+1)
			}
			usedSuffix[lang]++
			if usedSuffix[lang] > 1 {
				lang = fmt.Sprintf("%s-%d", lang, usedSuffix[lang])
			}
			stem = base + "." + lang
		}
		if wantSRT {
			if body := subtitles.FormatSRT(tr.Cues); body != "" {
				blobs = append(blobs, sidecarBlob{path: stem + ".srt", data: []byte(body)})
			}
		}
		if wantVTT {
			if body := subtitles.FormatWebVTT(tr.Cues); body != "" {
				blobs = append(blobs, sidecarBlob{path: stem + ".vtt", data: []byte(body)})
			}
		}
	}
	return blobs
}

// writeMVSubtitleSidecars stages and atomically installs optional .srt and/or
// .vtt sidecar subtitle files alongside a committed music video file using the
// same 0644 + fsync + rollback-safe staging primitive as lyrics sidecars.
func writeMVSubtitleSidecars(outPath string, tracks []subtitles.Track, formats []string) error {
	blobs := mvSubtitleSidecarBlobs(outPath, tracks, formats)
	if len(blobs) == 0 {
		return nil
	}
	var sidecars stagedSidecars
	defer sidecars.discard()
	for _, b := range blobs {
		install, discard, err := stageFileAtomic(b.path, b.data)
		if err != nil {
			return fmt.Errorf("stage subtitle sidecar %s: %w", filepath.Base(b.path), err)
		}
		sidecars.installs = append(sidecars.installs, install)
		sidecars.discards = append(sidecars.discards, discard)
	}
	if err := sidecars.install(context.Background()); err != nil {
		return fmt.Errorf("install subtitle sidecar: %w", err)
	}
	return nil
}

// extractClassicMVSubtitleSidecars reads any clcp/c608 closed-caption track
// from a committed Classic .m4v file and exports requested sidecar files.
func extractClassicMVSubtitleSidecars(ctx context.Context, outPath string, formats []string, logger *Downloader) {
	if outPath == "" || len(formats) == 0 {
		return
	}
	f, err := os.Open(outPath)
	if err != nil {
		return
	}
	tracks, err := subtitles.ExtractFromMP4(f)
	_ = f.Close()
	if err != nil {
		if logger != nil {
			logging.FromContext(ctx, logger.logger).Warn("extract classic MV captions failed", "error", err)
		}
		return
	}
	if len(tracks) == 0 {
		return
	}
	if err := writeMVSubtitleSidecars(outPath, tracks, formats); err != nil && logger != nil {
		logging.FromContext(ctx, logger.logger).Warn("write classic MV subtitle sidecars failed", "error", err)
	}
}
