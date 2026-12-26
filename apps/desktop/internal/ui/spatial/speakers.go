package spatial

import (
	"math"

	"github.com/SyngUp/amcore-hiro-go/player/spatial"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type spatialSpeakerKind uint8

const (
	speakerMonitor spatialSpeakerKind = iota
	speakerCeiling
	speakerSub
)

type SpatialSpeakerSpec struct {
	ch        int
	Label     string
	Pos       Vec3
	kind      spatialSpeakerKind
	worldSize float32
}

const (
	SpatialSpeakerRadius   = SpatialMixRadius * 1.18
	SpatialCeilingRadius   = SpatialSpeakerRadius * 0.70710678 // exact cos(45°) on speaker sphere
	SpatialCeilingZ        = SpatialSpeakerRadius * 0.70710678 // exact sin(45°) on speaker sphere
	spatialSubFloorOffsetZ = float32(0.44)
)

func speakerPosAz(azDeg, radius, z float32) Vec3 {
	rad := float64(azDeg) * math.Pi / 180
	// Azimuth 0° = Front (+Y), +90° = Right (+X), -90° = Left (-X).
	return Vec3{
		X: float32(math.Sin(rad)) * radius,
		Y: float32(math.Cos(rad)) * radius,
		Z: z,
	}
}

var (
	spatialSpeakers51  = buildSpatialSpeakers(spatial.Surround51)
	spatialSpeakers71  = buildSpatialSpeakers(spatial.Surround71)
	spatialSpeakers512 = buildSpatialSpeakers(spatial.Surround512)
	spatialSpeakers714 = buildSpatialSpeakers(spatial.Surround714)
)

// SpatialSpeakersForLayout returns the cached physical/virtual studio speaker
// array matching spatial.Layout channel ordering in amcore-hiro-go/player/spatial.
func SpatialSpeakersForLayout(layout spatial.Layout) []SpatialSpeakerSpec {
	switch layout {
	case spatial.Surround51:
		return spatialSpeakers51
	case spatial.Surround71:
		return spatialSpeakers71
	case spatial.Surround512:
		return spatialSpeakers512
	default:
		return spatialSpeakers714
	}
}

func buildSpatialSpeakers(layout spatial.Layout) []SpatialSpeakerSpec {
	const (
		rEar  = SpatialSpeakerRadius
		rTop  = SpatialCeilingRadius
		zTop  = SpatialCeilingZ
		zSub  = SpatialFloorZ + spatialSubFloorOffsetZ
		szMon = float32(0.38)
		szTop = float32(0.38)
		szSub = float32(0.44)
	)
	base51 := []SpatialSpeakerSpec{
		{ch: 0, Label: "L", Pos: speakerPosAz(-30, rEar, 0), kind: speakerMonitor, worldSize: szMon},
		{ch: 1, Label: "R", Pos: speakerPosAz(30, rEar, 0), kind: speakerMonitor, worldSize: szMon},
		{ch: 2, Label: "C", Pos: speakerPosAz(0, rEar, 0), kind: speakerMonitor, worldSize: szMon},
		{ch: 3, Label: "LFE", Pos: speakerPosAz(0, rEar*1.16, zSub), kind: speakerSub, worldSize: szSub},
	}
	switch layout {
	case spatial.Surround51:
		return append(base51,
			SpatialSpeakerSpec{ch: 4, Label: "Ls", Pos: speakerPosAz(-110, rEar, 0), kind: speakerMonitor, worldSize: szMon},
			SpatialSpeakerSpec{ch: 5, Label: "Rs", Pos: speakerPosAz(110, rEar, 0), kind: speakerMonitor, worldSize: szMon},
		)
	case spatial.Surround71:
		return append(base51,
			SpatialSpeakerSpec{ch: 4, Label: "Lb", Pos: speakerPosAz(-135, rEar, 0), kind: speakerMonitor, worldSize: szMon},
			SpatialSpeakerSpec{ch: 5, Label: "Rb", Pos: speakerPosAz(135, rEar, 0), kind: speakerMonitor, worldSize: szMon},
			SpatialSpeakerSpec{ch: 6, Label: "Ls", Pos: speakerPosAz(-90, rEar, 0), kind: speakerMonitor, worldSize: szMon},
			SpatialSpeakerSpec{ch: 7, Label: "Rs", Pos: speakerPosAz(90, rEar, 0), kind: speakerMonitor, worldSize: szMon},
		)
	case spatial.Surround512:
		return append(base51,
			SpatialSpeakerSpec{ch: 4, Label: "Ls", Pos: speakerPosAz(-110, rEar, 0), kind: speakerMonitor, worldSize: szMon},
			SpatialSpeakerSpec{ch: 5, Label: "Rs", Pos: speakerPosAz(110, rEar, 0), kind: speakerMonitor, worldSize: szMon},
			SpatialSpeakerSpec{ch: 6, Label: "Tfl", Pos: speakerPosAz(-45, rTop, zTop), kind: speakerCeiling, worldSize: szTop},
			SpatialSpeakerSpec{ch: 7, Label: "Tfr", Pos: speakerPosAz(45, rTop, zTop), kind: speakerCeiling, worldSize: szTop},
		)
	default:
		// Binaural renders internally through a full 7.1.4 virtual studio rig
		// matching SADIE II HRIR speaker directions (±30°/0°/±90°/±135° ear,
		// ±45°/±135° at +45° elevation overhead).
		return append(base51,
			SpatialSpeakerSpec{ch: 4, Label: "Lb", Pos: speakerPosAz(-135, rEar, 0), kind: speakerMonitor, worldSize: szMon},
			SpatialSpeakerSpec{ch: 5, Label: "Rb", Pos: speakerPosAz(135, rEar, 0), kind: speakerMonitor, worldSize: szMon},
			SpatialSpeakerSpec{ch: 6, Label: "Ls", Pos: speakerPosAz(-90, rEar, 0), kind: speakerMonitor, worldSize: szMon},
			SpatialSpeakerSpec{ch: 7, Label: "Rs", Pos: speakerPosAz(90, rEar, 0), kind: speakerMonitor, worldSize: szMon},
			SpatialSpeakerSpec{ch: 8, Label: "Tfl", Pos: speakerPosAz(-45, rTop, zTop), kind: speakerCeiling, worldSize: szTop},
			SpatialSpeakerSpec{ch: 9, Label: "Tfr", Pos: speakerPosAz(45, rTop, zTop), kind: speakerCeiling, worldSize: szTop},
			SpatialSpeakerSpec{ch: 10, Label: "Tbl", Pos: speakerPosAz(-135, rTop, zTop), kind: speakerCeiling, worldSize: szTop},
			SpatialSpeakerSpec{ch: 11, Label: "Tbr", Pos: speakerPosAz(135, rTop, zTop), kind: speakerCeiling, worldSize: szTop},
		)
	}
}

// SpeakerBasis returns an orthonormal (right, fwd, up) frame for a speaker
// aimed squarely at the central listening origin (0, 0, 0).
func SpeakerBasis(sp SpatialSpeakerSpec) (right, fwd, up Vec3) {
	if sp.kind == speakerCeiling {
		fwd = Vec3{-sp.Pos.X, -sp.Pos.Y, -sp.Pos.Z}.Norm()
	} else {
		fwd = Vec3{-sp.Pos.X, -sp.Pos.Y, 0}.Norm()
	}
	if fwd == (Vec3{}) {
		fwd = Vec3{0, -1, 0}
	}
	worldUp := Vec3{0, 0, 1}
	right = fwd.cross(worldUp).Norm()
	if right == (Vec3{}) {
		right = Vec3{1, 0, 0}
	}
	up = right.cross(fwd).Norm()
	return right, fwd, up
}

// PaintStudioSpeaker draws a clean 3D perspective wireframe cube placeholder
// oriented accurately toward the acoustic center (0, 0, 0), without floor
// stands, ceiling stems, or sprites.
func (st *SpatialStageState) PaintStudioSpeaker(paint *ui.Painter, cam SpatialCamera, sp SpatialSpeakerSpec, level float32) {
	sx, sy, depth, scale, ok := cam.Project(sp.Pos)
	if !ok {
		return
	}

	right, fwd, up := SpeakerBasis(sp)
	toCam := cam.Eye.Sub(sp.Pos).Norm()

	halfExtent := float32(0.16)
	if sp.kind == speakerSub {
		halfExtent = 0.19
	}
	halfW, halfD, halfH := halfExtent, halfExtent, halfExtent

	// Reactive acoustic tint (cool sapphire-ice shifting toward champagne gold when driven).
	accent := spatialIce
	if sp.kind == speakerSub {
		accent = SpatialGold
	} else if level > 0.25 {
		accent = accent.Mix(SpatialGold, Clamp32((level-0.25)/0.55, 0, 0.80))
	}
	depthAlpha := Clamp32(1.14-depth*0.028, 0.65, 1.0)

	// 1. Subtle reactive acoustic bloom behind active placeholder housing.
	size := Clamp32(sp.worldSize*scale, 22, 88)
	half := size * 0.5
	bloomAlpha := float32(0.07) + level*0.42
	bloomR := half * (1.35 + level*0.55)
	if cam.firstPerson {
		bloomAlpha = float32(0.04) + level*0.26
		bloomR = half * (1.15 + level*0.35)
	}
	st.stops3[0] = ui.GradientStop{At: 0, Color: accent.Alpha(bloomAlpha)}
	st.stops3[1] = ui.GradientStop{At: 0.55, Color: accent.Alpha(bloomAlpha * 0.24)}
	st.stops3[2] = ui.GradientStop{At: 1, Color: accent.Alpha(0)}
	paint.FillRadialGradient(ui.Rect{X: sx - bloomR, Y: sy - bloomR, W: 2 * bloomR, H: 2 * bloomR}, ui.RadialGradient{
		Center: ui.Point{X: 0.5, Y: 0.5},
		Radius: bloomR,
		Stops:  st.stops3[:],
	}, bloomR)

	// 2. True 3D perspective-projected architectural speaker box (8 corners, 12 edges).
	// Corners 0..3 = front acoustic baffle (+fwd), corners 4..7 = rear cabinet (-fwd).
	var corners [8]struct {
		x, y float32
		ok   bool
	}
	var minY, maxY, maxX float32
	minY = math.MaxFloat32
	maxY = -math.MaxFloat32
	maxX = -math.MaxFloat32
	allOK := true
	idx := 0
	for _, fd := range [2]float32{halfD, -halfD} {
		for _, hz := range [2]float32{halfH, -halfH} {
			for _, wr := range [2]float32{-halfW, halfW} {
				p := sp.Pos.Add(fwd.Mul(fd)).Add(up.Mul(hz)).Add(right.Mul(wr))
				px, py, _, _, pok := cam.Project(p)
				corners[idx] = struct {
					x, y float32
					ok   bool
				}{px, py, pok}
				if pok {
					minY = min(minY, py)
					maxY = max(maxY, py)
					maxX = max(maxX, px)
				} else {
					allOK = false
				}
				idx++
			}
		}
	}

	if allOK {
		// True 3D visibility-aware wireframe cube (no axis-aligned 2D AABB smudge
		// behind tilted boxes): hidden back edges stay whisper-thin for spatial
		// depth while visible front/side/top edges stay crisp and architectural.
		// Corner indices:
		//   Front (+fwd): 0=(+H,-W) 1=(+H,+W) 2=(-H,-W) 3=(-H,+W)
		//   Rear  (-fwd): 4=(+H,-W) 5=(+H,+W) 6=(-H,-W) 7=(-H,+W)
		showFront := fwd.Dot(toCam) > 0
		showRear := !showFront
		showTop := up.Dot(toCam) > 0
		showBot := !showTop
		showRight := right.Dot(toCam) > 0
		showLeft := !showRight

		hiddenCol := s.RGBA(205, 218, 240, (0.14+level*0.10)*depthAlpha)
		visCol := s.RGBA(224, 234, 250, (0.42+level*0.28)*depthAlpha)
		frontCol := s.RGBA(240, 246, 255, (0.58+level*0.36)*depthAlpha)
		if level > 0.25 || sp.kind == speakerSub {
			frontCol = frontCol.Mix(accent, Clamp32(0.40+level*0.52, 0, 0.88))
		}

		// Each of the 12 cube edges belongs to 2 adjacent faces: visible if either
		// adjacent face points toward the camera.
		type cubeEdge struct {
			a, b    int
			visible bool
			isFront bool
		}
		edges := [12]cubeEdge{
			// Rear face edges
			{4, 5, showRear || showTop, false},
			{5, 7, showRear || showRight, false},
			{7, 6, showRear || showBot, false},
			{6, 4, showRear || showLeft, false},
			// Side depth ribs
			{0, 4, showTop || showLeft, false},
			{1, 5, showTop || showRight, false},
			{2, 6, showBot || showLeft, false},
			{3, 7, showBot || showRight, false},
			// Front acoustic baffle perimeter
			{0, 1, showFront || showTop, true},
			{1, 3, showFront || showRight, true},
			{3, 2, showFront || showBot, true},
			{2, 0, showFront || showLeft, true},
		}
		drawDriver := func(behind bool) {
			baffleCenter := sp.Pos.Add(fwd.Mul(halfD))
			wx, wy, _, wscale, wok := cam.Project(baffleCenter)
			if !wok {
				return
			}
			radWorld := float32(0.092)
			if sp.kind == speakerSub {
				radWorld = 0.115
			}
			wr := Clamp32(radWorld*wscale, 3.5, 16)
			fillAlpha := float32(0.78) * depthAlpha
			ringAlpha := (0.52 + level*0.46) * depthAlpha
			if behind {
				// Seen through the transparent wireframe cabinet from behind:
				// keep the front baffle driver clearly visible without heavy
				// opaque fill blocking the interior ribs.
				fillAlpha = float32(0.42) * depthAlpha
				ringAlpha = (0.44 + level*0.40) * depthAlpha
			}
			paint.Fill(ui.Rect{X: wx - wr, Y: wy - wr, W: 2 * wr, H: 2 * wr},
				s.RGBA(8, 11, 18, fillAlpha), wr)
			paint.Border(ui.Rect{X: wx - wr, Y: wy - wr, W: 2 * wr, H: 2 * wr},
				accent.Alpha(ringAlpha), 1.35, wr)
		}

		// Draw in true 3D transparent-wireframe order:
		// - When looking from behind (!showFront), the front baffle and its
		//   driver aperture sit on the far side of the open wireframe cage, so
		//   paint them first and layer nearer side/rear ribs cleanly in front.
		// - When looking from the front (showFront), paint hidden/rear/side
		//   wireframe ribs first, then the front driver aperture and baffle.
		if !showFront {
			for _, e := range edges {
				if e.visible {
					continue
				}
				a, b := corners[e.a], corners[e.b]
				st.queueSeg(paint, a.x, a.y, b.x, b.y, 0.85, hiddenCol)
			}
			for _, e := range edges {
				if !e.visible || !e.isFront {
					continue
				}
				a, b := corners[e.a], corners[e.b]
				st.queueSeg(paint, a.x, a.y, b.x, b.y, 1.35+level*0.35, frontCol)
			}
			st.FlushSegs(paint)
			drawDriver(true)
			for _, e := range edges {
				if !e.visible || e.isFront {
					continue
				}
				a, b := corners[e.a], corners[e.b]
				st.queueSeg(paint, a.x, a.y, b.x, b.y, 1.10+level*0.20, visCol)
			}
			st.FlushSegs(paint)
		} else {
			for _, e := range edges {
				if e.visible {
					continue
				}
				a, b := corners[e.a], corners[e.b]
				st.queueSeg(paint, a.x, a.y, b.x, b.y, 0.85, hiddenCol)
			}
			for _, e := range edges {
				if !e.visible || e.isFront {
					continue
				}
				a, b := corners[e.a], corners[e.b]
				st.queueSeg(paint, a.x, a.y, b.x, b.y, 1.10+level*0.20, visCol)
			}
			st.FlushSegs(paint)
			drawDriver(false)
			for _, e := range edges {
				if !e.visible || !e.isFront {
					continue
				}
				a, b := corners[e.a], corners[e.b]
				st.queueSeg(paint, a.x, a.y, b.x, b.y, 1.45+level*0.45, frontCol)
			}
			st.FlushSegs(paint)
		}

		// Subtle inward acoustic aiming tick pointing from front baffle toward listener.
		bafflePt := sp.Pos.Add(fwd.Mul(halfD))
		aimTip := sp.Pos.Add(fwd.Mul(halfD + 0.18 + level*0.12))
		if ax0, ay0, _, _, ok0 := cam.Project(bafflePt); ok0 {
			if ax1, ay1, _, _, ok1 := cam.Project(aimTip); ok1 {
				st.paintSeg(paint, ax0, ay0, ax1, ay1, 1.1+level*0.5, accent.Alpha((0.26+level*0.48)*depthAlpha))
			}
		}
	}

	// 4. Minimal architectural channel badge (brightens gold when driven).
	if size >= 22 {
		tagCol := s.RGBA(255, 255, 255, 0.60+level*0.36)
		if level > 0.35 || (sp.kind == speakerSub && level > 0.20) {
			tagCol = SpatialGold.Alpha(0.78 + level*0.22)
		}
		tl := st.shapeText(paint, sp.Label, 10, 650, false)
		pillW := tl.Width + 10
		pillH := tl.Height + 3
		lx := sx - pillW/2
		var ly float32
		if allOK {
			ly = maxY + 5
			if sp.kind == speakerCeiling || (sp.Label == "C" && !cam.firstPerson) {
				ly = minY - pillH - 5
			} else if sp.kind == speakerSub && !cam.firstPerson {
				lx = maxX + 6
				ly = (minY+maxY)/2 - pillH/2
			}
		} else {
			ly = sy + half*0.78
			if sp.kind == speakerCeiling || (sp.Label == "C" && !cam.firstPerson) {
				ly = sy - half*0.78 - pillH
			}
		}
		pill := ui.Rect{X: lx, Y: ly, W: pillW, H: pillH}
		paint.Fill(pill, s.RGBA(10, 14, 24, 0.66), pillH/2)
		paint.Border(pill, tagCol.Alpha(0.34), 0.8, pillH/2)
		paint.Text(tl, lx+5, ly+1.5, tagCol)
	}
}
