package theme

// The resting pair has the same 0.46 em spacing as the animated arrows.
// One nonzero fill keeps their overlapping tips at the same opacity.
const skipRightPath = " 5.18q0-1.85 1.55-.92l7.56 4.83q1.35.91 0 1.82l-7.56 4.83q-1.55.93-1.55-.92Z"

var (
	IcPlayerPlay  = fluent("M4.25 3.64c0-1.17 1.27-1.9 2.28-1.31l10.8 6.36c1 .59 1 2.03 0 2.62l-10.8 6.36c-1.01.59-2.28-.14-2.28-1.31Z")
	IcPlayerPause = Icon(`<g fill="currentColor" stroke="none"><rect x="3" y="2" width="3.7" height="12" rx="1.1"/><rect x="9.3" y="2" width="3.7" height="12" rx="1.1"/></g>`)
	IcSkipRight   = fluent("M5.4" + skipRightPath)
	IcNext        = fluent("M.8" + skipRightPath + "M10" + skipRightPath)
	IcSkipLeft    = fluent("M14.6 5.18q0-1.85-1.55-.92L5.49 9.09q-1.35.91 0 1.82l7.56 4.83q1.55.93 1.55-.92Z")
	IcShuffleDown = Icon(`<path d="M2 4h1.5c3 0 5 8 8 8H14m-2-2 2 2-2 2"/>`)
	IcShuffleUp   = Icon(`<path d="M2 12h1.5c1 0 1.7-.8 2.5-2m4-4c.8-1.3 1.5-2 2-2h2m-2-2 2 2-2 2"/>`)
	IcSpeaker     = Icon(`<path d="M2 6h2l4-3v10l-4-3H2z"/>`)
	IcWaveNear    = Icon(`<path d="M11 6q1.5 2 0 4"/>`)
	IcWaveFar     = Icon(`<path d="M13 4q3 4 0 8"/>`)
	IcMuteMark    = Icon(`<path d="M11 6l3 4m0-4-3 4"/>`)
)
