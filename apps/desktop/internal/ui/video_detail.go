package ui

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/SyngUp/amcore-hiro-go/ampapi"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/region"
	"amdl/apps/desktop/internal/store"
	playerui "amdl/apps/desktop/internal/ui/player"
	"amdl/apps/desktop/internal/ui/textmorph"
	"amdl/apps/desktop/internal/ui/uikit"
	"amdl/apps/desktop/locales"
	"amdl/internal/domain"
	"amdl/internal/format"
)

// isStandaloneVideoPage reports whether ScreenAlbum is currently holding a
// standalone music-video download job (not an album or playlist collection).
func (a *App) isStandaloneVideoPage() bool {
	if a.Store == nil {
		return false
	}
	return a.Store.Search.Album.ID == "" && a.Store.Detail().IsMusicVideo()
}

// isStandaloneVideoScreen reactively reports whether the active (or
// currently transitioning) album layer is the full-bleed standalone
// music-video detail view.
func (a *App) isStandaloneVideoScreen() bool {
	_ = a.sig.screen.Get()
	_ = a.sig.fly.Get()
	_ = a.sig.revJobStatus.Get()
	_ = a.sig.revAlbum.Get()
	return (a.sig.screen.Get() == ScreenAlbum || a.fly.moving) && a.isStandaloneVideoPage()
}

func (a *App) canPlayStandaloneVideo(j *store.Job) bool {
	if a.Player == nil || !a.Player.CanPlayVideo() || !j.IsMusicVideo() {
		return false
	}
	vidID := j.ResourceID
	if vidID == "" {
		if it := playerui.VideoItem(j); it != nil {
			vidID = it.AdamID
		}
	}
	return ampapi.IsCatalogID(vidID)
}

func videoQualityIsHighTier(label string) bool {
	up := strings.ToUpper(strings.TrimSpace(label))
	return strings.Contains(up, "4K") ||
		strings.Contains(up, "2160") ||
		strings.Contains(up, "DV") ||
		strings.Contains(up, "DOLBY VISION") ||
		strings.Contains(up, "HDR") ||
		strings.Contains(up, "HLG")
}

// videoTheaterTopScrim returns a smooth multi-stop vertical gradient darkening
// the top edge of the full-bleed theater poster behind the floating title bar.
func videoTheaterTopScrim(dark bool) ui.LinearGradient {
	maxAlpha := float32(0.36)
	if dark {
		maxAlpha = 0.50
	}
	base := s.RGB(12, 13, 18)
	stops := make([]ui.GradientStop, 0, 9)
	for i := 0; i <= 8; i++ {
		t := float32(i) / 8
		// Ease out quickly toward transparent so only the titlebar band is shaded.
		inv := 1 - t
		k := inv * inv * (3 - 2*inv)
		stops = append(stops, ui.GradientStop{At: t, Color: base.Alpha(maxAlpha * k)})
	}
	return ui.LinearGradient{Angle: 180, Stops: stops}
}

// videoTheaterBottomVignette returns a smooth multi-stop gradient feathering
// the lower portion of the full-bleed theater poster directly into ground on
// solid themes, or providing a crisp dark legibility scrim on wallpaper themes
// where the translucent glass dossier begins cleanly beneath the theater.
func videoTheaterBottomVignette(ground s.Color, hasWallpaper bool) ui.LinearGradient {
	base := ground
	targetAlpha := float32(1)
	if hasWallpaper {
		base = s.RGB(10, 12, 18)
		targetAlpha = 0.72
	}
	stops := make([]ui.GradientStop, 0, 13)
	for i := 0; i <= 12; i++ {
		t := float32(i) / 12
		// Keep upper edge transparent, accelerate smoothly across the title
		// zone so solid themes transition into ground with zero seam and
		// wallpaper themes keep bright poster skies comfortably legible.
		var k float32
		if t >= 0.84 {
			k = 1
		} else {
			u := t / 0.84
			// Smooth S-curve biased slightly toward the bottom.
			k = u * u * (3 - 2*u)
			k = k * (0.25 + 0.75*u)
		}
		stops = append(stops, ui.GradientStop{At: t, Color: base.Alpha(targetAlpha * k)})
	}
	return ui.LinearGradient{Angle: 180, Stops: stops}
}

// videoTheaterTopBtn styles a titlebar management button floating over the
// full-bleed MV cinema scrim (always legible over bright skies in both themes).
func videoTheaterTopBtn(text string, ic *ui.SVG, off bool, rooms ...string) ui.Element {
	fg := s.RGB(244, 245, 250)
	b := ui.ButtonBase().Disabled(off).Style(
		s.Height(30), s.Padding(0, 11, 0, 11), s.Gap(6),
		s.Radius(radiusControl), s.Align(s.Center), s.Justify(s.Center),
		uikit.StPointerCursor,
		s.Background(s.RGBA(14, 16, 24, 0.46)),
		s.BorderWidth(1), s.BorderColor(s.RGBA(255, 255, 255, 0.20)),
		s.Hover(s.Background(s.RGBA(14, 16, 24, 0.70))),
		s.Pressed(s.Scale(0.97)),
	)
	if text == "" && ic != nil {
		b.Style(s.Width(30), s.Padding(0))
	}
	b.Children(func() {
		if ic != nil {
			ui.Icon(ic).Style(s.FontSize(14), s.TextColor(fg))
		}
		if text != "" {
			if len(rooms) > 0 {
				var maxW float32
				st := s.Of(s.FontSize(12.5), s.FontWeight(500), s.SingleLine(true))
				for _, r := range append([]string{text}, rooms...) {
					if w := ui.ShapeText(r, st, 0).Width; w > maxW {
						maxW = w
					}
				}
				ui.Text(text).Style(st, s.TextColor(fg), s.MinWidth(maxW), s.TextAlign(s.Center))
			} else {
				ui.Text(text).Style(s.FontSize(12.5), s.FontWeight(500), s.TextColor(fg), s.SingleLine(true))
			}
		}
	})
	return b
}

func (a *App) videoDetailPadX() float32 {
	if a.pageWidth() < 800 {
		return 24
	}
	return heroPad
}

// videoDetailScreen renders the standalone Music Video queue detail screen:
// C2 + P3 — full-bleed widescreen cinema theater feathering into the page ground,
// full-width title block, borderless open specification figures paired with a
// right-anchored primary Play capsule, unified file strip, 5-stage mastering
// pipeline during download, and a collapsible compact activity log.
func (a *App) videoDetailScreen() {
	c := ui.Current()
	st := a.scrollState("album")

	readJob := func() *store.Job {
		_ = a.sig.revJobStatus.Get()
		j := a.Store.Detail()
		if !j.IsMusicVideo() {
			return nil
		}
		_ = a.jobRev(j.ID)
		return j
	}

	padX := a.videoDetailPadX
	theaterHeight := func() float32 {
		w := a.pageWidth()
		if w <= 0 {
			w = 960
		}
		return min(max(w*0.41, 256), 388)
	}

	// Track local copy-path transient feedback and collapsible log toggle per job.
	copiedPath := ui.NewSignal(false)
	var cancelCopy func()
	ui.OnCleanup(func() {
		if cancelCopy != nil {
			cancelCopy()
		}
	})
	triggerCopyPath := func(path string) {
		if path == "" {
			return
		}
		a.Act.CopyText(path)
		copiedPath.Set(true)
		if cancelCopy != nil {
			cancelCopy()
		}
		cancelCopy = c.After(1500*time.Millisecond, func() {
			cancelCopy = nil
			copiedPath.Set(false)
		})
	}

	scrollHost := ui.Box().Key("video-detail-host").Style(
		s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0),
		s.Background(func() s.Color {
			_ = a.sig.revThemes.Get()
			_ = a.sig.revThemeDraft.Get()
			if a.hasWallpaper(c) {
				return s.Transparent
			}
			return adaptiveInk.Ground
		}),
	)
	a.flyStandalonePage(scrollHost)
	hostSize := scrollHost.Size()
	scrollHost.Children(func() {
		sc := ui.ScrollView().Key("video-detail-scroll").TrackScroll(st).Style(
			s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0),
		)
		a.bindScrollbar(sc)
		a.watchScroll("album", st)
		sc.Children(func() {
			ui.Column().Style(
				s.Width(s.Fill),
				s.MinHeight(func() s.Length {
					if h := hostSize.Get().Height; h > 0 {
						return s.Px(h)
					}
					if h := a.sig.mainSize.Get().Height; h > 0 {
						return s.Px(h)
					}
					return s.Auto
				}),
			).Children(func() {
				// 1. Full-bleed Widescreen Cinema Theater
				a.videoTheaterHero(readJob, theaterHeight, padX)

				// 2. Dossier Body (C2 open specs + P3 Play / 5-stage pipeline / failed strip + file row + compact log).
				// Grows to fill the viewport height so wallpaper themes render a single
				// continuous frosted glass surface all the way to the bottom edge.
				dossier := ui.Column().Key("video-dossier").Style(
					s.Width(s.Fill),
					s.Grow(1),
					s.PaddingTop(14),
					s.PaddingBottom(28),
					s.PaddingStart(padX),
					s.PaddingEnd(padX),
					s.Gap(18),
					s.BorderWidth(1, 0, 0, 0),
					s.BorderColor(func() s.Color {
						_ = a.sig.revThemes.Get()
						_ = a.sig.revThemeDraft.Get()
						if a.hasWallpaper(c) {
							return adaptiveInk.Line
						}
						return s.Transparent
					}),
					s.Background(func() s.Color {
						_ = a.sig.revThemes.Get()
						_ = a.sig.revThemeDraft.Get()
						if a.hasWallpaper(c) {
							return detailGround()
						}
						return s.Transparent
					}),
				)
				a.glassSurface(dossier)
				dossier.Children(func() {
					a.videoDossierBody(readJob, copiedPath, triggerCopyPath)
					a.videoActivityLog(readJob)
				})
			})
		})
		a.fadeEdgesSolid("album", sc, st, func() s.Color { return adaptiveInk.Ground }, func() float32 { return 1 })
	})
}

func (a *App) videoTheaterHero(readJob func() *store.Job, theaterHeight, padX func() float32) {
	c := ui.Current()
	jobLine := a.jobByline(func() *store.Job { return a.Store.Detail() })

	// Retain decoded widescreen artwork cleanly across URL/width updates.
	type artReq struct {
		url string
		px  int
	}
	var heldSig *ui.Signal[*ui.Signal[ui.ImageSource]]
	var holdRel func()
	readReq := func() artReq {
		j := readJob()
		if j == nil || j.ArtworkURL == "" {
			return artReq{}
		}
		w := a.pageWidth()
		if w < 640 {
			w = 640
		}
		px := max(1280, int(w*2))
		_, bucket := artKey(j.ArtworkURL, px)
		return artReq{url: j.ArtworkURL, px: bucket}
	}
	initReq := ui.Untrack(readReq)
	var initSig *ui.Signal[ui.ImageSource]
	if initReq.url != "" {
		initSig, holdRel = a.holdArt(initReq.url, initReq.px)
	}
	heldSig = ui.NewSignal(initSig)
	ui.OnCleanup(func() {
		if holdRel != nil {
			holdRel()
			holdRel = nil
		}
	})
	ui.Watch(readReq, func(next, prev artReq) {
		if next == prev {
			return
		}
		var newSig *ui.Signal[ui.ImageSource]
		var newRel func()
		if next.url != "" {
			newSig, newRel = a.holdArt(next.url, next.px)
		}
		if holdRel != nil {
			holdRel()
		}
		holdRel = newRel
		heldSig.Set(newSig)
	})

	resolvedImg := func() ui.ImageSource {
		if sig := heldSig.Get(); sig != nil {
			if img := sig.Get(); img != nil {
				return img
			}
		}
		if j := readJob(); j != nil && j.ArtworkURL != "" {
			return a.Art.Preview(j.ArtworkURL)
		}
		return nil
	}

	theater := ui.Box().Key("video-theater").Label(locales.AlbumArtworkLabel()).Style(
		s.Width(s.Fill),
		s.Height(func() s.Length { return s.Px(theaterHeight()) }),
		s.Overflow(s.Clip),
		s.Background(func() s.Color {
			j := readJob()
			if j != nil {
				if pal := jobPalette(j, false); pal.OK && pal.Bg.A > 0 {
					return pal.Bg
				}
			}
			return adaptiveInk.Raise
		}),
	)

	theater.Children(func() {
		// Full-bleed 16:9 poster artwork
		ui.Show(func() bool { return resolvedImg() != nil }, func() {
			ui.Image(resolvedImg).Fit(ui.Cover).Style(
				s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0),
			)
		})

		// Top scrim behind floating titlebar (< Queue + secondary utilities)
		ui.Box().Key("video-top-scrim").Style(
			s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Height(96),
			s.Dynamic(func() s.Attr {
				_ = a.sig.revThemes.Get()
				_ = a.sig.revThemeDraft.Get()
				return ui.GradientFill(videoTheaterTopScrim(a.isDark(c)))
			}),
		).PassThrough(true)

		// Bottom vignette smoothly feathering poster into ground
		ui.Box().Key("video-bottom-vignette").Style(
			s.Position(s.Absolute), s.Left(0), s.Right(0), s.Bottom(0),
			s.Height(func() s.Length { return s.Px(theaterHeight() * 0.66) }),
			s.Dynamic(func() s.Attr {
				_ = a.sig.revThemes.Get()
				_ = a.sig.revThemeDraft.Get()
				rk := a.rawTokens(c)
				return ui.GradientFill(videoTheaterBottomVignette(rk.Ground, rk.HasWallpaper))
			}),
		).PassThrough(true)

		// Full-width Hero Title Block (never squeezed by right-side actions)
		ui.Column().Key("video-hero-title").Style(
			s.Position(s.Absolute),
			s.Left(func() s.Length { return s.Px(padX()) }),
			s.Right(func() s.Length { return s.Px(padX()) }),
			s.Bottom(12),
			s.Gap(5),
			s.MinWidth(0),
		).Children(func() {
			kickerMemo := ui.NewMemo(func() string {
				j := readJob()
				if j == nil {
					return ""
				}
				_, year := releaseDateForms(j.ReleaseDate)
				return videoFacts(locales.LinkMusicVideo(), year, a.videoDuration(a.videoRecord(j), j))
			})
			ui.Text(kickerMemo.Get).Style(
				s.FontSize(12), s.FontWeight(600),
				s.TextColor(func() s.Color {
					_ = a.sig.revThemes.Get()
					_ = a.sig.revThemeDraft.Get()
					if a.isDark(c) || a.hasWallpaper(c) {
						return s.RGBA(238, 240, 247, 0.84)
					}
					return adaptiveInk.Muted
				}),
				s.SingleLine(true), s.Ellipsis("…"),
			)

			type titleSpec struct {
				raw     string
				wrapped string
				size    float32
			}
			titleMemo := ui.NewMemo(func() titleSpec {
				j := readJob()
				if j == nil {
					return titleSpec{}
				}
				w := max(float32(320), a.pageWidth()-2*padX())
				sz := float32(28)
				if a.pageWidth() < 860 {
					sz = 22
				}
				wrapped := textmorph.TitleBreakWith(c, j.Name(), sz, w)
				return titleSpec{raw: j.Name(), wrapped: wrapped, size: sz}
			})
			ui.DynamicOn(titleMemo.Get, func(ts titleSpec) {
				if ts.raw == "" {
					return
				}
				uikit.Display(ts.wrapped, ts.size).Style(
					s.TextColor(func() s.Color {
						_ = a.sig.revThemes.Get()
						_ = a.sig.revThemeDraft.Get()
						if a.hasWallpaper(c) {
							return s.RGB(246, 247, 250)
						}
						return adaptiveInk.Fg
					}),
					s.MaxLines(2), s.Ellipsis("…"),
				)
			})

			ui.DynamicOn(func() string {
				j := readJob()
				if j == nil {
					return ""
				}
				return j.By()
			}, func(name string) {
				if name == "" {
					return
				}
				a.artistText(jobLine, func() s.Color {
					_ = a.sig.revThemes.Get()
					_ = a.sig.revThemeDraft.Get()
					if a.hasWallpaper(c) {
						return s.RGBA(236, 238, 246, 0.80)
					}
					return adaptiveInk.Muted
				}).Style(
					s.FontSize(15), s.FontWeight(500),
				)
			})
		})
	})
}

func (a *App) videoPlayPill(readJob func() *store.Job) {
	ui.Show(func() bool {
		return a.canPlayStandaloneVideo(readJob())
	}, func() {
		b := ui.ButtonBase().Key("video-play-primary").Label(locales.PlayerPlay()).Style(
			s.Height(36), s.Padding(0, 18, 0, 18), s.Gap(7),
			s.Radius(radiusFull), s.Align(s.Center), s.Justify(s.Center),
			s.Cursor(s.CursorPointer), s.NoShrink(true),
			s.Background(adaptiveInk.Pill),
			s.Hover(s.Opacity(0.90)),
			s.Pressed(s.Scale(0.97)),
		).OnClick(func() {
			if j := a.Store.Detail(); j.IsMusicVideo() {
				a.playVideoJob(j)
			}
		})
		b.Children(func() {
			ui.Icon(icPlayerPlay).Style(s.FontSize(13), s.TextColor(adaptiveInk.PillInk))
			ui.Text(locales.PlayerPlay()).Style(
				s.FontSize(13), s.FontWeight(650), s.TextColor(adaptiveInk.PillInk), s.SingleLine(true),
			)
		})
	})
}

type videoDossierKey struct {
	id           string
	status       domain.JobStatus
	previewOnly  bool
	releaseDate  string
	genre        string
	durationMS   int
	starting     bool
	quality      string
	codec        string
	fileSize     int64
	elapsedSec   int64
	sf           string
	path         string
	saved        bool
	missing      bool
	reason       string
	revealDir    string
	accountIssue store.AccountIssueKind
	accountName  string
	playable     bool
}

func (a *App) videoDossierBody(readJob func() *store.Job, copiedPath *ui.Signal[bool], triggerCopyPath func(string)) {
	c := ui.Current()
	keyMemo := ui.NewMemo(func() videoDossierKey {
		_ = a.sig.revRecords.Get()
		_ = a.sig.revServer.Get()
		_ = a.sig.revSearch.Get()
		j := readJob()
		if j == nil {
			return videoDossierKey{}
		}
		k := videoDossierKey{
			id:          j.ID,
			status:      j.Status,
			previewOnly: j.PreviewOnly,
			releaseDate: j.ReleaseDate,
			genre:       j.Genre,
			sf:          j.Storefront,
			reason:      j.Error,
			playable:    a.canPlayStandaloneVideo(j),
		}
		if j.PreviewOnly {
			if it := playerui.VideoItem(j); it != nil {
				k.durationMS = it.DurationMS
			}
			_, k.starting = a.Store.Search.Starting[store.HitKey(a.videoJobHit(j))]
			return k
		}
		r := a.videoRecord(j)
		if r != nil {
			k.sf = cmp.Or(k.sf, r.Storefront)
		}
		if j.StartedAt != nil && j.FinishedAt != nil {
			if d := j.FinishedAt.Sub(*j.StartedAt); d > 0 {
				k.elapsedSec = int64(d / time.Second)
			}
		}
		if j.Status == domain.JobFailed {
			k.accountIssue, k.accountName = store.ClassifyJobAccountIssue(j)
		}
		if it := playerui.VideoItem(j); it != nil {
			k.reason = cmp.Or(it.Error, k.reason)
			if it.Finished() && (r == nil || r.TracksMissing == 0) {
				k.saved = true
				if a.BrowserFiles == nil {
					k.path = it.OutputPath
				}
			}
		}
		if j.Status == domain.JobCompleted {
			if r != nil && r.TracksMissing > 0 {
				k.missing = true
				k.reason = locales.RecordStatusMissing()
			} else {
				f := videoFile(r, j)
				k.quality = f.QualityLabel
				k.codec = f.Codec
				k.fileSize = f.FileSize
			}
			k.revealDir = a.revealDir(j)
		}
		return k
	})

	ui.DynamicOn(keyMemo.Get, func(k videoDossierKey) {
		if k.id == "" {
			return
		}
		if k.previewOnly {
			a.videoPreviewDossier(k, readJob)
			return
		}
		switch k.status {
		case domain.JobQueued, domain.JobRunning:
			a.videoRunningDossier(readJob)
		case domain.JobFailed, domain.JobCancelled:
			a.videoFailedDossier(k, readJob)
		case domain.JobCompleted:
			a.videoCompletedDossier(c, k, readJob, copiedPath, triggerCopyPath)
		}
	})
}

func (a *App) videoPreviewDossier(k videoDossierKey, readJob func() *store.Job) {
	// Keep the exact 44px-min-height rail as Completed/Running/Failed so
	// clicking Download transitions in-place to the 5-stage pipeline with
	// zero Play-pill vertical shift.
	ui.Row().Key("video-preview-row").Style(
		s.Width(s.Fill), s.MinHeight(44), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(20),
	).Children(func() {
		ui.Row().Style(s.Grow(1), s.Shrink(1), s.MinWidth(0), s.Wrap(true), s.Gap(28)).Children(func() {
			addFig := func(name, val string) {
				if val == "" {
					return
				}
				ui.Column().Style(s.Gap(3)).Children(func() {
					uikit.Label(name)
					uikit.MetaText(val, 16).Style(s.FontWeight(600), s.TextColor(adaptiveInk.Fg), s.SingleLine(true))
				})
			}
			fullDate, year := releaseDateForms(k.releaseDate)
			if rel := cmp.Or(fullDate, year); rel != "" {
				addFig(locales.AlbumFigureReleased(), rel)
			}
			if k.genre != "" {
				addFig(locales.AlbumFigureGenre(), k.genre)
			}
			if k.durationMS > 0 {
				addFig(locales.AlbumFigureLength(), a.songLength(k.durationMS))
			}
			if k.sf != "" {
				addFig(locales.AlbumFigureRegion(), region.Name(k.sf))
			}
		})
		ui.Row().Style(s.Align(s.Center), s.Gap(10), s.NoShrink(true)).Children(func() {
			a.videoPlayPill(readJob)
			lbl := locales.ActionDownload()
			if k.starting {
				lbl = locales.LinkStarting()
			}
			dl := ui.ButtonBase().Key("video-download-primary").Label(lbl).Disabled(k.starting).Style(
				s.Height(36), s.Padding(0, 18, 0, 18), s.Gap(7),
				s.Radius(radiusFull), s.Align(s.Center), s.Justify(s.Center),
				s.Cursor(s.CursorPointer), s.NoShrink(true),
				s.Background(adaptiveInk.Accent),
				s.Hover(s.Opacity(0.90)),
				s.Pressed(s.Scale(0.97)),
			).OnClick(func() {
				if j := a.Store.Detail(); j != nil && j.PreviewOnly {
					hit := a.videoJobHit(j)
					if _, busy := a.Store.Search.Starting[store.HitKey(hit)]; !busy {
						a.download(hit)
					}
				}
			})
			dl.Children(func() {
				if !k.starting {
					ui.Icon(icDown).Style(s.FontSize(14), s.TextColor(adaptiveInk.AccentInk))
				}
				ui.Text(lbl).Style(
					s.FontSize(13), s.FontWeight(650), s.TextColor(adaptiveInk.AccentInk), s.SingleLine(true),
				)
			})
		})
	})
}

func (a *App) videoCompletedDossier(c *ui.Context, k videoDossierKey, readJob func() *store.Job, copiedPath *ui.Signal[bool], triggerCopyPath func(string)) {
	// C2 + P3 Row: Open borderless figures on the left, right-anchored Play capsule on the right.
	// MinHeight(44) locks the Play pill's vertical center identically across Completed, Running, and Failed states.
	ui.Row().Key("video-specs-play-row").Style(
		s.Width(s.Fill), s.MinHeight(44), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(20),
	).Children(func() {
		ui.Row().Style(s.Grow(1), s.Shrink(1), s.MinWidth(0), s.Wrap(true), s.Align(s.Start), s.Gap(28)).Children(func() {
			const figSize, unitSize, figLineH = 16, 12, 22
			rowH := figureRowHeight(c, figSize, unitSize, figLineH)
			addFig := func(name, val, unit string, gold bool) {
				if val == "" {
					return
				}
				ui.Column().Style(s.Gap(3)).Children(func() {
					uikit.Label(name)
					ui.Row().Style(s.Align(s.Baseline), s.MinHeight(rowH), s.Gap(3)).Children(func() {
						valCol := func() s.Color {
							if gold {
								if a.isDark(c) {
									return s.Hex("#e8be6b")
								}
								return s.Hex("#9a6209")
							}
							return adaptiveInk.Fg
						}
						uikit.MetaText(val, figSize).Style(s.FixedLineHeight(figLineH), s.FontWeight(600), s.TextColor(valCol), s.SingleLine(true))
						if unit != "" {
							uikit.MetaText(unit, unitSize).Style(s.FixedLineHeight(figLineH), s.TextColor(adaptiveInk.Muted), s.SingleLine(true))
						}
					})
				})
			}

			if k.quality != "" {
				addFig(locales.VideoQuality(), k.quality, "", videoQualityIsHighTier(k.quality))
			}
			if codecTxt := a.qualityText(k.codec, 0, 0, 0); codecTxt != "" {
				addFig(locales.VideoCodec(), codecTxt, "", false)
			}
			if k.fileSize > 0 {
				num, unit, _ := strings.Cut(format.Bytes(k.fileSize), " ")
				addFig(locales.AlbumFigureSize(), num, unit, false)
			}
			if k.elapsedSec > 0 {
				addFig(locales.AlbumFigureTotalTime(), format.Duration(time.Duration(k.elapsedSec)*time.Second), "", false)
			}
			if k.sf != "" {
				addFig(locales.AlbumFigureRegion(), region.Name(k.sf), "", false)
			}
		})
		a.videoPlayPill(readJob)
	})

	// Missing-file warning or unified saved-file row
	if k.missing {
		uikit.InlineBanner("video-missing-row", bannerWarn,
			s.Padding(12, 14), s.Gap(12),
			s.BorderWidth(1), s.BorderColor(adaptiveInk.Warn.Alpha(0.28)),
			a.revealMotion(),
		).Children(func() {
			ui.Icon(icWarn).Style(s.FontSize(14), s.TextColor(adaptiveInk.Warn), s.NoShrink(true))
			ui.Text(k.reason).Style(
				s.FontSize(12.5), s.FontWeight(500), s.TextColor(adaptiveInk.Warn),
				s.Grow(1), s.Shrink(1), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"),
			)
		})
		return
	}

	if !k.saved && k.path == "" {
		return
	}

	ui.Row().Key("video-file-row").Style(
		s.Width(s.Fill), s.Padding(14, 0), s.Gap(14), s.Align(s.Center),
		s.BorderWidth(1, 0, 1, 0), s.BorderColor(adaptiveInk.Line),
	).Children(func() {
		ui.Column().Style(s.Grow(1), s.Shrink(1), s.MinWidth(0), s.Gap(3)).Children(func() {
			dir, base := splitDisplayPath(k.path)
			ui.Row().Style(s.Align(s.Center), s.Gap(7), s.MinWidth(0)).Children(func() {
				if k.saved {
					ui.Box().Style(s.Width(6), s.Height(6), s.Radius(3), s.Background(adaptiveInk.OK), s.NoShrink(true))
					uikit.MetaText(locales.TrackStateSaved(), 11.5).Style(s.FontWeight(600), s.TextColor(adaptiveInk.OK), s.NoShrink(true))
				}
				if k.path != "" {
					ui.Text(base).Tooltip(k.path).Style(
						s.FontSize(13), s.FontWeight(600), s.TextColor(adaptiveInk.Fg),
						s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.Shrink(1), s.MinWidth(0),
					)
				}
			})
			if k.path != "" {
				if dir == "." || dir == "" {
					dir = k.path
				}
				uikit.Mono(dir, 11.5).Tooltip(k.path).Style(
					s.TextColor(adaptiveInk.Faint), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0),
				)
			}
		})
		if k.revealDir != "" || k.path != "" {
			ui.Row().Style(s.Gap(8), s.Align(s.Center), s.NoShrink(true)).Children(func() {
				if k.revealDir != "" {
					button(buttonPlain, revealLabel(), icFolder).OnClick(func() {
						if cur := a.Store.Detail(); cur != nil {
							if d := a.revealDir(cur); d != "" {
								a.Act.Reveal(d)
							}
						}
					})
				}
				if k.path != "" {
					p := k.path
					ui.DynamicOn(copiedPath.Get, func(copied bool) {
						txt, ic := locales.ActionCopyPath(), icCopy
						if copied {
							txt, ic = locales.ActionCopied(), icCheck
						}
						btn := uikit.ButtonRooms(buttonPlain, txt, ic, false, locales.ActionCopyPath(), locales.ActionCopied()).Label(txt).OnClick(func() {
							triggerCopyPath(p)
						})
						if copied {
							btn.Style(s.BorderColor(adaptiveInk.OK.Alpha(0.45)))
						}
					})
				}
			})
		}
	})
}

type videoStageSnap struct {
	stageText string
	pctText   string
	metrics   string
	warn      bool
	// Per-stage completion [0..1] for Resolve, Download, Decrypt, Package, Save.
	fills [5]float32
	// Index of active stage (0..4), or -1 if queued.
	active int
}

func computeVideoStageSnap(j *store.Job, now time.Time) videoStageSnap {
	if j == nil {
		return videoStageSnap{active: -1}
	}
	snap := videoStageSnap{
		stageText: videoStage(j),
		active:    -1,
	}
	wait := jobWaitSummary(j, now)
	if wait != "" {
		snap.warn = true
		snap.metrics = wait
	} else {
		var parts []string
		if b := j.Transferred(); b > 0 {
			parts = append(parts, format.Bytes(b))
		}
		if sp := j.ShownSpeed(now); sp > 0 {
			parts = append(parts, format.Rate(sp))
		}
		if rem := locales.FormatRemaining(j.RemainingAt(now)); rem != "" {
			parts = append(parts, locales.PanelTimeLeft(rem))
		}
		snap.metrics = strings.Join(parts, " · ")
	}

	if j.Status == domain.JobQueued {
		return snap
	}
	it := playerui.VideoItem(j)
	if it == nil {
		snap.active = 0
		snap.fills[0] = 0.35
		return snap
	}
	p := it.Progress
	// Stage 0: Resolve
	if p.Resolved || it.Status != domain.ItemQueued && it.Status != domain.ItemResolving {
		snap.fills[0] = 1
	} else {
		snap.active = 0
		snap.fills[0] = 0.4
		return snap
	}
	// Stage 1: Download
	switch it.Status {
	case domain.ItemWaitingDownload, domain.ItemDownloading:
		snap.active = 1
		dl := float32(min(max(p.Download, 0), 1))
		if dl <= 0 {
			dl = 0.08
		}
		snap.fills[1] = dl
		if p.Download > 0 {
			snap.pctText = fmt.Sprintf("%d%%", int(math.Round(p.Download*100)))
		}
		return snap
	}
	snap.fills[1] = 1

	// Stage 2: Decrypt
	switch it.Status {
	case domain.ItemWaitingDecrypt, domain.ItemDecrypting:
		snap.active = 2
		dec := float32(min(max(p.Decrypt, 0), 1))
		if dec <= 0 {
			dec = 0.08
		}
		snap.fills[2] = dec
		if p.Decrypt > 0 {
			snap.pctText = fmt.Sprintf("%d%%", int(math.Round(p.Decrypt*100)))
		}
		return snap
	}
	snap.fills[2] = 1

	// Stage 3: Package (Remux + Tag)
	switch it.Status {
	case domain.ItemRemuxing:
		snap.active = 3
		snap.fills[3] = 0.45
		return snap
	case domain.ItemTagging:
		snap.active = 3
		snap.fills[3] = 0.80
		return snap
	}
	if p.Remuxed || p.Tagged || it.Status == domain.ItemSaving || it.Finished() {
		snap.fills[3] = 1
	}

	// Stage 4: Save
	if it.Status == domain.ItemSaving {
		snap.active = 4
		snap.fills[4] = 0.65
		return snap
	}
	if p.Saved || it.Finished() {
		snap.fills[4] = 1
	}
	return snap
}

func (a *App) videoRunningDossier(readJob func() *store.Job) {
	c := ui.Current()
	snapMemo := ui.NewMemo(func() videoStageSnap {
		_ = a.sig.etaTick.Get()
		return computeVideoStageSnap(readJob(), c.Now())
	})

	// Header row: active stage + transfer telemetry on left, online preview Play pill on right.
	// MinHeight(44) matches Completed and Failed states for 0px Play-pill vertical stability.
	ui.Row().Key("video-running-head").Style(
		s.Width(s.Fill), s.MinHeight(44), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(16),
	).Children(func() {
		ui.Column().Style(s.Grow(1), s.Shrink(1), s.MinWidth(0), s.Gap(4)).Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
				ui.Box().Style(
					s.Width(7), s.Height(7), s.Radius(3.5), s.NoShrink(true),
					s.Background(func() s.Color {
						if snapMemo.Get().warn {
							return adaptiveInk.Warn
						}
						return adaptiveInk.Accent
					}),
				)
				ui.Text(func() string {
					sn := snapMemo.Get()
					if sn.pctText != "" {
						return sn.stageText + " · " + sn.pctText
					}
					return sn.stageText
				}).Style(s.FontSize(14), s.FontWeight(650), s.TextColor(adaptiveInk.Fg), s.SingleLine(true), s.Ellipsis("…"))
			})
			metaTextFn(func() string {
				return snapMemo.Get().metrics
			}, 12).Style(
				s.TextColor(func() s.Color {
					if snapMemo.Get().warn {
						return adaptiveInk.Warn
					}
					return adaptiveInk.Muted
				}),
				s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0),
			)
		})
		a.videoPlayPill(readJob)
	})

	// 5-Stage Single-File Mastering Pipeline Rail
	stageNames := [5]string{
		locales.VideoStageResolve(),
		locales.VideoStageDownload(),
		locales.VideoStageDecrypt(),
		locales.VideoStagePackage(),
		locales.VideoStageSave(),
	}
	ui.Row().Key("video-pipeline").Style(
		s.Width(s.Fill), s.Padding(14, 0), s.Gap(8),
		s.BorderWidth(1, 0, 1, 0), s.BorderColor(adaptiveInk.Line),
	).Children(func() {
		for idx := range stageNames {
			i := idx
			name := stageNames[i]
			fillAnim := ui.NewAnimated(ui.Untrack(func() float32 { return snapMemo.Get().fills[i] }), ui.Animation{Duration: 180 * time.Millisecond, Ease: ui.EaseOut})
			ui.Watch(func() float32 { return snapMemo.Get().fills[i] }, func(next, _ float32) {
				if a.PageMotion {
					fillAnim.Animate(next, a.tune.slowed(ui.Animation{Duration: 180 * time.Millisecond, Ease: ui.EaseOut}))
				} else {
					fillAnim.Jump(next)
				}
			})
			ui.Column().Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.Gap(6)).Children(func() {
				ui.Box().Style(
					s.Width(s.Fill), s.Height(4), s.Radius(radiusFull),
					s.Background(adaptiveInk.Track), s.Overflow(s.Clip),
				).Children(func() {
					ui.Box().Style(
						s.Height(s.Fill), s.Radius(radiusFull),
						s.Width(func() s.Length {
							f := min(max(fillAnim.Get(), 0), 1)
							return s.Percent(f * 100)
						}),
						s.Background(func() s.Color {
							sn := snapMemo.Get()
							if sn.fills[i] >= 0.999 {
								return adaptiveInk.OK
							}
							if sn.active == i {
								if sn.warn {
									return adaptiveInk.Warn
								}
								return adaptiveInk.Accent
							}
							return adaptiveInk.Track
						}),
					)
				})
				ui.Text(name).Style(
					s.FontSize(11.5),
					s.FontWeight(func() s.Weight {
						if snapMemo.Get().active == i {
							return 600
						}
						return 500
					}),
					s.TextColor(func() s.Color {
						sn := snapMemo.Get()
						if sn.active == i {
							return adaptiveInk.Fg
						}
						if sn.fills[i] >= 0.999 {
							return adaptiveInk.Muted
						}
						return adaptiveInk.Faint
					}),
					s.SingleLine(true), s.Ellipsis("…"),
				)
			})
		}
	})
}

func (a *App) videoFailedDossier(k videoDossierKey, readJob func() *store.Job) {
	isFail := k.status == domain.JobFailed
	statusTitle := locales.QueueStatusCancelled()
	dotCol := adaptiveInk.Muted
	msg := locales.QueueStatusCancelled()
	col := adaptiveInk.Muted
	bg := adaptiveInk.Wash
	border := adaptiveInk.Line
	if isFail {
		statusTitle = locales.QueueStatusFailed()
		dotCol = adaptiveInk.Bad
		msg = locales.QueueStatusFailed()
		if k.reason != "" {
			msg = store.FriendlyDownloadError(k.reason)
		}
		col = adaptiveInk.Bad
		bg = adaptiveInk.BadSoft
		border = adaptiveInk.Bad.Alpha(0.24)
	}

	// Keep the P3 Play capsule on the exact same right-anchored 44px-min-height
	// rail as Completed and Running states instead of tucking it inside the error banner.
	ui.Row().Key("video-failed-head").Style(
		s.Width(s.Fill), s.MinHeight(44), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(16),
	).Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(8), s.MinWidth(0)).Children(func() {
			ui.Box().Style(s.Width(7), s.Height(7), s.Radius(3.5), s.Background(dotCol), s.NoShrink(true))
			ui.Text(statusTitle).Style(s.FontSize(14), s.FontWeight(650), s.TextColor(col), s.SingleLine(true))
		})
		a.videoPlayPill(readJob)
	})

	uikit.InlineBanner("video-failed-strip", bannerBad,
		s.Padding(12, 14), s.Gap(14),
		s.Background(bg), s.BorderWidth(1), s.BorderColor(border),
		a.revealMotion(),
	).Children(func() {
		ui.Text(msg).Tooltip(k.reason).Style(
			s.FontSize(13), s.FontWeight(500), s.TextColor(col),
			s.Grow(1), s.Shrink(1), s.MinWidth(0), s.MaxLines(2), s.Ellipsis("…"),
		)
		ui.Row().Style(s.Gap(8), s.Align(s.Center), s.NoShrink(true)).Children(func() {
			if isFail && k.accountIssue != store.AccountIssueNone {
				targetAcct := k.accountName
				devBtn := ui.ButtonBase().Key("video-manage-devices").Label(locales.AccountManageDevices()).Style(
					s.Height(34), s.Padding(0, 14, 0, 14),
					s.Radius(radiusFull), s.Align(s.Center), s.Justify(s.Center),
					s.Cursor(s.CursorPointer), s.NoShrink(true),
					s.Background(adaptiveInk.Raise),
					s.BorderWidth(1), s.BorderColor(adaptiveInk.Line2),
					s.Hover(s.Opacity(0.92)),
					s.Pressed(s.Scale(0.97)),
				).OnClick(func() {
					a.openAccountDevicesForJob(a.Store.Detail(), targetAcct)
				})
				devBtn.Children(func() {
					ui.Text(locales.AccountManageDevices()).Style(s.FontSize(12.5), s.FontWeight(500), s.TextColor(adaptiveInk.Fg), s.SingleLine(true))
				})
			}
			j := ui.Untrack(readJob)
			if j != nil {
				b := ui.ButtonBase().Key("video-retry-primary").Label(retryWord(j)).Style(
					s.Height(34), s.Padding(0, 16, 0, 16), s.Gap(6),
					s.Radius(radiusFull), s.Align(s.Center), s.Justify(s.Center),
					s.Cursor(s.CursorPointer), s.NoShrink(true),
					s.Background(adaptiveInk.Accent),
					s.Hover(s.Opacity(0.92)),
					s.Pressed(s.Scale(0.97)),
				).OnClick(func() {
					if cur := a.Store.Detail(); cur != nil {
						a.Store.Retry(cur.ID)
						a.Sync()
					}
				})
				b.Children(func() {
					ui.Text(retryWord(j)).Style(s.FontSize(12.5), s.FontWeight(650), s.TextColor(adaptiveInk.AccentInk), s.SingleLine(true))
				})
			}
		})
	})
}

func (a *App) videoActivityLog(readJob func() *store.Job) {
	c := ui.Current()
	expanded := ui.NewSignal(false)
	items := ui.NewMemoFunc(func() []activityEntry {
		_ = c.Locale()
		_ = a.sig.revActivity.Get()
		j := readJob()
		if j == nil {
			return nil
		}
		n := len(j.Activity)
		out := make([]activityEntry, n)
		for i, ev := range j.Activity {
			ek := ev.ID()
			if ek == 0 {
				ek = -int64(n - i)
			}
			ev.Text = ev.Format(j)
			out[i] = activityEntry{key: ek, ev: ev}
		}
		return out
	}, func(a, b []activityEntry) bool {
		return slices.EqualFunc(a, b, func(x, y activityEntry) bool {
			return x.key == y.key && x.ev.Kind == y.ev.Kind && x.ev.Text == y.ev.Text && x.ev.At.Equal(y.ev.At)
		})
	})

	// Reset expansion when switching jobs; auto-expand on failed runs so
	// diagnostic events are immediately visible without an extra click.
	ui.Watch(func() struct {
		id     string
		failed bool
	} {
		j := readJob()
		if j == nil {
			return struct {
				id     string
				failed bool
			}{}
		}
		return struct {
			id     string
			failed bool
		}{id: j.ID, failed: j.Status == domain.JobFailed}
	}, func(next, prev struct {
		id     string
		failed bool
	}) {
		if next.id != prev.id {
			expanded.Set(next.failed)
		} else if next.failed && !prev.failed {
			expanded.Set(true)
		}
	})

	ui.Show(func() bool { return len(items.Get()) > 0 }, func() {
		ui.Column().Key("video-activity").Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
				uikit.LabelFn(func() string {
					return locales.VideoActivityCount(len(items.Get()))
				})
				ui.Show(func() bool { return len(items.Get()) > 2 }, func() {
					ui.DynamicOn(func() struct {
						open bool
						n    int
					} {
						return struct {
							open bool
							n    int
						}{open: expanded.Get(), n: len(items.Get())}
					}, func(st struct {
						open bool
						n    int
					}) {
						txt, ic := locales.VideoLogShowAll(st.n), icChevron
						if st.open {
							txt, ic = locales.VideoLogCollapse(), icChevronUp
						}
						b := ui.ButtonBase().Key("video-log-toggle").Label(txt).Style(
							s.Height(24), s.Padding(0, 0, 0, 6), s.Gap(4),
							s.Radius(radiusInner), s.Align(s.Center), s.Cursor(s.CursorPointer),
							s.Hover(s.Background(adaptiveInk.Wash)),
						).OnClick(func() {
							expanded.Set(!expanded.Peek())
						})
						b.Children(func() {
							ui.Text(txt).Style(s.FontSize(12), s.FontWeight(500), s.TextColor(adaptiveInk.Muted), s.SingleLine(true))
							ui.Icon(ic).Style(s.FontSize(12), s.TextColor(adaptiveInk.Muted))
						})
					})
				})
			})

			type logViewKey struct {
				open      bool
				count     int
				firstKey  int64
				firstText string
			}
			ui.DynamicOn(func() logViewKey {
				all := items.Get()
				var fk int64
				var ft string
				if len(all) > 0 {
					fk, ft = all[0].key, all[0].ev.Text
				}
				return logViewKey{
					open:      expanded.Get(),
					count:     len(all),
					firstKey:  fk,
					firstText: ft,
				}
			}, func(lk logViewKey) {
				all := items.Peek()
				shown := all
				if !lk.open && len(shown) > 2 {
					shown = shown[:2]
				}
				colEl := ui.Column().Style(s.Width(s.Fill), s.Gap(6), a.revealMotion())
				colEl.Children(func() {
					for i, e := range shown {
						ev := e.ev
						col := adaptiveInk.Muted
						w := 400
						if i == 0 {
							col = adaptiveInk.Fg
							w = 500
						}
						switch ev.Kind {
						case store.ActivityWarn:
							col = adaptiveInk.Warn
						case store.ActivityFailed:
							col = adaptiveInk.Bad
						}
						ui.Row().Key(e.key).Style(s.Width(s.Fill), s.Gap(12), s.Align(s.Start)).Children(func() {
							uikit.Mono(format.Seconds(ev.At), 11).Style(s.TextColor(adaptiveInk.Faint), s.Width(60), s.NoShrink(true))
							ui.Text(ev.Text).Tooltip(ev.Text).Style(
								s.FontSize(12), s.FontWeight(w), s.LineHeight(1.4), s.TextColor(col),
								s.Grow(1), s.Shrink(1), s.MinWidth(0), s.MaxLines(2), s.Ellipsis("…"),
							)
						})
					}
				})
			})
		})
	})
}
