package player

import (
	"fmt"
	"math"
	"runtime"
	"strings"
	"time"

	"github.com/SyngUp/amcore-hiro-go/player/spatial"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/shader"

	"amdl/apps/desktop/internal/listening"
	"amdl/apps/desktop/internal/mode"
	"amdl/apps/desktop/internal/playerstate"
	spatialui "amdl/apps/desktop/internal/ui/spatial"
	"amdl/apps/desktop/internal/ui/textmorph"
	uitheme "amdl/apps/desktop/internal/ui/theme"
	"amdl/apps/desktop/internal/ui/uikit"
	"amdl/apps/desktop/locales"
)

var (
	deckActiveInk   = s.Hex("#222636")
	DeckSegLabelSty = s.Of(s.FontSize(12), s.FontWeight(600), s.SingleLine(true))
)

func (a View) SpatialControl() *playerstate.SpatialControl {
	if a.Player() == nil {
		return nil
	}
	return a.Player().Status.Peek().Spatial
}

func (a View) spatialControlLive() *playerstate.SpatialControl {
	if a.Player() == nil {
		return nil
	}
	return a.Player().Status.Get().Spatial
}

func (a View) IsSpatialEC3Active() bool {
	if a.Player() == nil {
		return false
	}
	return isSpatialEC3Status(a.Player().Status.Get())
}

func atmosEC3TargetFromStreams(streams []playerstate.TrackStream) (playerstate.StreamSwitch, bool) {
	for _, item := range streams {
		if item.Slot == playerstate.SlotAtmosEC3 ||
			(item.Slot == playerstate.SlotLocal && playerstate.IsSpatialEC3(item.Quality, item.Codec)) {
			return playerstate.StreamSwitch{
				Slot:       item.Slot,
				LocalIndex: item.LocalIndex,
				AudioGroup: item.AudioGroup,
			}, true
		}
	}
	return playerstate.StreamSwitch{}, false
}

func (a View) atmosEC3Target() (playerstate.StreamSwitch, bool) {
	if a.Player() == nil {
		return playerstate.StreamSwitch{}, false
	}
	st := a.Player().Status.Get()
	return atmosEC3TargetFromStreams(a.Player().effectiveTrackStreams(st))
}

func (a View) hasAtmosEC3Stream() bool {
	_, ok := a.atmosEC3Target()
	return ok
}

type spatialAvailability uint8

const (
	spatialUnavailable spatialAvailability = iota
	spatialProbing
	spatialAvailable
)

func isSpatialEC3Status(st listening.Status) bool {
	if playerstate.IsSpatialEC3(st.Signal.Quality, st.Codec) {
		return true
	}
	if st.Spatial != nil && st.Spatial.Scene != nil {
		if _, ok := st.Spatial.Scene(); ok {
			return true
		}
	}
	return false
}

func (a View) evaluateSpatialAvailability(cur listening.Track, st listening.Status, streams []playerstate.TrackStream, resolved, failed string, loading bool) spatialAvailability {
	p := a.Player()
	if p == nil {
		return spatialUnavailable
	}
	if isSpatialEC3Status(st) {
		return spatialAvailable
	}
	key := trackStreamsKey(cur, st.ID)
	if key == "" {
		return spatialUnavailable
	}
	if _, ok := atmosEC3TargetFromStreams(streams); ok {
		return spatialAvailable
	}
	if resolved == key {
		return spatialUnavailable
	}
	hint := listening.AtmosUnknown
	if cur.ID == st.ID || st.ID == "" {
		hint = cur.Atmos
	}
	switch hint {
	case listening.AtmosAvailable:
		return spatialAvailable
	case listening.AtmosAbsent:
		return spatialUnavailable
	default:
		if st.Loading || loading || (p.TrackStreams != nil && failed != key) {
			return spatialProbing
		}
		return spatialUnavailable
	}
}

// spatialAvailability combines frame-0 catalog track traits with authoritative
// stream inventory (including downloaded local EC-3 files) to decide whether
// the active track can enter the interactive Dolby Atmos 3D stage.
func (a View) spatialAvailability() spatialAvailability {
	p := a.Player()
	if p == nil {
		return spatialUnavailable
	}
	st := p.Status.Get()
	return a.evaluateSpatialAvailability(
		p.Current(),
		st,
		p.effectiveTrackStreams(st),
		p.streamsResolved.Get(),
		p.streamsFailed.Get(),
		p.streamsLoading.Get(),
	)
}

// spatialStage renders AMDL's native interactive Dolby Atmos 3D acoustic dome,
// frosted-glass acoustic tuning controls, slim 16-channel spectrum solo ribbon,
// and calm bottom controls dock. Persistent Collapse, Volume, and Pane Switcher
// pills remain owned by nowPlaying so they stay pixel-locked across transitions.
func (a View) spatialStage(header func() float32, bar ui.Reader[ui.TitleBar], bottom float32, travel *ui.Animated, stagePose func() s.Transform, paneOpacity func() float32, stageOpacity func() float32, stageBlur func() float64, cache *spatialui.SpatialStageCache) {
	p := a.Player()
	c := ui.Current()
	hidden := c.WindowHidden()
	stage := spatialui.NewSpatialStageState(cache)
	headMenuOpen := ui.NewSignal(false)
	tuningOpen := ui.NewSignal(false)
	headTrackOn := ui.NewSignal(false)

	prefs := a.Settings().Spatial.Normalized()
	headSig := ui.NewSignal(prefs.Head)
	roomSig := ui.NewSignal(prefs.Room)
	dynSig := ui.NewSignal(prefs.Dynamics)
	// Memoize stream-type predicates so playback clock ticks in p.State do not
	// re-evaluate a dozen UI bindings or copy SceneSnapshot repeatedly.
	ec3Active := ui.NewMemo(a.IsSpatialEC3Active).Get
	hasAtmos := ui.NewMemo(a.hasAtmosEC3Stream).Get

	syncFromCtrl := func(ctrl *playerstate.SpatialControl) {
		if ctrl == nil {
			return
		}
		if ctrl.Binaural != nil {
			b := ctrl.Binaural()
			if b.Head != "" {
				headSig.Set(b.Head)
			}
			roomSig.Set(string(b.Room))
			dynSig.Set(b.Dynamics)
		}
		if ctrl.ObjectMix != nil {
			stage.MixSig.Set(ctrl.ObjectMix())
		}
		if ctrl.Tuning != nil {
			t := ctrl.Tuning()
			stage.WalkX, stage.WalkY = t.Offset[0], t.Offset[1]
			if t.HeightScale > 0 {
				stage.Height.Set(float64(t.HeightScale))
			} else {
				stage.Height.Set(1.0)
			}
			stage.Focus.Set(float64(t.Focus))
		}
		if ctrl.HeadOrientation != nil {
			o := ctrl.HeadOrientation()
			stage.Yaw, stage.Pitch, stage.Roll = o.Yaw, o.Pitch, o.Roll
		}
		if ctrl.HeadTrackActive != nil {
			headTrackOn.Set(ctrl.HeadTrackActive())
		}
		stage.UpdatePoseText()
	}

	applyBinaural := func(head, room string, dyn bool) {
		headSig.Set(head)
		roomSig.Set(room)
		dynSig.Set(dyn)
		opts := spatial.BinauralOptions{
			Head:     head,
			Room:     spatial.BinauralRoom(room),
			Dynamics: dyn,
		}
		if ctrl := a.SpatialControl(); ctrl != nil && ctrl.SetBinaural != nil {
			_ = ctrl.SetBinaural(opts)
		}
		a.ChangePlayback(func(next *mode.Settings) {
			next.Spatial.Head = head
			next.Spatial.Room = room
			next.Spatial.Dynamics = dyn
		})
	}

	pushPose := func(o spatial.Orientation) {
		if ctrl := a.SpatialControl(); ctrl != nil && ctrl.SetOrientation != nil {
			_ = ctrl.SetOrientation(o)
		}
		if headTrackOn.Peek() {
			headTrackOn.Set(false)
		}
	}

	pushTuning := func() {
		t := spatial.Tuning{
			Offset:      [3]float32{stage.WalkX, stage.WalkY, 0},
			HeightScale: float32(stage.Height.Peek()),
			Focus:       float32(stage.Focus.Peek()),
		}
		if ctrl := a.SpatialControl(); ctrl != nil && ctrl.SetTuning != nil {
			_ = ctrl.SetTuning(t)
		}
	}

	applyMix := func(mix spatial.ObjectMix) {
		stage.MixSig.Set(mix)
		if ctrl := a.SpatialControl(); ctrl != nil && ctrl.SetObjectMix != nil {
			ctrl.SetObjectMix(mix)
		}
	}

	toggleSolo := func(index int) {
		if index < 0 || index >= spatial.MaxObjects {
			return
		}
		mix := stage.MixSig.Peek()
		bit := uint16(1) << index
		if mix.SoloMask&bit != 0 {
			mix.SoloMask &^= bit
		} else {
			mix.SoloMask |= bit
			mix.MuteMask &^= bit
		}
		applyMix(mix)
	}

	toggleMute := func(index int) {
		if index < 0 || index >= spatial.MaxObjects {
			return
		}
		mix := stage.MixSig.Peek()
		bit := uint16(1) << index
		if mix.MuteMask&bit != 0 {
			mix.MuteMask &^= bit
		} else {
			mix.MuteMask |= bit
			mix.SoloMask &^= bit
		}
		applyMix(mix)
	}

	// toggleChannel flips a single object's ON/OFF audible state from the
	// bottom channel ribbon without focusing/soloing it (3D canvas orb clicks
	// keep Solo/focus behavior). If objects were previously soloed via the 3D
	// stage, materialize the active set into MuteMask first so only the clicked
	// channel flips cleanly.
	toggleChannel := func(index int) {
		if index < 0 || index >= spatial.MaxObjects {
			return
		}
		mix := stage.MixSig.Peek()
		count := stage.ObjCount.Peek()
		if count <= 0 {
			count = 12
		}
		allMask := spatialObjectsMask(count)
		if mix.SoloMask != 0 {
			var nextMute uint16
			for i := range count {
				if !mix.Audible(i) {
					nextMute |= uint16(1) << i
				}
			}
			mix = spatial.ObjectMix{MuteMask: nextMute & allMask}
		}
		mix.MuteMask ^= uint16(1) << index
		mix.MuteMask &= allMask
		applyMix(mix)
	}

	resetAllPose := func() {
		stage.ResetView()
		stage.Focus.Set(0)
		stage.Height.Set(1.0)
		if ctrl := a.SpatialControl(); ctrl != nil {
			if ctrl.HeadTrackActive != nil && ctrl.HeadTrackActive() && ctrl.RecenterHead != nil {
				ctrl.RecenterHead()
			} else if ctrl.SetOrientation != nil {
				_ = ctrl.SetOrientation(spatial.Orientation{})
			}
			pushTuning()
		}
	}

	var boundCtrl *playerstate.SpatialControl
	var autoSwitchedID string
	setInteractive := func(ctrl *playerstate.SpatialControl, active bool) {
		if boundCtrl != nil && boundCtrl != ctrl && boundCtrl.SetInteractive != nil {
			boundCtrl.SetInteractive(false)
		}
		boundCtrl = ctrl
		if ctrl != nil && ctrl.SetInteractive != nil {
			ctrl.SetInteractive(active)
		}
	}
	ui.Watch(func() bool {
		return p.Pane.Get() == SpatialPane && p.Expanded.Get()
	}, func(active, _ bool) {
		ctrl := a.SpatialControl()
		setInteractive(ctrl, active)
		if active {
			syncFromCtrl(ctrl)
			if cur := p.CurrentSignal.Peek(); cur.ID != "" {
				a.ensureTrackStreams(cur)
			} else if id := p.Status.Peek().ID; id != "" {
				a.ensureTrackStreams(listening.Track{ID: id})
			}
		} else {
			autoSwitchedID = ""
			headMenuOpen.Set(false)
			tuningOpen.Set(false)
			stage.Tour.Set(false)
			stage.WalkKeys = [4]bool{}
		}
	})
	// Automatically switch to the native Dolby Atmos EC-3 stream (local or
	// online) when entering the Spatial Stage on a stereo track that offers
	// one, so the user doesn't have to click a second confirmation button.
	type autoSwitchKey struct {
		id     string
		target playerstate.StreamSwitch
		ok     bool
	}
	ui.Watch(func() autoSwitchKey {
		active := p.Pane.Get() == SpatialPane && p.Expanded.Get()
		id := p.Status.Get().ID
		isEC3 := ec3Active()
		target, canAtmos := a.atmosEC3Target()
		switching := p.SwitchingStream.Get().Slot
		if !active || id == "" || isEC3 || !canAtmos || switching != "" || p.SwitchStream == nil {
			return autoSwitchKey{}
		}
		return autoSwitchKey{id: id, target: target, ok: true}
	}, func(k, _ autoSwitchKey) {
		if !k.ok || autoSwitchedID == k.id {
			return
		}
		autoSwitchedID = k.id
		p.SwitchStream(k.target)
	})
	ui.Watch(a.spatialControlLive, func(ctrl, _ *playerstate.SpatialControl) {
		active := p.Pane.Peek() == SpatialPane && p.Expanded.Peek()
		setInteractive(ctrl, active)
		if active {
			syncFromCtrl(ctrl)
		}
	})
	lastSongID := p.Status.Peek().ID
	ui.Watch(func() string { return p.Status.Get().ID }, func(nextID, _ string) {
		if nextID == lastSongID {
			return
		}
		lastSongID = nextID
		autoSwitchedID = ""
		stage.ResetTrails()
		stage.MixSig.Set(spatial.ObjectMix{})
		stage.HasSnap = false
		stage.SceneActive.Set(false)
		stage.ObjCount.Set(0)
		if p.Pane.Peek() == SpatialPane && nextID != "" {
			if cur := p.CurrentSignal.Peek(); cur.ID != "" {
				a.ensureTrackStreams(cur)
			} else {
				a.ensureTrackStreams(listening.Track{ID: nextID})
			}
		}
	})
	ui.OnCleanup(func() {
		setInteractive(nil, false)
	})

	root := ui.Column().Key("spatial-stage").Style(
		s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0),
		s.TextColor(DeckWhite),
	)
	root.OnKey(func(e ui.KeyEvent) bool {
		if p.Pane.Peek() != SpatialPane {
			return false
		}
		key := e.Physical
		if key == ui.KeyUnknown {
			key = e.Key
		}
		switch key {
		case ui.KeyW:
			stage.WalkKeys[0] = true
			if stage.CanvasEl.Valid() {
				stage.CanvasEl.Repaint()
			}
			return true
		case ui.KeyA:
			stage.WalkKeys[1] = true
			if stage.CanvasEl.Valid() {
				stage.CanvasEl.Repaint()
			}
			return true
		case ui.KeyS:
			stage.WalkKeys[2] = true
			if stage.CanvasEl.Valid() {
				stage.CanvasEl.Repaint()
			}
			return true
		case ui.KeyD:
			stage.WalkKeys[3] = true
			if stage.CanvasEl.Valid() {
				stage.CanvasEl.Repaint()
			}
			return true
		case ui.KeyV:
			if !e.Repeat {
				stage.FirstPerson.Set(!stage.FirstPerson.Peek())
			}
			return true
		case ui.KeyR:
			if !e.Repeat {
				resetAllPose()
			}
			return true
		case ui.KeyLeft:
			stage.Tour.Set(false)
			stage.Yaw = wrapAngleDeg(stage.Yaw - 7)
			pushPose(spatial.Orientation{Yaw: stage.Yaw, Pitch: stage.Pitch, Roll: stage.Roll})
			stage.UpdatePoseText()
			return true
		case ui.KeyRight:
			stage.Tour.Set(false)
			stage.Yaw = wrapAngleDeg(stage.Yaw + 7)
			pushPose(spatial.Orientation{Yaw: stage.Yaw, Pitch: stage.Pitch, Roll: stage.Roll})
			stage.UpdatePoseText()
			return true
		case ui.KeyUp:
			stage.Tour.Set(false)
			stage.Pitch = clamp64(stage.Pitch+6, -75, 75)
			pushPose(spatial.Orientation{Yaw: stage.Yaw, Pitch: stage.Pitch, Roll: stage.Roll})
			stage.UpdatePoseText()
			return true
		case ui.KeyDown:
			stage.Tour.Set(false)
			stage.Pitch = clamp64(stage.Pitch-6, -75, 75)
			pushPose(spatial.Orientation{Yaw: stage.Yaw, Pitch: stage.Pitch, Roll: stage.Roll})
			stage.UpdatePoseText()
			return true
		}
		return false
	}).OnKeyUp(func(e ui.KeyEvent) bool {
		key := e.Physical
		if key == ui.KeyUnknown {
			key = e.Key
		}
		switch key {
		case ui.KeyW:
			stage.WalkKeys[0] = false
			return true
		case ui.KeyA:
			stage.WalkKeys[1] = false
			return true
		case ui.KeyS:
			stage.WalkKeys[2] = false
			return true
		case ui.KeyD:
			stage.WalkKeys[3] = false
			return true
		}
		return false
	})

	root.Children(func() {
		// Defocus and subtly dim the idle 3D dome while EC-3 is not yet active
		// so the foreground Liquid Glass prompt remains the sole sharp focal
		// layer, then fade the prompt out before the dome finishes snapping
		// back into full sharpness (zero double-sharp overlap).
		promptDepth := a.DeckReveal(func() bool { return !ec3Active() }, 260*time.Millisecond, uikit.RevealEase)
		promptVisible := ui.NewMemo(func() bool { return !ec3Active() || promptDepth() > 0.01 }).Get
		promptPhase := func() float32 { return textmorph.Smoothstep(0.32, 1.0, promptDepth()) }
		scrimOpacity := func() float32 {
			op := float32(1)
			if stageOpacity != nil {
				op = stageOpacity()
			}
			return op * textmorph.Smoothstep(0.0, 0.85, promptDepth())
		}
		promptOpacity := func() float32 {
			op := float32(1)
			if stageOpacity != nil {
				op = stageOpacity()
			}
			return op * promptPhase()
		}
		promptBlur := func() float64 {
			if runtime.GOOS == "js" {
				return 0
			}
			return float64((1 - promptPhase()) * 4)
		}
		canvasOpacity := func() float32 {
			op := float32(1)
			if stageOpacity != nil {
				op = stageOpacity()
			}
			d := textmorph.Smoothstep(0.0, 0.85, promptDepth())
			if d <= 0 {
				return op
			}
			return op * (1 - 0.32*d)
		}
		canvasBlur := func() float64 {
			b := float64(0)
			if stageBlur != nil {
				b = stageBlur()
			}
			if runtime.GOOS != "js" {
				b += float64(textmorph.Smoothstep(0.0, 0.75, promptDepth())) * 4.5
			}
			return b
		}
		var promptBlurMix float32

		// 1. Full-bleed 3D Acoustic Dome Canvas over AMDL's living albumLight.
		// LivePose, LiveOpacity, and Blur live directly on canvas (not on a
		// parent wrapper) so MyGo paints the fading canvas into its layer once
		// and glides it as a single GPU quad blit per frame.
		canvas := ui.Box().Key("spatial-canvas").Focusable().Style(
			s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0),
			s.Cursor(s.CursorGrab), ui.LivePose(stagePose), ui.LiveOpacity(canvasOpacity),
		)
		if runtime.GOOS != "js" {
			canvas.Blur(canvasBlur)
		} else {
			ui.Effect(func() {
				promptBlurMix = textmorph.Smoothstep(0.0, 0.75, promptDepth())
				canvas.Repaint()
			})
		}
		stage.CanvasEl = canvas
		canvas.Draw(func(paint *ui.Painter, r ui.Rect) {
			ctrl := a.SpatialControl()
			var snap spatial.SceneSnapshot
			var hasSnap bool
			if ctrl != nil && ctrl.Scene != nil {
				snap, hasSnap = ctrl.Scene()
			}
			tracking := ctrl != nil && ctrl.HeadTrackActive != nil && ctrl.HeadTrackActive()
			if tracking != headTrackOn.Peek() {
				c.Post(func() {
					if tracking != headTrackOn.Peek() {
						headTrackOn.Set(tracking)
					}
				})
			}
			playing := p.Playing()
			stage.InPaint = true
			stage.Step(paint.Now(), snap, hasSnap, playing, tracking, pushPose, pushTuning)
			stage.InPaint = false
			if stage.PendingPose != "" || stage.PendingStatus != "" || stage.PendingObjValid {
				c.Post(stage.PublishPending)
			}
			if hasSnap != stage.SceneActive.Peek() {
				c.Post(func() {
					if hasSnap != stage.SceneActive.Peek() {
						stage.SceneActive.Set(hasSnap)
					}
				})
			}
			if runtime.GOOS == "js" || spatialui.SpatialBlurForceForTest {
				stage.PaintWithPromptBlur(paint, r, promptBlurMix)
			} else {
				stage.Paint(paint, r)
			}
			// While the opacity ramp is active (0 < op < 0.99), keep the
			// offscreen opacity layer cached across fade frames instead of
			// dirtying it at 30/60 Hz; live playback resumes immediately once
			// stageOpacity reaches 1.0 (watched below).
			fading := false
			if stageOpacity != nil {
				op := stageOpacity()
				fading = op > 0 && op < 0.99
			}
			now := paint.Now()
			mixNow := stage.MixSig.Peek()
			hovNow := stage.Hovered.Peek()
			prevHover := stage.LastChipHover
			hoverChanged := hovNow != prevHover
			mixChanged := mixNow != stage.LastChipMix
			forceChips := mixChanged || hoverChanged
			needAnim := stage.NeedsAnimation(playing)
			if !fading && (forceChips || (needAnim && now.Sub(stage.LastChipPush) >= 50*time.Millisecond)) {
				stage.LastChipPush = now
				stage.LastChipMix = mixNow
				stage.LastChipHover = hovNow
				for i := range stage.ChipEls {
					if !stage.ChipEls[i].Valid() {
						continue
					}
					lvl := stage.Orbs[i].Level
					if stage.HasSnap && i < stage.LastSnap.Objects && stage.LastSnap.Object[i].IsLFE {
						lvl = stage.LfeLevel
					}
					if spatialChipNeedsRepaint(i, hovNow, prevHover, hoverChanged, mixChanged, lvl, stage.LastChipLevels[i]) {
						stage.LastChipLevels[i] = lvl
						stage.ChipEls[i].Repaint()
					}
				}
			}
			if !fading && needAnim && p.Pane.Peek() == SpatialPane && p.Expanded.Peek() && !hidden.Peek() && !a.NoMotion() {
				// EC-3 JOC access units update at 31.25 Hz (1536/48000 s).
				// Pace passive rendering at 30 fps on both desktop and Wasm
				// (in lockstep with the 30 fps ambient backdrop), and boost
				// to 60 fps during active pointer, camera, tour, walk, or
				// live head-tracking motion.
				fps := float32(30)
				if stage.Dragging || stage.Tour.Peek() || tracking ||
					stage.WalkKeys[0] || stage.WalkKeys[1] || stage.WalkKeys[2] || stage.WalkKeys[3] {
					fps = 60
				}
				paint.AnimationFrameRate(fps)
			}
		})
		if stageOpacity != nil {
			ui.Watch(func() bool { return stageOpacity() >= 0.99 }, func(settled, _ bool) {
				if settled {
					canvas.Repaint()
				}
			})
		}
		// Wake the canvas immediately when playback resumes or any interactive
		// control changes while idling at 0 fps.
		ui.Effect(func() {
			_ = p.Playing()
			_ = p.Pane.Get()
			_ = p.Expanded.Get()
			_ = ec3Active()
			_ = stage.Tour.Get()
			_ = stage.FirstPerson.Get()
			_ = stage.Focus.Get()
			_ = stage.Height.Get()
			_ = stage.MixSig.Get()
			_ = stage.Hovered.Get()
			canvas.Repaint()
		})
		canvas.OnPointer(func(e ui.PointerEvent) {
			switch e.Kind {
			case ui.PointerMove:
				stage.LastHoverAt = ui.Point{X: e.X, Y: e.Y}
				if stage.Dragging {
					dx := e.X - stage.DragLastX
					dy := e.Y - stage.DragLastY
					stage.DragLastX, stage.DragLastY = e.X, e.Y
					if math.Hypot(float64(e.X-stage.DragStartX), float64(e.Y-stage.DragStartY)) > 4 {
						stage.DragMoved = true
					}
					fpv := stage.FirstPerson.Peek()
					orbitDrag := !fpv && (stage.DragButton == 1 || stage.DragShift)
					if orbitDrag {
						stage.CamAz += dx * 0.0065
						stage.CamPitch = spatialui.Clamp32(stage.CamPitch+dy*0.0065, -0.18, 1.45)
					} else if stage.Walk.Peek() && !fpv {
						yawRad := float64(stage.CamAz)
						sa, ca := float32(math.Sin(yawRad)), float32(math.Cos(yawRad))
						scale := float32(0.0085) * (stage.CamDist / 8.8)
						stage.WalkX = spatialui.Clamp32(stage.WalkX+(dx*ca-dy*sa)*scale, -2.2, 2.2)
						stage.WalkY = spatialui.Clamp32(stage.WalkY+(-dx*sa-dy*ca)*scale, -2.2, 2.2)
						pushTuning()
						stage.UpdatePoseText()
					} else {
						stage.Tour.Set(false)
						sens := 0.34
						if fpv {
							sens = 0.24 * float64(stage.FpvZoom)
						}
						stage.Yaw = wrapAngleDeg(stage.Yaw + float64(dx)*sens)
						stage.Pitch = clamp64(stage.Pitch-float64(dy)*sens, -75, 75)
						pushPose(spatial.Orientation{Yaw: stage.Yaw, Pitch: stage.Pitch, Roll: stage.Roll})
						stage.UpdatePoseText()
					}
					canvas.Repaint()
					return
				}
				hit := stage.HitOrbAt(e.X, e.Y)
				if hit != stage.Hovered.Peek() {
					stage.Hovered.Set(hit)
					canvas.Repaint()
				}
			case ui.PointerPress:
				canvas.Focus()
				if e.Clicks >= 2 && e.Button == 0 {
					resetAllPose()
					canvas.Repaint()
					return
				}
				stage.Dragging = true
				stage.DragButton = e.Button
				stage.DragShift = e.Mods&ui.Shift != 0
				stage.DragStartX, stage.DragStartY = e.X, e.Y
				stage.DragLastX, stage.DragLastY = e.X, e.Y
				stage.DragMoved = false
			case ui.PointerRelease, ui.PointerCancel:
				wasDrag := stage.Dragging
				moved := stage.DragMoved
				btn := stage.DragButton
				stage.Dragging = false
				if e.Kind == ui.PointerRelease && wasDrag && !moved {
					if idx := stage.HitOrbAt(e.X, e.Y); idx >= 0 {
						if btn == 1 || e.Mods&ui.Alt != 0 {
							toggleMute(idx)
						} else {
							toggleSolo(idx)
						}
						canvas.Repaint()
					}
				}
			}
		}).OnHover(func(in bool) {
			if !in && !stage.Dragging {
				stage.Hovered.Set(-1)
				canvas.Repaint()
			}
		}).OnScroll(func(e ui.ScrollEvent) bool {
			_, dy := e.Distance()
			if dy == 0 {
				return false
			}
			if stage.FirstPerson.Peek() {
				stage.FpvZoom = spatialui.Clamp32(stage.FpvZoom+dy*0.0025, 0.60, 1.60)
			} else {
				stage.CamDist = spatialui.Clamp32(stage.CamDist+dy*0.015, 3.2, 22.0)
			}
			canvas.Repaint()
			return true
		})

		// Subtle radial depth scrim + stage-centered non-EC-3 prompt (absolute
		// beneath top/bottom chrome so mounting the 16-channel ribbon never
		// shifts the exiting glass prompt vertically, and controls stay crisp).
		ui.Show(promptVisible, func() {
			ui.Box().Key("spatial-prompt-scrim").PassThrough(true).AccessHidden(true).Style(
				s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0),
				ui.LiveOpacity(scrimOpacity),
			).Draw(func(paint *ui.Painter, r ui.Rect) {
				paint.FillRadialGradient(r, ui.RadialGradient{
					Center: ui.Point{X: 0.5, Y: 0.5},
					Radius: max(r.W, r.H) * 0.48,
					Stops: []ui.GradientStop{
						{At: 0, Color: s.RGBA(10, 12, 18, 0.24)},
						{At: 0.65, Color: s.RGBA(10, 12, 18, 0.09)},
						{At: 1, Color: s.RGBA(10, 12, 18, 0)},
					},
				}, 0)
			})
			promptOverlay := ui.Box().Key("spatial-prompt-overlay").PassThrough(ec3Active).IgnoreInput(ec3Active).AccessHidden(ec3Active).
				Style(
					s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0),
					s.Align(s.Center), s.Justify(s.Center), ui.LiveOpacity(promptOpacity),
				)
			if runtime.GOOS != "js" {
				promptOverlay.Blur(promptBlur)
			}
			promptOverlay.Children(func() {
				a.spatialNonEC3Prompt(ec3Active, hasAtmos)
			})
		})

		// spatialEdgeChrome synchronizes Spatial Stage's own top and bottom bars
		// with nowPlaying's persistent Collapse/Volume (start=.48, rise=-10) and
		// Pane Switcher (start=.60, rise=+10) so closing or expanding the modal
		// moves every top and bottom control in exact lockstep, while pane switches
		// (travel == 1) crossfade cleanly via paneOpacity without vertical drift.
		spatialEdgeChrome := func(el ui.Element, start, rise float32) ui.Element {
			shown := func() float32 { return textmorph.Unit((travel.Get() - start) / (1 - start)) }
			el.Style(
				ui.LiveOpacity(func() float32 { return shown() * paneOpacity() }),
				s.Y(func() float32 { return (1 - shown()) * rise }),
			)
			return deckPartBlur(el, shown)
		}

		// 2. Top Floating Bar (Track cover+title+gold Atmos badge + Head Model;
		// clears nowPlaying's persistent Collapse & Volume pills and exits in
		// exact deckPart(.48, -10) lockstep with them).
		narrowStage := func() bool {
			return NarrowPlayer(c.Size().Get())
		}
		topChrome := ui.Row().Style(
			s.Dynamic(func() s.Attr {
				if narrowStage() {
					sa := a.EffectiveSafeArea()
					tb := bar.Get()
					padLeft := uikit.TitleBarInset(tb.Left, 12+sa.Left)
					padRight := uikit.TitleBarInset(tb.Right, 12+sa.Right)
					return s.Of(
						s.Height(max(sa.Top+60, tb.Height)),
						s.Padding(sa.Top+8, padRight, 8, padLeft+deckCapsule+8),
					)
				}
				return s.Of(
					s.Height(header()),
					s.PaddingStart(uikit.TitleBarInset(bar.Get().Left, 20)+deckCapsule+12),
					s.PaddingEnd(uikit.TitleBarInset(bar.Get().Right, 20)+174+10),
				)
			}),
			s.Align(s.Center), s.Gap(8),
		).DragWindow()
		spatialEdgeChrome(topChrome, .48, -10).Children(func() {
			// Compact cover + song identity anchored cleanly beside Collapse.
			ui.Row().Style(
				s.Align(s.Center), s.Gap(9), s.Shrink(1), s.MinWidth(0),
				s.When(narrowStage, s.Grow(1)),
				s.When(func() bool { return !narrowStage() }, s.MaxWidth(360)),
			).Children(func() {
				ui.Box().Style(s.Width(30), s.Height(30), s.Radius(7), s.Overflow(s.Clip), s.NoShrink(true)).Children(func() {
					ui.DynamicOn(func() string { return p.Current().Cover }, func(string) {
						a.playerCover(p.CurrentSignal.Peek(), 30)
					})
				})
				ui.Column().Style(s.Shrink(1), s.When(narrowStage, s.Grow(1)), s.MinWidth(0), s.Gap(1)).Children(func() {
					ui.Text(func() string { return p.Current().Title }).TooltipTruncated().Style(
						s.FontSize(13), s.FontWeight(650), s.TextColor(DeckWhite), s.SingleLine(true), s.Ellipsis("…"),
					)
					ui.Text(func() string {
						if st := stage.StatusText.Get(); st != "" && ec3Active() {
							return st
						}
						return p.Current().Artist
					}).TooltipTruncated().Style(
						s.FontSize(11), s.FontWeight(550), s.FontFeatures("tnum"), s.SingleLine(true), s.Ellipsis("…"),
						s.TextColor(DeckMuted), s.When(ec3Active, s.TextColor(spatialui.SpatialGold.Alpha(0.92))),
					)
				})
			})
			ui.Show(func() bool { return !narrowStage() }, func() { ui.Spacer() })
			// Live Binaural Header Bar (only primary head model + optional hardware
			// head tracking stay on the top bar; on narrow phone screens tuck
			// HeadTrack into Spatial Controls so nothing clips past the right edge).
			ui.Show(ec3Active, func() {
				ui.Row().Style(s.Align(s.Center), s.Gap(6), s.NoShrink(true)).Children(func() {
					a.spatialHeadModelPicker(headSig, headMenuOpen, func(head string) {
						applyBinaural(head, roomSig.Peek(), dynSig.Peek())
					})
					ui.Show(func() bool {
						if narrowStage() {
							return false
						}
						ctrl := a.spatialControlLive()
						return ctrl != nil && ctrl.HeadTrackSupported != nil && ctrl.HeadTrackSupported()
					}, func() {
						spatialGlassToggle("spatial-headtrack", locales.PlayerSpatialHeadTrack(), headTrackOn.Get, func() {
							ctrl := a.SpatialControl()
							if ctrl == nil || ctrl.SetHeadTracking == nil {
								return
							}
							next := !headTrackOn.Peek()
							if err := ctrl.SetHeadTracking(next); err == nil {
								headTrackOn.Set(next)
								if next {
									stage.Tour.Set(false)
								}
							}
						})
					})
				})
			})
		})

		// 3. Open middle spacer keeping topChrome and bottomChrome pinned to
		// the stage edges while allowing clicks to reach the canvas/overlay.
		ui.Spacer().PassThrough(true)

		// 4. Serene Bottom Dock: Slim 16-Channel Toggle Ribbon + Calm 60px Controls Row
		// (exits in exact deckPart(.60, +10) lockstep with the persistent Pane Switcher;
		// on narrow portrait screens lift above portraitDock so they never collide).
		const paneSwitcherReserve = float32(3*deckButton + 12 + 10)
		bottomChrome := ui.Column().Style(
			s.Width(s.Fill),
			s.Dynamic(func() s.Attr {
				if narrowStage() {
					sa := a.EffectiveSafeArea()
					return s.Padding(0, sa.Right, PortraitSpatialInset+sa.Bottom, sa.Left)
				}
				return s.Attr{}
			}),
		)
		spatialEdgeChrome(bottomChrome, .60, 10).Children(func() {
			ui.Show(ec3Active, func() {
				a.spatialSpectrumRibbon(stage, toggleChannel, toggleSolo, applyMix)
			})
			ui.Row().Style(
				s.Width(s.Fill), s.Height(bottom),
				s.PaddingStart(func() float32 {
					if narrowStage() {
						return 12
					}
					return 20
				}),
				s.PaddingEnd(func() float32 {
					if narrowStage() {
						return 12
					}
					return 20 + paneSwitcherReserve
				}),
				s.Align(s.Center),
				s.Justify(func() s.Alignment {
					if c.Size().Get().Width < 460 {
						return s.Center
					}
					return s.Start
				}),
				s.Gap(8),
			).Children(func() {
				ui.Show(func() bool { return c.Size().Get().Width < 460 }, func() {
					a.spatialCompactPlayButton()
				}, func() {
					a.spatialMiniTransport()
					ui.Spacer()
				})
				ui.Show(ec3Active, func() {
					ui.Row().Style(s.Align(s.Center), s.Gap(8), s.NoShrink(true)).Children(func() {
						spatialViewSegmented(stage.FirstPerson)
						a.spatialTuningPopover(stage, tuningOpen, headTrackOn, roomSig, dynSig, func(room string) {
							applyBinaural(headSig.Peek(), room, dynSig.Peek())
						}, func(dyn bool) {
							applyBinaural(headSig.Peek(), roomSig.Peek(), dyn)
						}, pushTuning, resetAllPose)
						ui.Show(func() bool { return !narrowStage() }, func() {
							ui.Text(stage.PoseText.Get).Style(
								s.FontSize(11.5), s.TextColor(DeckMuted), s.FontFeatures("tnum"),
								s.MinWidth(74), s.SingleLine(true), s.TextAlign(s.End),
							)
						})
					})
				})
				ui.Show(func() bool { return !narrowStage() }, func() { ui.Spacer() })
			})
		})
	})
}

func (a View) spatialNonEC3Prompt(ec3Active, hasAtmos func() bool) {
	p := a.Player()
	switching := func() bool { return p.SwitchingStream.Get().Slot != "" }
	loading := func() bool { return p.streamsLoading.Get() || switching() }
	// Freeze shape and text once EC-3 becomes active so the exiting glass
	// surface fades out cleanly instead of morphing on its final frames.
	var lastAction bool
	var lastCopy string
	showAction := ui.NewMemo(func() bool {
		if ec3Active() {
			return lastAction
		}
		lastAction = hasAtmos() && !loading()
		return lastAction
	}).Get
	promptText := func() string {
		if ec3Active() && lastCopy != "" {
			return lastCopy
		}
		switch {
		case loading():
			lastCopy = locales.PlayerSpatialLoading()
		case hasAtmos():
			lastCopy = locales.PlayerSpatialSwitchPrompt()
		default:
			lastCopy = locales.PlayerSpatialUnavailable()
		}
		return lastCopy
	}
	ui.Show(func() bool { return !showAction() }, func() {
		pill := ui.Row().Key("spatial-prompt-pill").Style(
			s.Align(s.Center), s.Justify(s.Center), s.Gap(9),
			s.Height(42), s.Padding(0, 18), s.Radius(21),
			s.BorderWidth(1), s.BorderColor(DeckWhite.Alpha(.17)),
			s.Shadow(s.BoxShadow{Y: 10, Blur: 28, Color: s.RGBA(0, 0, 0, 0.36)}),
		)
		a.deckPopoverSurface(pill)
		pill.Children(func() {
			ui.Icon(uitheme.IcSpatial).Style(s.FontSize(17), s.TextColor(spatialui.SpatialGold))
			ui.Text(promptText).Style(s.FontSize(13.5), s.FontWeight(550), s.TextColor(DeckWhite.Alpha(0.92)), s.SingleLine(true))
		})
	})
	ui.Show(showAction, func() {
		card := ui.Column().Key("spatial-prompt-card").Style(
			s.Align(s.Center), s.Gap(12),
			s.Padding(20, 26), s.Radius(18),
			s.BorderWidth(1), s.BorderColor(DeckWhite.Alpha(.17)),
			s.Shadow(s.BoxShadow{Y: 12, Blur: 32, Color: s.RGBA(0, 0, 0, 0.38)}),
		)
		a.deckPopoverSurface(card)
		card.Children(func() {
			ui.Icon(uitheme.IcSpatial).Style(s.FontSize(26), s.TextColor(spatialui.SpatialGold.Alpha(0.94)))
			ui.Text(promptText).Style(s.FontSize(13.5), s.FontWeight(550), s.TextColor(DeckWhite.Alpha(0.92)), s.SingleLine(true))
			btn := ui.ButtonBase().Key("spatial-switch-atmos").Label(locales.PlayerSpatialSwitchAction()).
				Disabled(switching).
				OnClick(func() {
					if p.SwitchStream == nil {
						return
					}
					if target, ok := a.atmosEC3Target(); ok {
						p.SwitchStream(target)
					}
				}).
				Style(
					s.Height(32), s.Padding(0, 16), s.Radius(16),
					s.Background(DeckWhite.Alpha(0.94)), s.Align(s.Center), s.Justify(s.Center),
					uikit.StPointerCursor, s.Hover(s.Opacity(0.90)), s.Pressed(s.Scale(0.97)),
					s.Disabled(s.Opacity(0.55)), ui.Animate(DeckTouch),
				)
			btn.Children(func() {
				ui.Text(locales.PlayerSpatialSwitchAction()).Style(s.FontSize(13), s.FontWeight(650), s.TextColor(s.Hex("#181d2c")), s.SingleLine(true))
			})
		})
	})
}

func (a View) spatialCompactPlayButton() {
	p := a.Player()
	GlassRow().Children(func() {
		playLabel := func() string {
			if p.Playing() {
				return locales.PlayerPause()
			}
			return locales.PlayerPlay()
		}
		transportKey("spatial-toggle", deckButton, p.Toggle).Label(playLabel).Children(func() {
			p.transportIcon(18, DeckWhite)
		})
	})
}

func (a View) spatialMiniTransport() {
	p := a.Player()
	GlassRow().Style(s.Gap(2)).Children(func() {
		p.skipKey("spatial-prev", locales.PlayerPrevious(), deckButton, 16, DeckWhite, -1, p.Previous)
		playLabel := func() string {
			if p.Playing() {
				return locales.PlayerPause()
			}
			return locales.PlayerPlay()
		}
		transportKey("spatial-toggle", deckButton, p.Toggle).Label(playLabel).Children(func() {
			p.transportIcon(18, DeckWhite)
		})
		p.skipKey("spatial-next", locales.PlayerNext(), deckButton, 16, DeckWhite, 1, func() { p.Send("next", 0) })
	})
}

// spatialTuningPopover consolidates secondary spatial stage controls (Tour,
// Walk, Focus, Height, Room externalization, Dynamics, Reset, and concise
// gesture guide) into a single frosted Liquid Glass AMDL popover.
func (a View) spatialTuningPopover(stage *spatialui.SpatialStageState, open *ui.Signal[bool], headTrackOn *ui.Signal[bool], roomSig *ui.Signal[string], dynSig *ui.Signal[bool], onPickRoom func(string), onToggleDyn func(bool), pushTuning func(), resetAllPose func()) {
	hasActiveTuning := func() bool {
		return stage.Tour.Get() || stage.Walk.Get() || stage.Focus.Get() > 0.01 || stage.Height.Get() > 1.05 || roomSig.Get() != ""
	}
	var trigger ui.Element
	GlassRow().Children(func() {
		trigger = ui.ButtonBase().Key("spatial-tuning").Label(locales.PlayerSpatialControls()).
			Checked(open.Get).
			OnClick(func() { open.Set(!open.Peek()) }).
			Style(
				s.Height(deckButton), s.Padding(0, 11), s.Radius(deckButton/2),
				s.Gap(6), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer),
				s.When(open.Get, s.Background(DeckWhite.Alpha(.93))),
				s.When(func() bool { return !open.Get() }, s.Hover(s.Background(DeckWhite.Alpha(.10)))),
				s.Pressed(s.Opacity(.72)), ui.Animate(DeckTouch),
			)
		trigger.Children(func() {
			ui.Icon(uitheme.IcSliders).Style(
				s.FontSize(14), s.TextColor(DeckWhite),
				s.When(func() bool { return !open.Get() && hasActiveTuning() }, s.TextColor(spatialui.SpatialGold)),
				s.When(open.Get, s.TextColor(deckActiveInk)),
			)
			ui.Text(locales.PlayerSpatialControls()).Style(
				DeckSegLabelSty,
				s.TextColor(DeckWhite), s.When(open.Get, s.TextColor(deckActiveInk)),
			)
		})
	})
	ui.PopoverBase(trigger, open, func(panel ui.Element) {
		panel.Style(a.FadeMotion(uikit.FadeEnter))
		card := ui.Column().Key("spatial-tuning-popover").Style(
			s.Width(392), s.MaxWidth(func() s.Length { return s.Px(max(120, min(392, ui.Current().Size().Get().Width-24))) }), s.Padding(12), s.Gap(10), s.Radius(15),
			s.BorderWidth(1), s.BorderColor(DeckWhite.Alpha(.17)),
			s.Shadow(s.BoxShadow{Y: 8, Blur: 24, Color: s.RGBA(0, 0, 0, 0.34)}),
			a.FadeMotion(uikit.FadeExit),
		)
		a.deckPopoverSurface(card)
		card.Children(func() {
			// Mode toggles row: Tour + Walk + (HeadTrack on narrow screens) + Reset.
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Wrap(true), s.Gap(6)).Children(func() {
				spatialPopoverToggle("spatial-tour", locales.PlayerSpatialTour(), stage.Tour.Get, func() {
					if !headTrackOn.Peek() {
						stage.Tour.Set(!stage.Tour.Peek())
					}
				})
				spatialPopoverToggle("spatial-walk", locales.PlayerSpatialWalk(), stage.Walk.Get, func() {
					stage.Walk.Set(!stage.Walk.Peek())
				})
				ui.Show(func() bool {
					sz := ui.Current().Size().Get()
					if !(sz.Width < 700 || (sz.Width >= 700 && sz.Height < 500)) {
						return false
					}
					ctrl := a.spatialControlLive()
					return ctrl != nil && ctrl.HeadTrackSupported != nil && ctrl.HeadTrackSupported()
				}, func() {
					spatialPopoverToggle("spatial-headtrack-pop", locales.PlayerSpatialHeadTrack(), headTrackOn.Get, func() {
						ctrl := a.SpatialControl()
						if ctrl == nil || ctrl.SetHeadTracking == nil {
							return
						}
						next := !headTrackOn.Peek()
						if err := ctrl.SetHeadTracking(next); err == nil {
							headTrackOn.Set(next)
							if next {
								stage.Tour.Set(false)
							}
						}
					})
				})
				ui.Spacer()
				btn := ui.ButtonBase().Key("spatial-reset").Label(locales.PlayerSpatialReset()).OnClick(resetAllPose).Style(
					s.Height(deckButton), s.Padding(0, 12), s.Radius(deckButton/2),
					s.Background(deckWash), s.Align(s.Center), s.Justify(s.Center),
					s.Cursor(s.CursorPointer), s.Hover(s.Background(DeckWhite.Alpha(.18))), s.Pressed(s.Opacity(.72)),
					ui.Animate(DeckTouch),
				)
				btn.Children(func() {
					ui.Text(locales.PlayerSpatialReset()).Style(DeckSegLabelSty, s.TextColor(DeckWhite))
				})
			})
			// Hairline divider.
			ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(DeckWhite.Alpha(.10)))
			// Focus & Height sliders (matching player_slider.go expanding-capsule style).
			// Size the shared label column to fit both localized slider labels
			// (e.g. Japanese "フォーカス") without truncation while keeping tracks aligned.
			sliderLabelStyle := s.Of(s.FontSize(12), s.FontWeight(600), s.SingleLine(true))
			sliderLabelW := func() float32 {
				ctx := ui.Current()
				_ = ctx.Locale()
				w := max(
					ctx.ShapeText(locales.PlayerSpatialFocus(), sliderLabelStyle, 0).Width,
					ctx.ShapeText(locales.PlayerSpatialHeight(), sliderLabelStyle, 0).Width,
				)
				return max(44, float32(math.Ceil(float64(w)))+4)
			}
			spatialPopoverSlider("spatial-focus", locales.PlayerSpatialFocus(), sliderLabelW, stage.Focus, 0, 1, 0.05, func(v float64) string {
				return fmt.Sprintf("%.0f%%", v*100)
			}, pushTuning)
			spatialPopoverSlider("spatial-height", locales.PlayerSpatialHeight(), sliderLabelW, stage.Height, 1.0, 3.0, 0.1, func(v float64) string {
				return fmt.Sprintf("%.1f×", v)
			}, pushTuning)
			// Hairline divider.
			ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(DeckWhite.Alpha(.10)))
			// Acoustic rendering controls (Room externalization + Dynamics).
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
				ui.Text(locales.PlayerSpatialRoom()).Style(s.FontSize(12), s.FontWeight(600), s.TextColor(DeckWhite.Alpha(.88)), s.MinWidth(44), s.NoShrink(true), s.SingleLine(true))
				ui.Spacer()
				spatialRoomSegmented(roomSig, onPickRoom)
			})
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
				ui.Text(locales.PlayerSpatialDynamics()).AccessHidden(true).Style(s.FontSize(12), s.FontWeight(600), s.TextColor(DeckWhite.Alpha(.88)), s.SingleLine(true))
				ui.Spacer()
				sw := deckToggle("spatial-dynamics", dynSig, locales.PlayerSpatialDynamics())
				sw.OnChange(func() { onToggleDyn(dynSig.Peek()) })
			})
			// Concise single-line gesture footer inside the popover.
			ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(DeckWhite.Alpha(.10)))
			ui.Text(locales.PlayerSpatialHint()).Style(
				s.FontSize(10.5), s.TextColor(DeckMuted.Alpha(.78)), s.LineHeight(1.35),
			)
		})
	}, ui.Placement{Side: ui.SideTop, Align: s.Center, Offset: 68, EdgeMargin: 16})
}

func spatialChipNeedsRepaint(i, hovNow, prevHover int, hoverChanged, mixChanged bool, lvl, prevLvl float32) bool {
	if mixChanged {
		return true
	}
	if hoverChanged && (i == hovNow || i == prevHover) {
		return true
	}
	return math.Abs(float64(lvl-prevLvl)) >= 0.025
}

func spatialObjectsMask(count int) uint16 {
	if count <= 0 {
		count = 12
	}
	if count >= spatial.MaxObjects {
		return ^uint16(0)
	}
	return uint16((1 << count) - 1)
}

func deckToggle(key string, on *ui.Signal[bool], name string) ui.Element {
	c := ui.Current()
	phase := ui.NewAnimated(uikit.Pick[float32](on.Peek(), 1, 0), uikit.ControlSlide)
	ui.Watch(on.Get, func(next, _ bool) {
		phase.Animate(uikit.Pick[float32](next, 1, 0), uikit.ControlMotion(c, "Switch", uikit.ControlSlide))
	})
	sw := ui.SwitchBase(on).Key(key).Label(name).Style(
		s.Width(uikit.SwitchWidth), s.Height(20), s.Radius(uitheme.RadiusFull),
		s.Cursor(s.CursorPointer),
	)
	ui.Effect(func() {
		_ = phase.Get()
		sw.Repaint()
	})
	sw.Draw(func(p *ui.Painter, r ui.Rect) {
		t := phase.Peek()
		track := DeckWhite.Alpha(.22).Mix(spatialui.SpatialGold, t)
		p.Fill(r, track, uitheme.RadiusFull)
		left, right := uikit.LiquidSpan(2, 18, 16, 32, t, 14)
		p.Fill(ui.Rect{X: r.X + left, Y: r.Y + 2, W: right - left, H: 16}, s.RGB(255, 255, 255), uitheme.RadiusFull)
	})
	return sw
}

func spatialPopoverToggle(key, label string, active func() bool, click func()) {
	b := ui.ButtonBase().Key(key).Label(label).Checked(active).OnClick(click).Style(
		s.Height(deckButton), s.Padding(0, 12), s.Radius(deckButton/2),
		s.Background(deckWash),
		s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer),
		s.When(active, s.Background(DeckWhite.Alpha(.93))),
		s.When(func() bool { return !active() }, s.Hover(s.Background(DeckWhite.Alpha(.18)))),
		s.Pressed(s.Opacity(.72)), ui.Animate(DeckTouch),
	)
	b.Children(func() {
		ui.Text(label).Style(
			DeckSegLabelSty,
			s.TextColor(DeckWhite), s.When(active, s.TextColor(deckActiveInk)),
		)
	})
}

// spatialPopoverSlider uses AMDL's exact player_slider.go expanding-capsule
// geometry (round stroke growing smoothly on hover/drag, no separate round knob).
func spatialPopoverSlider(key, label string, labelW func() float32, val *ui.Signal[float64], minV, maxV, step float64, formatVal func(float64) string, onChange func()) {
	ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
		ui.Text(label).AccessHidden(true).Style(
			s.FontSize(12), s.FontWeight(600), s.TextColor(DeckWhite.Alpha(.88)),
			s.Width(func() s.Length { return s.Px(labelW()) }), s.NoShrink(true), s.SingleLine(true),
		)
		const inset = float32(5)
		track := ui.SliderBase(val, func() float64 { return minV }, func() float64 { return maxV }, ui.SliderOptions{Step: step}).
			Key(key).Label(label).Value(func() string { return formatVal(val.Get()) }).
			OnChange(onChange).
			Style(s.Grow(1), s.MinWidth(120), s.Height(20), s.Padding(0, inset), s.Cursor(s.CursorPointer))
		hover, down := ui.NewSignal(false), ui.NewSignal(false)
		track.OnHover(hover.Set)
		track.OnPointer(func(e ui.PointerEvent) {
			switch e.Kind {
			case ui.PointerPress:
				if e.Button == 0 {
					down.Set(true)
				}
			case ui.PointerRelease, ui.PointerCancel:
				down.Set(false)
			}
		})
		touch := ui.AnimateTo(func() float32 {
			if down.Get() {
				return 2
			}
			if hover.Get() {
				return 1
			}
			return 0
		}, uikit.CtxSlowed(ui.Current(), ui.Animation{Duration: 145 * time.Millisecond, Ease: ui.EaseOut}))
		var sliderVals *shader.Values
		track.Draw(func(paint *ui.Painter, r ui.Rect) {
			k := touch.Peek()
			if track.FocusVisible() {
				k = max(k, 1)
			}
			h := float32(4) + 2*k
			r.X += inset
			r.W = max(0, r.W-2*inset)
			frac := spatialui.Clamp32(float32((val.Peek()-minV)/(maxV-minV)), 0, 1)
			PaintCapsuleSlider(paint, &sliderVals, r, h, frac, DeckWhite.Alpha(.26+.04*k), DeckWhite.Alpha(.90+.10*min(1, k)))
		})
		ui.Effect(func() { _ = val.Get(); _ = touch.Get(); track.Repaint() })
		ui.Text(func() string { return formatVal(val.Get()) }).Style(
			s.FontSize(11.5), s.TextColor(DeckMuted), s.FontFeatures("tnum"), s.MinWidth(40), s.NoShrink(true), s.TextAlign(s.End), s.SingleLine(true),
		)
	})
}

func (a View) spatialHeadModelPicker(headSig *ui.Signal[string], open *ui.Signal[bool], onPick func(string)) {
	models := spatial.HeadModels()
	GlassRow().Children(func() {
		sel := ui.SelectBaseOpen(headSig, open)
		headLabel := func() string {
			id := headSig.Get()
			for _, m := range models {
				if m.ID == id {
					return m.ID + " " + m.Name
				}
			}
			return id
		}
		trig := sel.Trigger.Key("spatial-head-model").Label(locales.PlayerSpatialHeadModel()).Style(
			s.Height(deckButton), s.Padding(0, 10), s.Radius(deckButton/2), s.Gap(5),
			s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer),
			s.When(open.Get, s.Background(DeckWhite.Alpha(.18))),
			s.When(func() bool { return !open.Get() }, s.Hover(s.Background(DeckWhite.Alpha(.10)))),
			ui.Animate(DeckTouch),
		)
		uikit.BindSelectA11y(trig, locales.PlayerSpatialHeadModel(), open.Get, headLabel)
		trig.OnChange(func() {
			onPick(headSig.Peek())
		})
		trig.Children(func() {
			ui.Icon(uitheme.IcHeadset).Style(s.FontSize(14), s.TextColor(DeckMuted))
			ui.Text(func() string { return headSig.Get() }).Style(
				DeckSegLabelSty, s.TextColor(DeckWhite), s.FontFeatures("tnum"), s.MinWidth(24),
			)
			ui.Icon(uitheme.IcChevron).Style(s.FontSize(11), s.TextColor(DeckMuted))
		})
		sel.Popup(func(panel ui.Element) {
			panel.Style(
				s.Width(244), s.MaxWidth(func() s.Length { return s.Px(max(120, min(244, ui.Current().Size().Get().Width-24))) }), s.MaxHeight(340), s.Padding(5), s.Gap(2), s.Radius(14),
				s.BorderWidth(1), s.BorderColor(DeckWhite.Alpha(.17)),
				s.Shadow(s.BoxShadow{Y: 8, Blur: 22, Color: s.RGBA(0, 0, 0, 0.34)}),
			)
			a.deckPopoverSurface(panel)
			ui.ScrollView().Style(s.Width(s.Fill), s.MaxHeight(328)).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.Gap(1)).Children(func() {
					for _, m := range models {
						model := m
						item := sel.Item(model.ID).Label(model.ID+" "+model.Name).Style(
							s.Height(30), s.Padding(0, 10), s.Radius(9), s.Align(s.Center), s.Gap(8),
							s.Cursor(s.CursorPointer), s.Hover(s.Background(deckWash)), s.Focused(s.Background(deckWash)),
						)
						item.Children(func() {
							ui.Text(model.ID).Style(s.FontSize(12), s.FontWeight(700), s.TextColor(DeckWhite), s.Width(32), s.FontFeatures("tnum"), s.SingleLine(true))
							ui.Text(model.Name).Style(s.FontSize(12), s.TextColor(DeckMuted), s.Grow(1), s.SingleLine(true), s.Ellipsis("…"))
							ui.Icon(uitheme.IcCheck).Style(s.FontSize(12), s.TextColor(spatialui.SpatialGold), s.When(func() bool { return headSig.Get() != model.ID }, s.Opacity(0)))
						})
					}
				})
			})
		}, ui.Placement{Side: ui.SideBottom, Align: s.End, Offset: 8, EdgeMargin: 16})
	})
}

// DeckSegments renders a glass segmented capsule matching AMDL's exact
// glassRow (3px uniform inset on every edge, deckButton=32px tall inner pills)
// plus AMDL's liquid selectionBox sliding indicator & clipped ink wipe.
func DeckSegments(key string, selected *ui.Signal[int], labels []func() string, onPick func(int)) {
	c := ui.Current()
	parts := ui.SegmentedBase(selected)
	track := parts.Group.Key(key).Style(
		s.Align(s.Center), s.Height(deckCapsule), s.Radius(deckCapsule/2),
		s.Padding(2), s.Gap(2), deckGlass,
	)
	segs := make([]ui.Element, len(labels))
	phase := ui.NewAnimated(1, uikit.ControlSlide)
	var from ui.Rect
	local := func(i int) ui.Rect {
		if i < 0 || i >= len(segs) {
			return ui.Rect{}
		}
		r, parent := segs[i].LayoutBounds(), track.LayoutBounds()
		r.X -= parent.X
		r.Y -= parent.Y
		return r
	}
	ui.Watch(selected.Get, func(next, prev int) {
		if onPick != nil && next != prev {
			onPick(next)
		}
		start := local(prev)
		if phase.Peek() < 1 && !start.Empty() {
			start = uikit.SelectionBox(from, start, phase.Peek())
		}
		from = start
		target := local(next)
		if from.Empty() || target.Empty() || from == target {
			phase.Jump(1)
			return
		}
		phase.Jump(0)
		phase.Animate(1, uikit.ControlMotion(c, "Selection", uikit.ControlSlide))
	})
	ui.Effect(func() {
		_ = phase.Get()
		track.Repaint()
	})
	track.DrawOver(func(p *ui.Painter, at ui.Rect) {
		t := phase.Peek()
		if t >= 1 {
			return
		}
		target := local(selected.Peek())
		if target.Empty() {
			return
		}
		r := uikit.SelectionBox(from, target, t)
		r.X += at.X
		r.Y += at.Y
		p.Fill(r, DeckWhite.Alpha(.93), r.H/2)
		parent := track.LayoutBounds()
		p.Clip(r, r.H/2, func() {
			for i, seg := range segs {
				b := seg.LayoutBounds()
				b.X += at.X - parent.X
				b.Y += at.Y - parent.Y
				if !r.Intersect(b).Empty() {
					l := p.ShapeText(labels[i](), DeckSegLabelSty, 0)
					p.Text(l, b.X+(b.W-l.Width)/2, b.Y+(b.H-l.Height)/2, deckActiveInk)
				}
			}
		})
	})
	still := ui.NewMemo(func() bool { return phase.Get() >= 1 }).Get
	selIdx := ui.NewSelector(selected)
	track.Children(func() {
		for i, lFn := range labels {
			idx := i
			labelFn := lFn
			isSel := func() bool { return selIdx.Is(idx) }
			seg := parts.Segment().Style(
				s.Height(deckButton), s.Padding(0, 11), s.Radius(deckButton/2),
				s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer),
				s.When(func() bool { return isSel() && still() }, s.Background(DeckWhite.Alpha(.93))),
				s.When(func() bool { return !isSel() }, s.Hover(s.Background(DeckWhite.Alpha(.10)))),
			)
			segs[idx] = seg
			seg.Children(func() {
				ui.Text(labelFn).Style(
					DeckSegLabelSty,
					s.TextColor(func() s.Color {
						if isSel() && still() {
							return deckActiveInk
						}
						return DeckWhite
					}),
				)
			})
		}
	})
}

func spatialRoomSegmented(roomSig *ui.Signal[string], onPick func(string)) {
	ids := []string{
		string(spatial.RoomDry),
		string(spatial.RoomNear),
		string(spatial.RoomMid),
		string(spatial.RoomFar),
	}
	labels := []func() string{
		locales.PlayerSpatialRoomDry,
		locales.PlayerSpatialRoomNear,
		locales.PlayerSpatialRoomMid,
		locales.PlayerSpatialRoomFar,
	}
	indexOf := func(id string) int {
		for i, v := range ids {
			if v == id {
				return i
			}
		}
		return 0
	}
	sel := ui.NewSignal(indexOf(roomSig.Peek()))
	ui.Watch(roomSig.Get, func(id, _ string) {
		if idx := indexOf(id); idx != sel.Peek() {
			sel.Set(idx)
		}
	})
	DeckSegments("spatial-room", sel, labels, func(idx int) {
		if idx >= 0 && idx < len(ids) && ids[idx] != roomSig.Peek() {
			onPick(ids[idx])
		}
	})
}

func spatialViewSegmented(fpv *ui.Signal[bool]) {
	labels := []func() string{
		locales.PlayerSpatialOrbit,
		locales.PlayerSpatialFirstPerson,
	}
	indexOf := func(on bool) int {
		if on {
			return 1
		}
		return 0
	}
	sel := ui.NewSignal(indexOf(fpv.Peek()))
	ui.Watch(fpv.Get, func(on, _ bool) {
		if idx := indexOf(on); idx != sel.Peek() {
			sel.Set(idx)
		}
	})
	DeckSegments("spatial-view", sel, labels, func(idx int) {
		want := idx == 1
		if want != fpv.Peek() {
			fpv.Set(want)
		}
	})
}

func spatialGlassToggle(key, label string, active func() bool, click func()) {
	GlassRow().Children(func() {
		b := ui.ButtonBase().Key(key).Label(label).Checked(active).OnClick(click).Style(
			s.Height(deckButton), s.Padding(0, 11), s.Radius(deckButton/2),
			s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer),
			s.When(active, s.Background(DeckWhite.Alpha(.93))),
			s.When(func() bool { return !active() }, s.Hover(s.Background(DeckWhite.Alpha(.10)))),
			s.Pressed(s.Opacity(.72)), ui.Animate(DeckTouch),
		)
		b.Children(func() {
			ui.Text(label).Style(
				DeckSegLabelSty,
				s.TextColor(DeckWhite), s.When(active, s.TextColor(deckActiveInk)),
			)
		})
	})
}

// spatialSpectrumRibbon is AMDL's sleek glass 16-channel live acoustic bar
// matching glassRow's exact 3px uniform inset and deckButton=32px inner height:
// click any column to toggle its ON/OFF audible state (3D canvas orbs remain
// Solo/focus), right-click or Alt-click to Solo, hover to spotlight.
func (a View) spatialSpectrumRibbon(stage *spatialui.SpatialStageState, toggleChannel, toggleSolo func(int), applyMix func(spatial.ObjectMix)) {
	c := ui.Current()
	allMask := func() uint16 { return spatialObjectsMask(stage.ObjCount.Get()) }
	allOn := func() bool {
		m := stage.MixSig.Get()
		return m.SoloMask == 0 && (m.MuteMask&allMask()) == 0
	}
	ui.Row().Style(s.Width(s.Fill), s.Justify(s.Center)).Children(func() {
		strip := uikit.ScrollXStrip("spatial-spectrum-scroll", func() {
			ui.Row().Key("spatial-ribbon").Style(
				s.Height(SpatialRibbonHeight), s.Padding(0, 12), s.Justify(s.Center), s.Align(s.Center), s.Gap(8),
			).Children(func() {
				bar := GlassRow().Style(s.Gap(2))
				bar.Children(func() {
					for i := range spatial.MaxObjects {
						idx := i
						visible := func() bool {
							n := stage.ObjCount.Get()
							if n <= 0 {
								return idx < 12
							}
							return idx < n
						}
						ui.Show(visible, func() {
							audibleOn := func() bool { return stage.MixSig.Get().Audible(idx) }
							soloOn := func() bool { return stage.MixSig.Get().Soloed(idx) }
							var suppressNextClick bool
							colBtn := ui.ButtonBase().Key(fmt.Sprintf("spatial-ch-%d", idx)).
								Label(locales.PlayerSpatialObjectLabel(idx+1)).
								Checked(audibleOn).
								OnPointer(func(e ui.PointerEvent) {
									if e.Kind == ui.PointerRelease {
										if e.Button == 1 {
											toggleSolo(idx)
										} else if e.Mods&ui.Alt != 0 {
											suppressNextClick = true
											toggleSolo(idx)
										}
									}
								}).
								OnClick(func() {
									if suppressNextClick {
										suppressNextClick = false
										return
									}
									toggleChannel(idx)
								}).
								Style(
									s.Width(deckButton), s.Height(deckButton), s.Radius(deckButton/2),
									s.Justify(s.Center), s.Align(s.Center), s.Cursor(s.CursorPointer),
								)
							stage.ChipEls[idx] = colBtn
							ui.OnCleanup(func() {
								if stage.ChipEls[idx] == colBtn {
									stage.ChipEls[idx] = ui.Element{}
								}
							})
							colBtn.OnHover(func(in bool) {
								if in {
									stage.Hovered.Set(idx)
								} else if stage.Hovered.Peek() == idx {
									stage.Hovered.Set(-1)
								}
								if stage.CanvasEl.Valid() {
									stage.CanvasEl.Repaint()
								}
							})
							colBtn.Draw(func(paint *ui.Painter, r ui.Rect) {
								var isLFE bool
								var lvl float32
								if stage.HasSnap && idx < stage.LastSnap.Objects {
									obj := stage.LastSnap.Object[idx]
									isLFE = obj.IsLFE
									if isLFE {
										lvl = stage.LfeLevel
									} else {
										lvl = stage.Orbs[idx].Level
									}
								}
								hue := spatialui.SpatialHue(idx, isLFE)
								mix := stage.MixSig.Peek()
								audible := mix.Audible(idx)
								isSolo := mix.Soloed(idx)
								isHov := stage.Hovered.Peek() == idx

								if isSolo {
									paint.Fill(r, spatialui.SpatialGold.Alpha(0.24), r.H/2)
									paint.Border(r, spatialui.SpatialGold.Alpha(0.88), 1.2, r.H/2)
								} else if isHov {
									paint.Fill(r, DeckWhite.Alpha(.12), r.H/2)
								}

								// Rising luminous acoustic level bar clipped inside pill geometry.
								if lvl > 0.01 {
									alpha := float32(0.42)
									if !audible {
										alpha = 0.08
									}
									h := spatialui.Clamp32(lvl, 0, 1) * (r.H - 4)
									paint.Clip(r, r.H/2, func() {
										paint.Fill(ui.Rect{X: r.X + 2, Y: r.Y + r.H - 2 - h, W: r.W - 4, H: h},
											spatialui.HslColor(hue, 0.64, 0.62, alpha), 6)
									})
								}

								// Bottom micro status pip (gold for Solo, subtle dim dash when OFF).
								if isSolo {
									paint.Fill(ui.Rect{X: r.X + r.W/2 - 2.5, Y: r.Y + r.H - 5, W: 5, H: 2.5}, spatialui.SpatialGold, 1.25)
								} else if !audible {
									paint.Fill(ui.Rect{X: r.X + r.W/2 - 4, Y: r.Y + r.H - 4.5, W: 8, H: 1.5}, DeckWhite.Alpha(0.32), 0.75)
								}
							})
							colBtn.Children(func() {
								ui.Text(func() string {
									_ = stage.SceneActive.Get()
									_ = stage.ObjCount.Get()
									if stage.HasSnap && idx < stage.LastSnap.Objects {
										return spatialui.SpatialChannelTag(stage.LastSnap.Object[idx])
									}
									return fmt.Sprintf("%d", idx+1)
								}).Style(
									s.FontSize(10.5), s.FontWeight(650), s.FontFeatures("tnum"), s.SingleLine(true),
									s.TextColor(func() s.Color {
										_ = stage.SceneActive.Get()
										_ = stage.ObjCount.Get()
										isLFE := stage.HasSnap && idx < stage.LastSnap.Objects && stage.LastSnap.Object[idx].IsLFE
										if soloOn() {
											return spatialui.SpatialGoldHi
										}
										if !audibleOn() {
											return DeckWhite.Alpha(0.30)
										}
										if isLFE {
											return spatialui.SpatialGold.Alpha(0.95)
										}
										return DeckWhite.Alpha(0.86)
									}),
								)
							})
						})
					}
					// Inline hairline divider + Mute All / Restore All bulk toggle (symmetric width across states).
					ui.Box().Style(s.Width(1), s.Height(18), s.Margin(0, 4), s.Background(DeckWhite.Alpha(.14)))
					bulkLabel := func() string {
						if allOn() {
							return locales.PlayerSpatialMuteAll()
						}
						return locales.PlayerSpatialRestoreAll()
					}
					bulkFont := s.Of(s.FontSize(11.5), s.FontWeight(600), s.SingleLine(true))
					bulkMinW := func() float32 {
						_ = c.Locale()
						return max(
							c.ShapeText(locales.PlayerSpatialMuteAll(), bulkFont, 0).Width,
							c.ShapeText(locales.PlayerSpatialRestoreAll(), bulkFont, 0).Width,
						)
					}
					bulk := ui.ButtonBase().Key("spatial-restore").Label(bulkLabel).
						OnClick(func() {
							if allOn() {
								applyMix(spatial.ObjectMix{MuteMask: spatialObjectsMask(stage.ObjCount.Peek())})
							} else {
								applyMix(spatial.ObjectMix{})
							}
						}).
						Style(
							s.Height(deckButton), s.Padding(0, 11), s.Radius(deckButton/2),
							s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer),
							s.Hover(s.Background(DeckWhite.Alpha(.10))),
							s.Pressed(s.Opacity(.72)), ui.Animate(DeckTouch),
						)
					bulk.Children(func() {
						ui.Text(bulkLabel).Style(
							bulkFont, s.MinWidth(bulkMinW), s.TextAlign(s.Center),
							s.TextColor(DeckMuted), s.When(func() bool { return !allOn() }, s.TextColor(spatialui.SpatialGold)),
						)
					})
				})
			})
		})
		strip.Style(s.MaxWidth(func() s.Length { return s.Px(max(180, c.Size().Get().Width-24)) }))
	})
}

func wrapAngleDeg(deg float64) float64 {
	deg = math.Mod(deg+180, 360)
	if deg < 0 {
		deg += 360
	}
	return deg - 180
}

func clamp64(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func spatialLayoutLabel(layout string) string {
	switch strings.ToLower(strings.TrimSpace(layout)) {
	case "", string(spatial.Binaural):
		return locales.PlayerBinaural()
	default:
		return layout
	}
}
