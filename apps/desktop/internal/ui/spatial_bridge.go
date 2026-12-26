package ui

import (
	"github.com/SyngUp/amcore-hiro-go/player/spatial"
	"github.com/egoist/mygo/ui"

	spatialui "amdl/apps/desktop/internal/ui/spatial"
)

const spatialMixRadius = spatialui.SpatialMixRadius
const spatialFloorZ = spatialui.SpatialFloorZ

type vec3 = spatialui.Vec3
type spatialCamera = spatialui.SpatialCamera

func buildSpatialCamera(r ui.Rect, firstPerson bool, camAz float32, camPitch float32, camDist float32, fpvZoom float32, listener vec3, orient spatial.Orientation) spatialCamera {
	return spatialui.BuildSpatialCamera(r, firstPerson, camAz, camPitch, camDist, fpvZoom, listener, orient)
}

type spatialOrbAnim = spatialui.SpatialOrbAnim
type spatialStageState = spatialui.SpatialStageState
type spatialStageCache = spatialui.SpatialStageCache
type lyricRowBlur = spatialui.LyricRowBlur
type playerLightSnap = spatialui.PlayerLightSnap

const deckPopoverGlassAuto = spatialui.DeckPopoverGlassAuto
const deckPopoverGlassWasm = spatialui.DeckPopoverGlassWasm
const deckPopoverGlassFlat = spatialui.DeckPopoverGlassFlat

type deckWasmGlass = spatialui.DeckWasmGlass
type coverShadowKey = spatialui.CoverShadowKey
type spatialSpeakerSpec = spatialui.SpatialSpeakerSpec

const spatialSpeakerRadius = spatialui.SpatialSpeakerRadius
const spatialCeilingRadius = spatialui.SpatialCeilingRadius
const spatialCeilingZ = spatialui.SpatialCeilingZ
