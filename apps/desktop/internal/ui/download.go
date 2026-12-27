package ui

import (
	"slices"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/store"
	"amdl/apps/desktop/internal/ui/uikit"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
	"amdl/internal/config"
	"amdl/internal/domain"
	"amdl/internal/format"
)

// downloadAsk is a download waiting for its sheet: which of two qualities
// to take, where the hit has both and the server's priority names both,
// and, for a hit amdl has downloaded, whether to download it again.
type downloadAsk struct {
	hit client.SearchHit
	// codecs are the choices in the server's priority order, the first
	// the default; nil asks nothing about quality.
	codecs   []string
	priority []string
	codec    int
	// again is how much of the hit is downloaded: MarkDone or MarkPartial,
	// MarkNone for nothing. A partial one chooses whether to fetch only
	// the missing tracks (all 0) or all of them again.
	again store.MarkState
	all   int
	open  bool
	// ref, songID, initialStamp, and overwriteSig track the authoritative
	// on-disk file inventory for overwrite confirmation and refresh live on
	// every feed/snapshot mutation touching ref (even when uncached in Queue).
	ref          domain.ResourceRef
	hasRef       bool
	songID       string
	initialStamp store.RecordChangeStamp
	inspectGen   uint64
	overwriteSig *ui.Signal[store.OverwriteInfo]
	codecAlt     bool
	losslessFmt  string
	mvQuality    string
	mvCodec      string
}

// download starts h, after a sheet when there is something to ask: the
// quality where the hit offers both lossless and Dolby and the server would
// take either, and whether to download again what is already downloaded.
// A paused hit resumes. An album whose record wants only the songs added
// one by one asks nothing about the library: its Download adds the whole
// album, and the tracks already downloaded stay.
func (a *App) download(h client.SearchHit) {
	a.downloadWith(h, false)
}

// downloadAgain opens the download-again confirmation sheet for h even when the
// store has not cached h's record mark yet (such as a completed job page opened
// before any resource_updated event arrives).
func (a *App) downloadAgain(h client.SearchHit) {
	a.downloadWith(h, true)
}

func (a *App) downloadWith(h client.SearchHit, forceAgain bool) {
	s := a.Store
	mark, _ := s.HitMark(h)
	r := s.HitRecord(h)
	if mark == store.MarkPaused && r != nil {
		s.Resume(domain.ResourceRef{Kind: r.Kind, ID: r.ID})
		a.Sync()
		return
	}
	priority := uikit.Strs(s.Config.Value("download.quality_priority"))
	var codecs []string
	if h.Type != "music-video" {
		codecs = format.QualityChoices(h.AudioTraits, priority)
	}
	codecAlt := true
	if v, ok := s.Config.Value("download.codec_alternative").(bool); ok {
		codecAlt = v
	}
	ask := downloadAsk{
		hit:         h,
		priority:    priority,
		codecs:      codecs,
		codecAlt:    codecAlt,
		losslessFmt: strings.TrimSpace(uikit.ValueText(s.Config.Value("download.lossless_format"))),
		mvQuality:   strings.TrimSpace(uikit.ValueText(s.Config.Value("download.music_video_quality"))),
		mvCodec:     strings.TrimSpace(uikit.ValueText(s.Config.Value("download.music_video_codec"))),
	}
	songsOnly := h.Type == "album" && r != nil && r.Kind == domain.ResourceAlbum && !r.WantedAll
	switch {
	case forceAgain:
		ask.again = store.MarkDone
	case mark == store.MarkDone || (mark == store.MarkPartial && !songsOnly):
		ask.again = mark
	}
	if ask.codecs == nil && ask.again == store.MarkNone {
		s.SubmitHit(h, nil)
		a.Sync()
		return
	}
	if ask.again != store.MarkNone {
		ask.ref, ask.hasRef = s.HitRef(h)
		if h.Type == "song" {
			ask.songID = h.ID
		}
		ask.initialStamp = s.RecordChangeStamp(ask.ref)
		localOv := s.LocalOverwrite(ask.ref, ask.songID)
		ask.overwriteSig = ui.NewSignalFunc(localOv, store.OverwriteInfoEqual)
	}
	ask.open = true
	target := &ask
	a.asking = target
	a.Sync()
	if target.hasRef && target.overwriteSig != nil && !target.overwriteSig.Peek().Loaded {
		a.inspectDownloadOverwrite(target, false)
	}
}

func (a *App) inspectDownloadOverwrite(d *downloadAsk, forceFresh bool) {
	if d == nil || !d.hasRef || d.overwriteSig == nil {
		return
	}
	s := a.Store
	if forceFresh {
		cur := d.overwriteSig.Peek()
		cur.Loaded = false
		cur.Err = ""
		d.overwriteSig.Set(cur)
	}
	d.inspectGen++
	gen := d.inspectGen
	s.InspectOverwriteFresh(d.ref, d.songID, forceFresh, func(info store.OverwriteInfo) {
		if a.asking != d || !d.open || d.inspectGen != gen {
			return
		}
		d.overwriteSig.Set(info)
	})
}

// openOrDownload opens the download in the queue a hit's mark names, or
// else downloads the hit.
func (a *App) openOrDownload(h client.SearchHit) {
	s := a.Store
	if mark, job := s.HitMark(h); mark == store.MarkActive && s.Job(job) != nil {
		a.OpenJob(job)
		return
	}
	if _, on := s.Search.Starting[store.HitKey(h)]; !on {
		a.download(h)
	}
}

// codecOrderFor is the chosen codec at idx first, then the rest of the server's
// priority in its order; nil when the sheet asked nothing about quality.
func (d *downloadAsk) codecOrderFor(idx int) []string {
	if len(d.codecs) == 0 {
		return nil
	}
	if idx < 0 || idx >= len(d.codecs) {
		idx = 0
	}
	first := d.codecs[idx]
	list := []string{first}
	for _, c := range d.priority {
		if c != first {
			list = append(list, c)
		}
	}
	return list
}

// codecOrder is the chosen codec first, then the rest of the server's
// priority in its order; nil when the sheet asked nothing about quality.
func (d *downloadAsk) codecOrder() []string {
	return d.codecOrderFor(d.codec)
}

// overrides are a submit's: the codec order, nil without a choice.
func (d *downloadAsk) overrides() *config.DownloadOverrides {
	list := d.codecOrder()
	if list == nil {
		return nil
	}
	return &config.DownloadOverrides{QualityPriority: &list}
}

// replaces reports whether the answer downloads again what is downloaded,
// a reset of the hit's record, rather than adding what it lacks.
func (d *downloadAsk) replaces() bool {
	return d.again == store.MarkDone || (d.again == store.MarkPartial && d.all == 1)
}

// start does what the sheet's answer asks: a reset of the hit's record,
// a song's track alone, or a submit of the hit.
func (a *App) start(d *downloadAsk) {
	s := a.Store
	if !d.replaces() {
		s.SubmitHit(d.hit, d.overrides())
		return
	}
	ref, ok := s.HitRef(d.hit)
	if !ok {
		s.SubmitHit(d.hit, d.overrides())
		return
	}
	var songs []string
	if d.hit.Type == "song" {
		songs = []string{d.hit.ID}
	}
	var replaceSlots *[]string
	if d.overwriteSig != nil {
		if ov := d.overwriteSig.Peek(); ov.Loaded && ov.Err == "" {
			confirmed := a.downloadConfirmedReplaceSlots(d, ov, d.codec)
			replaceSlots = &confirmed
		}
	}
	s.ResetWithReplaceSlots(ref, songs, d.codecOrder(), replaceSlots, uikit.HitName(d.hit))
}

// downloadSheet asks what download waits on: its quality, or whether to
// replace the files on disk, or both in one sheet.
func (a *App) downloadSheet() {
	a.ensureSignals()
	ui.Watch(a.sig.downloadOpen.Get, func(open, _ bool) {
		if !open {
			if a.asking != nil {
				a.asking.open = false
			}
			a.asking = nil
		}
	})
	a.dialogBase(a.sig.downloadOpen, func(_, panel ui.Element) {
		panel.Key("download").Label(func() string {
			d := a.sig.downloadAsk.Get()
			if d == nil {
				return locales.ActionDownload()
			}
			name := clip(uikit.HitName(d.hit), 44)
			if d.again == store.MarkDone {
				return locales.DownloadSheetTitleAgain(name)
			}
			return locales.DownloadSheetTitle(name)
		}).Style(a.dialogWidth(420), style.Gap(16))
		ui.DynamicOn(a.sig.downloadAsk.Get, func(d *downloadAsk) {
			if d == nil {
				return
			}
			codecSig := ui.NewSignal(d.codec)
			allSig := ui.NewSignal(d.all)
			ui.Watch(codecSig.Get, func(v, _ int) { d.codec = v })
			ui.Watch(allSig.Get, func(v, _ int) { d.all = v })

			// If background SSE or a recovery/full snapshot updates the target
			// record while the confirmation modal is open (even when not cached
			// in Queue or when completed track counts stay unchanged, such as
			// adding a secondary quality slot), lock Confirm and re-fetch
			// authoritative files before allowing Reset.
			lastStamp := d.initialStamp
			readRecWatch := func() store.RecordChangeStamp {
				if !d.hasRef || d.overwriteSig == nil {
					return store.RecordChangeStamp{}
				}
				_ = a.recordRev(d.ref)
				_ = a.sig.revRecords.Get()
				return a.Store.RecordChangeStamp(d.ref)
			}
			ui.Watch(readRecWatch, func(next, _ store.RecordChangeStamp) {
				if !d.hasRef || !d.open || a.asking != d || next == lastStamp {
					return
				}
				lastStamp = next
				a.inspectDownloadOverwrite(d, true)
			})

			name := clip(uikit.HitName(d.hit), 44)
			title := locales.DownloadSheetTitle(name)
			if d.again == store.MarkDone {
				title = locales.DownloadSheetTitleAgain(name)
			}
			ui.Text(title).Style(style.FontSize(15), style.FontWeight(650), style.MaxLines(2), style.Ellipsis("…"), style.NoShrink(true))
			bodyScroll := dialogScroll("download-sheet-body", style.Shrink(1), style.MinHeight(0))
			a.bindScrollbar(bodyScroll)
			bodyScroll.Children(func() {
				ui.Column().Style(style.Width(style.Fill), style.Gap(16)).Children(func() {
					if d.codecs != nil {
						ui.Column().Style(style.Gap(8)).Children(func() {
							uikit.Label(locales.DownloadSheetQuality())
							names := make([]string, len(d.codecs))
							for i, cd := range d.codecs {
								names[i] = downloadCodecName(cd)
							}
							// A row, so the track is as wide as its choices.
							ui.Row().Style(style.Wrap(true)).Children(func() { uikit.Segmented("codec", codecSig, names, nil) })
						})
					}
					if d.again == store.MarkPartial {
						ui.Column().Style(style.Gap(8)).Children(func() {
							uikit.Label(locales.DownloadSheetInLibrary())
							ui.Row().Style(style.Wrap(true)).Children(func() {
								uikit.Segmented("all", allSig, []string{locales.DownloadSheetMissingTracks(), locales.DownloadSheetAllTracks()}, nil)
							})
						})
					}
					ui.Show(func() bool {
						return d.again == store.MarkDone || (d.again == store.MarkPartial && allSig.Get() == 1)
					}, func() {
						a.downloadOverwriteSummary(d, codecSig)
					})
				})
			})
			ui.Row().Style(style.Gap(8), style.Wrap(true), style.Justify(style.End), style.Padding(4, 0, 0, 0), style.NoShrink(true)).Children(func() {
				button(buttonPlain, locales.ActionCancel(), nil).OnClick(func() {
					d.open = false
					a.asking = nil
					a.Sync()
				})
				type confirmKey struct {
					replaces bool
					disabled bool
				}
				ui.DynamicOn(func() confirmKey {
					replaces := d.again == store.MarkDone || (d.again == store.MarkPartial && allSig.Get() == 1)
					disabled := false
					if replaces && d.overwriteSig != nil {
						ov := d.overwriteSig.Get()
						disabled = !ov.Loaded || ov.Err != ""
						if !disabled {
							if sum, ok := a.downloadOverwritePlan(d, ov, codecSig.Get()); ok && sum.BlocksConfirm() {
								disabled = true
							}
						}
					}
					return confirmKey{replaces: replaces, disabled: disabled}
				}, func(ck confirmKey) {
					text := locales.ActionDownload()
					if ck.replaces {
						text = locales.ActionDownloadAgain()
					}
					uikit.ButtonRooms(buttonPrimary, text, icDown, ck.disabled, locales.ActionDownload(), locales.ActionDownloadAgain()).OnClick(func() {
						if ck.replaces && d.overwriteSig != nil {
							ov := d.overwriteSig.Peek()
							if !ov.Loaded || ov.Err != "" {
								return
							}
							if sum, ok := a.downloadOverwritePlan(d, ov, codecSig.Peek()); ok && sum.BlocksConfirm() {
								return
							}
						}
						d.codec = codecSig.Peek()
						d.all = allSig.Peek()
						a.start(d)
						d.open = false
						a.asking = nil
						a.Sync()
					})
				})
			})
		})
	})
}

func (d *downloadAsk) baseCodecConfig() config.DownloadConfig {
	return config.DownloadConfig{
		QualityPriority:   d.priority,
		CodecAlternative:  d.codecAlt,
		LosslessFormat:    d.losslessFmt,
		MusicVideoQuality: d.mvQuality,
		MusicVideoCodec:   d.mvCodec,
	}
}

func (a *App) downloadOverwritePlan(d *downloadAsk, ov store.OverwriteInfo, codecIdx int) (store.OverwriteSummary, bool) {
	if len(ov.Slots) == 0 || d.hit.Type == "music-video" {
		return store.OverwriteSummary{}, false
	}
	resetSlot := ""
	overrideCodecs := d.codecOrderFor(codecIdx)
	if overrideCodecs != nil {
		resetSlot = domain.SlotMain
	}
	return store.SummarizeOverwriteWithOverrides(ov.Slots, d.songID, resetSlot, overrideCodecs, d.baseCodecConfig(), ov.Overrides), true
}

func (a *App) downloadConfirmedReplaceSlots(d *downloadAsk, ov store.OverwriteInfo, codecIdx int) []string {
	if sum, ok := a.downloadOverwritePlan(d, ov, codecIdx); ok {
		if sum.ConfirmedReplace == nil {
			return []string{}
		}
		return slices.Clone(sum.ConfirmedReplace)
	}
	confirmed := make([]string, 0, len(ov.Slots))
	for _, f := range ov.Slots {
		if d.songID != "" && f.SongID != d.songID {
			continue
		}
		slot := f.Slot
		if slot == "" {
			slot = domain.SlotMain
		}
		if format.SlotHasExistingFile(format.TrackSlot{
			Slot:         slot,
			AudioState:   string(f.AudioState),
			Path:         f.Path,
			HasCompleted: f.CompletedAt != nil,
		}) {
			confirmed = append(confirmed, format.SlotKey(f.SongID, slot))
		}
	}
	return confirmed
}

func (a *App) downloadOverwriteSummary(d *downloadAsk, codecSig *ui.Signal[int]) {
	readOv := func() store.OverwriteInfo {
		if d.overwriteSig == nil {
			return store.OverwriteInfo{Loaded: true}
		}
		return d.overwriteSig.Get()
	}
	type ovKey struct {
		loaded          bool
		errText         string
		blocksConfirm   bool
		partialConflict bool
		conflictCodec   string
		files           int
		samples         string
		saved           string
		target          string
		downgrade       bool
	}
	keyMemo := ui.NewMemo(func() ovKey {
		ov := readOv()
		if !ov.Loaded || ov.Err != "" {
			return ovKey{loaded: ov.Loaded, errText: ov.Err}
		}
		codecIdx := codecSig.Get()
		if sum, ok := a.downloadOverwritePlan(d, ov, codecIdx); ok {
			cc := sum.ConflictCodec
			if cc == "" {
				cc = sum.ConflictSlot
			}
			if sum.BlocksConfirm() {
				return ovKey{
					loaded:        true,
					blocksConfirm: true,
					conflictCodec: cc,
				}
			}
			saved := a.formatOverwriteCodecs(sum.SavedCodecs, sum.BitDepth, sum.SampleRate, sum.Bitrate)
			target := formatOverwriteTargetTokens(sum.TargetCodecs)
			return ovKey{
				loaded:          true,
				partialConflict: sum.SlotConflict,
				conflictCodec:   cc,
				files:           sum.Files,
				samples:         strings.Join(sum.Samples, "\x00"),
				saved:           saved,
				target:          target,
				downgrade:       sum.Downgrade,
			}
		}
		saved := a.formatOverwriteSaved(d, ov)
		target, targetRaw := formatOverwriteTarget(d, ov, codecIdx)
		return ovKey{
			loaded:    true,
			files:     ov.Files,
			samples:   strings.Join(ov.Samples, "\x00"),
			saved:     saved,
			target:    target,
			downgrade: isCodecDowngrade(ov, targetRaw),
		}
	})

	render := func(k ovKey) {
		if k.errText != "" {
			ui.Row().Key("overwrite-error").Style(
				style.Width(style.Fill),
				style.Gap(10),
				style.Align(style.Center),
			).Children(func() {
				ui.Icon(icWarn).Style(style.FontSize(13), style.TextColor(adaptiveInk.Bad), style.NoShrink(true))
				ui.Text(locales.DownloadSheetCheckFailed()).Tooltip(k.errText).Style(
					style.FontSize(12.5), style.FontWeight(500), style.TextColor(adaptiveInk.Bad),
					style.Grow(1), style.Shrink(1), style.MinWidth(0),
				)
				button(buttonPlain, locales.ActionRetry(), nil).OnClick(func() {
					a.inspectDownloadOverwrite(d, true)
				})
			})
			return
		}
		if !k.loaded {
			ui.Row().Key("overwrite-loading").Style(
				style.Width(style.Fill),
				style.Gap(8),
				style.Align(style.Center),
			).Children(func() {
				ui.Spinner().Style(style.FontSize(14), style.TextColor(adaptiveInk.Muted))
				ui.Text(locales.DownloadSheetCheckingFiles()).Style(
					style.FontSize(12.5), style.TextColor(adaptiveInk.Muted),
					style.Grow(1), style.Shrink(1), style.MinWidth(0),
				)
			})
			return
		}
		if k.blocksConfirm {
			codecLabel := downloadTargetCodecName(k.conflictCodec)
			if codecLabel == "" {
				codecLabel = k.conflictCodec
			}
			ui.Row().Key("overwrite-conflict").Style(
				style.Width(style.Fill),
				style.Gap(8),
				style.Align(style.Center),
			).Children(func() {
				ui.Icon(icWarn).Style(style.FontSize(13), style.TextColor(adaptiveInk.Warn), style.NoShrink(true))
				ui.Text(locales.DownloadSheetQualityConflict(codecLabel)).Style(
					style.FontSize(12.5), style.FontWeight(500), style.TextColor(adaptiveInk.Warn),
					style.Grow(1), style.Shrink(1), style.MinWidth(0),
				)
			})
			return
		}
		var samples []string
		if k.samples != "" {
			samples = strings.Split(k.samples, "\x00")
		}
		headline := locales.DownloadSheetReplacesFiles()
		if k.files == 1 {
			headline = locales.DownloadSheetOverwriteOne()
		} else if k.files > 1 {
			headline = locales.DownloadSheetOverwriteMany(k.files)
		}
		hasDetails := len(samples) > 0 || k.saved != "" || k.target != ""
		if !hasDetails {
			ui.Text(headline).Style(style.FontSize(13), style.TextColor(adaptiveInk.Muted))
			return
		}
		ui.Column().Key("overwrite-summary").Style(
			style.Width(style.Fill), style.Gap(8), a.fadeMotion(uikit.FadeEnter),
		).Children(func() {
			ui.Row().Style(style.Align(style.Center), style.Gap(7), style.MinWidth(0)).Children(func() {
				ui.Icon(icWarn).Style(style.FontSize(13), style.TextColor(adaptiveInk.Warn), style.NoShrink(true))
				ui.Text(headline).Style(
					style.FontSize(12.5), style.FontWeight(600), style.TextColor(adaptiveInk.Fg),
					style.Grow(1), style.Shrink(1), style.MinWidth(0),
				)
			})
			if len(samples) > 0 {
				ui.Column().Key("overwrite-samples").Style(style.Width(style.Fill), style.Gap(3)).Children(func() {
					for i, p := range samples {
						_, base := splitDisplayPath(p)
						if base == "" {
							base = p
						}
						uikit.Mono(base, 11.5).Key(i).Tooltip(p).Style(
							style.TextColor(adaptiveInk.Muted),
							style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0),
						)
					}
					if extra := k.files - len(samples); extra > 0 {
						ui.Text(locales.DownloadSheetMoreFiles(extra)).Style(
							style.FontSize(11.5), style.TextColor(adaptiveInk.Faint), style.SingleLine(true),
						)
					}
				})
			}
			if k.saved != "" || k.target != "" {
				savedText := k.saved
				if savedText == "" {
					savedText = "—"
				}
				targetText := k.target
				if targetText == "" {
					targetText = "—"
				}
				targetCol := adaptiveInk.Fg
				if k.downgrade {
					targetCol = adaptiveInk.Warn
				} else if k.saved != "" && k.saved == k.target {
					targetCol = adaptiveInk.Muted
				}
				ui.Row().Key("overwrite-codecs").Style(
					style.Width(style.Fill), style.Align(style.Center), style.Justify(style.SpaceBetween), style.Gap(10),
				).Children(func() {
					uikit.Label(locales.DownloadSheetFormatChange())
					ui.Row().Style(style.Align(style.Center), style.Gap(6), style.Shrink(1), style.MinWidth(0)).Children(func() {
						uikit.MetaText(savedText, 12).Style(style.FontWeight(500), style.TextColor(adaptiveInk.Muted), style.SingleLine(true), style.Ellipsis("…"))
						uikit.MetaText("→", 12).Style(style.TextColor(adaptiveInk.Faint), style.NoShrink(true))
						uikit.MetaText(targetText, 12).Style(style.FontWeight(650), style.TextColor(targetCol), style.SingleLine(true), style.Ellipsis("…"))
					})
				})
			}
			if k.partialConflict {
				codecLabel := downloadTargetCodecName(k.conflictCodec)
				if codecLabel == "" {
					codecLabel = k.conflictCodec
				}
				ui.Row().Key("overwrite-partial-conflict").Style(
					style.Width(style.Fill), style.Align(style.Center), style.Gap(7), style.MinWidth(0),
				).Children(func() {
					ui.Icon(icWarn).Style(style.FontSize(12), style.TextColor(adaptiveInk.Warn), style.NoShrink(true))
					ui.Text(locales.DownloadSheetQualityConflict(codecLabel)).Style(
						style.FontSize(11.5), style.TextColor(adaptiveInk.Warn),
						style.Grow(1), style.Shrink(1), style.MinWidth(0),
					)
				})
			}
		})
	}

	// As in account settings, measure the content at its natural height.
	// Anchor the dividers to the animated edges, outside the clipped text.
	var presence style.Attr
	if d.again == store.MarkPartial {
		presence = a.settingsReveal()
	}
	ui.Column().Style(
		presence, style.Width(style.Fill), style.Padding(12, 0),
		style.BorderWidth(1, 0, 1, 0), style.BorderColor(adaptiveInk.Line),
	).Children(func() {
		a.revealDrawer("overwrite-details", a.sig.downloadOpen.Get,
			uikit.SettingsRevealTransition.Animation, uikit.DrawerFadeAnim, style.Attr{}, func(_ func() float32) {
				ui.DynamicOn(keyMemo.Get, render)
			})
	})
}

func (a *App) formatOverwriteCodecs(codecs []string, bitDepth, sampleRate, bitrate int) string {
	if len(codecs) == 1 {
		return a.qualityText(codecs[0], bitDepth, sampleRate, bitrate)
	}
	if len(codecs) > 1 {
		parts := make([]string, 0, len(codecs))
		for _, c := range codecs {
			name := locales.CodecName(c)
			if name != "" && !slices.Contains(parts, name) {
				parts = append(parts, name)
			}
		}
		return strings.Join(parts, " · ")
	}
	return ""
}

func formatOverwriteTargetTokens(tokens []string) string {
	if len(tokens) == 0 {
		return ""
	}
	parts := make([]string, 0, len(tokens))
	for _, tok := range tokens {
		name := downloadTargetCodecName(tok)
		if name != "" && !slices.Contains(parts, name) {
			parts = append(parts, name)
		}
	}
	return strings.Join(parts, " · ")
}

func (a *App) formatOverwriteSaved(d *downloadAsk, ov store.OverwriteInfo) string {
	if d.hit.Type == "music-video" {
		var codecTxt string
		if len(ov.Codecs) > 0 {
			codecTxt = a.qualityText(ov.Codecs[0], 0, 0, 0)
		}
		return videoFacts(ov.QualityLabel, codecTxt)
	}
	return a.formatOverwriteCodecs(ov.Codecs, ov.BitDepth, ov.SampleRate, ov.Bitrate)
}

func formatOverwriteTarget(d *downloadAsk, ov store.OverwriteInfo, codecIdx int) (label, raw string) {
	eff := ov.Overrides.Apply(config.Config{Download: d.baseCodecConfig()}).Download
	if d.hit.Type == "music-video" {
		var q, c string
		if v := strings.TrimSpace(eff.MusicVideoQuality); v != "" && !strings.EqualFold(v, "best") && !strings.EqualFold(v, "auto") {
			q = v
		}
		switch strings.ToLower(strings.TrimSpace(eff.MusicVideoCodec)) {
		case "hevc", "h265":
			c, raw = "HEVC", "hevc"
		case "avc", "h264":
			c, raw = "H.264", "avc"
		case "auto", "":
		default:
			c, raw = strings.ToUpper(eff.MusicVideoCodec), strings.ToLower(eff.MusicVideoCodec)
		}
		return videoFacts(q, c), raw
	}
	var tok string
	if len(d.codecs) > 0 && codecIdx >= 0 && codecIdx < len(d.codecs) {
		tok = d.codecs[codecIdx]
	} else if len(eff.QualityPriority) > 0 {
		tok = eff.QualityPriority[0]
	}
	if tok == "" {
		return "", ""
	}
	low := strings.ToLower(strings.TrimSpace(tok))
	if low == "alac" && strings.EqualFold(eff.LosslessFormat, "flac") {
		return locales.CodecName("flac"), "flac"
	}
	return downloadTargetCodecName(low), low
}

func downloadTargetCodecName(cd string) string {
	switch cd {
	case "alac":
		return locales.CodecName("alac")
	case "flac":
		return locales.CodecName("flac")
	case "ec3", "atmos":
		return locales.QualityDolbyAtmos()
	case "ac3":
		return "Dolby Digital"
	case "aac":
		return "AAC 256"
	case "aac-classic":
		return locales.CodecName("aac-classic")
	case "aac-he", "he":
		return "HE-AAC"
	default:
		return locales.CodecName(cd)
	}
}

func isLosslessCodecToken(cd string) bool {
	low := strings.ToLower(strings.TrimSpace(cd))
	return strings.HasPrefix(low, "alac") || strings.HasPrefix(low, "flac")
}

func isCodecDowngrade(ov store.OverwriteInfo, targetRaw string) bool {
	if targetRaw == "" || isLosslessCodecToken(targetRaw) {
		return false
	}
	for _, c := range ov.Codecs {
		if isLosslessCodecToken(c) {
			return true
		}
	}
	return false
}

func downloadCodecName(cd string) string {
	switch cd {
	case "alac":
		return locales.QualityLossless()
	case "ec3":
		return locales.QualityDolbyAtmos()
	case "ac3":
		return "Dolby Digital"
	default:
		return locales.CodecName(cd)
	}
}
