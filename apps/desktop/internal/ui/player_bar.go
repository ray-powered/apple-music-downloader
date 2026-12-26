package ui

import (
	"github.com/egoist/mygo/plugins/glass"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/listening"
	"amdl/apps/desktop/internal/ui/orderlist"
	"amdl/apps/desktop/internal/widgets"
	"amdl/apps/desktop/locales"
)

// The resting pair has the same 0.46 em spacing as the animated arrows.
// One nonzero fill keeps their overlapping tips at the same opacity.
const skipRightPath = " 5.18q0-1.85 1.55-.92l7.56 4.83q1.35.91 0 1.82l-7.56 4.83q-1.55.93-1.55-.92Z"

var (
	icPlayerPlay  = fluent("M4.25 3.64c0-1.17 1.27-1.9 2.28-1.31l10.8 6.36c1 .59 1 2.03 0 2.62l-10.8 6.36c-1.01.59-2.28-.14-2.28-1.31Z")
	icPlayerPause = icon(`<g fill="currentColor" stroke="none"><rect x="3" y="2" width="3.7" height="12" rx="1.1"/><rect x="9.3" y="2" width="3.7" height="12" rx="1.1"/></g>`)
	icSkipRight   = fluent("M5.4" + skipRightPath)
	icNext        = fluent("M.8" + skipRightPath + "M10" + skipRightPath)
	icSkipLeft    = fluent("M14.6 5.18q0-1.85-1.55-.92L5.49 9.09q-1.35.91 0 1.82l7.56 4.83q1.55.93 1.55-.92Z")
	icShuffleDown = icon(`<path d="M2 4h1.5c3 0 5 8 8 8H14m-2-2 2 2-2 2"/>`)
	icShuffleUp   = icon(`<path d="M2 12h1.5c1 0 1.7-.8 2.5-2m4-4c.8-1.3 1.5-2 2-2h2m-2-2 2 2-2 2"/>`)
	icSpeaker     = icon(`<path d="M2 6h2l4-3v10l-4-3H2z"/>`)
	icWaveNear    = icon(`<path d="M11 6q1.5 2 0 4"/>`)
	icWaveFar     = icon(`<path d="M13 4q3 4 0 8"/>`)
	icMuteMark    = icon(`<path d="M11 6l3 4m0-4-3 4"/>`)
)

func (a *App) playerExpanded() bool {
	return a.Player != nil && (a.Player.expanded.Get() || a.Player.present.Get())
}

func (a *App) playerCover(t listening.Track, size float32) {
	widgets.Cover{ArtTemplate: t.Cover, ArtPx: max(76, int(size*2)), Image: a.Art.Preview(t.Cover), HoldArt: a.holdArt, ArtKey: artKey,
		Placeholder: adaptiveInk.Track, Size: size, Radius: min(size/8, 14), Color: 1, Border: lightCoverBorder()}.Show()
}

const (
	miniButtonSize  = 28
	miniTitleHeight = 20
)

func playerButton(key, label string, glyph *ui.SVG, click func()) ui.Element {
	b := transportKey(key, miniButtonSize, click).Label(label).Style(s.TextColor(adaptiveInk.Muted))
	b.Children(func() {
		ui.Icon(glyph).Style(s.FontSize(16), playerToolHover(glyph))
	})
	return b
}

// The mini player also handles Space within its own subtree: otherwise
// a focused Next or Previous button would consume the window shortcut.
func (p *Playback) space() {
	if !ui.Current().ShortcutRepeated() {
		p.toggle()
	}
}

// bindSpaceKey handles Space inside mini-player containers directly via OnKey
// so held-key repeats (k.Repeat) are consumed without oscillating playback
// (MyGo's Element.OnShortcut does not populate Context.ShortcutRepeated).
func (p *Playback) bindSpaceKey(el ui.Element) ui.Element {
	return el.OnKey(func(k ui.KeyEvent) bool {
		if k.Mods != 0 || k.Key != ui.KeySpace {
			return false
		}
		if !k.Repeat {
			p.toggle()
		}
		return true
	})
}

func (p *Playback) active() bool { return p.Current().ID != "" || p.status.Get().Loading }

func miniCard() ui.Element {
	return ui.Column().Style(s.Radius(radiusControl), s.Background(adaptiveInk.Wash))
}

// The player grows up into the spacer. A download already in progress
// and the connection card below it keep their hit targets.
func (a *App) playerSlot(gap ui.Element) {
	p := a.Player
	if p == nil {
		return
	}
	ui.Show(p.active, func() {
		c := ui.Current()
		miniCol := p.bindSpaceKey(ui.Column().Key("player-mini")).Style(s.Padding(0, 0, 8, 0), a.fadePresence())
		ui.OnCleanup(func() {
			if miniCol.Valid() && miniCol.FocusWithin() {
				wantSeq := a.inputSeq
				c.Post(func() {
					if a.inputSeq == wantSeq && !c.Root().FocusWithin() && !c.FocusInOverlay() {
						a.focusAdjacentSidebar(true)
					}
				})
			}
		})
		miniCol.Children(func() {
			card := miniCard().Style(s.Padding(8, 6, 6, 6))
			card.Children(func() {
				ui.Show(func() bool { return p.Current().IsVideo }, func() {
					mini := ui.ButtonBase().Key("player-mini-video").Label(locales.PlayerNow()).OnClick(func() {
						p.expanded.Set(true)
					}).Style(
						s.Width(s.Fill), s.AspectRatio(p.videoAspect), s.MaxHeight(220), s.MarginBottom(6),
						s.Radius(radiusControl-2), s.Overflow(s.Clip),
						s.Background(func() s.Color {
							if p.VideoFloating.Get() {
								return s.Hex("#0B0D12")
							}
							return adaptiveInk.Wash
						}), s.BorderWidth(1), s.BorderColor(lightCoverBorder()),
						s.Cursor(s.CursorPointer),
						s.Align(s.Center), s.Justify(s.Center),
						s.When(p.present.Get, s.Opacity(0)),
					)
					p.videoOrigin = mini
					ui.OnCleanup(func() {
						if p.videoOrigin == mini {
							p.videoOrigin = ui.Element{}
						}
					})
					mini.Children(func() {
						ui.Show(func() bool { return !p.present.Get() && !p.VideoFloating.Get() }, func() {
							a.miniVideoPoster()
							ui.DynamicOn(p.mainVideo, func(vp *ui.VideoPlayer) {
								if vp != nil {
									ui.Video(vp).Fit(ui.Cover).Style(s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0))
								}
							})
						})
					})
				})
				ui.Row().Style(s.Align(s.Start), s.PaddingStart(3), s.Gap(2)).Group().Children(func() {
					a.playerIdentity(38, true)
					// Center the full close target on the title line, above Queue.
					var stopBtn ui.Element
					stopBtn = playerButton("stop", locales.PlayerStop(), icCross, func() {
						if stopBtn.Focused() || (miniCol.Valid() && miniCol.FocusWithin()) {
							a.focusAdjacentSidebar(stopBtn.FocusVisible())
						}
						p.Send("stop", 0)
					}).Style(s.MarginTop((miniTitleHeight-miniButtonSize)/2), s.Opacity(0), s.GroupHover(s.Opacity(1)), s.FocusVisible(s.Opacity(1)), s.When(a.isTouch, s.Opacity(.82)))
				})
				miniPopoverOpen := ui.NewSignal(false)
				prevOnPress := p.onMiniSeekPress
				p.onMiniSeekPress = func() {
					if miniPopoverOpen.Peek() {
						miniPopoverOpen.Set(false)
					}
				}
				ui.OnCleanup(func() { p.onMiniSeekPress = prevOnPress })
				ui.Row().Style(s.Width(s.Fill)).Children(func() { p.playerSlider(miniTimeline) })
				ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween), s.Width(s.Fill)).Children(func() {
					a.miniControls(card, gap, miniPopoverOpen)
				})
			})
		})
	})
}

// Both tools share one layer anchored to the card so switching tools doesn't
// dismiss the first click or change the expanded player's selected pane.
func (a *App) miniControls(card, gap ui.Element, open *ui.Signal[bool]) {
	p := a.Player
	ctrlCtx := ui.Current()
	queue := ui.NewSignal(false)
	var speakerBtn, queueBtn, activeTrigger, muteEl, sliderEl ui.Element
	openedByKey := false
	var openTabSeq uint64
	toggle := func(showQueue bool) func() {
		return func() {
			btn := speakerBtn
			if showQueue {
				btn = queueBtn
			}
			keyed := btn.Valid() && btn.FocusVisible()
			if open.Peek() && queue.Peek() == showQueue {
				open.Set(false)
				if btn.Valid() && (keyed || btn.Focused()) {
					btn.Focus(ui.FocusOptions{PreventScroll: true, FocusVisible: keyed, NoRing: !keyed})
				}
				return
			}
			activeTrigger = btn
			openedByKey = keyed
			openTabSeq = a.tabSeq
			queue.Set(showQueue)
			open.Set(true)
		}
	}
	speakerBtn = transportKey("speaker", miniButtonSize, toggle(false)).Label(locales.PlayerVolume()).
		HasPopup(ui.PopupDialog).Expanded(func() bool { return open.Get() && !queue.Get() }).
		Style(s.TextColor(adaptiveInk.Muted), s.When(func() bool { return open.Get() && !queue.Get() }, s.TextColor(adaptiveInk.Accent))).
		Children(func() { p.volumeIcon(16) })
	speakerBtn.OnKey(func(k ui.KeyEvent) bool {
		if k.Key == ui.KeyTab && k.Mods&^ui.Shift == 0 && open.Peek() && !queue.Peek() {
			if sliderEl.Valid() {
				sliderEl.Focus(ui.FocusOptions{PreventScroll: true, FocusVisible: true})
			} else if muteEl.Valid() {
				muteEl.Focus(ui.FocusOptions{PreventScroll: true, FocusVisible: true})
			}
			return true
		}
		return false
	})
	p.transport(false, 6)
	queueBtn = playerButton("queue", locales.PlayerQueue(), icQueue, toggle(true)).
		HasPopup(ui.PopupDialog).Expanded(func() bool { return open.Get() && queue.Get() }).
		Style(s.When(func() bool { return open.Get() && queue.Get() }, s.TextColor(adaptiveInk.Accent)))
	queueBtn.OnKey(func(k ui.KeyEvent) bool {
		// If Tab arrives on the same frame Enter opened the queue dialog
		// before afterNextFrame moves focus in, consume it so focus stays
		// trapped inside the opening dialog rather than escaping to the page.
		return k.Key == ui.KeyTab && k.Mods&^ui.Shift == 0 && open.Peek() && queue.Peek()
	})
	ui.Watch(p.expanded.Get, func(expanded, _ bool) {
		if expanded {
			open.Set(false)
		}
	})
	ui.Watch(open.Get, func(isOpen, prev bool) {
		if !prev || isOpen {
			return
		}
		target := activeTrigger
		keyed := openedByKey
		if !target.Valid() {
			return
		}
		ctrlCtx.Post(func() {
			if open.Peek() || !target.Valid() {
				return
			}
			// Restore focus to the trigger when dismissal left the window
			// unfocused (e.g. clicking empty canvas), without stealing focus
			// from a real focusable control clicked outside.
			if (!a.rootEl.Valid() || !a.rootEl.FocusWithin()) && !ctrlCtx.FocusInOverlay() {
				target.Focus(ui.FocusOptions{PreventScroll: true, FocusVisible: keyed, NoRing: !keyed})
			}
		})
	})
	const offset, volumePad = 6, 7
	space := gap.Size()
	minTopQueueH := float32(2*miniQueueInset + miniQueuePitch*3)
	// When remaining elastic space in the sidebar cannot fit the popover above
	// the player card without overlapping sidebar navigation ("Recognize" /
	// "Settings" on 560px short windows), pop the tool cleanly to the right
	// over the open main canvas instead of covering navigation items.
	popRight := ui.NewMemo(func() bool {
		avail := space.Get().Height - offset
		if queue.Get() {
			need := min(p.miniQueueHeight(), minTopQueueH)
			return avail < need
		}
		return avail < float32(miniButtonSize+2*volumePad)
	})
	queueHeight := func() float32 {
		want := p.miniQueueHeight()
		if popRight.Get() {
			winH := ctrlCtx.Size().Get().Height
			if winH > 0 {
				return min(want, max(minTopQueueH, winH-96))
			}
			return want
		}
		avail := space.Get().Height - offset
		if avail > 0 && avail < want {
			return max(min(want, minTopQueueH), avail)
		}
		return want
	}
	ui.DynamicOn(popRight.Get, func(sideRight bool) {
		place := ui.Placement{Side: ui.SideTop, Offset: offset, MatchWidth: true}
		if sideRight {
			place = ui.Placement{Side: ui.SideRight, Align: s.End, Offset: 10}
		}
		ui.PopoverBase(card, open, func(panel ui.Element) {
			ctx := ui.Current()
			muteEl, sliderEl = ui.Element{}, ui.Element{}
			ui.OnCleanup(func() {
				muteEl, sliderEl = ui.Element{}, ui.Element{}
			})
			panel.ObserveInput(a.observeUserInput)
			panel.Role(ui.RoleDialog).Label(func() string {
				if queue.Get() {
					return locales.PlayerQueue()
				}
				return locales.PlayerVolume()
			}).Style(
				s.Radius(radiusControl),
				s.Dynamic(func() s.Attr {
					if sideRight {
						return s.Of(
							s.Width(sidebarWidth-20),
							s.Background(adaptiveInk.Popover),
							s.Shadow(s.BoxShadow{X: 0, Y: 12, Blur: 28, Spread: 0, Color: s.RGBA(0, 0, 0, 0.30)}),
						)
					}
					// Only back the wash with solid sidebar paint when the tool would
					// otherwise show navigation text through it on a short window.
					height := float32(miniButtonSize + 2*volumePad)
					if queue.Get() {
						height = queueHeight()
					}
					if space.Get().Height >= height+offset {
						return s.Background(s.Transparent)
					}
					bg := ctx.Theme().Resolve(adaptiveInk.SidebarBg)
					bg.A = 255
					return s.Background(bg)
				}),
			)
			panel.OnKey(func(k ui.KeyEvent) bool {
				if k.Key == ui.KeyEscape && k.Mods == 0 {
					target := activeTrigger
					wantSeq := a.inputSeq
					open.Set(false)
					if target.Valid() {
						ctx.Post(func() {
							if a.inputSeq == wantSeq && target.Valid() {
								target.Focus(ui.FocusOptions{PreventScroll: true, FocusVisible: true})
							}
						})
					}
					return true
				}
				if k.Key == ui.KeyTab && k.Mods&^ui.Shift == 0 {
					if !queue.Peek() {
						shift := k.Mods&ui.Shift != 0
						if muteEl.Valid() && muteEl.Focused() && sliderEl.Valid() {
							sliderEl.Focus(ui.FocusOptions{PreventScroll: true, FocusVisible: true})
						} else if sliderEl.Valid() && sliderEl.Focused() && muteEl.Valid() {
							muteEl.Focus(ui.FocusOptions{PreventScroll: true, FocusVisible: true})
						} else if shift && sliderEl.Valid() {
							sliderEl.Focus(ui.FocusOptions{PreventScroll: true, FocusVisible: true})
						} else if muteEl.Valid() {
							muteEl.Focus(ui.FocusOptions{PreventScroll: true, FocusVisible: true})
						}
						return true
					}
					// Queue rows handle cyclic Tab/Shift+Tab directly; keep any
					// fallback Tab trapped inside the queue dialog as well.
					return true
				}
				return false
			})
			panel.OnFocusLeave(func() {
				if !open.Peek() {
					return
				}
				if (speakerBtn.Valid() && speakerBtn.Focused() && !speakerBtn.FocusVisible()) ||
					(queueBtn.Valid() && queueBtn.Focused() && !queueBtn.FocusVisible()) {
					return
				}
				open.Set(false)
			})
			ui.Show(queue.Get, func() {
				a.miniQueueWithHeight(queueHeight, openedByKey, openTabSeq, open.Peek)
			}, func() {
				miniCard().Style(s.Padding(volumePad, 6)).Children(func() {
					muteEl, sliderEl = p.volumeRow(false)
				})
				keyed := openedByKey
				wantTabSeq := openTabSeq
				afterNextFrame(func() {
					if !open.Peek() || queue.Peek() || panel.FocusWithin() {
						return
					}
					if a.tabSeq > wantTabSeq && sliderEl.Valid() {
						sliderEl.Focus(ui.FocusOptions{PreventScroll: true, FocusVisible: true})
						return
					}
					if muteEl.Valid() {
						muteEl.Focus(ui.FocusOptions{PreventScroll: true, FocusVisible: keyed, NoRing: !keyed})
					}
				})
			})
		}, place)
	})
}

const (
	titlePlayerMaxW   = float32(296)
	titlePlayerHeight = float32(38)
	titlePlayerGap    = float32(10)
)

// titleAlbumChromeVisible reports whether the album title-bar controls (Back
// and page actions) are still visible and need clearance from the centered
// title-bar mini player.
func (a *App) titleAlbumChromeVisible() bool {
	_ = a.sig.fly.Get()
	if a.sig.screen.Get() == ScreenAlbum {
		return true
	}
	f := &a.fly
	if !f.moving {
		return false
	}
	if f.growing() {
		return a.lateShown() > 0
	}
	return f.q > f.partsFrom()
}

// With the sidebar closed, anchor the mini player to the window's top strip
// (sibling of sidebarToggle, outside growSurface) centered in the window so
// entering or leaving Album pages never jumps it sideways, and only yielding
// smoothly when narrow windows would otherwise collide with Back or actions.
func (a *App) playerTitleSlot(sidebar func() bool, tc *titleClearance) {
	p := a.Player
	if p == nil {
		return
	}
	c := ui.Current()
	bar := c.TitleBar()
	winSize := c.Size()

	type slotTarget struct {
		winW float32
		x, w float32
	}
	target := ui.NewMemo(func() slotTarget {
		winW := winSize.Get().Width
		if winW <= 0 {
			return slotTarget{}
		}
		tb := bar.Get()
		left := toggleRight(tb) + titlePlayerGap
		rightPad := float32(18)
		if tb.Right > 0 {
			rightPad = tb.Right + captionGap
		}
		right := max(left, winW-rightPad)
		if tc != nil && a.titleAlbumChromeVisible() {
			if lw := tc.leftW.Get(); lw > 0 {
				left += lw + titlePlayerGap
			}
			if rw := tc.rightW.Get(); rw > 0 {
				right = max(left, right-rw-titlePlayerGap)
			}
		}
		avail := max(0, right-left)
		w := min(titlePlayerMaxW, avail)
		x := (winW - w) / 2
		if x < left {
			x = left
		}
		if x+w > right {
			x = max(left, right-w)
		}
		return slotTarget{winW: winW, x: x, w: w}
	})

	ui.Box().Key("player-title-band").Style(
		s.Position(s.Absolute),
		s.Top(0), s.Left(0), s.Right(0),
		s.Height(func() s.Length { return s.Px(max(52, bar.Get().Height)) }),
	).PassThrough(true).Children(func() {
		ui.Show(func() bool {
			if !p.active() || sidebar() || a.isPhone() {
				return false
			}
			// Below this width the title slot cannot keep identity and transport
			// controls legible. Let the title bar remain entirely uncluttered.
			return winSize.Get().Width-(toggleRight(bar.Get())+titlePlayerGap)-bar.Get().Right-captionGap >= 120
		}, func() {
			init := ui.Untrack(target.Get)
			animX := ui.NewAnimated(init.x, ui.Animation{})
			animW := ui.NewAnimated(init.w, ui.Animation{})
			ui.Watch(target.Get, func(next, prev slotTarget) {
				if next.winW <= 0 {
					return
				}
				if prev.winW <= 0 || prev.winW != next.winW || !a.PageMotion || a.NoMotion || c.Preferences().ReduceMotion {
					animX.Jump(next.x)
					animW.Jump(next.w)
					return
				}
				if next.x == prev.x && next.w == prev.w {
					return
				}
				anim := a.tune.slowed(ui.Animation{Duration: revealOutDuration, Ease: revealEase})
				animX.Animate(next.x, anim)
				animW.Animate(next.w, anim)
			})
			p.bindSpaceKey(ui.Row().Key("player-title")).Style(
				s.Position(s.Absolute),
				s.Top(func() s.Length { return s.Px((max(52, bar.Get().Height) - titlePlayerHeight) / 2) }),
				s.Left(func() s.Length { return s.Px(orderlist.SnapAnimatedHeight(c, animX.Get(), target.Get().x)) }),
				s.Width(func() s.Length { return s.Px(orderlist.SnapAnimatedHeight(c, animW.Get(), target.Get().w)) }),
				s.Height(titlePlayerHeight),
				s.Overflow(s.Clip),
				s.Gap(8), s.Align(s.Center),
				a.playerTitleFade(),
			).Children(func() {
				a.playerIdentity(32, false)
				p.transport(false, 2)
			})
		})
	})
}

func (a *App) playerIdentity(size float32, hideCoverForVideo bool) {
	p := a.Player
	ui.ButtonBase().Key("player-expand").Label(locales.PlayerNow()).Description(func() string {
		return p.Current().Title + " · " + p.artistOrError()
	}).Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.Gap(10), s.Align(s.Center), s.Justify(s.Start), s.Cursor(s.CursorPointer),
		s.Radius(radiusControl), s.Hover(s.Opacity(.8))).OnClick(func() { p.expanded.Set(true) }).Children(func() {
		ui.Show(func() bool { return !hideCoverForVideo || !p.Current().IsVideo }, func() {
			a.miniCover(size)
		})
		ui.Column().Style(s.Grow(1), s.Basis(0), s.MinWidth(0)).Children(func() {
			ui.Text(func() string { return p.Current().Title }).Style(s.Height(miniTitleHeight), s.FontSize(13), s.FontWeight(600), s.LineHeight(1.5), s.SingleLine(true), s.Ellipsis("…"))
			ui.Text(p.artistOrError).Style(s.Height(18), s.FontSize(11.5), s.LineHeight(1.5), s.SingleLine(true), s.Ellipsis("…"), s.TextColor(adaptiveInk.Muted),
				s.When(p.slow, s.TextColor(adaptiveInk.Warn)),
				s.When(p.failed, s.TextColor(adaptiveInk.Bad)))
		})
	})
}

func (p *Playback) failed() bool { return p.status.Get().Failure != "" }

func (p *Playback) artistOrError() string {
	switch p.status.Get().Failure {
	case "quality":
		return locales.PlayerUnavailable()
	case "account":
		return locales.PlayerAccount()
	case "video_plugin":
		return locales.PlayerVideoPluginMissing()
	case "":
		if p.slow() {
			return locales.PlayerSlowConnection()
		}
		return p.Current().Artist
	default:
		if p.Current().IsVideo {
			return locales.PlayerVideoFailed()
		}
		return locales.PlayerFailed()
	}
}

// mobilePlayerBar floats a compact, thumb-friendly Liquid Glass mini player
// capsule above the phone floating tab bar. It mounts only in LayoutPhone while
// playback is active and shares the same player-origin cover slot so tapping
// expands seamlessly into the fullscreen player.
func (a *App) mobilePlayerBar() {
	p := a.Player
	if p == nil {
		return
	}
	ui.Show(a.mobilePlayerVisible, func() {
		ui.Row().Key("mobile-player-bar-lane").Style(
			s.Position(s.Absolute),
			s.Left(0), s.Right(0),
			s.Dynamic(func() s.Attr {
				sb := a.unappliedSafeArea().Bottom
				return s.Of(
					s.Bottom(mobileTabBarBottom+mobileTabBarHeight+sb+mobilePlayerBarGap),
					s.Padding(0, 16),
				)
			}),
			s.Justify(s.Center),
		).PassThrough(true).Children(func() {
			ui.Box().Style(
				s.Width(s.Fill),
				s.MaxWidth(mobileTabBarMaxWidth),
				s.Height(mobilePlayerBarHeight),
			).Children(func() {
				widgets.ShowSoftShadowStatic(widgets.SoftShadow{
					OffsetY: 18,
					Blur:    40,
					Spread:  -14,
					Radius:  mobilePlayerBarHeight / 2,
					Color:   s.RGBA(0, 0, 0, 0.4),
					Ground:  s.Transparent,
				})
				bar := p.bindSpaceKey(ui.Box().Key("mobile-player-bar")).Style(
					s.Width(s.Fill),
					s.Height(s.Fill),
					s.Radius(radiusFull),
					s.Overflow(s.Clip),
					s.BorderWidth(1), s.BorderColor(adaptiveInk.Line),
				).Material(glass.Glass{})
				bar.Children(func() {
					ui.Row().Style(
						s.Width(s.Fill), s.Height(s.Fill),
						s.Padding(0, 8, 0, 12), s.Gap(6), s.Align(s.Center),
					).Children(func() {
						a.playerIdentity(34, false)
						ui.Row().Style(s.Align(s.Center), s.Gap(2), s.NoShrink(true)).Children(func() {
							toggle := transportKey("mobile-toggle", 40, p.toggle).Label(func() string {
								if p.Playing() {
									return locales.PlayerPause()
								}
								return locales.PlayerPlay()
							}).Style(s.TextColor(adaptiveInk.Fg))
							toggle.Children(func() {
								ui.Icon(func() *ui.SVG {
									if p.Playing() {
										return icPlayerPause
									}
									return icPlayerPlay
								}).Style(s.FontSize(18))
							})
							next := transportKey("mobile-next", 40, func() { p.Send("next", 0) }).Label(locales.PlayerNext()).Style(s.TextColor(adaptiveInk.Muted))
							next.Children(func() {
								ui.Icon(icSkipRight).Style(s.FontSize(17))
							})
						})
					})
					// Subtle hairline progress indicator inset cleanly along the bottom arc
					// without shifting the vertically centered cover and transport row.
					ui.Box().PassThrough(true).Style(s.Position(s.Absolute), s.Left(26), s.Right(26), s.Bottom(2), s.Height(2), s.Radius(1), s.Overflow(s.Clip), s.Background(adaptiveInk.Track)).Children(func() {
						ui.Box().Style(
							s.Height(2),
							s.Radius(1),
							s.Width(func() s.Length {
								st := p.State.Get()
								if st.Duration <= 0 {
									return s.Percent(0)
								}
								frac := float32(st.Position) / float32(st.Duration)
								if frac < 0 {
									frac = 0
								} else if frac > 1 {
									frac = 1
								}
								return s.Percent(frac * 100)
							}),
							s.Background(adaptiveInk.Accent),
						)
					})
				})
			})
		})
	})
}
