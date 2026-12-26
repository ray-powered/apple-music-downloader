package ui

import (
	"runtime"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/listening"
	spatialui "amdl/apps/desktop/internal/ui/spatial"
	"amdl/apps/desktop/internal/ui/textmorph"
	"amdl/apps/desktop/internal/ui/uikit"
	"amdl/apps/desktop/locales"
)

var (
	deckWhite    = spatialui.DeckWhite
	deckMuted    = deckWhite.Alpha(.76)
	deckWash     = deckWhite.Alpha(.12)
	deckGlass    = s.Of(s.Background(deckWash), s.BorderWidth(1), s.BorderColor(deckWhite.Alpha(.14)))
	deckTouch    = &ui.Transition{Animation: ui.Animation{Duration: 140 * time.Millisecond, Ease: ui.EaseOut}, Colors: true, Pose: true}
	icRepeatOne  = icon(`<path d="M7 7l1-1v4"/>`)
	icWords      = icon(`<path d="M4 2.5h8q2 0 2 2V10q0 2-2 2H7l-3.5 2v-2Q2 12 2 10V4.5q0-2 2-2Z"/><path stroke-width="1.8" d="M6.25 6 5.5 8.2M10.5 6l-.75 2.2"/>`)
	icDownloaded = icon(`<circle cx="8" cy="8" r="6.4"/><path d="M8 4.7v6.4M5.3 8.5 8 11.2l2.7-2.7"/>`)
)

const playerPaneStart = .5
const paneFadeStart = .3

type playerPane uint8

const (
	lyricsPane playerPane = iota
	queuePane
	spatialPane
	closedPane
)

func (p *Playback) togglePane(next playerPane) {
	if p.pane.Peek() == next {
		if next == spatialPane {
			next = p.lastDeckPane
			if next == spatialPane {
				next = lyricsPane
			}
		} else {
			next = closedPane
		}
	}
	p.selectPane(next)
}

func (p *Playback) selectPane(next playerPane) {
	if next != spatialPane {
		p.paneChosen.Set(true)
		p.lastDeckPane = next
	}
	p.setPane(next)
}

func (p *Playback) setPane(next playerPane) {
	p.pane.Set(next)
	if p.OnPaneChange != nil {
		p.OnPaneChange(paneName(next))
	}
}

// Before the first explicit pane selection, portrait opens on the cover
// while desktop keeps its default split. Thereafter both follow pane.
func (p *Playback) portraitActivePane() playerPane {
	pane := p.pane.Get()
	if pane == lyricsPane && !p.paneChosen.Get() {
		return closedPane
	}
	return pane
}

func (p *Playback) togglePortraitPane(next playerPane) {
	if ui.Untrack(p.portraitActivePane) == next {
		next = closedPane
	}
	p.selectPane(next)
}

func (a *App) exitSpatialPane() {
	p := a.Player
	if p == nil || p.pane.Peek() != spatialPane {
		return
	}
	next := p.lastDeckPane
	if next == spatialPane {
		next = lyricsPane
	}
	// An automatic exit must not convert the default portrait cover
	// into an explicit lyrics selection.
	p.setPane(next)
}

func narrowPlayer(sz ui.Size) bool { return sz.Width < 700 || sz.Height < 500 }

// The one-DIP stroke counts towards the three-DIP inset on every edge.
const (
	deckBottom           = 60
	spatialRibbonHeight  = 46
	portraitSpatialInset = 64
	deckButton           = 32
	deckCapsule          = deckButton + 6
	portraitDeckButton   = 42
)

func glassRow() ui.Element {
	return ui.Row().Style(s.Align(s.Center), s.Height(deckCapsule), s.Radius(deckCapsule/2), s.Padding(2), deckGlass)
}

func transportTarget(b ui.Element, size float32) ui.Element {
	return b.Group().Style(
		s.Width(size), s.Height(size), s.NoShrink(true), s.Radius(size/2), s.Justify(s.Center), s.Align(s.Center),
		uikit.StPointerCursor, s.Pressed(s.Opacity(.64)), ui.Animate(&ui.Transition{
			Animation: uikit.CtxSlowed(ui.Current(), ui.Animation{Duration: 85 * time.Millisecond, Ease: ui.EaseOut}), Opacity: true, Colors: true,
		}))
}

func transportKey(key string, size float32, click func()) ui.Element {
	return transportTarget(ui.ButtonBase().Key("player-"+key).OnClick(click), size)
}

// Scale the glyph, not the pointer target. The two skip triangles share
// one origin so they stay together while the pointer enters and leaves.
func transportHover() s.Attr {
	return glyphHover(145*time.Millisecond, s.Scale(1.08))
}

func glyphHover(duration time.Duration, pose ...s.Attr) s.Attr {
	return s.Of(s.GroupHover(pose...), ui.Animate(&ui.Transition{
		Animation: uikit.CtxSlowed(ui.Current(), ui.Animation{Duration: duration, Ease: ui.EaseOut}), Pose: true,
	}))
}

func playerToolHover(ic *ui.SVG) s.Attr {
	switch ic {
	case icCross:
		return glyphHover(230*time.Millisecond, s.Rotate(90), s.Scale(1.08))
	case icQueue:
		return glyphHover(180*time.Millisecond, s.ScaleY(1.2))
	case icChevron:
		return glyphHover(180*time.Millisecond, s.Y(1.5))
	}
	return transportHover()
}

func deckTool(key, label string, ic *ui.SVG, selected func() bool, click func()) ui.Element {
	b := ui.ButtonBase().Key("player-" + key).OnClick(click).Label(label)
	if selected != nil {
		b.Checked(selected)
	}
	return styleDeckTool(b, ic, selected)
}

func styleDeckTool(b ui.Element, ic *ui.SVG, selected func() bool) ui.Element {
	return styleDeckToolSize(b, ic, selected, deckButton, 18)
}

func portraitDeckTool(key, label string, ic *ui.SVG, selected func() bool, click func()) ui.Element {
	b := ui.ButtonBase().Key("player-" + key).OnClick(click).Label(label)
	if selected != nil {
		b.Checked(selected)
	}
	return styleDeckToolSize(b, ic, selected, portraitDeckButton, 20)
}

func styleDeckToolSize(b ui.Element, ic *ui.SVG, selected func() bool, size, iconSize float32) ui.Element {
	if selected == nil {
		selected = func() bool { return false }
	}
	transportTarget(b, size).Style(s.When(selected, s.Background(deckWhite.Alpha(.93))))
	b.Children(func() {
		ui.Icon(ic).Style(s.FontSize(iconSize), s.TextColor(deckWhite), s.When(selected, s.TextColor(s.Hex("#222636"))), playerToolHover(ic))
	})
	return b
}

func (p *Playback) transport(large bool, gap float32) {
	spec := transportSpec{
		edge: 28, center: 30, skip: 17, main: 20,
		ink: adaptiveInk.Fg, gap: gap,
	}
	if large {
		spec = transportSpec{
			edge: 46, center: 58, skip: 30, main: 37,
			ink: deckWhite, modes: true, fill: true,
		}
	}
	p.transportControls(spec)
}

func (a *App) nowPlaying(travel *ui.Animated) {
	p := a.Player
	c := ui.Current()
	bar := c.TitleBar()
	header := func() float32 { return max(60, bar.Get().Height) }
	collapse := func() { p.expanded.Set(false) }
	root := ui.Column().Key("now-playing").Modal().Role(ui.RoleDialog).Label(locales.PlayerNow()).
		OverlayShortcut(0, ui.KeyEscape, collapse).OverlayShortcut(0, ui.KeySpace, p.space).
		Style(s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0), s.TextColor(deckWhite), s.Padding(func() s.Edges {
			sa := a.effectiveSafeArea()
			return s.Pad(sa.Top, sa.Right, sa.Bottom, sa.Left)
		}))
	a.bindQualityOrderRoot(root)
	root.Children(func() {
		ui.Show(func() bool { return p.Current().IsVideo }, func() {
			a.videoDeckContent(root, travel, header, collapse)
		}, func() {
			// Paint behind the controls, using the cover's layout from this frame.
			light := ui.Box().Key("player-light")
			var desktopArtwork, portraitArtwork func() ui.Rect
			desktopReady, portraitReady := ui.NewSignal(false), ui.NewSignal(false)
			var back, mute, volume, extra, spatialBtn, lyrics, queue, seek ui.Element
			detail := ui.NewSignal(a.Settings.LyricDetail)
			desktopOptionsOpen, portraitOptionsOpen := ui.NewSignal(false), ui.NewSignal(false)
			if p.qualityOpen == nil {
				p.qualityOpen = ui.NewSignal(false)
			}
			// Keep fullscreen audio popovers mutually exclusive so quality and
			// lyric-detail menus never overlap.
			ui.Watch(desktopOptionsOpen.Get, func(open, _ bool) {
				if open && p.qualityOpen.Peek() {
					p.qualityOpen.Set(false)
				}
			})
			ui.Watch(p.qualityOpen.Get, func(open, _ bool) {
				if open && desktopOptionsOpen.Peek() {
					desktopOptionsOpen.Set(false)
				}
			})
			narrow := func() bool { return narrowPlayer(c.Size().Get()) }
			portraitActivePane := p.portraitActivePane
			isSpatial := func() bool { return p.pane.Get() == spatialPane }
			// Remember the last non-spatial pane so entering, leaving, or auto-exiting
			// Spatial Stage restores the user's previous view without sliding the cover
			// sideways mid-dissolve.
			if cur := p.pane.Peek(); cur != spatialPane {
				p.lastDeckPane = cur
			}
			lastDeckSplit := ui.NewSignal(p.lastDeckPane == lyricsPane || p.lastDeckPane == queuePane)
			ui.Watch(p.pane.Get, func(next, _ playerPane) {
				if next != spatialPane {
					p.lastDeckPane = next
					lastDeckSplit.Set(next == lyricsPane || next == queuePane)
				}
			})

			// Keep the active track's stream inventory synced while Now Playing is
			// expanded so the Spatial Stage button knows whether an EC-3 rendition
			// exists. Tracks whose catalog audioTraits positively omit Atmos skip
			// the network probe unless the user opens the quality menu.
			syncActiveStreams := func() {
				if !p.expanded.Peek() {
					return
				}
				cur := p.current.Peek()
				st := p.State.Peek()
				track := cur
				if track.ID == "" {
					track = listening.Track{ID: st.ID}
				}
				probe := track.ID != "" && track.Atmos != listening.AtmosAbsent
				a.syncTrackStreams(track, probe)
			}
			type streamProbeKey struct {
				expanded bool
				key      string
				atmos    listening.AtmosHint
			}
			ui.Watch(func() streamProbeKey {
				cur := p.Current()
				st := p.status.Get()
				return streamProbeKey{
					expanded: p.expanded.Get(),
					key:      trackStreamsKey(cur, st.ID),
					atmos:    cur.Atmos,
				}
			}, func(next, prev streamProbeKey) {
				if next.expanded && next != prev {
					syncActiveStreams()
				}
			})

			spatialAvail := ui.NewMemo(a.spatialAvailability)
			// If the user collapsed from Spatial Stage, skipped to a stereo-only
			// track in the mini-player, and re-expanded, open straight into the
			// previous non-spatial view instead of flashing the Spatial Stage.
			shouldExitSpatial := ui.NewMemo(func() bool {
				return isSpatial() && p.expanded.Get() && spatialAvail.Get() == spatialUnavailable
			})
			ui.Watch(shouldExitSpatial.Get, func(exit, _ bool) {
				if exit {
					a.exitSpatialPane()
				}
			})
			spatialBtnVisible := ui.NewMemo(func() bool {
				av := spatialAvail.Get()
				return av == spatialAvailable || (av == spatialProbing && isSpatial())
			})
			spatialBtnReveal := a.deckReveal(spatialBtnVisible.Get, 220*time.Millisecond, uikit.RevealEase)
			// Match split's exact 440 ms total duration so entering/leaving Spatial
			// Stage shares the same calm cadence as opening/closing Lyrics or Queue.
			// Drive spatialReveal linearly and apply per-phase easing below so neither
			// the outgoing fade nor the incoming glide gets double-eased into a rush.
			spatialReveal := a.deckReveal(isSpatial, 440*time.Millisecond, ui.Linear)
			split := a.deckReveal(lastDeckSplit.Get, 440*time.Millisecond, ui.CubicBezier(.32, 0, .28, 1))

			const bottom = deckBottom
			margin := func() float32 { w := c.Size().Get().Width; return max(w*.086, (w-1460)/2) }
			width := func() float32 {
				sz := c.Size().Get()
				return max(240, min(550, sz.Width*.32, (sz.Height-header()-bottom-115)/1.18))
			}
			cover := func() float32 { return min(width()*.94, c.Size().Get().Height-header()-bottom-199) }
			shift := func() float32 {
				center := (c.Size().Get().Width - width()) / 2
				return (center - margin()) * (1 - split())
			}
			left := func() s.Length { return s.Px(margin() + shift()) }
			right := func() s.Length {
				return s.Px(margin() + width() + min(c.Size().Get().Width*.083, 142))
			}

			// Two-phase sequential horizontal slide (U-03) matching the bottom-right
			// [Spatial | Lyrics | Queue] switcher order: Spatial lives on the left,
			// Lyrics/Queue on the right. On native GPUs the outgoing layer softens
			// with Blur as it glides out; on WebGL/Wasm full-viewport animated Blur
			// forces per-frame FBO resizing and 2-pass blur over millions of pixels,
			// so Wasm uses a clean sequential opacity + slide handoff instead so
			// even the very first Lyrics -> Spatial transition stays 60 fps.
			maxDeckBlur := 8.0
			maxSpatialBlur := 6.0
			deckFadeEnd := float32(0.42)
			spatialFadeStart := float32(0.28)
			spatialFadeEnd := float32(0.72)
			if runtime.GOOS == "js" {
				maxDeckBlur = 0
				maxSpatialBlur = 0
				deckFadeEnd = 0.40
				spatialFadeStart = 0.36
				spatialFadeEnd = 0.76
			}
			const spatialSlide = float32(72)
			easeInQuad := func(u float32) float32 { return u * u }
			easeOutCubic := func(u float32) float32 {
				inv := 1 - u
				return 1 - inv*inv*inv
			}
			deckOpacity := func() float32 {
				t := spatialReveal()
				if isSpatial() {
					return 1 - textmorph.Smoothstep(0.0, deckFadeEnd, t)
				}
				return 1 - textmorph.Smoothstep(1-spatialFadeEnd, 1-spatialFadeStart, t)
			}
			deckBlur := func() float64 {
				if maxDeckBlur <= 0 || !isSpatial() {
					return 0
				}
				t := spatialReveal()
				if t <= 0 || t >= deckFadeEnd {
					return 0
				}
				return maxDeckBlur * float64(textmorph.Smoothstep(0.0, deckFadeEnd, t))
			}
			deckPose := func() s.Transform {
				t := spatialReveal()
				if t <= 0.001 {
					return s.Transform{}
				}
				if isSpatial() {
					u := spatialui.Clamp32(t/deckFadeEnd, 0, 1)
					return s.Transform{X: spatialSlide * easeInQuad(u)}
				}
				span := 1 - spatialFadeStart
				u := spatialui.Clamp32((span-t)/span, 0, 1)
				return s.Transform{X: spatialSlide * (1 - easeOutCubic(u))}
			}
			travelSpatial := func() float32 { return textmorph.Smoothstep(0.68, 1.0, travel.Get()) }
			spatialPaneOpacity := func() float32 {
				t := spatialReveal()
				if isSpatial() {
					return textmorph.Smoothstep(spatialFadeStart, spatialFadeEnd, t)
				}
				return textmorph.Smoothstep(1-deckFadeEnd, 1.0, t)
			}
			spatialOpacity := func() float32 {
				return spatialPaneOpacity() * travelSpatial()
			}
			spatialBlur := func() float64 {
				if maxSpatialBlur <= 0 || isSpatial() || travel.Get() < 0.98 {
					return 0
				}
				t := spatialReveal()
				if t <= 1-deckFadeEnd || t >= 1.0 {
					return 0
				}
				return maxSpatialBlur * float64(1-textmorph.Smoothstep(1-deckFadeEnd, 1.0, t))
			}
			spatialSlidePose := func() s.Transform {
				t := spatialReveal()
				if t >= 0.999 {
					return s.Transform{}
				}
				if isSpatial() {
					span := 1 - spatialFadeStart
					u := spatialui.Clamp32((t-spatialFadeStart)/span, 0, 1)
					return s.Transform{X: -spatialSlide * (1 - easeOutCubic(u))}
				}
				u := spatialui.Clamp32((1-t)/deckFadeEnd, 0, 1)
				return s.Transform{X: -spatialSlide * easeInQuad(u)}
			}

			// Keep the top strip draggable across Now Playing without covering
			// Spatial Stage's own header controls or inheriting head's idle fade.
			ui.Box().Style(
				s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0),
				s.Height(func() s.Length { return s.Px(header()) }),
			).DragWindow()

			// Regular split cover + lyrics/queue content (shares persistent top/bottom chrome).
			deckLayer := ui.Box().
				Hidden(func() bool { return deckOpacity() == 0 || narrow() }).
				IgnoreInput(isSpatial).AccessHidden(isSpatial).
				Style(s.Position(s.Absolute), s.Top(func() s.Length { return s.Px(header()) }), s.Left(0), s.Right(0), s.Bottom(bottom),
					ui.LiveOpacity(deckOpacity), ui.LivePose(deckPose))
			if runtime.GOOS != "js" {
				deckLayer.Blur(deckBlur)
			}
			deckLayer.Children(func() {
				ui.Column().Style(s.Position(s.Absolute), s.Left(left), s.Top(0), s.Bottom(0), s.Width(width), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
					desktopArtwork = a.deckCover(cover, travel, desktopReady)
					el := ui.Column().Style(s.Width(cover), s.MarginTop(func() float32 { return min(32, width()*.07) }))
					deckPart(el, travel, .78, 26).Children(func() {
						seek = a.playingDeck(width)
						if !ui.Untrack(narrow) {
							seek.AutoFocus(ui.FocusOptions{PreventScroll: true})
						}
					})
				})
				// Both panes share the same track. Sliding it must not re-wrap
				// lyrics or rebuild the list on the cover's first moving frame.
				flight := func() float32 { return textmorph.Unit((travel.Get() - playerPaneStart) / (1 - playerPaneStart)) }
				ui.Column().Style(s.Position(s.Absolute), s.Left(right), s.Right(func() s.Length { return s.Px(margin()) }), s.Top(0), s.Bottom(0),
					ui.LivePose(func() s.Transform { return s.Transform{X: shift(), Y: (1 - flight()) * 24} }),
					ui.LiveOpacity(func() float32 { return textmorph.Smoothstep(paneFadeStart, 1, split()) * flight() })).Children(func() {
					a.deckPane(lyricsPane, split, func() { a.syncedLyrics(travel, detail.Get) })
					a.deckPane(queuePane, split, a.playerQueue)
				})
			})

			// A portrait/narrow player is a single pane. Keep the desktop layer
			// mounted for the collapse flight, while giving Lyrics and Queue the
			// entire usable width instead of a squeezed right-hand column.
			// Unmounting the portrait controls drops the modal's focus. Return
			// to their desktop counterparts, defaulting to the timeline.
			focusTarget := &seek
			remember := func(peer *ui.Element) func(bool) {
				return func(focused bool) {
					if focused {
						focusTarget = peer
					} else if ui.Untrack(narrow) && focusTarget == peer {
						focusTarget = &seek
					}
				}
			}
			portraitDock := func() {
				dock := ui.Row().Style(s.Width(s.Fill), s.Height(56), s.Align(s.Center), s.NoShrink(true))
				deckPart(dock, travel, .60, 10).Children(func() {
					// Fixed 44 DIP left/right slots keep [Lyrics | Queue | Spatial]
					// dead-center with 0px horizontal shift when lyricOptions appears.
					ui.Row().Style(s.Width(44), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Start)).Children(func() {
						ui.Show(func() bool { return portraitActivePane() == lyricsPane }, func() {
							a.lyricOptions(detail, portraitOptionsOpen)
							ui.OnCleanup(func() { portraitOptionsOpen.Set(false) })
						})
					})
					ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Gap(16), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
						portraitDeckTool("portrait-lyrics", locales.PlayerLyrics(), icWords, func() bool { return portraitActivePane() == lyricsPane }, func() { p.togglePortraitPane(lyricsPane) }).OnFocus(remember(&lyrics))
						portraitDeckTool("portrait-queue", locales.PlayerQueue(), icQueue, func() bool { return portraitActivePane() == queuePane }, func() { p.togglePortraitPane(queuePane) }).OnFocus(remember(&queue))
						ui.Show(spatialBtnVisible.Get, func() {
							portraitDeckTool("portrait-spatial", locales.PlayerSpatial(), icSpatial, func() bool { return portraitActivePane() == spatialPane }, func() { p.togglePortraitPane(spatialPane) }).OnFocus(remember(&spatialBtn))
						})
					})
					ui.Box().Style(s.Width(44), s.NoShrink(true))
				})
			}
			ui.Show(narrow, func() {
				paneOpen := func() bool {
					cur := portraitActivePane()
					return cur == lyricsPane || cur == queuePane
				}
				portrait := ui.Column().Key("player-portrait").Style(
					s.Position(s.Absolute),
					s.Dynamic(func() s.Attr {
						sa := a.effectiveSafeArea()
						return s.Of(s.Top(sa.Top), s.Left(sa.Left), s.Right(sa.Right), s.Bottom(sa.Bottom))
					}),
					s.Padding(8, 24, 8, 24), s.MinWidth(0), s.Gap(8),
				)
				portrait.Children(func() {
					ui.Show(func() bool { return !paneOpen() && !isSpatial() }, func() {
						var swipeStartY float32
						var swiping bool
						topBar := ui.Row().Style(s.Width(s.Fill), s.Height(44), s.Align(s.Center), s.NoShrink(true))
						topBar.OnPointer(func(e ui.PointerEvent) {
							switch e.Kind {
							case ui.PointerPress:
								if e.Button == 0 {
									swipeStartY = e.Window.Y
									swiping = true
								}
							case ui.PointerRelease:
								if swiping && e.Window.Y-swipeStartY >= 56 {
									collapse()
								}
								swiping = false
							case ui.PointerCancel:
								swiping = false
							}
						})
						deckPart(topBar, travel, .52, -10).Children(func() {
							ui.Row().Style(s.Width(44), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Start)).Children(func() {
								portraitDeckTool("portrait-collapse", locales.PlayerCollapse(), icChevron, nil, collapse).KeyShortcuts(0, ui.KeyEscape)
							})
							ui.Row().Style(s.Grow(1), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
								ui.Box().Style(s.Width(36), s.Height(4), s.Radius(2), s.Background(deckWhite.Alpha(.34)))
							})
							ui.Box().Style(s.Width(44), s.NoShrink(true))
						})
					})
					ui.Show(paneOpen, func() {
						paneHead := ui.Row().Style(s.Width(s.Fill), s.Height(56), s.Gap(8), s.Align(s.Center), s.NoShrink(true))
						deckPart(paneHead, travel, .52, -10).Children(func() {
							// Tapping cover/title in Lyrics or Queue returns cleanly to
							// the Now Playing artwork view (matching iOS Apple Music).
							headIdentity := ui.ButtonBase().Key("portrait-pane-return").Label(locales.PlayerNow()).Style(
								s.Grow(1), s.Basis(0), s.MinWidth(0), s.Height(48), s.Gap(10),
								s.Align(s.Center), s.Justify(s.Start), s.Radius(radiusControl),
								s.Cursor(s.CursorPointer), s.Pressed(s.Opacity(.72)),
							).OnClick(func() {
								p.togglePortraitPane(portraitActivePane())
							})
							headIdentity.Children(func() {
								ui.DynamicOn(func() string { return p.Current().Cover }, func(string) {
									a.playerCover(p.current.Peek(), 44)
								})
								ui.Column().Style(s.Grow(1), s.Basis(0), s.MinWidth(0)).Children(func() {
									ui.Text(func() string { return p.Current().Title }).Style(s.FontSize(14), s.FontWeight(650), s.SingleLine(true), s.Ellipsis("…"))
									ui.Text(p.artistOrError).Style(s.FontSize(12), s.TextColor(deckMuted), s.SingleLine(true), s.Ellipsis("…"))
								})
							})
							transportKey("portrait-toggle", 42, p.toggle).Label(func() string {
								if p.Playing() {
									return locales.PlayerPause()
								}
								return locales.PlayerPlay()
							}).Children(func() { p.transportIcon(18, deckWhite) })
							portraitDeckTool("portrait-collapse", locales.PlayerCollapse(), icChevron, nil, collapse).KeyShortcuts(0, ui.KeyEscape)
						})
						paneBody := ui.Box().Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill))
						deckPart(paneBody, travel, .62, 16).Children(func() {
							a.deckPane(lyricsPane, func() float32 { return 1 }, func() { a.syncedLyrics(travel, detail.Get) })
							a.deckPane(queuePane, func() float32 { return 1 }, a.playerQueue)
						})
					})
					ui.Show(func() bool { return !paneOpen() && !isSpatial() }, func() {
						availW := func() float32 {
							sz := c.Size().Get()
							sa := a.effectiveSafeArea()
							return max(160, sz.Width-sa.Left-sa.Right-48)
						}
						// Short landscape windows cannot stack the artwork, controls
						// and dock without putting the volume row below the window.
						sideBySide := func() bool { return c.Size().Get().Height < 500 && availW() >= 520 }
						coverSize := func() float32 {
							sz := c.Size().Get()
							sa := a.effectiveSafeArea()
							middleH := sz.Height - sa.Top - sa.Bottom - 132
							if sideBySide() {
								return max(1, min(middleH, (availW()-18)/2, availW()-298))
							}
							return portraitStackedCoverSize(availW(), middleH)
						}
						deckWidth := func() float32 {
							return max(min(availW(), 280), coverSize())
						}
						ui.Column().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.Align(s.Center), s.Justify(s.Center), s.Gap(18),
							s.When(sideBySide, s.Direction(s.Horizontal))).Children(func() {
							ui.Box().Style(s.ZIndex(2)).Children(func() {
								portraitArtwork = a.deckCover(coverSize, travel, portraitReady)
								ui.OnCleanup(func() { portraitArtwork = nil })
							})
							deckCol := ui.Column().Style(s.Width(deckWidth), s.MinWidth(0), s.Align(s.Start))
							deckPart(deckCol, travel, .82, 20).Children(func() { a.playingDeck(deckWidth) })
						})
					})
					ui.Show(func() bool { return !isSpatial() }, portraitDock)
				})
			})

			// Interactive full-stage Dolby Atmos 3D canvas + acoustic/mixer HUD.
			// Unmount reactive stage nodes once faded out (keeping 0 background
			// watchers or timers on Lyrics/Queue), while reusing spatialCache
			// (domeCanvas FBO + shaped label cache) across switches within this
			// modal session so re-entry needs zero FBO reallocation or redraws.
			spatialCache := &p.spatialCache
			spatialMounted := ui.NewMemo(func() bool { return isSpatial() || spatialPaneOpacity() > 0 })
			ui.Show(spatialMounted.Get, func() {
				spatialLayer := ui.Box().
					Hidden(func() bool { return spatialPaneOpacity() == 0 }).
					IgnoreInput(func() bool { return !isSpatial() }).
					AccessHidden(func() bool { return !isSpatial() }).
					Style(s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0))
				spatialLayer.Children(func() {
					a.spatialStage(header, bar, bottom, travel, spatialSlidePose, spatialPaneOpacity, spatialOpacity, spatialBlur, spatialCache)
				})
			})
			// Keep Collapse and pane switching reachable above Spatial Stage on
			// narrow/portrait screens where desktop head/foot chrome are hidden.
			ui.Show(func() bool { return narrow() && isSpatial() }, func() {
				ui.Column().Key("player-portrait-spatial-chrome").PassThrough(true).Style(
					s.Position(s.Absolute),
					s.Dynamic(func() s.Attr {
						sa := a.effectiveSafeArea()
						return s.Of(s.Top(sa.Top), s.Left(sa.Left), s.Right(sa.Right), s.Bottom(sa.Bottom))
					}),
					s.Padding(8, 12, 8, 12),
				).Children(func() {
					ui.Row().PassThrough(true).Style(s.Width(s.Fill), s.Height(44), s.Align(s.Center), s.NoShrink(true)).Children(func() {
						glassRow().Children(func() {
							deckTool("portrait-collapse", locales.PlayerCollapse(), icChevron, nil, collapse).KeyShortcuts(0, ui.KeyEscape)
						})
						ui.Spacer().PassThrough(true)
					})
					ui.Spacer().PassThrough(true)
					portraitDock()
				})
			})

			// Persistent edge chrome (Collapse, Volume, and Spatial/Lyrics/Queue
			// pane switcher) stays pixel-locked at identical coordinates across all
			// panes so switching never produces double-vision or vertical shift.
			head := ui.Row().PassThrough(true).Style(
				s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0),
				s.Height(func() s.Length { return s.Px(header()) }),
				s.PaddingStart(func() float32 { return max(20, bar.Get().Left+captionGap) }),
				s.PaddingEnd(func() float32 { return max(20, bar.Get().Right+captionGap) }),
				s.Align(s.Center),
			)
			deckPart(head, travel, .48, -10).Children(func() {
				glassRow().Children(func() {
					back = deckTool("collapse", locales.PlayerCollapse(), icChevron, nil, collapse).KeyShortcuts(0, ui.KeyEscape)
				})
				ui.Spacer().PassThrough(true)
				glassRow().Style(s.Width(174), s.Padding(0, 10, 0, 4)).Children(func() { mute, volume = p.volumeRow(true) })
			})
			foot := ui.Row().PassThrough(true).Style(
				s.Position(s.Absolute), s.Bottom(0), s.Left(0), s.Right(0),
				s.Height(bottom), s.Gap(8), s.PaddingEnd(20), s.Align(s.Center), s.Justify(s.End),
			)
			head.Hidden(narrow)
			foot.Hidden(narrow)
			deckPart(foot, travel, .6, 10).Children(func() {
				extra = a.lyricOptions(detail, desktopOptionsOpen)
				glassRow().Children(func() {
					const spatialSlotFull = float32(deckButton + 2)
					spatialHidden := func() bool { return !spatialBtnVisible.Get() }
					spatialGone := func() bool { return spatialHidden() && spatialBtnReveal() == 0 }
					spatialSlotW := func() float32 {
						target := float32(0)
						if spatialBtnVisible.Get() {
							target = spatialSlotFull
						}
						return uikit.SnapAnimatedHeight(c, spatialBtnReveal()*spatialSlotFull, target)
					}
					ui.Row().
						Hidden(spatialGone).IgnoreInput(spatialHidden).AccessHidden(spatialHidden).
						Style(
							s.Width(spatialSlotW), s.Height(deckButton), s.NoShrink(true),
							s.Align(s.Center), s.Justify(s.Start), s.Overflow(s.Clip),
						).Children(func() {
						spatialBtn = deckTool("spatial", locales.PlayerSpatial(), icSpatial, isSpatial, func() { p.togglePane(spatialPane) }).
							IgnoreInput(spatialHidden).AccessHidden(spatialHidden).
							Style(ui.LiveOpacity(func() float32 { return textmorph.Smoothstep(0.25, 1.0, spatialBtnReveal()) }))
					})
					lyrics = deckTool("lyrics", locales.PlayerLyrics(), icWords, func() bool { return p.pane.Get() == lyricsPane }, func() { p.togglePane(lyricsPane) }).
						Style(s.MarginEnd(2))
					queue = deckTool("queue", locales.PlayerQueue(), icQueue, func() bool { return p.pane.Get() == queuePane }, func() { p.togglePane(queuePane) })
				})
			})
			fade := a.deckEdgeFade(root, func() bool {
				return desktopOptionsOpen.Get() || (p.qualityOpen != nil && p.qualityOpen.Get()) || isSpatial() || p.failed()
			}, back, mute, volume, extra, spatialBtn, lyrics, queue)
			head.Style(fade)
			foot.Style(fade)

			ui.Watch(narrow, func(now, was bool) {
				if now {
					desktopOptionsOpen.Set(false)
				} else if was && p.expanded.Peek() {
					focusTarget.AutoFocus(ui.FocusOptions{PreventScroll: true})
					focusTarget = &seek
				}
			})

			// Only the visible layout may hide the mini cover during collapse.
			ui.Watch(func() bool {
				if travel.Get() <= 0 || isSpatial() {
					return false
				}
				if narrow() {
					return portraitActivePane() == closedPane && portraitReady.Get()
				}
				return deckOpacity() > 0 && desktopReady.Get()
			}, func(shown, _ bool) { p.present.Set(shown) })
			a.playerBackdrop(light, travel, split, deckOpacity, func() ui.Rect {
				if !narrow() {
					return desktopArtwork()
				}
				if portraitActivePane() != closedPane || portraitArtwork == nil {
					return ui.Rect{}
				}
				return portraitArtwork()
			})
			a.qualityCodecDragGhost()
		})
	})
}

func playingDeckTextSizes(w float32) (title, artist float32) {
	return max(18, min(28, w*.057)), max(14, min(20, w*.041))
}

// narrowPlayingDeckHeight returns playingDeck's stacked height in narrowPlayer:
// title + credits + seek (12+40) + clock (18) + transport (12+58) + volume (6+40).
func narrowPlayingDeckHeight(w float32) float32 {
	title, artist := playingDeckTextSizes(w)
	return (title+artist)*1.55 + 186
}

// portraitStackedCoverSize returns the largest square cover <= availW that fits
// with playingDeck and its 18 DIP gap inside middleH without colliding with portraitDock.
func portraitStackedCoverSize(availW, middleH float32) float32 {
	const deckGap = 18
	cover := max(1, availW)
	minDeckW := min(cover, 280)
	for range 5 {
		cover = min(availW, max(1, middleH-deckGap-narrowPlayingDeckHeight(max(minDeckW, cover))))
	}
	if over := cover + deckGap + narrowPlayingDeckHeight(max(minDeckW, cover)) - middleH; over > 0 {
		cover = max(1, cover-over)
	}
	return cover
}

func (a *App) playingDeck(width func() float32) ui.Element {
	p := a.Player
	titleSize := func() float32 { t, _ := playingDeckTextSizes(width()); return t }
	artistSize := func() float32 { _, ar := playingDeckTextSizes(width()); return ar }
	line := func(size func() float32) s.Attr {
		return s.Of(s.FontSize(size), s.Height(func() s.Length { return s.Px(size() * 1.55) }), s.LineHeight(1.5), s.SingleLine(true), s.Ellipsis("…"))
	}
	title := func() string { return p.Current().Title }
	ui.Text(title).Style(line(titleSize), s.FontWeight(700), s.TextColor(deckWhite))
	a.playerCredits(line(artistSize))
	var seek ui.Element
	var elapsed, remaining func() string
	ui.Row().Style(s.Width(s.Fill), s.MarginTop(12)).Children(func() { seek, elapsed, remaining = p.playerSlider(fullTimeline) })
	ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Height(18)).Children(func() {
		clock := s.Of(s.Grow(1), s.Basis(0), s.MinWidth(0), s.SingleLine(true), s.TextColor(deckMuted))
		monoFn(elapsed, 12).Style(clock)
		a.qualityBadge()
		monoFn(remaining, 12).Style(clock, s.TextAlign(s.End))
	})
	ui.Box().Style(s.MarginTop(12), s.Width(s.Fill)).Children(func() { p.transport(true, 0) })
	ui.Show(func() bool {
		return narrowPlayer(ui.Current().Size().Get())
	}, func() {
		ui.Row().Style(s.Width(s.Fill), s.MarginTop(6), s.Height(40), s.Align(s.Center)).Children(func() {
			p.volumeRow(true)
		})
	})
	a.deckSlowNotice()
	return seek
}

// deckSlowNotice anchors a frameless, single-line buffering hint below the
// transport controls via a zero-height flow anchor so showing or hiding it
// never shifts the centered cover, timeline, quality badge, or controls.
func (a *App) deckSlowNotice() {
	ui.Box().Style(s.Width(s.Fill), s.Height(0)).PassThrough(true).Children(func() {
		a.slowBufferingNotice("player-slow-notice", s.Position(s.Absolute), s.Top(14), s.Left(0), s.Right(0), s.Height(20))
	})
}
