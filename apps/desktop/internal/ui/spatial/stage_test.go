package spatial

import (
	"math"
	"testing"
	"time"

	"github.com/SyngUp/amcore-hiro-go/player/spatial"
	"github.com/egoist/mygo/ui"
)

func TestSpatialSpeakerLayoutsAndAiming(t *testing.T) {
	t.Parallel()
	cases := []struct {
		layout spatial.Layout
		want   int
	}{
		{spatial.Binaural, 12},
		{spatial.Surround714, 12},
		{spatial.Surround51, 6},
		{spatial.Surround71, 8},
		{spatial.Surround512, 8},
	}
	for _, tc := range cases {
		speakers := SpatialSpeakersForLayout(tc.layout)
		if got := len(speakers); got != tc.want {
			t.Errorf("spatialSpeakersForLayout(%q) = %d, want %d", tc.layout, got, tc.want)
		}
		for _, sp := range speakers {
			_, fwd, _ := SpeakerBasis(sp)
			toOrigin := Vec3{-sp.Pos.X, -sp.Pos.Y, 0}.Norm()
			if sp.kind == speakerCeiling {
				toOrigin = Vec3{-sp.Pos.X, -sp.Pos.Y, -sp.Pos.Z}.Norm()
			}
			if dot := fwd.Dot(toOrigin); dot < 0.999 {
				t.Errorf("%q speaker %s aim dot origin = %.4f, want >= 0.999", tc.layout, sp.Label, dot)
			}
		}
	}
	// Verify 7.1.4 / binaural virtual speaker azimuth & elevation match SADIE II HRIR directions.
	wantAngles := map[string][2]float64{
		"L": {-30, 0}, "R": {30, 0}, "C": {0, 0},
		"Ls": {-90, 0}, "Rs": {90, 0}, "Lb": {-135, 0}, "Rb": {135, 0},
		"Tfl": {-45, 45}, "Tfr": {45, 45}, "Tbl": {-135, 45}, "Tbr": {135, 45},
	}
	for _, sp := range SpatialSpeakersForLayout(spatial.Binaural) {
		want, ok := wantAngles[sp.Label]
		if !ok {
			continue // LFE is omnidirectional on floor
		}
		az := math.Atan2(float64(sp.Pos.X), float64(sp.Pos.Y)) * 180 / math.Pi
		horiz := math.Hypot(float64(sp.Pos.X), float64(sp.Pos.Y))
		el := math.Atan2(float64(sp.Pos.Z), horiz) * 180 / math.Pi
		if math.Abs(az-want[0]) > 0.1 || math.Abs(el-want[1]) > 0.1 {
			t.Errorf("binaural speaker %s = (az=%.1f°, el=%.1f°), want (%.1f°, %.1f°)", sp.Label, az, el, want[0], want[1])
		}
	}
}

func TestSpatialFirstPersonEdgeMarkerDirections(t *testing.T) {
	t.Parallel()
	r := ui.Rect{X: 20, Y: 10, W: 1200, H: 760}
	cam := BuildSpatialCamera(r, true, 0, 0, 0, 1, Vec3{}, spatial.Orientation{})

	if _, _, _, ok := spatialFirstPersonEdgeMarker(r, cam, Vec3{0, 1, 0}); ok {
		t.Fatal("front-center object should stay in the first-person playfield")
	}

	right, dx, dy, ok := spatialFirstPersonEdgeMarker(r, cam, Vec3{6, 1, 0})
	if !ok {
		t.Fatal("right-side object should receive an edge marker")
	}
	if right.X < r.X+r.W-spatialFPEdgeInset-0.1 || math.Abs(float64(dy)) > 0.01 || dx <= 0 {
		t.Fatalf("right marker = point=%+v dir=(%.3f, %.3f), want right edge", right, dx, dy)
	}

	back, dx, dy, ok := spatialFirstPersonEdgeMarker(r, cam, Vec3{0, -1, 0})
	if !ok {
		t.Fatal("rear object should receive an edge marker")
	}
	if back.Y < r.Y+r.H-spatialFPBottomClear-0.1 || math.Abs(float64(dx)) > 0.01 || dy <= 0 {
		t.Fatalf("back marker = point=%+v dir=(%.3f, %.3f), want bottom edge", back, dx, dy)
	}

	above, dx, dy, ok := spatialFirstPersonEdgeMarker(r, cam, Vec3{0, 1, 6})
	if !ok {
		t.Fatal("overhead object should receive an edge marker")
	}
	if above.Y > r.Y+spatialFPTopClear+0.1 || math.Abs(float64(dx)) > 0.01 || dy >= 0 {
		t.Fatalf("overhead marker = point=%+v dir=(%.3f, %.3f), want top edge", above, dx, dy)
	}
}

func TestSpatialDynamicObjectSilentOnsetAndPauseTrails(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	st := NewSpatialStageState(nil)
	now := time.Unix(1000, 0)

	// Priming/silent frame: dynamic object 1 carries raw OAMD (0,0,0) -> (-1,+1,0)
	// with zero RMS. It must NOT initialize at the front-left corner.
	silentSnap := spatial.SceneSnapshot{
		Frame:      0,
		SampleRate: 48000,
		Layout:     spatial.Binaural,
		Objects:    2,
		LFE:        0,
	}
	silentSnap.Object[0] = spatial.SceneObject{Index: 0, Bed: "LFE", IsLFE: true, Active: true, Gain: 1, Audible: true}
	silentSnap.Object[1] = spatial.SceneObject{Index: 1, Active: true, X: -1, Y: 1, Z: 0, Gain: 1, RMS: 0, Audible: true}

	st.Step(now, silentSnap, true, true, false, func(spatial.Orientation) {}, func() {})
	if st.Orbs[1].Initialized {
		t.Fatalf("silent dynamic object initialized prematurely at %+v", st.Orbs[1].Pos)
	}

	// First audible frame places object 1 on the right ceiling (+0.8, -0.4, +0.9).
	// It must snap cleanly into place with zero cross-room trail from front-left.
	activeSnap := silentSnap
	activeSnap.Frame = 1536
	activeSnap.Object[1] = spatial.SceneObject{Index: 1, Active: true, X: 0.8, Y: -0.4, Z: 0.9, Gain: 1, RMS: 0.35, Audible: true}
	now = now.Add(16 * time.Millisecond)
	st.Step(now, activeSnap, true, true, false, func(spatial.Orientation) {}, func() {})
	if !st.Orbs[1].Initialized {
		t.Fatal("audible dynamic object failed to initialize")
	}
	wantPos := Vec3{0.8 * SpatialMixRadius, -0.4 * SpatialMixRadius, 0.9 * SpatialMixRadius}
	if dist := st.Orbs[1].Pos.Sub(wantPos).len(); dist > 1e-4 {
		t.Fatalf("onset pos = %+v, want exact snap to %+v (dist=%.4f)", st.Orbs[1].Pos, wantPos, dist)
	}

	// Build a few motion frames so a trail exists, then pause with a silent reset
	// frame back at (-1, +1, 0): position must hold and trail must evaporate.
	for k := 1; k <= 6; k++ {
		now = now.Add(16 * time.Millisecond)
		activeSnap.Frame += 1536
		activeSnap.Object[1].X = 0.8 - float32(k)*0.03
		st.Step(now, activeSnap, true, true, false, func(spatial.Orientation) {}, func() {})
	}
	if st.Orbs[1].trailCount < 3 {
		t.Fatalf("expected active moving object to accumulate trail, got %d", st.Orbs[1].trailCount)
	}
	heldPos := st.Orbs[1].Pos
	for range 12 {
		now = now.Add(16 * time.Millisecond)
		silentSnap.Frame = activeSnap.Frame
		st.Step(now, silentSnap, true, false, false, func(spatial.Orientation) {}, func() {})
	}
	if st.Orbs[1].trailCount != 0 {
		t.Fatalf("expected paused trail to clear cleanly, got trailCount=%d", st.Orbs[1].trailCount)
	}
	if dist := st.Orbs[1].Pos.Sub(heldPos).len(); dist > 1e-4 {
		t.Fatalf("silent/paused reset dragged orb from %+v to %+v", heldPos, st.Orbs[1].Pos)
	}
}

func TestSpatialHitPicksFrontmostVisibleOrb(t *testing.T) {
	// The farther orb's center lies within the nearer one's silhouette.
	stage := SpatialStageState{hits: []spatialHitOrb{
		{index: 0, sx: 60, sy: 62, radius: 12, depth: 12},
		{index: 1, sx: 71, sy: 62, radius: 12, depth: 8},
	}}
	for _, tc := range []struct {
		x    float32
		want int
	}{{60, 1}, {61, 1}, {71, 1}, {47, 0}, {19, -1}} {
		if got := stage.HitOrbAt(tc.x, 62); got != tc.want {
			t.Errorf("x=%v: hit channel %d, want %d", tc.x, got, tc.want)
		}
	}
}
