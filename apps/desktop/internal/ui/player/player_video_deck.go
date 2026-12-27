package player

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/SyngUp/amcore-hiro-go/subtitles"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/mode"
	"amdl/apps/desktop/internal/ui/textmorph"
	uitheme "amdl/apps/desktop/internal/ui/theme"
	"amdl/apps/desktop/internal/ui/uikit"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
	"amdl/internal/playerrpc"
)

var (
	icCaptions       = uitheme.Icon(`<rect x="1.8" y="3" width="12.4" height="10" rx="1.8"/><path d="M6.9 6.6a1.4 1.4 0 1 0 0 2.8M10.9 6.6a1.4 1.4 0 1 0 0 2.8"/>`)
	icPiP            = uitheme.Icon(`<rect x="1.8" y="3" width="12.4" height="10" rx="1.6"/><rect x="7.8" y="7.4" width="5.2" height="4.2" rx="0.8" fill="currentColor" stroke="none"/>`)
	icFullscreen     = uitheme.Icon(`<path d="M2.5 6V3.5a1 1 0 0 1 1-1H6M10 2.5h2.5a1 1 0 0 1 1 1V6M13.5 10v2.5a1 1 0 0 1-1 1H10M6 13.5H3.5a1 1 0 0 1-1-1V10"/>`)
	icFullscreenExit = uitheme.Icon(`<path d="M6 2.5V5a1 1 0 0 1-1 1H2.5M10 2.5V5a1 1 0 0 0 1 1h2.5M13.5 10H11a1 1 0 0 0-1 1v2.5M2.5 10H5a1 1 0 0 1 1 1v2.5"/>`)
)

func videoQualityBadgeLabel(q string) string {
	switch strings.ToLower(strings.TrimSpace(q)) {
	case "2160p", "4k":
		return "4K"
	case "1080p":
		return "1080p"
	case "720p", "hdmv":
		return "720p"
	case "480p", "sd", "sdmv":
		return "480p"
	case "local":
		return locales.PlayerLocal()
	case "preview":
		return locales.PlayerPreview()
	default:
		if q != "" {
			return strings.ToUpper(q)
		}
		return "MV"
	}
}

func videoCodecFamily(codec string) string {
	low := strings.ToLower(strings.TrimSpace(codec))
	switch {
	case strings.Contains(low, "dvh"):
		return "HEVC"
	case strings.Contains(low, "hvc") || strings.Contains(low, "hev"):
		return "HEVC"
	case strings.Contains(low, "avc") || strings.Contains(low, "h264"):
		return "H.264"
	default:
		return strings.ToUpper(strings.TrimSpace(codec))
	}
}

func videoRangeBucket(opt playerrpc.VideoStreamOption) string {
	lowCodec := strings.ToLower(strings.TrimSpace(opt.VideoCodec))
	vr := strings.ToUpper(strings.TrimSpace(opt.VideoRange))
	switch {
	case vr == "DV" || strings.Contains(lowCodec, "dvh"):
		return "DV"
	case vr == "PQ" || vr == "HDR" || vr == "HDR10":
		return "HDR"
	case vr == "HLG":
		return "HLG"
	default:
		return "SDR"
	}
}

func videoStreamTier(opt playerrpc.VideoStreamOption) string {
	tier := strings.ToLower(strings.TrimSpace(opt.Quality))
	if tier == "" || tier == "local" {
		if opt.Height >= 2000 || opt.Width >= 3200 {
			return "2160p"
		}
		if opt.Height >= 1000 || opt.Width >= 1600 {
			return "1080p"
		}
		if opt.Height >= 680 || opt.Width >= 1100 {
			return "720p"
		}
		if opt.Height >= 440 || opt.Width >= 700 {
			return "480p"
		}
		if opt.Height > 0 {
			return strconv.Itoa(opt.Height) + "p"
		}
		return ""
	}
	return tier
}

// videoStreamMediaSignature returns the protocol-independent media identity
// ("<tier>|<codec>|<range>") used to match a downloaded local file against its
// corresponding online stream, or "" when either tier or codec is unknown.
func videoStreamMediaSignature(opt playerrpc.VideoStreamOption) string {
	tier := videoStreamTier(opt)
	codec := videoCodecFamily(opt.VideoCodec)
	if tier == "" || codec == "" {
		return ""
	}
	return tier + "|" + codec + "|" + videoRangeBucket(opt)
}

func videoCodecRank(codec string) int {
	switch videoCodecFamily(codec) {
	case "HEVC":
		return 2
	case "H.264":
		return 1
	default:
		return 0
	}
}

func videoStreamGroupKey(opt playerrpc.VideoStreamOption) string {
	if opt.Protocol == "local" {
		return "local"
	}
	return opt.Protocol + "|" + videoStreamTier(opt) + "|" + videoRangeBucket(opt)
}

func videoStreamBetter(cand, prev playerrpc.VideoStreamOption) bool {
	cr, pr := videoCodecRank(cand.VideoCodec), videoCodecRank(prev.VideoCodec)
	if cr != pr {
		return cr > pr
	}
	return cand.Bandwidth > prev.Bandwidth
}

// partitionVideoStreams builds the outer quality menu and the "More" overflow:
//   - Local downloads stay in primary with their probed quality spec; any
//     online stream matching a downloaded file's (tier, codec, dynamic range)
//     is tucked into extra ("More") so the outer menu never duplicates it.
//   - Classic streams are folded into extra ("More") whenever any non-classic
//     stream (local or HLS) is present.
//   - Remaining streams promote a single winner per (Protocol, Tier, Dynamic
//     range) group into primary, preferring HEVC over H.264 first and then the
//     highest bitrate; alternate codecs (such as H.264 when HEVC exists at the
//     same resolution/range) and lower bitrates fold into extra ("More").
//   - If a group's winning stream matches an already-downloaded local file, the
//     group is omitted from primary rather than falling back to promote H.264.
//   - The currently active stream (activeID) is always kept visible in primary.
func partitionVideoStreams(streams []playerrpc.VideoStreamOption, activeID string) (primary, extra []playerrpc.VideoStreamOption) {
	if len(streams) == 0 {
		return nil, nil
	}
	hasNonClassic := false
	downloadedSigs := map[string]bool{}
	for _, opt := range streams {
		if opt.Protocol != "classic" {
			hasNonClassic = true
		}
		if opt.Protocol == "local" {
			if sig := videoStreamMediaSignature(opt); sig != "" {
				downloadedSigs[sig] = true
			}
		}
	}

	promoted := make(map[int]bool, len(streams))
	bestIdx := make(map[string]int, len(streams))
	for i, opt := range streams {
		if opt.Protocol == "local" {
			promoted[i] = true
			continue
		}
		if opt.Protocol == "classic" && hasNonClassic {
			continue
		}
		k := videoStreamGroupKey(opt)
		if prev, ok := bestIdx[k]; !ok || videoStreamBetter(opt, streams[prev]) {
			bestIdx[k] = i
		}
	}
	for _, idx := range bestIdx {
		if len(downloadedSigs) > 0 {
			if sig := videoStreamMediaSignature(streams[idx]); sig != "" && downloadedSigs[sig] {
				continue
			}
		}
		promoted[idx] = true
	}
	if activeID != "" {
		for i, opt := range streams {
			if opt.ID == activeID {
				promoted[i] = true
				break
			}
		}
	}
	primary = make([]playerrpc.VideoStreamOption, 0, len(promoted))
	extra = make([]playerrpc.VideoStreamOption, 0, len(streams)-len(promoted))
	for i, opt := range streams {
		if promoted[i] {
			primary = append(primary, opt)
		} else {
			extra = append(extra, opt)
		}
	}
	return primary, extra
}

func videoStreamTitleAndSpec(opt playerrpc.VideoStreamOption, detailed bool) (title, spec string) {
	tierKey := videoStreamTier(opt)
	rng := videoRangeBucket(opt)
	codec := videoCodecFamily(opt.VideoCodec)

	if opt.Protocol == "local" {
		var specParts []string
		if detailed && opt.Width > 0 && opt.Height > 0 {
			specParts = append(specParts, fmt.Sprintf("%d×%d", opt.Width, opt.Height))
		} else if tierKey != "" {
			specParts = append(specParts, videoQualityBadgeLabel(tierKey))
		}
		switch rng {
		case "DV":
			specParts = append(specParts, "DV")
		case "HDR":
			specParts = append(specParts, "HDR")
		case "HLG":
			specParts = append(specParts, "HLG")
		case "SDR":
			if detailed && codec != "" {
				specParts = append(specParts, "SDR")
			}
		}
		if codec != "" {
			specParts = append(specParts, codec)
		}
		if opt.FrameRate > 0 && (detailed || opt.FrameRate > 30.5) {
			if opt.FrameRate-float64(int(opt.FrameRate)) < 0.05 {
				specParts = append(specParts, fmt.Sprintf("%.0ffps", opt.FrameRate))
			} else {
				specParts = append(specParts, fmt.Sprintf("%.2ffps", opt.FrameRate))
			}
		}
		if opt.Bandwidth >= 1_000_000 {
			specParts = append(specParts, fmt.Sprintf("%.1fM", float64(opt.Bandwidth)/1_000_000))
		} else if opt.Bandwidth >= 1_000 {
			specParts = append(specParts, fmt.Sprintf("%dk", opt.Bandwidth/1_000))
		}
		return locales.PlayerLocal(), strings.Join(specParts, " · ")
	}
	tier := videoQualityBadgeLabel(opt.Quality)

	var titleParts []string
	if opt.Protocol == "classic" {
		titleParts = append(titleParts, "Classic")
	}
	titleParts = append(titleParts, tier)
	switch rng {
	case "DV":
		titleParts = append(titleParts, "Dolby Vision")
	case "HDR":
		titleParts = append(titleParts, "HDR")
	case "HLG":
		titleParts = append(titleParts, "HLG")
	}
	title = strings.Join(titleParts, " ")

	var specParts []string
	if detailed && opt.Width > 0 && opt.Height > 0 {
		specParts = append(specParts, fmt.Sprintf("%d×%d", opt.Width, opt.Height))
	}
	if codec != "" {
		specParts = append(specParts, codec)
	}
	if rng == "SDR" && opt.Protocol == "hls" && detailed {
		specParts = append(specParts, "SDR")
	}
	if opt.FrameRate > 0 && (detailed || opt.FrameRate > 30.5) {
		if opt.FrameRate-float64(int(opt.FrameRate)) < 0.05 {
			specParts = append(specParts, fmt.Sprintf("%.0ffps", opt.FrameRate))
		} else {
			specParts = append(specParts, fmt.Sprintf("%.2ffps", opt.FrameRate))
		}
	}
	if opt.Bandwidth >= 1_000_000 {
		specParts = append(specParts, fmt.Sprintf("%.1fM", float64(opt.Bandwidth)/1_000_000))
	} else if opt.Bandwidth >= 1_000 {
		specParts = append(specParts, fmt.Sprintf("%dk", opt.Bandwidth/1_000))
	}
	if detailed {
		if hdcp := strings.TrimSpace(opt.HDCP); hdcp != "" && !strings.EqualFold(hdcp, "NONE") {
			specParts = append(specParts, hdcp)
		}
		if opt.DRM != "" && opt.DRM != "classic" {
			specParts = append(specParts, "["+opt.DRM+"]")
		}
	}
	return title, strings.Join(specParts, " · ")
}

func videoStreamTriggerBadge(quality, streamID string, streams []playerrpc.VideoStreamOption) (string, bool) {
	if streamID != "" {
		for _, opt := range streams {
			if opt.ID == streamID {
				tierKey := videoStreamTier(opt)
				if opt.Protocol == "local" && tierKey == "" && videoCodecFamily(opt.VideoCodec) == "" {
					return locales.PlayerLocal(), false
				}
				tier := videoQualityBadgeLabel(tierKey)
				if tierKey == "" {
					tier = videoQualityBadgeLabel(opt.Quality)
				}
				rng := videoRangeBucket(opt)
				gold := tierKey == "2160p" || tierKey == "4k" || rng == "DV" || rng == "HDR" || rng == "HLG"
				switch rng {
				case "DV":
					return tier + " · DV", true
				case "HDR":
					return tier + " · HDR", true
				case "HLG":
					return tier + " · HLG", true
				}
				if opt.Protocol == "classic" {
					return "Classic · " + tier, false
				}
				if c := videoCodecFamily(opt.VideoCodec); c != "" {
					return tier + " · " + c, gold
				}
				return tier, gold
			}
		}
	}
	q := strings.ToLower(strings.TrimSpace(quality))
	return videoQualityBadgeLabel(quality), q == "2160p" || q == "4k"
}

func videoStreamsKey(streams []playerrpc.VideoStreamOption) string {
	if len(streams) == 0 {
		return ""
	}
	var b strings.Builder
	for i, opt := range streams {
		if i > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(opt.ID)
		b.WriteByte('\t')
		b.WriteString(opt.Label)
	}
	return b.String()
}

func videoAudioTracksKey(tracks []playerrpc.VideoAudioOption) string {
	if len(tracks) == 0 {
		return ""
	}
	var b strings.Builder
	for i, tr := range tracks {
		if i > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(tr.GroupID)
		b.WriteByte('\t')
		b.WriteString(tr.Label)
		b.WriteByte('\t')
		b.WriteString(tr.Spec)
	}
	return b.String()
}

func (p *Playback) videoAspect() float32 {
	_ = p.Status.Get()
	if vp := p.Video.Get(); vp != nil {
		if w, h := vp.Size(); w > 0 && h > 0 {
			return float32(w) / float32(h)
		}
	}
	return 16.0 / 9
}

func (p *Playback) FloatingVideo() {
	bar := ui.Current().TitleBar()
	ui.Shortcut(0, ui.KeySpace, p.space)
	ui.Shortcut(0, ui.KeyEscape, p.ToggleVideoWindow)
	root := ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center)).Group()
	root.Children(func() {
		ui.Box().DragWindow().Style(s.Position(s.Absolute), s.Left(0), s.Right(0), s.Top(0), s.Bottom(0)).Children(func() {
			ui.DynamicOn(p.Video.Get, func(vp *ui.VideoPlayer) {
				if vp != nil {
					ui.Video(vp).Fit(ui.Contain).Style(s.Width(s.Fill), s.Height(s.Fill)).PassThrough(true)
				}
			})
		})
		// Keep contrast over bright frames even when the pointer moves from
		// the drag surface onto the button. The cinema tools use a pale wash.
		control := func(b ui.Element) ui.Element {
			return b.Style(s.Background(s.Hex("#10121A").Alpha(.8)), s.Opacity(0),
				s.GroupHover(s.Opacity(1)), s.GroupFocusWithin(s.Opacity(1)),
				s.Hover(s.Opacity(1), s.Background(s.Hex("#282B35").Alpha(.95))),
				s.Pressed(s.Opacity(1), s.Scale(.94)), s.Cursor(s.CursorPointer),
				s.Align(s.Center), s.Justify(s.Center), ui.Animate(DeckTouch))
		}
		closeBtn := control(ui.ButtonBase().Key("player-floating-close").Label(locales.ActionClose()).OnClick(p.ToggleVideoWindow)).Group()
		closeBtn.Style(s.Position(s.Absolute), s.Top(6), s.Left(func() s.Length { return s.Px(uikit.TitleBarInset(bar.Get().Left, 6)) }), s.Width(36), s.Height(36), s.Radius(18)).
			Children(func() {
				ui.Icon(uitheme.IcCross).Style(s.FontSize(18), s.TextColor(DeckWhite), playerToolHover(uitheme.IcCross))
			})
		play := ui.ButtonBase().Label(func() string {
			if p.Playing() {
				return locales.PlayerPause()
			}
			return locales.PlayerPlay()
		}).OnClick(p.Toggle).Group().Style(s.Width(42), s.Height(42), s.Radius(21))
		control(play)
		play.Children(func() { p.transportIcon(20, DeckWhite) })
	})
}

func (a View) videoDeckContent(root ui.Element, travel *ui.Animated, header func() float32, collapse func()) {
	p := a.Player()
	c := ui.Current()
	bar := c.TitleBar()
	qualityOpen := ui.NewSignal(false)
	qualityToolOpen := ui.NewSignal(false)
	moreOpen := ui.NewSignal(false)
	captionsOpen := ui.NewSignal(false)
	videoOwnedFS := ui.NewSignal(false)
	var lastFSToggle time.Time
	closeQuality := func() {
		qualityOpen.Set(false)
		qualityToolOpen.Set(false)
	}

	ui.Watch(p.Expanded.Get, func(expanded, _ bool) {
		if !expanded {
			closeQuality()
			moreOpen.Set(false)
			captionsOpen.Set(false)
		}
	})
	ui.Watch(func() string { return p.Current().ID }, func(nextID, prevID string) {
		if nextID != prevID {
			closeQuality()
			moreOpen.Set(false)
			captionsOpen.Set(false)
		}
	})
	ui.Watch(qualityOpen.Get, func(open, _ bool) {
		if open {
			qualityToolOpen.Set(false)
			captionsOpen.Set(false)
		} else if !qualityToolOpen.Peek() {
			moreOpen.Set(false)
		}
	})
	ui.Watch(qualityToolOpen.Get, func(open, _ bool) {
		if open {
			qualityOpen.Set(false)
			captionsOpen.Set(false)
		} else if !qualityOpen.Peek() {
			moreOpen.Set(false)
		}
	})
	ui.Watch(captionsOpen.Get, func(open, _ bool) {
		if open {
			closeQuality()
		}
	})

	toggleFullscreen := func() {
		if p.ToggleFullscreen == nil {
			return
		}
		now := c.Now()
		if !lastFSToggle.IsZero() && now.Sub(lastFSToggle) < 250*time.Millisecond {
			return
		}
		lastFSToggle = now
		entering := p.Fullscreen == nil || !p.Fullscreen.Peek()
		videoOwnedFS.Set(entering)
		p.ToggleFullscreen()
	}
	exitOrCollapse := func() {
		if qualityOpen.Peek() || qualityToolOpen.Peek() {
			closeQuality()
			return
		}
		if captionsOpen.Peek() {
			captionsOpen.Set(false)
			return
		}
		if videoOwnedFS.Peek() && p.Fullscreen != nil && p.Fullscreen.Peek() && p.ToggleFullscreen != nil {
			videoOwnedFS.Set(false)
			p.ToggleFullscreen()
			return
		}
		collapse()
	}
	root.OverlayShortcut(0, ui.KeyF, toggleFullscreen).OverlayShortcut(0, ui.KeyEscape, exitOrCollapse)

	var back, mute, volume, sliderEl, qualityBtn, qualityToolBtn, ccBtn, queueBtn, pipBtn, fsBtn, surface, previewSignInBtn ui.Element
	var artistLinks []ui.Element
	artistFocused := func() bool {
		for _, el := range artistLinks {
			if el.Valid() && el.FocusVisible() {
				return true
			}
		}
		return false
	}
	previewSignInHover := ui.NewSignal(false)
	var transportBtns []ui.Element
	var chromeShown *ui.Memo[bool]

	previewIntro := ui.NewSignal(false)
	var cancelPreviewIntro func()
	armPreviewIntro := func() {
		if cancelPreviewIntro != nil {
			cancelPreviewIntro()
			cancelPreviewIntro = nil
		}
		previewIntro.Set(true)
		cancelPreviewIntro = c.After(4*time.Second, func() {
			cancelPreviewIntro = nil
			previewIntro.Set(false)
		})
	}
	ui.OnCleanup(func() {
		if cancelPreviewIntro != nil {
			cancelPreviewIntro()
			cancelPreviewIntro = nil
		}
	})
	type previewIntroKey struct {
		id       string
		quality  string
		expanded bool
	}
	readPreviewIntro := func() previewIntroKey {
		return previewIntroKey{
			id:       p.Current().ID,
			quality:  strings.ToLower(strings.TrimSpace(p.VideoQuality.Get())),
			expanded: p.Expanded.Get(),
		}
	}
	if init := ui.Untrack(readPreviewIntro); init.expanded && init.quality == "preview" && init.id != "" {
		armPreviewIntro()
	}
	ui.Watch(readPreviewIntro, func(next, prev previewIntroKey) {
		if next.expanded && next.quality == "preview" && next.id != "" {
			if !prev.expanded || prev.quality != "preview" || prev.id != next.id {
				armPreviewIntro()
			}
			return
		}
		if cancelPreviewIntro != nil {
			cancelPreviewIntro()
			cancelPreviewIntro = nil
		}
		previewIntro.Set(false)
	})

	openAccountSettings := func() {
		closeQuality()
		captionsOpen.Set(false)
		if videoOwnedFS.Peek() && p.Fullscreen != nil && p.Fullscreen.Peek() && p.ToggleFullscreen != nil {
			videoOwnedFS.Set(false)
			p.ToggleFullscreen()
		}
		p.Expanded.Set(false)
		a.GoSettings("account")
	}

	// Pure dark cinema canvas behind the video frame.
	ui.Box().Key("player-video-bg").Style(
		s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0),
		s.Background(s.Hex("#08090D")),
		ui.LiveOpacity(func() float32 { return textmorph.Unit(travel.Get() / deckOpaqueAt) }),
	)

	// Right-side queue drawer reveal (matches audio deck's 440ms reveal curve).
	// Below 700 DIP, the queue renders as a full-width overlay instead of
	// squeezing the stage and bottom capsule.
	queueOpen := func() bool { return p.Pane.Get() == QueuePane }
	queueOverlay := func() bool { return c.Size().Get().Width < 700 }
	hideStageForQueue := func() bool { return queueOverlay() && queueOpen() }
	ui.Watch(hideStageForQueue, func(hidden, _ bool) {
		if hidden {
			closeQuality()
			captionsOpen.Set(false)
		}
	})
	split := a.DeckReveal(queueOpen, 440*time.Millisecond, ui.CubicBezier(.32, 0, .28, 1))
	drawerW := func() float32 {
		w := c.Size().Get().Width
		if w < 700 {
			return w
		}
		return min(360, max(280, w*0.28))
	}
	stageSplitRight := func() float32 {
		if queueOverlay() {
			return 0
		}
		return drawerW() * split()
	}
	stageW := func() float32 {
		return max(0, c.Size().Get().Width-stageSplitRight())
	}
	stageRight := func() s.Length { return s.Px(stageSplitRight()) }
	// Move one live surface all the way back to its slot. With the sidebar
	// hidden, use the title player's cover or fade into the page instead.
	ui.Watch(func() bool { return travel.Get() > 0 }, func(on, _ bool) { p.Present.Set(on) })
	ui.OnCleanup(func() { p.Present.Set(false) })
	origin := func() ui.Rect {
		if p.VideoOrigin.Valid() {
			return p.VideoOrigin.Bounds()
		}
		if p.Origin.Valid() {
			return p.Origin.Bounds()
		}
		return ui.Rect{}
	}
	stage := func() ui.Rect {
		size := c.Size().Get()
		to := ui.Rect{W: size.Width - stageSplitRight(), H: size.Height}
		k := travel.Get()
		if k >= 1 {
			return to
		}
		from := origin()
		if from.W <= 0 || from.H <= 0 {
			return to
		}
		return ui.Rect{X: from.X * (1 - k), Y: from.Y * (1 - k), W: textmorph.Lerp(from.W, to.W, k), H: textmorph.Lerp(from.H, to.H, k)}
	}
	capsuleWidth := func() float32 {
		return min(680, max(240, stageW()-24))
	}
	// Below 600 DIP, wrap Row 2 in place into centered transport + volume/tools
	// rows so every control keeps its mounted identity and stays inside the viewport.
	compact := func() bool { return capsuleWidth() < 600 }
	const sideZoneW = float32(172)
	hudOverlayBottom := func(desktop float32) s.Length {
		var extra float32
		if NarrowPlayer(c.Size().Get()) {
			extra += 20
		}
		if compact() {
			extra += 44
		}
		if extra == 0 {
			return s.Px(desktop)
		}
		return s.Px(max(desktop+extra, 142+extra))
	}

	// Main video stage + optional right queue drawer.
	ui.Box().Key("player-video-body").Style(
		s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0),
	).Children(func() {
		// Full-bleed video canvas preserving original aspect ratio (never cropped).
		surface = ui.ButtonBase().Key("player-video-surface").IgnoreInput(hideStageForQueue).AccessHidden(hideStageForQueue).Label(func() string {
			if p.Playing() {
				return locales.PlayerPause()
			}
			return locales.PlayerPlay()
		}).OnClick(func() {
			if qualityOpen.Peek() || qualityToolOpen.Peek() || captionsOpen.Peek() {
				closeQuality()
				captionsOpen.Set(false)
				return
			}
			p.Toggle()
		}).Style(
			s.Position(s.Absolute),
			s.Left(func() s.Length { return s.Px(stage().X) }), s.Top(func() s.Length { return s.Px(stage().Y) }),
			s.Width(func() s.Length { return s.Px(stage().W) }), s.Height(func() s.Length { return s.Px(stage().H) }),
			s.Radius(func() float32 { return (uitheme.RadiusControl - 2) * (1 - travel.Get()) }),
			ui.LiveOpacity(func() float32 {
				k := travel.Get()
				if k == 0 || !p.VideoOrigin.Valid() {
					return textmorph.Unit(k / deckOpaqueAt)
				}
				return 1
			}),
			s.Align(s.Center), s.Justify(s.Center),
			s.Overflow(s.Clip),
		)
		surface.Children(func() {
			ui.DynamicOn(p.mainVideo, func(vp *ui.VideoPlayer) {
				if vp != nil {
					ui.Video(vp).Fit(ui.Contain).Style(s.Width(s.Fill), s.Height(s.Fill))
				}
			})
			// Calm frameless slow-buffering hint (shared with deckSlowNotice in the
			// audio player — no center spinner ring during normal loads).
			ui.Show(func() bool {
				return !p.VideoFloating.Get() && p.Status.Get().Failure == ""
			}, func() {
				a.slowBufferingNotice("player-video-slow-notice", s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0))
			})
			// Center diagnostic overlay on video playback failure so the user
			// sees the real reason (e.g. missing GStreamer plugin) instead of a
			// dead black stage.
			ui.Show(func() bool {
				return !p.VideoFloating.Get() && p.failed()
			}, func() {
				ui.Column().Key("player-video-error-overlay").Style(
					s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0),
					s.Align(s.Center), s.Justify(s.Center), s.Gap(10), s.Padding(0, 32),
				).Children(func() {
					ui.Icon(uitheme.IcWarn).Style(s.FontSize(30), s.TextColor(s.Hex("#ffd4c8")))
					ui.Text(p.artistOrError).Style(
						s.FontSize(15), s.FontWeight(650), s.TextColor(DeckWhite.Alpha(.94)),
						s.TextAlign(s.Center), s.MaxWidth(520),
					)
					ui.Show(func() bool {
						return p.VideoErrorDetail != nil && p.VideoErrorDetail.Get() != ""
					}, func() {
						ui.Text(func() string {
							if p.VideoErrorDetail == nil {
								return ""
							}
							return p.VideoErrorDetail.Get()
						}).Style(
							s.FontSize(12), s.TextColor(DeckMuted), s.TextAlign(s.Center),
							s.MaxWidth(520), s.MaxLines(2), s.Ellipsis("…"),
						)
					})
				})
			})
		})

		// Sliding right queue drawer (full-width overlay when narrow).
		ui.Show(func() bool { return split() > 0.005 }, func() {
			ui.Column().Key("player-video-queue").IgnoreInput(func() bool { return !queueOpen() }).AccessHidden(func() bool { return !queueOpen() }).Style(
				s.Position(s.Absolute), s.Right(0),
				s.Width(func() s.Length { return s.Px(drawerW()) }),
				s.Dynamic(func() s.Attr {
					if queueOverlay() {
						return s.Of(s.Top(0), s.Bottom(0), s.Padding(header()+8, 16, 24, 16), s.Background(s.Hex("#08090D").Alpha(.94)))
					}
					return s.Of(s.Top(s.Px(header()+8)), s.Bottom(24), s.Padding(0, 20, 0, 12), s.Background(s.Transparent))
				}),
				ui.LivePose(func() s.Transform { return s.Transform{X: (1 - split()) * drawerW()} }),
				ui.LiveOpacity(func() float32 { return textmorph.Smoothstep(0.15, 1, split()) * travel.Get() }),
			).Children(a.PlayerQueue)
		})
	})

	// Persistent full-width top window drag strip (behind head's controls and
	// independent of idle fade, matching audio Now Playing).
	ui.Box().Key("player-video-drag-strip").Style(
		s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0),
		s.Height(func() s.Length { return s.Px(header()) }),
	).DragWindow()

	// Top-left floating bar: Liquid Glass collapse pill + title/artist pill.
	headPad := func(inset float32) float32 {
		base := float32(20)
		if queueOverlay() {
			base = 12
		}
		return max(base, inset+uikit.CaptionGap)
	}
	headGlassPill := func() ui.Element {
		el := GlassRow().Style(
			s.NoShrink(true),
			s.BorderWidth(1), s.BorderColor(DeckWhite.Alpha(.17)),
			s.Shadow(s.BoxShadow{Y: 6, Blur: 18, Color: s.RGBA(0, 0, 0, .28)}),
		)
		a.deckPopoverSurface(el)
		return el
	}
	head := ui.Row().Key("player-video-head").PassThrough(true).Style(
		s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0),
		s.Height(func() s.Length { return s.Px(header()) }),
		s.PaddingStart(func() float32 { return headPad(bar.Get().Left) }),
		s.PaddingEnd(func() float32 { return headPad(bar.Get().Right) }),
		s.Align(s.Center), s.Gap(10),
	)
	deckPart(head, travel, .48, -10).Children(func() {
		headGlassPill().Children(func() {
			back = DeckTool("collapse", locales.PlayerCollapse(), uitheme.IcChevron, nil, exitOrCollapse)
		})

		titlePill := ui.Row().Key("player-video-title-pill").
			PassThrough(func() bool { return chromeShown != nil && !chromeShown.Get() }).
			Style(
				s.Height(deckCapsule), s.Radius(deckCapsule/2), s.Padding(0, 14, 0, 14),
				s.Align(s.Center), s.Gap(6), s.Overflow(s.Clip), s.Shrink(1), s.MinWidth(0),
				s.MaxWidth(func() s.Length {
					w := c.Size().Get().Width
					if !queueOverlay() {
						return s.Px(min(680, max(240, w-140)))
					}
					reserved := headPad(bar.Get().Left) + headPad(bar.Get().Right) + deckCapsule + 10
					if hideStageForQueue() {
						reserved += deckCapsule + 20
					}
					return s.Px(min(680, max(80, w-reserved)))
				}),
				s.BorderWidth(1), s.BorderColor(DeckWhite.Alpha(.17)),
				s.Shadow(s.BoxShadow{Y: 6, Blur: 18, Color: s.RGBA(0, 0, 0, .28)}),
			)
		a.deckPopoverSurface(titlePill)
		titlePill.Children(func() {
			ui.Text(func() string { return p.Current().Title }).Style(
				s.FontSize(13.5), s.FontWeight(600), s.TextColor(DeckWhite),
				s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0),
			)
			ui.Show(func() bool { return p.Current().Artist != "" && !p.failed() }, func() {
				ui.Text("·").Style(s.FontSize(12.5), s.TextColor(DeckWhite.Alpha(0.45)), s.NoShrink(true))
				resolved := a.ResolveTrackCredits(p.Current)
				bylineMemo := ui.NewMemoFunc(func() uikit.ArtistByline {
					return uikit.TrackArtistByline(resolved())
				}, uikit.ArtistByline.Equal)
				artistTextStyle := s.Of(s.FontSize(12.5), s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0))
				ui.Dynamic(func() {
					artistLinks = artistLinks[:0]
					b := bylineMemo.Get()
					a.PlayerArtistLinks("player-video-artist", b, artistTextStyle, s.Of(s.Shrink(1), s.MinWidth(0)), true,
						func() bool { return chromeShown != nil && !chromeShown.Get() },
						func(cr client.ArtistCredit) {
							qualityOpen.Set(false)
							captionsOpen.Set(false)
							if videoOwnedFS.Peek() && p.Fullscreen != nil && p.Fullscreen.Peek() && p.ToggleFullscreen != nil {
								videoOwnedFS.Set(false)
								p.ToggleFullscreen()
							}
							p.Expanded.Set(false)
							a.OpenArtistDirect(client.SearchHit{Type: "artist", ID: cr.ID, Name: cr.Name}, b.Storefront)
						},
						func(el ui.Element) {
							artistLinks = append(artistLinks, el)
							ui.OnCleanup(func() {
								for i, x := range artistLinks {
									if x == el {
										artistLinks = append(artistLinks[:i], artistLinks[i+1:]...)
										return
									}
								}
							})
						})
				})
			})
			ui.Show(func() bool { return p.failed() }, func() {
				ui.Text("·").Style(s.FontSize(12.5), s.TextColor(DeckWhite.Alpha(0.45)), s.NoShrink(true))
				ui.Text(p.artistOrError).Style(
					s.FontSize(12.5), s.TextColor(s.Hex("#ffe2d9")),
					s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0),
				)
			})
		})
		ui.Show(hideStageForQueue, func() {
			ui.Spacer().PassThrough(true)
			headGlassPill().Children(func() {
				DeckTool("video-queue-close", locales.PlayerQueue(), uitheme.IcQueue, queueOpen, func() { p.TogglePane(QueuePane) })
			})
		})
	})

	// Floating bottom Liquid Glass cinema capsule (aligned with main audio & spatial HUDs).
	foot := ui.Row().Key("player-video-foot").Style(
		s.Position(s.Absolute), s.Left(0), s.Right(stageRight), s.Bottom(22),
		s.Justify(s.Center), s.Align(s.End),
	).PassThrough(true).Hidden(hideStageForQueue).IgnoreInput(hideStageForQueue).AccessHidden(hideStageForQueue)
	deckPart(foot, travel, .6, 10).Children(func() {
		capsule := ui.Column().Key("player-video-capsule").Style(
			s.Width(func() s.Length { return s.Px(capsuleWidth()) }),
			s.Dynamic(func() s.Attr {
				if compact() {
					return s.Padding(10, 14, 10, 14)
				}
				return s.Padding(10, 18, 10, 18)
			}),
			s.Gap(6), s.Radius(22),
			s.BorderWidth(1), s.BorderColor(DeckWhite.Alpha(.17)),
			s.Shadow(s.BoxShadow{Y: 8, Blur: 24, Color: s.RGBA(0, 0, 0, .34)}),
		)
		a.deckPopoverSurface(capsule)
		capsule.Children(func() {
			// Row 1: full-width seekable timeline + centered quality badge between timestamps
			// (matching playingDeck's exact elapsed | qualityBadge | remaining rhythm).
			var elapsed, remaining func() string
			ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
				ui.Row().Style(s.Width(s.Fill)).Children(func() {
					sliderEl, elapsed, remaining = p.PlayerSlider(fullTimeline)
				})
				ui.Row().Style(s.Width(s.Fill), s.Height(24), s.Align(s.Center)).Children(func() {
					clock := s.Of(s.Grow(1), s.Basis(0), s.MinWidth(0), s.SingleLine(true), s.TextColor(DeckMuted))
					uikit.MonoFn(elapsed, 11.5).Style(clock)
					qualityBtn = a.videoQualityBadge(qualityOpen, moreOpen, openAccountSettings)
					uikit.MonoFn(remaining, 11.5).Style(clock, s.TextAlign(s.End))
				})
			})

			// Row 2: symmetric 3-zone controls on desktop (Play/Pause dead-center),
			// wrapping in place into transport + volume/tools rows when narrow.
			ui.Row().Style(
				s.Width(s.Fill), s.Align(s.Center), s.AlignContent(s.Center),
				s.Dynamic(func() s.Attr {
					if compact() {
						return s.Of(s.Height(s.Auto), s.Wrap(true), s.GapX(8), s.GapY(4))
					}
					return s.Of(s.Height(38), s.Wrap(false), s.Gap(8))
				}),
			).Children(func() {
				ui.Row().Style(s.Align(s.Center), s.Height(38), s.Dynamic(func() s.Attr {
					if compact() {
						return s.Of(s.Order(1), s.Grow(1), s.Basis(0), s.MinWidth(0))
					}
					return s.Of(s.Order(0), s.Width(sideZoneW), s.NoShrink(true))
				})).Children(func() {
					mute, volume = p.volumeRow(true)
				})
				ui.Row().Style(s.Align(s.Center), s.Justify(s.Center), s.Dynamic(func() s.Attr {
					if compact() {
						return s.Of(s.Order(-1), s.Width(s.Fill), s.Height(40), s.NoShrink(true))
					}
					return s.Of(s.Order(0), s.Grow(1), s.Basis(0), s.MinWidth(0), s.Height(38))
				})).Children(func() {
					transportBtns = p.transportControls(transportSpec{
						edge: 34, center: 40, skip: 19, main: 22,
						ink: DeckWhite, modes: true, gap: 4, grow: true,
					})
				})
				ui.Row().Style(s.Align(s.Center), s.Justify(s.End), s.Gap(2), s.NoShrink(true), s.Height(38), s.Dynamic(func() s.Attr {
					if compact() {
						return s.Of(s.Order(2), s.Width(s.Auto))
					}
					return s.Of(s.Order(0), s.Width(sideZoneW))
				})).Children(func() {
					ccBtn = a.videoCaptionsTool(captionsOpen, qualityOpen)

					qualityToolBtn = a.videoQualityTool(qualityToolOpen, moreOpen, openAccountSettings)

					queueBtn = DeckTool("queue", locales.PlayerQueue(), uitheme.IcQueue, queueOpen, func() {
						closeQuality()
						captionsOpen.Set(false)
						p.TogglePane(QueuePane)
					})

					if p.ToggleVideoWindow != nil {
						pipDisabled := func() bool {
							vp := p.Video.Get()
							return vp == nil || !vp.Ready()
						}
						pipBtn = DeckTool("pip", locales.PlayerPiP(), icPiP, p.VideoFloating.Get, func() {
							closeQuality()
							captionsOpen.Set(false)
							p.ToggleVideoWindow()
						}).Disabled(pipDisabled).Style(s.When(pipDisabled, s.Opacity(.35)))
					}

					fsActive := func() bool { return p.Fullscreen != nil && p.Fullscreen.Get() }
					fsLabel := func() string {
						if fsActive() {
							return locales.PlayerExitFullscreen()
						}
						return locales.PlayerFullscreen()
					}
					fsBtn = transportTarget(ui.ButtonBase().Key("player-fullscreen").Label(fsLabel).Checked(fsActive).OnClick(toggleFullscreen), deckButton)
					fsBtn.Children(func() {
						ui.Icon(func() *ui.SVG {
							if fsActive() {
								return icFullscreenExit
							}
							return icFullscreen
						}).Style(s.FontSize(18), s.TextColor(DeckWhite), transportHover())
					})
				})
			})
		})
	})

	// Cinema closed-caption / subtitle overlay above the bottom HUD.
	a.videoSubtitleOverlay(stageRight, stageW, hideStageForQueue, func() s.Length { return hudOverlayBottom(128) })

	// Liquid Glass preview notice above the bottom HUD when playback degraded
	// to Apple's cleartext preview (e.g. remote-wrapper-only or signed-out mode).
	previewNotice := ui.Row().Key("player-video-preview-notice").Style(
		s.Position(s.Absolute), s.Left(0), s.Right(stageRight),
		s.Bottom(func() s.Length { return hudOverlayBottom(162) }),
		s.Padding(0, 16), s.Justify(s.Center),
	).PassThrough(true)
	deckPart(previewNotice, travel, .55, 8).Children(func() {
		ui.DynamicOn(func() string {
			if hideStageForQueue() || p.VideoFloating.Get() || p.VideoSwitchFailed.Get() || p.failed() || qualityOpen.Get() || qualityToolOpen.Get() || captionsOpen.Get() {
				return ""
			}
			return a.VideoPreviewReason()
		}, func(reason string) {
			if reason == "" {
				return
			}
			pill, btn := a.VideoPreviewNoticePill(reason, stageW, func() bool {
				return chromeShown != nil && !chromeShown.Get()
			}, func(in bool) {
				previewSignInHover.Set(in)
			}, openAccountSettings)
			_ = pill
			if btn.Valid() {
				previewSignInBtn = btn
				ui.OnCleanup(func() {
					if previewSignInBtn == btn {
						previewSignInBtn = ui.Element{}
						previewSignInHover.Set(false)
					}
				})
			}
		})
	})

	// Liquid Glass transient toast when an explicit stream switch fails.
	ui.Show(func() bool { return p.VideoSwitchFailed.Get() && !hideStageForQueue() }, func() {
		ui.OnCleanup(c.After(3*time.Second, func() { p.VideoSwitchFailed.Set(false) }))
		ui.Row().Style(
			s.Position(s.Absolute), s.Left(0), s.Right(stageRight),
			s.Bottom(func() s.Length { return hudOverlayBottom(142) }),
			s.Padding(0, 16), s.Justify(s.Center),
		).PassThrough(true).Children(func() {
			toast := ui.Row().Style(
				s.Height(32), s.Padding(0, 14), s.Radius(16), s.Align(s.Center),
				s.MaxWidth(func() s.Length { return s.Px(max(120, stageW()-32)) }),
				s.BorderWidth(1), s.BorderColor(DeckWhite.Alpha(.17)),
				s.Shadow(s.BoxShadow{Y: 6, Blur: 18, Color: s.RGBA(0, 0, 0, .28)}),
				a.FadePresence(),
			)
			a.deckPopoverSurface(toast)
			toast.Children(func() {
				ui.Text(func() string {
					if p.VideoSwitchError != nil {
						if msg := p.VideoSwitchError.Get(); msg != "" {
							return msg
						}
					}
					return locales.PlayerVideoUnavailable()
				}).Style(s.FontSize(12), s.TextColor(DeckWhite), s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0))
			})
		})
	})

	// Auto-fade top-left header and bottom floating capsule while playing,
	// registering every interactive leaf so focus keeps chrome awake and faded
	// buttons pass pointer hits cleanly to the video stage.
	keepChrome := func() bool {
		return qualityOpen.Get() || qualityToolOpen.Get() || captionsOpen.Get() || queueOpen() || previewIntro.Get() || p.VideoSwitching.Get() || p.failed() || !p.Playing() || p.Status.Get().Loading || artistFocused() || previewSignInHover.Get() || (previewSignInBtn.Valid() && previewSignInBtn.FocusVisible())
	}
	controls := make([]ui.Element, 0, 16)
	controls = append(controls, back, mute, volume, sliderEl, queueBtn, fsBtn)
	if qualityBtn.Valid() {
		controls = append(controls, qualityBtn)
	}
	if qualityToolBtn.Valid() {
		controls = append(controls, qualityToolBtn)
	}
	if ccBtn.Valid() {
		controls = append(controls, ccBtn)
	}
	if pipBtn.Valid() {
		controls = append(controls, pipBtn)
	}
	controls = append(controls, transportBtns...)
	var fade s.Attr
	fade, chromeShown = a.deckEdgeFadeState(root, keepChrome, controls...)
	active, hidden := c.WindowActive(), c.WindowHidden()
	stageCursor := func() s.CursorShape {
		if p.Expanded.Get() && p.Current().IsVideo && active.Get() && !hidden.Get() && !chromeShown.Get() {
			return s.CursorNone
		}
		return s.CursorDefault
	}
	root.Style(s.Cursor(stageCursor))
	surface.Style(s.Cursor(stageCursor))
	head.Style(fade)
	previewNotice.Style(fade)
	foot.Style(fade)
}

func (a View) VideoPreviewReason() string {
	p := a.Player()
	if p == nil || !strings.EqualFold(strings.TrimSpace(p.VideoQuality.Get()), "preview") {
		return ""
	}
	if p.VideoFallbackReason != nil {
		if r := strings.TrimSpace(p.VideoFallbackReason.Get()); r != "" {
			return r
		}
	}
	if !a.MvSupported() {
		return "account"
	}
	return "unavailable"
}

func videoPreviewReasonText(reason string) string {
	switch reason {
	case "account":
		return locales.PlayerVideoPreviewAccount()
	case "browser":
		return locales.PlayerVideoPreviewBrowser()
	default:
		return locales.PlayerVideoPreviewUnavailable()
	}
}

func (a View) VideoPreviewNoticePill(reason string, stageW func() float32, passThrough func() bool, onHover func(bool), onSignIn func()) (pill, signInBtn ui.Element) {
	showSignIn := reason == "account"
	pill = ui.Row().Key("player-video-preview-pill").
		PassThrough(passThrough).
		Style(
			s.Height(34), s.Radius(17),
			s.Align(s.Center), s.Gap(8),
			s.MaxWidth(func() s.Length { return s.Px(max(120, stageW()-32)) }),
			s.BorderWidth(1), s.BorderColor(DeckWhite.Alpha(.17)),
			s.Shadow(s.BoxShadow{Y: 6, Blur: 18, Color: s.RGBA(0, 0, 0, .28)}),
			a.FadePresence(),
		)
	if showSignIn {
		// 1px border + 4px inset = 5px visual margin on top/right/bottom;
		// inner Fill-height button (24px) gets R = 17 - 5 = 12 for concentric geometry.
		pill.Style(s.Padding(4, 4, 4, 12))
	} else {
		pill.Style(s.Padding(0, 14, 0, 12))
	}
	a.deckPopoverSurface(pill)
	pill.Children(func() {
		ui.Icon(uitheme.IcInfo).Style(s.FontSize(13.5), s.TextColor(DeckWhite.Alpha(.84)), s.NoShrink(true))
		msg := videoPreviewReasonText(reason)
		ui.Text(msg).TooltipTruncated().Style(
			s.FontSize(12), s.FontWeight(550), s.TextColor(DeckWhite),
			s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0),
		)
		if showSignIn {
			signInBtn = ui.ButtonBase().Key("player-video-preview-signin").
				Label(locales.PlayerVideoPreviewSignIn()).
				PassThrough(passThrough).
				OnHover(onHover).
				OnClick(onSignIn).
				Style(
					s.Height(s.Fill), s.Radius(12), s.Padding(0, 11),
					s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
					s.Background(DeckWhite.Alpha(.16)),
					s.Hover(s.Background(DeckWhite.Alpha(.26))),
					s.Pressed(s.Scale(.97)),
					s.Cursor(s.CursorPointer), ui.Animate(DeckTouch),
				)
			signInBtn.Children(func() {
				ui.Text(locales.PlayerVideoPreviewSignIn()).Style(
					s.FontSize(11.5), s.FontWeight(600), s.TextColor(DeckWhite), s.SingleLine(true),
				)
			})
		}
	})
	return pill, signInBtn
}

func hasVideoQualityChoices(p *Playback) bool {
	return p.VideoQuality.Get() != "" || p.VideoStreamID.Get() != "" || len(p.VideoStreams.Get()) > 0 || len(p.VideoQualities.Get()) > 0
}

func (a View) videoQualityPopover(trigger ui.Element, open, moreOpen *ui.Signal[bool], key string, align s.Alignment, offset float32, openAccountSettings func()) {
	a.deckStreamPopover(trigger, open, key, ui.Placement{Side: ui.SideTop, Align: align, Offset: offset, EdgeMargin: 12}, func() {
		ui.Show(moreOpen.Get, func() {
			a.videoStreamMoreMenu(open, func() { moreOpen.Set(false) })
		}, func() {
			a.videoStreamOuterMenu(open, func() { moreOpen.Set(true) }, openAccountSettings)
		})
	})
}

func (a View) videoQualityTool(open, moreOpen *ui.Signal[bool], openAccountSettings func()) ui.Element {
	p := a.Player()
	hasAny := func() bool { return hasVideoQualityChoices(p) }
	btn := DeckTool("video-quality-tool", locales.PlayerVideoQuality(), uitheme.IcSliders, open.Get, func() {
		p.VideoSwitchFailed.Set(false)
		if !open.Peek() && p.LoadVideoChoices != nil {
			p.LoadVideoChoices()
		}
		open.Set(!open.Peek())
	}).Hidden(func() bool { return !hasAny() }).PassThrough(func() bool { return !hasAny() })

	a.videoQualityPopover(btn, open, moreOpen, "player-video-quality-tool-menu", s.End, 84, openAccountSettings)
	return btn
}

func (a View) videoQualityBadge(open, moreOpen *ui.Signal[bool], openAccountSettings func()) ui.Element {
	p := a.Player()
	type badge struct {
		text string
		gold bool
	}
	hasAny := func() bool { return hasVideoQualityChoices(p) }
	trigger := ui.ButtonBase().Key("player-video-quality").Label(locales.PlayerVideoQuality()).OnClick(func() {
		p.VideoSwitchFailed.Set(false)
		if !open.Peek() && p.LoadVideoChoices != nil {
			p.LoadVideoChoices()
		}
		open.Set(!open.Peek())
	}).Group().Style(
		s.Height(24), s.MinWidth(48), s.Padding(0, 10), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center),
		s.Cursor(s.CursorPointer),
		s.When(func() bool { return !hasAny() }, s.Opacity(0)),
	).PassThrough(func() bool { return !hasAny() })
	trigger.Children(func() {
		// Scale the inner visual wrapper so PopoverBase's anchor (trigger)
		// keeps untransformed bounds during press/release and never bobs.
		ui.Box().Style(
			s.Align(s.Center), s.Justify(s.Center),
			s.GroupPressed(s.Scale(.97)), ui.Animate(DeckTouch),
		).Children(func() {
			ui.DynamicOn(func() badge {
				lbl, gold := videoStreamTriggerBadge(p.VideoQuality.Get(), p.VideoStreamID.Get(), p.VideoStreams.Get())
				return badge{text: lbl, gold: gold}
			}, func(b badge) {
				ui.Row().Style(uikit.StTagBase, s.When(p.VideoSwitching.Get, s.Opacity(.52))).Children(func() {
					if !b.gold {
						uikit.TagText(b.text, DeckMuted)
						return
					}
					goldTagText(b.text)
				})
			})
		})
	})

	a.videoQualityPopover(trigger, open, moreOpen, "player-video-quality-menu", s.Center, 54, openAccountSettings)

	return trigger
}

func (a View) videoStreamOuterMenu(open *ui.Signal[bool], openMore, openAccountSettings func()) {
	c := ui.Current()
	p := a.Player()
	menuMaxW := func() float32 { return max(120, c.Size().Get().Width-36) }
	type outerKey struct {
		streamsSig    string
		tiersSig      string
		audioSig      string
		activeID      string
		activeQ       string
		activeAG      string
		previewReason string
		switching     bool
		loading       bool
	}
	keyFn := func() outerKey {
		return outerKey{
			streamsSig:    videoStreamsKey(p.VideoStreams.Get()),
			tiersSig:      strings.Join(p.VideoQualities.Get(), ","),
			audioSig:      videoAudioTracksKey(p.VideoAudioTracks.Get()),
			activeID:      p.VideoStreamID.Get(),
			activeQ:       p.VideoQuality.Get(),
			activeAG:      p.VideoAudioGroup.Get(),
			previewReason: a.VideoPreviewReason(),
			switching:     p.VideoSwitching.Get(),
			loading:       p.VideoChoicesLoading.Get(),
		}
	}
	ui.DynamicOn(keyFn, func(ok outerKey) {
		streams := p.VideoStreams.Peek()
		audioTracks := p.VideoAudioTracks.Peek()
		ui.Column().Style(
			s.MinWidth(func() s.Length { return s.Px(min(272, menuMaxW())) }),
			s.MaxWidth(func() s.Length { return s.Px(menuMaxW()) }),
			s.Overflow(s.Clip), s.Gap(2),
		).Children(func() {
			if len(streams) > 0 {
				primary, extra := partitionVideoStreams(streams, ok.activeID)
				for _, opt := range primary {
					item := opt
					title, spec := videoStreamTitleAndSpec(item, false)
					isActive := (ok.activeID != "" && ok.activeID == item.ID) || (ok.activeID == "" && (strings.EqualFold(ok.activeQ, item.Quality) || (item.Protocol == "local" && strings.EqualFold(ok.activeQ, "local"))))
					isSwitching := ok.switching && isActive
					a.deckStreamRow(deckStreamRowSpec{
						key:       "video-stream-" + item.ID,
						isLocal:   item.Protocol == "local",
						title:     title,
						spec:      spec,
						active:    isActive,
						switching: isSwitching,
						onClick: func() {
							open.Set(false)
							if p.SwitchVideoQuality != nil && (!isActive || ok.switching) {
								p.SwitchVideoQuality(item.ID)
							}
						},
					})
				}

				// Orthogonal audio track selector: shown only when the active
				// HLS stream offers >= 2 distinct audio codecs (e.g. Atmos / AC-3 / AAC).
				isHLS := strings.HasPrefix(ok.activeID, "hls:") || ok.activeAG != ""
				if isHLS && len(audioTracks) >= 2 && p.SwitchVideoAudio != nil {
					deckStreamDivider()
					ui.Text(locales.FieldMVAudioLabel()).Style(
						s.Padding(2, 10), s.FontSize(11), s.FontWeight(550), s.TextColor(DeckWhite.Alpha(.50)), s.SingleLine(true),
					)
					for _, tr := range audioTracks {
						audio := tr
						activeAudio := strings.EqualFold(ok.activeAG, audio.GroupID)
						switchingAudio := ok.switching && activeAudio
						a.deckStreamRow(deckStreamRowSpec{
							key:       "video-audio-" + audio.GroupID,
							title:     audio.Label,
							spec:      audio.Spec,
							active:    activeAudio,
							switching: switchingAudio,
							onClick: func() {
								open.Set(false)
								if !activeAudio || ok.switching {
									p.SwitchVideoAudio(audio.GroupID)
								}
							},
						})
					}
				}

				if len(extra) > 0 || ok.loading {
					a.deckStreamMoreButton("player-video-more", len(extra), ok.loading, openMore)
				}
				return
			}

			// Fallback tier list when only VideoQualities is populated (e.g. legacy callers/tests).
			if ok.tiersSig == "" {
				if ok.previewReason != "" {
					ui.Row().Key("video-preview-menu-info").Style(s.Padding(6, 10), s.Gap(8), s.Align(s.Center)).Children(func() {
						ui.Icon(uitheme.IcInfo).Style(s.FontSize(13), s.TextColor(DeckWhite.Alpha(.78)), s.NoShrink(true))
						ui.Text(videoPreviewReasonText(ok.previewReason)).TooltipTruncated().Style(
							s.FontSize(12), s.TextColor(DeckWhite.Alpha(.88)),
							s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0),
						)
					})
					if ok.previewReason == "account" && openAccountSettings != nil {
						deckStreamDivider()
						a.deckStreamRow(deckStreamRowSpec{
							key:   "video-preview-menu-signin",
							title: locales.PlayerVideoPreviewSignIn(),
							onClick: func() {
								open.Set(false)
								openAccountSettings()
							},
						})
					}
				}
				return
			}
			tiers := strings.Split(ok.tiersSig, ",")
			for _, tier := range tiers {
				t := tier
				isActive := strings.EqualFold(ok.activeQ, t)
				isSwitching := ok.switching && isActive
				a.deckStreamRow(deckStreamRowSpec{
					key:       "video-tier-" + t,
					isLocal:   t == "local",
					title:     videoQualityBadgeLabel(t),
					active:    isActive,
					switching: isSwitching,
					onClick: func() {
						open.Set(false)
						if p.SwitchVideoQuality != nil && (!isActive || ok.switching) {
							p.SwitchVideoQuality(t)
						}
					},
				})
			}
			if ok.tiersSig == "local" {
				ui.Row().Style(s.Height(28), s.Align(s.Center), s.Padding(0, 10), s.Gap(6)).Children(func() {
					if ok.loading {
						ui.Text(locales.PlayerOnline()).Style(s.FontSize(11.5), s.TextColor(DeckMuted))
						ui.Spinner().Style(s.FontSize(11.5), s.TextColor(DeckMuted))
					} else {
						ui.Text(locales.PlayerVideoUnavailable()).Style(s.FontSize(11.5), s.TextColor(DeckMuted))
					}
				})
			}
		})
	})
}

func (a View) videoStreamMoreMenu(open *ui.Signal[bool], goBack func()) {
	c := ui.Current()
	p := a.Player()
	type moreKey struct {
		streamsSig string
		activeID   string
		activeQ    string
		switching  bool
	}
	keyFn := func() moreKey {
		return moreKey{
			streamsSig: videoStreamsKey(p.VideoStreams.Get()),
			activeID:   p.VideoStreamID.Get(),
			activeQ:    p.VideoQuality.Get(),
			switching:  p.VideoSwitching.Get(),
		}
	}
	ui.DynamicOn(keyFn, func(mk moreKey) {
		streams := p.VideoStreams.Peek()
		ui.Column().Style(
			s.Width(func() s.Length { return s.Px(max(120, min(368, c.Size().Get().Width-36))) }),
			s.Overflow(s.Clip), s.Gap(2),
		).Children(func() {
			a.deckStreamMoreHeader("player-video-more-back", goBack)
			ui.Box().Style(s.Height(1), s.Margin(2, 6), s.Background(DeckWhite.Alpha(.10)))
			ui.ScrollView().Style(s.Width(s.Fill), s.MaxHeight(300)).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
					for _, opt := range streams {
						item := opt
						title, spec := videoStreamTitleAndSpec(item, true)
						isActive := (mk.activeID != "" && mk.activeID == item.ID) || (mk.activeID == "" && (strings.EqualFold(mk.activeQ, item.Quality) || (item.Protocol == "local" && strings.EqualFold(mk.activeQ, "local"))))
						isSwitching := mk.switching && isActive
						a.deckStreamRow(deckStreamRowSpec{
							key:       "video-more-" + item.ID,
							isLocal:   item.Protocol == "local",
							title:     title,
							spec:      spec,
							active:    isActive,
							switching: isSwitching,
							onClick: func() {
								open.Set(false)
								if p.SwitchVideoQuality != nil && (!isActive || mk.switching) {
									p.SwitchVideoQuality(item.ID)
								}
							},
						})
					}
				})
			})
		})
	})
}

func (a View) videoCaptionsTool(open, qualityOpen *ui.Signal[bool]) ui.Element {
	p := a.Player()
	hasSubs := func() bool { return len(p.VideoSubtitles.Get()) > 0 }
	active := func() bool { return p.VideoSubtitleID.Get() != "" }

	btn := DeckTool("captions", locales.PlayerCaptions(), icCaptions, active, func() {
		qualityOpen.Set(false)
		if len(p.VideoSubtitles.Peek()) == 0 {
			return
		}
		open.Set(!open.Peek())
	}).Hidden(func() bool { return !hasSubs() }).PassThrough(func() bool { return !hasSubs() })

	a.deckStreamPopover(btn, open, "player-video-captions-menu", ui.Placement{Side: ui.SideTop, Align: s.End, Offset: 14, EdgeMargin: 12}, func() {
		type capKey struct {
			sig    string
			active string
		}
		ui.DynamicOn(func() capKey {
			subs := p.VideoSubtitles.Get()
			var b strings.Builder
			for _, sub := range subs {
				b.WriteString(sub.ID)
				b.WriteByte('|')
			}
			return capKey{sig: b.String(), active: p.VideoSubtitleID.Get()}
		}, func(ck capKey) {
			subs := p.VideoSubtitles.Peek()
			a.deckStreamRow(deckStreamRowSpec{
				key:    "video-sub-off",
				title:  locales.PlayerCaptionsOff(),
				active: ck.active == "",
				onClick: func() {
					open.Set(false)
					if p.SelectVideoSubtitle != nil {
						p.SelectVideoSubtitle("")
					}
				},
			})
			for _, opt := range subs {
				item := opt
				isAct := ck.active == item.ID
				spec := strings.ToUpper(strings.TrimSpace(item.Language))
				a.deckStreamRow(deckStreamRowSpec{
					key:    "video-sub-" + item.ID,
					title:  item.Name,
					spec:   spec,
					active: isAct,
					onClick: func() {
						open.Set(false)
						if p.SelectVideoSubtitle != nil {
							p.SelectVideoSubtitle(item.ID)
						}
					},
				})
			}
		})

		ui.Box().Style(s.Height(1), s.Margin(3, 6), s.Background(DeckWhite.Alpha(.10)))

		offsetMS := func() int {
			if p.subtitleOffsetRev != nil {
				_ = p.subtitleOffsetRev.Get()
			}
			return mode.NormalizeSubtitleOffsetMS(a.Settings().SubtitleOffsetMS)
		}
		nudge := func(delta int) {
			a.ChangePlayback(func(next *mode.Settings) {
				next.SubtitleOffsetMS = mode.NormalizeSubtitleOffsetMS(next.SubtitleOffsetMS + delta)
			})
		}
		resetOffset := func() {
			if mode.NormalizeSubtitleOffsetMS(a.Settings().SubtitleOffsetMS) == 0 {
				return
			}
			a.ChangePlayback(func(next *mode.Settings) {
				next.SubtitleOffsetMS = 0
			})
		}
		atMin := func() bool { return offsetMS() <= mode.SubtitleOffsetMinMS }
		atMax := func() bool { return offsetMS() >= mode.SubtitleOffsetMaxMS }
		isZero := func() bool { return offsetMS() == 0 }

		stepBtn := func(key, label, glyph string, disabled func() bool, onClick func()) {
			ui.ButtonBase().Key(key).Label(label).Disabled(disabled).OnClick(onClick).Style(
				s.Width(24), s.Height(24), s.Radius(7), s.NoShrink(true),
				s.Align(s.Center), s.Justify(s.Center),
				s.Cursor(s.CursorPointer),
				s.Hover(s.Background(DeckWhite.Alpha(.12))),
				s.Pressed(s.Scale(.94), s.Background(DeckWhite.Alpha(.16))),
				s.When(disabled, s.Opacity(.32), s.Cursor(s.CursorDefault)),
				ui.Animate(DeckTouch),
			).Children(func() {
				ui.Text(glyph).Style(
					s.FontSize(14), s.FontWeight(550), s.LineHeight(1),
					s.TextColor(DeckWhite), s.SingleLine(true),
				)
			})
		}

		ui.Row().Key("video-sub-offset-row").Style(
			s.Width(s.Fill), s.Height(34), s.Padding(0, 8, 0, 10),
			s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(10),
		).Children(func() {
			ui.Text(locales.PlayerCaptionsOffset()).Style(
				s.FontSize(12.5), s.FontWeight(500), s.TextColor(DeckWhite.Alpha(.78)),
				s.SingleLine(true),
			)
			ui.Row().Style(s.Align(s.Center), s.Gap(2), s.NoShrink(true)).Children(func() {
				stepBtn("video-sub-offset-minus", locales.PlayerCaptionsEarlier(), "−", atMin, func() {
					nudge(-mode.SubtitleOffsetStepMS)
				})
				ui.ButtonBase().Key("video-sub-offset-reset").Label(locales.PlayerCaptionsReset()).
					Disabled(isZero).OnClick(resetOffset).Style(
					s.Width(52), s.Height(24), s.Radius(7), s.NoShrink(true),
					s.Align(s.Center), s.Justify(s.Center),
					s.When(func() bool { return !isZero() }, s.Cursor(s.CursorPointer), s.Hover(s.Background(DeckWhite.Alpha(.1)))),
					s.Pressed(s.Scale(.96)),
					ui.Animate(DeckTouch),
				).Children(func() {
					uikit.MonoFn(func() string { return formatSubtitleOffset(offsetMS()) }, 12).Style(
						s.FontWeight(550), s.SingleLine(true), s.TextAlign(s.Center),
						s.TextColor(func() s.Color {
							if isZero() {
								return DeckMuted
							}
							return DeckWhite
						}),
					)
				})
				stepBtn("video-sub-offset-plus", locales.PlayerCaptionsLater(), "+", atMax, func() {
					nudge(mode.SubtitleOffsetStepMS)
				})
			})
		})
	}, s.MinWidth(220))

	return btn
}

func formatSubtitleOffset(ms int) string {
	ms = mode.NormalizeSubtitleOffsetMS(ms)
	if ms == 0 {
		return "0.0s"
	}
	sign := "+"
	if ms < 0 {
		sign = "-"
		ms = -ms
	}
	return fmt.Sprintf("%s%d.%ds", sign, ms/1000, (ms%1000)/100)
}

func (a View) videoSubtitleOverlay(stageRight func() s.Length, stageW func() float32, hidden func() bool, bottom func() s.Length) {
	p := a.Player()
	activeText := func() string {
		if (hidden != nil && hidden()) || p.VideoFloating.Get() || p.VideoSubtitleID.Get() == "" {
			return ""
		}
		cues := p.VideoSubtitleCues.Get()
		if len(cues) == 0 {
			return ""
		}
		if p.subtitleOffsetRev != nil {
			_ = p.subtitleOffsetRev.Get()
		}
		pos := p.State.Get().Position
		if vp := p.Video.Get(); vp != nil && vp.Ready() {
			if live := vp.Position(); live > 0 {
				pos = live
			}
		}
		offset := time.Duration(mode.NormalizeSubtitleOffsetMS(a.Settings().SubtitleOffsetMS)) * time.Millisecond
		return activeSubtitleCueText(cues, pos-offset)
	}
	ui.Show(func() bool { return activeText() != "" }, func() {
		fontSize := func() float32 { return max(12, min(34, 17*a.lyricSizeScale())) }
		maxW := func() s.Length {
			want := min(840, max(560, 640*a.lyricSizeScale()))
			if stageW != nil {
				want = min(want, max(120, stageW()-48))
			}
			return s.Px(want)
		}
		ui.Row().Key("player-video-subtitle").Style(
			s.Position(s.Absolute), s.Left(0), s.Right(stageRight),
			s.Padding(0, 24), s.Bottom(bottom), s.Justify(s.Center),
		).PassThrough(true).Children(func() {
			ui.Box().Style(
				s.MaxWidth(maxW), s.Padding(7, 16), s.Radius(12),
				s.Background(s.RGBA(8, 10, 16, .74)),
				s.BorderWidth(1), s.BorderColor(DeckWhite.Alpha(.12)),
				s.Shadow(s.BoxShadow{Y: 4, Blur: 14, Color: s.RGBA(0, 0, 0, .38)}),
			).PassThrough(true).Children(func() {
				ui.Text(activeText).Style(
					s.FontSize(fontSize), s.FontWeight(550), s.LineHeight(1.38),
					s.TextColor(DeckWhite), s.TextAlign(s.Center),
				)
			})
		})
	})
}

func activeSubtitleCueText(cues []subtitles.Cue, pos time.Duration) string {
	if len(cues) == 0 {
		return ""
	}
	// Binary search the last cue with Start <= pos.
	idx := sort.Search(len(cues), func(i int) bool { return cues[i].Start > pos }) - 1
	if idx < 0 {
		return ""
	}
	if pos < cues[idx].End {
		return cues[idx].Text
	}
	return ""
}
