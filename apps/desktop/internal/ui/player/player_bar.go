package player

import (
	"github.com/egoist/mygo/plugins/glass"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/listening"
	uitheme "amdl/apps/desktop/internal/ui/theme"
	"amdl/apps/desktop/internal/ui/uikit"
	"amdl/apps/desktop/internal/widgets"
	"amdl/apps/desktop/locales"
)

func (a View) PlayerExpanded() bool {
	return a.Player() != nil && (a.Player().Expanded.Get() || a.Player().Present.Get())
}

func (a View) playerCover(t listening.Track, size float32) {
	widgets.Cover{ArtTemplate: t.Cover, ArtPx: max(76, int(size*2)), Image: a.Art().Preview(t.Cover), HoldArt: a.HoldArt, ArtKey: a.ArtKey,
		Placeholder: uitheme.AdaptiveInk.Track, Size: size, Radius: min(size/8, 14), Color: 1, Border: uikit.LightCoverBorder()}.Show()
}

const (
	miniButtonSize  = 28
	miniTitleHeight = 20
)

func playerButton(key, label string, glyph *ui.SVG, click func()) ui.Element {
	b := transportKey(key, miniButtonSize, click).Label(label).Style(s.TextColor(uitheme.AdaptiveInk.Muted))
	b.Children(func() {
		ui.Icon(glyph).Style(s.FontSize(16), playerToolHover(glyph))
	})
	return b
}

// The mini player also handles Space within its own subtree: otherwise
// a focused Next or Previous button would consume the window shortcut.
func (p *Playback) space() {
	if !ui.Current().ShortcutRepeated() {
		p.Toggle()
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
			p.Toggle()
		}
		return true
	})
}

func (p *Playback) Active() bool { return p.Current().ID != "" || p.Status.Get().Loading }

func miniCard() ui.Element {
	return ui.Column().Style(s.Radius(uitheme.RadiusControl), s.Background(uitheme.AdaptiveInk.Wash))
}

// The player grows up into the spacer. A download already in progress
// and the connection card below it keep their hit targets.
func (a View) PlayerSlot(gap ui.Element) {
	p := a.Player()
	if p == nil {
		return
	}
	ui.Show(p.Active, func() {
		c := ui.Current()
		miniCol := p.bindSpaceKey(ui.Column().Key("player-mini")).Style(s.Padding(0, 0, 8, 0), a.FadePresence())
		ui.OnCleanup(func() {
			if miniCol.Valid() && miniCol.FocusWithin() {
				wantSeq := a.InputSeq()
				c.Post(func() {
					if a.InputSeq() == wantSeq && !c.Root().FocusWithin() && !c.FocusInOverlay() {
						a.FocusAdjacentSidebar(true)
					}
				})
			}
		})
		miniCol.Children(func() {
			card := miniCard().Style(s.Padding(8, 6, 6, 6))
			card.Children(func() {
				ui.Show(func() bool { return p.Current().IsVideo }, func() {
					mini := ui.ButtonBase().Key("player-mini-video").Label(locales.PlayerNow()).OnClick(func() {
						p.Expanded.Set(true)
					}).Style(
						s.Width(s.Fill), s.AspectRatio(p.videoAspect), s.MaxHeight(220), s.MarginBottom(6),
						s.Radius(uitheme.RadiusControl-2), s.Overflow(s.Clip),
						s.Background(func() s.Color {
							if p.VideoFloating.Get() {
								return s.Hex("#0B0D12")
							}
							return uitheme.AdaptiveInk.Wash
						}), s.BorderWidth(1), s.BorderColor(uikit.LightCoverBorder()),
						s.Cursor(s.CursorPointer),
						s.Align(s.Center), s.Justify(s.Center),
						s.When(p.Present.Get, s.Opacity(0)),
					)
					p.VideoOrigin = mini
					ui.OnCleanup(func() {
						if p.VideoOrigin == mini {
							p.VideoOrigin = ui.Element{}
						}
					})
					mini.Children(func() {
						ui.Show(func() bool { return !p.Present.Get() && !p.VideoFloating.Get() }, func() {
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
					stopBtn = playerButton("stop", locales.PlayerStop(), uitheme.IcCross, func() {
						if stopBtn.Focused() || (miniCol.Valid() && miniCol.FocusWithin()) {
							a.FocusAdjacentSidebar(stopBtn.FocusVisible())
						}
						p.Send("stop", 0)
					}).Style(s.MarginTop((miniTitleHeight-miniButtonSize)/2), s.Opacity(0), s.GroupHover(s.Opacity(1)), s.FocusVisible(s.Opacity(1)), s.When(a.IsTouch, s.Opacity(.82)))
				})
				miniPopoverOpen := ui.NewSignal(false)
				prevOnPress := p.onMiniSeekPress
				p.onMiniSeekPress = func() {
					if miniPopoverOpen.Peek() {
						miniPopoverOpen.Set(false)
					}
				}
				ui.OnCleanup(func() { p.onMiniSeekPress = prevOnPress })
				ui.Row().Style(s.Width(s.Fill)).Children(func() { p.PlayerSlider(miniTimeline) })
				ui.Row().Style(s.Align(s.Center), s.Justify(s.SpaceBetween), s.Width(s.Fill)).Children(func() {
					a.miniControls(card, gap, miniPopoverOpen)
				})
			})
		})
	})
}

// Both tools share one layer anchored to the card so switching tools doesn't
// dismiss the first click or change the expanded player's selected pane.
func (a View) miniControls(card, gap ui.Element, open *ui.Signal[bool]) {
	p := a.Player()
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
			openTabSeq = a.TabSeq()
			queue.Set(showQueue)
			open.Set(true)
		}
	}
	speakerBtn = transportKey("speaker", miniButtonSize, toggle(false)).Label(locales.PlayerVolume()).
		HasPopup(ui.PopupDialog).Expanded(func() bool { return open.Get() && !queue.Get() }).
		Style(s.TextColor(uitheme.AdaptiveInk.Muted), s.When(func() bool { return open.Get() && !queue.Get() }, s.TextColor(uitheme.AdaptiveInk.Accent))).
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
	p.Transport(false, 6)
	queueBtn = playerButton("queue", locales.PlayerQueue(), uitheme.IcQueue, toggle(true)).
		HasPopup(ui.PopupDialog).Expanded(func() bool { return open.Get() && queue.Get() }).
		Style(s.When(func() bool { return open.Get() && queue.Get() }, s.TextColor(uitheme.AdaptiveInk.Accent)))
	queueBtn.OnKey(func(k ui.KeyEvent) bool {
		// If Tab arrives on the same frame Enter opened the queue dialog
		// before afterNextFrame moves focus in, consume it so focus stays
		// trapped inside the opening dialog rather than escaping to the page.
		return k.Key == ui.KeyTab && k.Mods&^ui.Shift == 0 && open.Peek() && queue.Peek()
	})
	ui.Watch(p.Expanded.Get, func(expanded, _ bool) {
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
			if (!a.RootEl().Valid() || !a.RootEl().FocusWithin()) && !ctrlCtx.FocusInOverlay() {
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
			panel.ObserveInput(a.ObserveUserInput)
			panel.Role(ui.RoleDialog).Label(func() string {
				if queue.Get() {
					return locales.PlayerQueue()
				}
				return locales.PlayerVolume()
			}).Style(
				s.Radius(uitheme.RadiusControl),
				s.Dynamic(func() s.Attr {
					if sideRight {
						return s.Of(
							s.Width(uitheme.SidebarWidth-20),
							s.Background(uitheme.AdaptiveInk.Popover),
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
					bg := ctx.Theme().Resolve(uitheme.AdaptiveInk.SidebarBg)
					bg.A = 255
					return s.Background(bg)
				}),
			)
			panel.OnKey(func(k ui.KeyEvent) bool {
				if k.Key == ui.KeyEscape && k.Mods == 0 {
					target := activeTrigger
					wantSeq := a.InputSeq()
					open.Set(false)
					if target.Valid() {
						ctx.Post(func() {
							if a.InputSeq() == wantSeq && target.Valid() {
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
				uikit.AfterNextFrame(func() {
					if !open.Peek() || queue.Peek() || panel.FocusWithin() {
						return
					}
					if a.TabSeq() > wantTabSeq && sliderEl.Valid() {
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

// With the sidebar closed, anchor the mini player to the window's top strip
// (sibling of sidebarToggle, outside growSurface) centered in the window so
// entering or leaving Album pages never jumps it sideways, and only yielding
// smoothly when narrow windows would otherwise collide with Back or actions.
func (a View) PlayerTitleSlot(sidebar func() bool, tc *uikit.TitleClearance) {
	p := a.Player()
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
		left := uikit.ToggleRight(tb) + titlePlayerGap
		rightPad := float32(18)
		if tb.Right > 0 {
			rightPad = tb.Right + uikit.CaptionGap
		}
		right := max(left, winW-rightPad)
		if tc != nil && a.TitleAlbumChromeVisible() {
			if lw := tc.LeftW.Get(); lw > 0 {
				left += lw + titlePlayerGap
			}
			if rw := tc.RightW.Get(); rw > 0 {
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
			if !p.Active() || sidebar() || a.IsPhone() {
				return false
			}
			// Below this width the title slot cannot keep identity and transport
			// controls legible. Let the title bar remain entirely uncluttered.
			return winSize.Get().Width-(uikit.ToggleRight(bar.Get())+titlePlayerGap)-bar.Get().Right-uikit.CaptionGap >= 120
		}, func() {
			init := ui.Untrack(target.Get)
			animX := ui.NewAnimated(init.x, ui.Animation{})
			animW := ui.NewAnimated(init.w, ui.Animation{})
			ui.Watch(target.Get, func(next, prev slotTarget) {
				if next.winW <= 0 {
					return
				}
				if prev.winW <= 0 || prev.winW != next.winW || !a.PageMotion() || a.NoMotion() || c.Preferences().ReduceMotion {
					animX.Jump(next.x)
					animW.Jump(next.w)
					return
				}
				if next.x == prev.x && next.w == prev.w {
					return
				}
				anim := a.Slowed(ui.Animation{Duration: uikit.RevealOutDuration, Ease: uikit.RevealEase})
				animX.Animate(next.x, anim)
				animW.Animate(next.w, anim)
			})
			p.bindSpaceKey(ui.Row().Key("player-title")).Style(
				s.Position(s.Absolute),
				s.Top(func() s.Length { return s.Px((max(52, bar.Get().Height) - titlePlayerHeight) / 2) }),
				s.Left(func() s.Length { return s.Px(uikit.SnapAnimatedHeight(c, animX.Get(), target.Get().x)) }),
				s.Width(func() s.Length { return s.Px(uikit.SnapAnimatedHeight(c, animW.Get(), target.Get().w)) }),
				s.Height(titlePlayerHeight),
				s.Overflow(s.Clip),
				s.Gap(8), s.Align(s.Center),
				a.PlayerTitleFade(),
			).Children(func() {
				a.playerIdentity(32, false)
				p.Transport(false, 2)
			})
		})
	})
}

func (a View) playerIdentity(size float32, hideCoverForVideo bool) {
	p := a.Player()
	ui.ButtonBase().Key("player-expand").Label(locales.PlayerNow()).Description(func() string {
		return p.Current().Title + " · " + p.artistOrError()
	}).Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.Gap(10), s.Align(s.Center), s.Justify(s.Start), s.Cursor(s.CursorPointer),
		s.Radius(uitheme.RadiusControl), s.Hover(s.Opacity(.8))).OnClick(func() { p.Expanded.Set(true) }).Children(func() {
		ui.Show(func() bool { return !hideCoverForVideo || !p.Current().IsVideo }, func() {
			a.miniCover(size)
		})
		ui.Column().Style(s.Grow(1), s.Basis(0), s.MinWidth(0)).Children(func() {
			ui.Text(func() string { return p.Current().Title }).Style(s.Height(miniTitleHeight), s.FontSize(13), s.FontWeight(600), s.LineHeight(1.5), s.SingleLine(true), s.Ellipsis("…"))
			ui.Text(p.artistOrError).Style(s.Height(18), s.FontSize(11.5), s.LineHeight(1.5), s.SingleLine(true), s.Ellipsis("…"), s.TextColor(uitheme.AdaptiveInk.Muted),
				s.When(p.slow, s.TextColor(uitheme.AdaptiveInk.Warn)),
				s.When(p.failed, s.TextColor(uitheme.AdaptiveInk.Bad)))
		})
	})
}

func (p *Playback) failed() bool { return p.Status.Get().Failure != "" }

func (p *Playback) artistOrError() string {
	switch p.Status.Get().Failure {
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

// MobilePlayerBar floats a compact, thumb-friendly Liquid Glass mini player
// capsule above the phone floating tab bar. It mounts only in LayoutPhone while
// playback is active and shares the same player-origin cover slot so tapping
// expands seamlessly into the fullscreen player.
func (a View) MobilePlayerBar() {
	p := a.Player()
	if p == nil {
		return
	}
	ui.Show(a.MobilePlayerVisible, func() {
		ui.Row().Key("mobile-player-bar-lane").Style(
			s.Position(s.Absolute),
			s.Left(0), s.Right(0),
			s.Dynamic(func() s.Attr {
				sb := a.UnappliedSafeArea().Bottom
				return s.Of(
					s.Bottom(uikit.MobileTabBarBottom+uikit.MobileTabBarHeight+sb+uikit.MobilePlayerBarGap),
					s.Padding(0, 16),
				)
			}),
			s.Justify(s.Center),
		).PassThrough(true).Children(func() {
			ui.Box().Style(
				s.Width(s.Fill),
				s.MaxWidth(uikit.MobileTabBarMaxWidth),
				s.Height(uikit.MobilePlayerBarHeight),
			).Children(func() {
				widgets.ShowSoftShadowStatic(widgets.SoftShadow{
					OffsetY: 18,
					Blur:    40,
					Spread:  -14,
					Radius:  uikit.MobilePlayerBarHeight / 2,
					Color:   s.RGBA(0, 0, 0, 0.4),
					Ground:  s.Transparent,
				})
				bar := p.bindSpaceKey(ui.Box().Key("mobile-player-bar")).Style(
					s.Width(s.Fill),
					s.Height(s.Fill),
					s.Radius(uitheme.RadiusFull),
					s.Overflow(s.Clip),
					s.BorderWidth(1), s.BorderColor(uitheme.AdaptiveInk.Line),
				).Material(glass.Glass{})
				bar.Children(func() {
					ui.Row().Style(
						s.Width(s.Fill), s.Height(s.Fill),
						s.Padding(0, 8, 0, 12), s.Gap(6), s.Align(s.Center),
					).Children(func() {
						a.playerIdentity(34, false)
						ui.Row().Style(s.Align(s.Center), s.Gap(2), s.NoShrink(true)).Children(func() {
							toggle := transportKey("mobile-toggle", 40, p.Toggle).Label(func() string {
								if p.Playing() {
									return locales.PlayerPause()
								}
								return locales.PlayerPlay()
							}).Style(s.TextColor(uitheme.AdaptiveInk.Fg))
							toggle.Children(func() {
								ui.Icon(func() *ui.SVG {
									if p.Playing() {
										return uitheme.IcPlayerPause
									}
									return uitheme.IcPlayerPlay
								}).Style(s.FontSize(18))
							})
							next := transportKey("mobile-next", 40, func() { p.Send("next", 0) }).Label(locales.PlayerNext()).Style(s.TextColor(uitheme.AdaptiveInk.Muted))
							next.Children(func() {
								ui.Icon(uitheme.IcSkipRight).Style(s.FontSize(17))
							})
						})
					})
					// Subtle hairline progress indicator inset cleanly along the bottom arc
					// without shifting the vertically centered cover and transport row.
					ui.Box().PassThrough(true).Style(s.Position(s.Absolute), s.Left(26), s.Right(26), s.Bottom(2), s.Height(2), s.Radius(1), s.Overflow(s.Clip), s.Background(uitheme.AdaptiveInk.Track)).Children(func() {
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
							s.Background(uitheme.AdaptiveInk.Accent),
						)
					})
				})
			})
		})
	})
}
