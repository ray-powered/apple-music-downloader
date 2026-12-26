package spatial

import (
	"math"

	"github.com/SyngUp/amcore-hiro-go/player/spatial"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/shader"

	"amdl/apps/desktop/internal/widgets"
)

// spatialDomeShader renders every circular and curved architectural element of
// the 3D Dolby Atmos Spatial Stage analytically per physical pixel in a single
// GPU pass: all four concentric floor rings, the ear-level speaker horizon,
// the dashed overhead coaxial ring, both hemispherical meridian ribs, live
// LFE floor ripples, and directional Focus range arcs.
//
// Because each ring is solved directly from the exact perspective ray-plane
// intersection and its analytic screen-space Jacobian (with a smooth edge-on
// plane fallback when the camera crosses a ring's plane), every curve stays a
// mathematically exact pure ellipse at any zoom, drag/tour speed, or HiDPI
// scale with zero polygon segmentation and zero offscreen dome FBO churn.
var spatialDomeShader = widgets.MustPrepareShader(`package main

var Eye vec3
var Right vec3
var Up vec3
var Forward vec3
var Focal float
var ListenerXY vec2
var LfeRing0 vec4   // radius, width, alpha, active
var LfeRing1 vec4   // radius, width, alpha, active
var GoldColor vec3  // straight sRGB champagne gold
var FocusDir vec4   // flatFwd.x, flatFwd.y, halfAngle (>0 when active), length
var FocusMeta vec4  // tint.rgb, focus [0..1]

const (
	sdTwoPi    = 6.28318530718
	sdNearZ    = 0.14
	sdFloorZ   = -1.12
	sdLfeZ     = -1.11
	sdMixR     = 2.19327927
	sdSpeakerR = 2.58806954
	sdCeilingR = 1.83004152
	sdCeilingZ = 1.83004152
)

func strokeCov(distDIP, width, px float) float {
	hw := max(0.5*width, 0.5*px)
	thin := min(1.0, width/px)
	return clamp((hw+0.5*px-distDIP)/px, 0.0, 1.0) * thin
}

func blendOver(dst vec4, rgb vec3, a float) vec4 {
	a = clamp(a, 0.0, 1.0)
	return vec4(rgb*a, a) + dst*(1.0-a)
}

// edgePlaneRingCov handles grazing / dead edge-on views where Eye lies within
// a few centimeters of the ring's plane and the projected ellipse collapses
// toward a crisp hairline segment.
func edgePlaneRingCov(d, center, normal vec3, radius, width, px float, hemisphere bool) float {
	numer := dot(center-Eye, normal)
	denom := dot(d, normal)
	rn := dot(Right, normal)
	un := dot(Up, normal)
	planeGrad := sqrt(rn*rn+un*un) / Focal
	planeDistDIP := abs(denom) / max(planeGrad, 1e-5)
	c := strokeCov(planeDistDIP, width, px)
	if c <= 0.0 {
		return 0.0
	}
	eyeProj := Eye + normal*numer
	dProj := d - normal*denom
	dLen := length(dProj)
	if dLen <= 1e-5 {
		return 0.0
	}
	dHat := dProj / dLen
	oc := center - eyeProj
	sMid := dot(oc, dHat)
	perp2 := dot(oc, oc) - sMid*sMid
	r2 := radius * radius
	if perp2 > r2 {
		return 0.0
	}
	halfChord := sqrt(max(0.0, r2-perp2))
	sA := sMid - halfChord
	sB := sMid + halfChord
	minS := sdNearZ * dLen
	if hemisphere {
		hitA := sA >= minS && (eyeProj.z+dHat.z*sA) >= 0.0
		hitB := sB >= minS && (eyeProj.z+dHat.z*sB) >= 0.0
		if !hitA && !hitB {
			return 0.0
		}
	} else if sB < minS {
		return 0.0
	}
	return c
}

// planeCircleCov evaluates the exact anti-aliased coverage of a 3D circle in
// an arbitrary plane, optionally clipped to the upper hemisphere (z >= 0) or
// broken into anti-aliased angular dashes (for horizontal rings).
func planeCircleCov(d, center, normal vec3, radius, width, px float, hemisphere bool, dashCount float) float {
	numer := dot(center-Eye, normal)
	absNumer := abs(numer)
	denom := dot(d, normal)

	covPlane := 0.0
	if absNumer > 0.004 && abs(denom) > 1e-5 {
		t := numer / denom
		if t >= sdNearZ {
			p := Eye + d*t
			if !hemisphere || p.z >= -0.15 {
				q := p - center
				r := length(q)
				if abs(r-radius) < radius*0.65+0.65 {
					rn := dot(Right, normal)
					un := dot(Up, normal)
					sc := t / Focal
					dPdx := (Right - d*(rn/denom)) * sc
					dPdy := (Up - d*(un/denom)) * (-sc)
					rho := q / max(r, 1e-5)
					gx := dot(rho, dPdx)
					gy := dot(rho, dPdy)
					grad := sqrt(gx*gx + gy*gy)
					distDIP := abs(r-radius) / max(grad, 1e-5)
					covPlane = strokeCov(distDIP, width, px)
					if covPlane > 0.0 {
						if hemisphere {
							gz := sqrt(dPdx.z*dPdx.z + dPdy.z*dPdy.z)
							zDIP := p.z / max(gz, 1e-5)
							covPlane *= clamp(0.5+zDIP/px, 0.0, 1.0)
						}
						if dashCount > 0.5 {
							ang := atan2(q.y, q.x)
							phase := fract(ang * (dashCount / sdTwoPi))
							period := sdTwoPi * radius / dashCount
							dashDistWorld := (abs(phase-0.5) - 0.25) * period
							tau := vec3(-rho.y, rho.x, 0.0)
							tx := dot(tau, dPdx)
							ty := dot(tau, dPdy)
							arcGrad := sqrt(tx*tx + ty*ty)
							dashDistDIP := dashDistWorld / max(arcGrad, 1e-5)
							periodPx := period / max(arcGrad*px, 1e-5)
							dashMask := clamp(0.5-dashDistDIP/px, 0.0, 1.0)
							dashFade := smoothstep(2.0, 4.0, periodPx)
							covPlane *= mix(0.5, dashMask, dashFade)
						}
					}
				}
			}
		}
	}

	if absNumer >= 0.032 {
		return covPlane
	}
	covEdge := edgePlaneRingCov(d, center, normal, radius, width, px, hemisphere)
	if dashCount > 0.5 {
		covEdge *= 0.5
	}
	edgeW := 1.0 - smoothstep(0.008, 0.032, absNumer)
	return mix(covPlane, covEdge, edgeW)
}

func Fragment(dst vec4, pos vec2) vec4 {
	half := rectSize() * 0.5
	u := (pos.x - half.x) / Focal
	v := (half.y - pos.y) / Focal
	d := Forward + Right*u + Up*v
	px := 1.0 / max(pixelScale(), 1.0)

	out := vec4(0.0)
	white := vec3(1.0)
	zAxis := vec3(0.0, 0.0, 1.0)

	// 1. Concentric polar floor rings (shared z = sdFloorZ plane intersection).
	floorNumer := sdFloorZ - Eye.z
	floorAbs := abs(floorNumer)
	floorCenter := vec3(0.0, 0.0, sdFloorZ)
	if floorAbs > 0.004 && abs(d.z) > 1e-5 {
		t := floorNumer / d.z
		if t >= sdNearZ {
			p := Eye + d*t
			r := length(p.xy)
			if r < 4.5 {
				sc := t / Focal
				dPdx := (Right.xy - d.xy*(Right.z/d.z)) * sc
				dPdy := (Up.xy - d.xy*(Up.z/d.z)) * (-sc)
				rho := p.xy / max(r, 1e-5)
				gx := dot(rho, dPdx)
				gy := dot(rho, dPdy)
				grad := max(sqrt(gx*gx+gy*gy), 1e-5)

				c0 := strokeCov(abs(r-1.05)/grad, 1.0, px)
				c1 := strokeCov(abs(r-sdMixR)/grad, 1.0, px)
				c2 := strokeCov(abs(r-sdSpeakerR)/grad, 1.25, px)
				c3 := strokeCov(abs(r-3.25)/grad, 0.9, px)
				if floorAbs < 0.032 {
					ew := 1.0 - smoothstep(0.008, 0.032, floorAbs)
					c0 = mix(c0, edgePlaneRingCov(d, floorCenter, zAxis, 1.05, 1.0, px, false), ew)
					c1 = mix(c1, edgePlaneRingCov(d, floorCenter, zAxis, sdMixR, 1.0, px, false), ew)
					c2 = mix(c2, edgePlaneRingCov(d, floorCenter, zAxis, sdSpeakerR, 1.25, px, false), ew)
					c3 = mix(c3, edgePlaneRingCov(d, floorCenter, zAxis, 3.25, 0.9, px, false), ew)
				}
				if c0 > 0.0 {
					out = blendOver(out, white, c0*0.08)
				}
				if c1 > 0.0 {
					out = blendOver(out, white, c1*0.12)
				}
				if c2 > 0.0 {
					out = blendOver(out, white, c2*0.22)
				}
				if c3 > 0.0 {
					out = blendOver(out, white, c3*0.075)
				}
				// Orthogonal floor cross-axis guidelines (-3.25..3.25 on X and Y).
				gradX := max(sqrt(dPdx.x*dPdx.x+dPdy.x*dPdy.x), 1e-5)
				gradY := max(sqrt(dPdx.y*dPdx.y+dPdy.y*dPdy.y), 1e-5)
				covAxisX := strokeCov(abs(p.y)/gradY, 1.0, px) * clamp(0.5+(3.25-abs(p.x))/gradX/px, 0.0, 1.0)
				covAxisY := strokeCov(abs(p.x)/gradX, 1.0, px) * clamp(0.5+(3.25-abs(p.y))/gradY/px, 0.0, 1.0)
				covAxis := max(covAxisX, covAxisY)
				if covAxis > 0.0 {
					out = blendOver(out, white, covAxis*0.065)
				}
			}
		}
	} else if floorAbs < 0.032 {
		ew := 1.0 - smoothstep(0.008, 0.032, floorAbs)
		c0 := edgePlaneRingCov(d, floorCenter, zAxis, 1.05, 1.0, px, false) * ew
		c1 := edgePlaneRingCov(d, floorCenter, zAxis, sdMixR, 1.0, px, false) * ew
		c2 := edgePlaneRingCov(d, floorCenter, zAxis, sdSpeakerR, 1.25, px, false) * ew
		c3 := edgePlaneRingCov(d, floorCenter, zAxis, 3.25, 0.9, px, false) * ew
		if c0 > 0.0 {
			out = blendOver(out, white, c0*0.08)
		}
		if c1 > 0.0 {
			out = blendOver(out, white, c1*0.12)
		}
		if c2 > 0.0 {
			out = blendOver(out, white, c2*0.22)
		}
		if c3 > 0.0 {
			out = blendOver(out, white, c3*0.075)
		}
	}

	// 2. Ear-level speaker horizon ring (z = 0).
	cEar := planeCircleCov(d, vec3(0.0), zAxis, sdSpeakerR, 1.0, px, false, 0.0)
	if cEar > 0.0 {
		out = blendOver(out, white, cEar*0.13)
	}

	// 3. Overhead coaxial dashed ring (z = sdCeilingZ, 48 anti-aliased dashes).
	cCeil := planeCircleCov(d, vec3(0.0, 0.0, sdCeilingZ), zAxis, sdCeilingR, 1.0, px, false, 48.0)
	if cCeil > 0.0 {
		out = blendOver(out, white, cCeil*0.13)
	}

	// 4. Hemispherical meridian ribs (Left-Right y=0 and Front-Back x=0).
	cMerLR := planeCircleCov(d, vec3(0.0), vec3(0.0, 1.0, 0.0), sdSpeakerR, 1.0, px, true, 0.0)
	if cMerLR > 0.0 {
		out = blendOver(out, white, cMerLR*0.08)
	}
	cMerFB := planeCircleCov(d, vec3(0.0), vec3(1.0, 0.0, 0.0), sdSpeakerR, 1.0, px, true, 0.0)
	if cMerFB > 0.0 {
		out = blendOver(out, white, cMerFB*0.08)
	}

	// 5. Live LFE subwoofer ripples on the floor plane (z = sdLfeZ).
	if LfeRing0.w > 0.5 {
		lfeCenter := vec3(ListenerXY.x, ListenerXY.y, sdLfeZ)
		cLfe0 := planeCircleCov(d, lfeCenter, zAxis, LfeRing0.x, LfeRing0.y, px, false, 0.0)
		if cLfe0 > 0.0 {
			out = blendOver(out, GoldColor, cLfe0*LfeRing0.z)
		}
		if LfeRing1.w > 0.5 {
			cLfe1 := planeCircleCov(d, lfeCenter, zAxis, LfeRing1.x, LfeRing1.y, px, false, 0.0)
			if cLfe1 > 0.0 {
				out = blendOver(out, GoldColor, cLfe1*LfeRing1.z)
			}
		}
	}

	// 6. Directional Focus range arcs on the ear-level plane (z = 0).
	if FocusDir.z > 0.0 {
		earNumer := -Eye.z
		earAbs := abs(earNumer)
		if earAbs > 0.008 && abs(d.z) > 1e-5 {
			t := earNumer / d.z
			if t >= sdNearZ {
				p := Eye + d*t
				q := p.xy - ListenerXY
				r := length(q)
				halfAngle := FocusDir.z
				beamLen := FocusDir.w
				if r > 0.1 && r < beamLen+0.7 {
					fwd := FocusDir.xy
					fwdComp := dot(q, fwd)
					sideComp := q.x*fwd.y - q.y*fwd.x
					ang := abs(atan2(sideComp, fwdComp))
					if ang < halfAngle+0.25 {
						sc := t / Focal
						dPdx := (Right.xy - d.xy*(Right.z/d.z)) * sc
						dPdy := (Up.xy - d.xy*(Up.z/d.z)) * (-sc)
						rho := q / max(r, 1e-5)
						gx := dot(rho, dPdx)
						gy := dot(rho, dPdy)
						grad := max(sqrt(gx*gx+gy*gy), 1e-5)
						tau := vec2(-rho.y, rho.x)
						tx := dot(tau, dPdx)
						ty := dot(tau, dPdy)
						arcGrad := max(sqrt(tx*tx+ty*ty), 1e-5)

						focus := FocusMeta.w
						tint := FocusMeta.rgb
						fade := smoothstep(0.008, 0.032, earAbs)
						arcCount := 1
						if focus > 0.15 {
							arcCount = 3
						}
						for k := 0; k < 3; k++ {
							if k >= arcCount {
								break
							}
							frac := float(k+1) / float(arcCount)
							rad := beamLen * (0.42 + 0.58*frac)
							cov := strokeCov(abs(r-rad)/grad, 1.0, px)
							if cov > 0.0 {
								angDistDIP := (ang - halfAngle) * rad / arcGrad
								arcMask := clamp(0.5-angDistDIP/px, 0.0, 1.0)
								arcAlpha := (0.10 + focus*0.34) * (1.1 - 0.55*frac)
								out = blendOver(out, tint, cov*arcMask*arcAlpha*fade)
							}
						}
					}
				}
			}
		}
	}

	return out
}
`)

var (
	sdEye        = spatialDomeShader.Uniform("Eye")
	sdRight      = spatialDomeShader.Uniform("Right")
	sdUp         = spatialDomeShader.Uniform("Up")
	sdForward    = spatialDomeShader.Uniform("Forward")
	sdFocal      = spatialDomeShader.Uniform("Focal")
	sdListenerXY = spatialDomeShader.Uniform("ListenerXY")
	sdLfeRing0   = spatialDomeShader.Uniform("LfeRing0")
	sdLfeRing1   = spatialDomeShader.Uniform("LfeRing1")
	sdGoldColor  = spatialDomeShader.Uniform("GoldColor")
	sdFocusDir   = spatialDomeShader.Uniform("FocusDir")
	sdFocusMeta  = spatialDomeShader.Uniform("FocusMeta")
)

// spatialGimbalShader draws the back or front depth-split half of the
// listener's tilted 3D azimuth gimbal ring analytically over a tight local
// bounding box so the ring stays a pure ellipse even at close zoom.
var spatialGimbalShader = widgets.MustPrepareShader(`package main

var Eye vec3
var Right vec3
var Up vec3
var Forward vec3
var Focal float
var CamCenter vec2
var Center vec3
var Normal vec3
var RingParams vec4 // radius, width, centerDepth, backFlag (>0.5 = back)
var RingColor vec4  // straight sRGB RGBA

const sgNearZ = 0.14

func strokeCov(distDIP, width, px float) float {
	hw := max(0.5*width, 0.5*px)
	thin := min(1.0, width/px)
	return clamp((hw+0.5*px-distDIP)/px, 0.0, 1.0) * thin
}

func Fragment(dst vec4, pos vec2) vec4 {
	u := (pos.x - CamCenter.x) / Focal
	v := (CamCenter.y - pos.y) / Focal
	d := Forward + Right*u + Up*v
	px := 1.0 / max(pixelScale(), 1.0)

	radius := RingParams.x
	width := RingParams.y
	centerDepth := RingParams.z
	wantBack := RingParams.w > 0.5

	numer := dot(Center-Eye, Normal)
	absNumer := abs(numer)
	denom := dot(d, Normal)

	covPlane := 0.0
	if absNumer > 0.003 && abs(denom) > 1e-5 {
		t := numer / denom
		if t >= sgNearZ {
			inHalf := (wantBack && t > centerDepth) || (!wantBack && t <= centerDepth)
			if inHalf {
				p := Eye + d*t
				q := p - Center
				r := length(q)
				if abs(r-radius) < radius*0.75+0.25 {
					rn := dot(Right, Normal)
					un := dot(Up, Normal)
					sc := t / Focal
					dPdx := (Right - d*(rn/denom)) * sc
					dPdy := (Up - d*(un/denom)) * (-sc)
					rho := q / max(r, 1e-5)
					gx := dot(rho, dPdx)
					gy := dot(rho, dPdy)
					grad := max(sqrt(gx*gx+gy*gy), 1e-5)
					covPlane = strokeCov(abs(r-radius)/grad, width, px)
				}
			}
		}
	}

	cov := covPlane
	if absNumer < 0.025 {
		rn := dot(Right, Normal)
		un := dot(Up, Normal)
		planeGrad := sqrt(rn*rn+un*un) / Focal
		planeDistDIP := abs(denom) / max(planeGrad, 1e-5)
		cEdge := strokeCov(planeDistDIP, width, px)
		if cEdge > 0.0 {
			eyeProj := Eye + Normal*numer
			dProj := d - Normal*denom
			dLen := length(dProj)
			if dLen > 1e-5 {
				dHat := dProj / dLen
				oc := Center - eyeProj
				sMid := dot(oc, dHat)
				perp2 := dot(oc, oc) - sMid*sMid
				r2 := radius * radius
				if perp2 <= r2 {
					halfChord := sqrt(max(0.0, r2-perp2))
					sA := sMid - halfChord
					sB := sMid + halfChord
					minS := sgNearZ * dLen
					depthA := dot(eyeProj+dHat*sA-Eye, Forward)
					depthB := dot(eyeProj+dHat*sB-Eye, Forward)
					hit := false
					if wantBack {
						hit = (sA >= minS && depthA > centerDepth) || (sB >= minS && depthB > centerDepth)
					} else {
						hit = (sA >= minS && depthA <= centerDepth) || (sB >= minS && depthB <= centerDepth)
					}
					if !hit {
						cEdge = 0.0
					}
				} else {
					cEdge = 0.0
				}
			} else {
				cEdge = 0.0
			}
		}
		edgeW := 1.0 - smoothstep(0.006, 0.025, absNumer)
		cov = mix(covPlane, cEdge, edgeW)
	}

	a := clamp(cov*RingColor.a, 0.0, 1.0)
	return vec4(RingColor.rgb*a, a)
}
`)

var (
	sgEye        = spatialGimbalShader.Uniform("Eye")
	sgRight      = spatialGimbalShader.Uniform("Right")
	sgUp         = spatialGimbalShader.Uniform("Up")
	sgForward    = spatialGimbalShader.Uniform("Forward")
	sgFocal      = spatialGimbalShader.Uniform("Focal")
	sgCamCenter  = spatialGimbalShader.Uniform("CamCenter")
	sgCenter     = spatialGimbalShader.Uniform("Center")
	sgNormal     = spatialGimbalShader.Uniform("Normal")
	sgRingParams = spatialGimbalShader.Uniform("RingParams")
	sgRingColor  = spatialGimbalShader.Uniform("RingColor")
)

func (st *SpatialStageState) PaintAcousticDomeShader(paint *ui.Painter, r ui.Rect, cam SpatialCamera, listener Vec3, orient spatial.Orientation, fpv bool) {
	if st.domeVals == nil {
		st.domeVals = spatialDomeShader.NewValues()
	}
	v := st.domeVals
	v.Vec3(sdEye, cam.Eye.X, cam.Eye.Y, cam.Eye.Z).
		Vec3(sdRight, cam.right.X, cam.right.Y, cam.right.Z).
		Vec3(sdUp, cam.up.X, cam.up.Y, cam.up.Z).
		Vec3(sdForward, cam.forward.X, cam.forward.Y, cam.forward.Z).
		Float(sdFocal, cam.focal).
		Vec2(sdListenerXY, listener.X, listener.Y).
		Color(sdGoldColor, SpatialGold)

	// LFE subwoofer floor ripples.
	lfeAudible := !st.HasSnap || st.LastSnap.LFE < 0 || st.MixSig.Peek().Audible(st.LastSnap.LFE)
	if lfeAudible && st.LfeLevel >= 0.01 {
		lfe := st.LfeLevel
		v.Vec4(sdLfeRing0, 0.56+lfe*0.85, 1.3+lfe*2.2, Clamp32(0.20+lfe*0.56, 0, 1), 1)
		if lfe > 0.18 {
			v.Vec4(sdLfeRing1, 0.88+lfe*1.38, 1.0+lfe*1.1, Clamp32((lfe-0.18)*0.36, 0, 1), 1)
		} else {
			v.Vec4(sdLfeRing1, 0, 0, 0, 0)
		}
	} else {
		v.Vec4(sdLfeRing0, 0, 0, 0, 0).Vec4(sdLfeRing1, 0, 0, 0, 0)
	}

	// Directional Focus range arcs (Orbit view only).
	if !fpv {
		focus := float32(st.Focus.Peek())
		_, fwd, _ := ListenerBasis(orient)
		flatFwd := Vec3{fwd.X, fwd.Y, 0}.Norm()
		if flatFwd == (Vec3{}) {
			flatFwd = Vec3{0, 1, 0}
		}
		length := 1.65 + focus*1.60
		halfAngle := float32(0.48 - focus*0.22)
		tint := spatialIce
		if focus > 0.05 {
			tint = spatialIce.Mix(SpatialGold, Clamp32(focus*0.78, 0, 0.78))
		}
		v.Vec4(sdFocusDir, flatFwd.X, flatFwd.Y, halfAngle, length).
			Vec4(sdFocusMeta, float32(tint.R)/255, float32(tint.G)/255, float32(tint.B)/255, focus)
	} else {
		v.Vec4(sdFocusDir, 0, 1, 0, 0).Vec4(sdFocusMeta, 0, 0, 0, 0)
	}

	spatialDomeShader.Draw(paint, r, shader.Options{Values: v})
}

func (st *SpatialStageState) PaintGimbalHalfShader(paint *ui.Painter, cam SpatialCamera, listener, up Vec3, sx, sy, depth, scale, ringR float32, back bool) {
	// Tight bounding box around the tilted gimbal ring (at most 1.35× projected
	// radius plus stroke padding), clipped to the stage rect.
	pad := Clamp32(ringR*scale*1.35+8, 20, max(cam.rect.W, cam.rect.H))
	x0 := max(cam.rect.X, float32(math.Floor(float64(sx-pad))))
	y0 := max(cam.rect.Y, float32(math.Floor(float64(sy-pad))))
	x1 := min(cam.rect.X+cam.rect.W, float32(math.Ceil(float64(sx+pad))))
	y1 := min(cam.rect.Y+cam.rect.H, float32(math.Ceil(float64(sy+pad))))
	if x1-x0 < 2 || y1-y0 < 2 {
		return
	}
	box := ui.Rect{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}

	if st.gimbalVals == nil {
		st.gimbalVals = spatialGimbalShader.NewValues()
	}
	col := s.RGBA(255, 255, 255, 0.34)
	backFlag := float32(0)
	if back {
		col = s.RGBA(255, 255, 255, 0.16)
		backFlag = 1
	}
	st.gimbalVals.
		Vec3(sgEye, cam.Eye.X, cam.Eye.Y, cam.Eye.Z).
		Vec3(sgRight, cam.right.X, cam.right.Y, cam.right.Z).
		Vec3(sgUp, cam.up.X, cam.up.Y, cam.up.Z).
		Vec3(sgForward, cam.forward.X, cam.forward.Y, cam.forward.Z).
		Float(sgFocal, cam.focal).
		Vec2(sgCamCenter, cam.rect.X+cam.rect.W*0.5-box.X, cam.rect.Y+cam.rect.H*0.5-box.Y).
		Vec3(sgCenter, listener.X, listener.Y, listener.Z).
		Vec3(sgNormal, up.X, up.Y, up.Z).
		Vec4(sgRingParams, ringR, 1.5, depth, backFlag).
		Color(sgRingColor, col)

	spatialGimbalShader.Draw(paint, box, shader.Options{Values: st.gimbalVals})
}

const spatialSegStride = 9 // ax, ay, bx, by, width, r, g, b, a

// spatialSegShader draws a batch of arbitrarily angled round-capped 2D line
// segments in a single GPU DrawInstances call (speaker wireframe cube edges,
// radial floor ticks, orb motion trails, and first-person edge chevrons),
// eliminating hundreds of per-segment Transform + Fill submissions per frame.
var spatialSegShader = widgets.MustPrepareShader(`package main

func Fragment(dst vec4, pos vec2) vec4 {
	a := vec2(instanceData(0), instanceData(1))
	b := vec2(instanceData(2), instanceData(3))
	width := instanceData(4)
	ab := b - a
	ab2 := dot(ab, ab)
	t := 0.0
	if ab2 > 1e-6 {
		t = clamp(dot(pos-a, ab)/ab2, 0.0, 1.0)
	}
	dist := length(pos - (a + ab*t))
	px := 1.0 / max(pixelScale(), 1.0)
	hw := max(0.5*width, 0.5*px)
	thin := min(1.0, width/px)
	cov := clamp((hw+0.5*px-dist)/px, 0.0, 1.0) * thin
	alpha := clamp(cov*instanceData(8), 0.0, 1.0)
	return vec4(vec3(instanceData(5), instanceData(6), instanceData(7))*alpha, alpha)
}
`)

func (st *SpatialStageState) queueSeg(paint *ui.Painter, x0, y0, x1, y1, width float32, col s.Color) {
	if !paint.Accelerated() {
		st.paintSeg(paint, x0, y0, x1, y1, width, col)
		return
	}
	st.AppendInstancedSeg(paint, x0, y0, x1, y1, width, col)
}

func (st *SpatialStageState) AppendInstancedSeg(paint *ui.Painter, x0, y0, x1, y1, width float32, col s.Color) {
	dx, dy := x1-x0, y1-y0
	if dx*dx+dy*dy < 0.25 || width <= 0 || col.A == 0 {
		return
	}
	if len(st.lineRects) >= shader.MaxInstances {
		st.FlushSegs(paint)
	}
	sc := paint.Scale()
	if sc <= 0 {
		sc = 1
	}
	pad := width*0.5 + 1.5/sc + 0.5
	minX := min(x0, x1) - pad
	minY := min(y0, y1) - pad
	maxX := max(x0, x1) + pad
	maxY := max(y0, y1) + pad
	// Snap each quad AABB to physical pixels so MyGo's Painter.snap is a
	// zero-shift no-op and instance-local endpoints stay sub-pixel exact.
	rx0 := float32(math.Floor(float64(minX*sc))) / sc
	ry0 := float32(math.Floor(float64(minY*sc))) / sc
	rx1 := float32(math.Ceil(float64(maxX*sc))) / sc
	ry1 := float32(math.Ceil(float64(maxY*sc))) / sc
	if rx1-rx0 <= 0 || ry1-ry0 <= 0 {
		return
	}
	st.lineRects = append(st.lineRects, ui.Rect{X: rx0, Y: ry0, W: rx1 - rx0, H: ry1 - ry0})
	st.lineData = append(st.lineData,
		x0-rx0, y0-ry0,
		x1-rx0, y1-ry0,
		width,
		float32(col.R)/255, float32(col.G)/255, float32(col.B)/255, float32(col.A)/255,
	)
}

func (st *SpatialStageState) FlushSegs(paint *ui.Painter) {
	if len(st.lineRects) == 0 {
		return
	}
	spatialSegShader.DrawInstances(paint, shader.Instances{
		Rects:  st.lineRects,
		Data:   st.lineData,
		Stride: spatialSegStride,
	}, shader.Options{})
	st.lineRects = st.lineRects[:0]
	st.lineData = st.lineData[:0]
}
