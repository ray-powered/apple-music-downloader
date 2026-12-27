package ui

import (
	"math"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/store"
	"amdl/apps/desktop/internal/ui/uikit"
	"amdl/apps/desktop/internal/widgets"
	"amdl/apps/desktop/locales"
)

// Home's layout, in DIPs.
const (
	// fieldHeight is the field on one line; its text, wrapped, grows it up
	// to fieldMaxLines, past which it scrolls, unless its bottom edge was
	// dragged (App.fieldDrawn), down to fieldHeight or up to half the
	// window.
	fieldHeight   = 64
	fieldMaxLines = 8
	fieldMaxWidth = 720
	// mobileFieldHeight / mobileFieldPad / mobileFieldTextY / mobileLinksMaxH
	// give narrow phone screens a sleeker 50 DIP single-line search bar whose
	// 36×36 circular icon well sits equidistant (6 DIP) from top, left, and
	// bottom inner borders (outer pill R=25, border 1 -> inner R=24, well R=18).
	mobileFieldHeight = 50
	mobileFieldPad    = 6
	mobileFieldRadius = mobileFieldHeight / 2
	mobileFieldTextY  = 7
	mobileLinksMaxH   = 136
	// homeMaxWidth bounds the results; the field is narrower.
	homeMaxWidth = 960
	// homeTop is the room between the title bar and the docked field.
	homeTop = 8
	// heroGlide is how long the field takes to glide between the page's
	// optical center and the top.
	heroGlide = 220 * time.Millisecond
)

// submitLabel names the field's submit keys as the platform writes them.
var submitLabel = uikit.SubmitShortcutLabel(uikit.MacKeys())

type homeBodyKind int

const (
	homeBodyNone homeBodyKind = iota
	homeBodySearch
	homeBodyLinks
	homeBodyTooLong
)

// home is the window's first page: one field to paste links into or type
// words in, and below it the links' cards or the catalog's answer, with the
// bar that starts the links floating over them, laid out in page, the width
// the sidebar leaves. Empty, the field waits at the page's optical center;
// the first character docks it at the top.
func (a *App) home(page func() float32) {
	a.ensureSignals()
	c := ui.Current()
	s := a.Store
	winSize := c.Size()
	titleBar := c.TitleBar()

	// A download's sheet reads the server's codec priority (download).
	s.WatchConfig()
	type homeCfgKey struct {
		connected bool
		invSeq    uint64
	}
	ui.Watch(func() homeCfgKey {
		_ = a.sig.revConn.Get()
		_ = a.sig.revConfig.Get()
		return homeCfgKey{
			connected: s.Client() != nil,
			invSeq:    s.Config.InvSeq(),
		}
	}, func(next, _ homeCfgKey) {
		if next.connected && (s.Config.Values == nil || s.Config.Stale()) {
			s.WatchConfig()
		}
	})

	// Keep the retained field signal aligned with any programmatic Omni.Text writes.
	ui.Watch(func() string {
		_ = a.sig.revOmni.Get()
		return s.Omni.Text
	}, func(txt, _ string) {
		a.fieldTxt = txt
		if a.sig.fieldTxt.Peek() != txt {
			a.sig.fieldTxt.Set(txt)
		}
	})

	// Follow the search term reactively so typing, drops, and store updates
	// start catalog searches without remounting home.
	firstTerm := true
	ui.Watch(func() string {
		_ = a.sig.revOmni.Get()
		term, _ := a.searchText()
		return term
	}, func(term, _ string) {
		beforeStatus, beforeTerm, beforeRes := s.Search.Status, s.Search.Term, s.Search.Result
		s.WantSearch(term)
		if !firstTerm && s.Search.Term != beforeTerm {
			a.cancelPendingRouteJob()
			a.savedHomeView = nil
			a.clearNavStack()
			a.searchSel = ""
			a.searchKeyed = false
			a.searchReveal = false
			if st := a.scrolls["home-body"]; st != nil {
				st.ScrollTo(0, 0)
			}
		}
		if !firstTerm && (s.Search.Status != beforeStatus || s.Search.Term != beforeTerm || s.Search.Result != beforeRes) {
			a.Sync()
		}
		firstTerm = false
	})

	isDocked := func() bool {
		_ = a.sig.revOmni.Get()
		_ = a.sig.revArtist.Get()
		return strings.TrimSpace(a.liveFieldText()) != "" || s.Search.Artist.ID != ""
	}
	ui.Watch(isDocked, func(docked, _ bool) {
		if docked != a.docked {
			a.docked, a.dockedAt = docked, c.Now()
		}
		if !docked {
			a.artistFly.reset()
		}
	})

	root := ui.Box().Style(style.Grow(1), style.MinHeight(0))

	// Compute the page width synchronously from the window size and live
	// sidebar width instead of root.Size() (which updates one frame later via
	// afterFrame) so resizing the window never lags a frame behind MyGo's
	// resize pass.
	pageWidth := func() float32 {
		if page != nil {
			if w := page(); w > 0 {
				return w
			}
		}
		return winSize.Get().Width
	}
	contentWidth := func() float32 {
		_ = a.sig.revOmni.Get()
		_ = a.sig.revArtist.Get()
		pw := pageWidth()
		padX := a.contentPadX()
		return max(0, min(pw-2*padX, homeMaxWidth))
	}
	fieldWidth := func() float32 {
		return min(contentWidth(), fieldMaxWidth)
	}
	bottomPad := func() float32 {
		_ = a.sig.revOmni.Get()
		_ = a.sig.revArtist.Get()
		inset := a.pageBottomInset()
		if a.dockShown() {
			if a.isPhone() {
				return mobileDockBottom + inset + mobileDockHeight + 16
			}
			return dockBottom + inset + dockHeight + 24
		}
		if a.isPhone() {
			return inset + 16
		}
		return inset + 32
	}

	// Keep searchWidth synced for 2D keyboard grid navigation.
	a.searchWidth = ui.Untrack(contentWidth)
	ui.Effect(func() {
		a.searchWidth = contentWidth()
	})

	centerLift := func() float32 {
		h := winSize.Get().Height
		title := max(52, titleBar.Get().Height)
		fh := float32(fieldHeight)
		ratio := float32(0.42)
		if a.isPhone() {
			fh = mobileFieldHeight
			ratio = 0.28
		}
		return max(0, ratio*h-title-fh/2-homeTop)
	}
	initLift := float32(1)
	if ui.Untrack(isDocked) {
		initLift = 0
	}
	liftProg := ui.NewAnimated(initLift, ui.Animation{Duration: heroGlide, Ease: ui.EaseOut})
	ui.Watch(isDocked, func(docked, _ bool) {
		target := float32(1)
		if docked {
			target = 0
		}
		if a.PageMotion && !c.Preferences().ReduceMotion {
			a.beginMotionCapture("Search dock", heroGlide+40*time.Millisecond)
			liftProg.Animate(target, a.tune.slowed(ui.Animation{Duration: heroGlide, Ease: ui.EaseOut}))
			return
		}
		liftProg.Jump(target)
	})

	bodyKind := func() homeBodyKind {
		_ = a.sig.revOmni.Get()
		_ = a.sig.revArtist.Get()
		inArtist := s.Search.Artist.ID != ""
		if strings.TrimSpace(a.liveFieldText()) == "" && !inArtist {
			return homeBodyNone
		}
		_, long := a.searchText()
		switch {
		case inArtist:
			return homeBodySearch
		case len(s.Omni.Links) > 0:
			return homeBodyLinks
		case long:
			return homeBodyTooLong
		default:
			return homeBodySearch
		}
	}

	root.Children(func() {
		ui.Column().Key("home").Style(
			style.Position(style.Absolute), style.Top(0), style.Left(0), style.Right(0), style.Bottom(0),
			style.Align(style.Center),
		).Children(func() {
			ui.Box().Key("lift").Style(
				style.Width(1),
				style.Height(func() style.Length {
					p := liftProg.Get()
					if p == 0 {
						return style.Px(0)
					}
					return style.Px(centerLift() * p)
				}),
			)
			ui.Column().Style(
				style.Width(func() style.Length { return style.Px(fieldWidth()) }),
				// Keep the field shadow behind the scrolling content unless
				// the suggestions need to receive input above it.
				style.ZIndex(func() int {
					if a.suggestionsShown() {
						return 1
					}
					return 0
				}),
				style.Padding(homeTop, 0, 0, 0),
				style.Align(style.Center),
			).Children(func() {
				a.homeField(fieldWidth)
			})
			ui.DynamicOn(bodyKind, func(kind homeBodyKind) {
				switch kind {
				case homeBodyNone:
					return
				case homeBodyLinks:
					a.artistFly.reset()
					a.scrollArea("home-body", 0, func() {
						ui.Column().Style(
							style.Width(style.Fill), style.Align(style.Center),
							style.Padding(func() style.Edges {
								top := float32(32)
								if a.isPhone() {
									top = 16
								}
								return style.Pad(top, 0, bottomPad(), 0)
							}),
						).Children(func() {
							a.linkCards(fieldWidth)
						})
					}).Style(style.Grow(1), style.Width(style.Fill))
				case homeBodyTooLong:
					a.artistFly.reset()
					a.scrollArea("home-body", 0, func() {
						ui.Column().Style(
							style.Width(style.Fill), style.Align(style.Center),
							style.Padding(func() style.Edges {
								top := float32(32)
								if a.isPhone() {
									top = 16
								}
								return style.Pad(top, 0, bottomPad(), 0)
							}),
						).Children(func() {
							searchMessage(icSearch, locales.HomeTooLongTitle(), locales.HomeTooLongBody(store.SearchMaxTerm))
						})
					}).Style(style.Grow(1), style.Width(style.Fill))
				case homeBodySearch:
					a.searchStage(contentWidth, bottomPad)
				}
			})
		})
		ui.Show(func() bool {
			_ = a.sig.revOmni.Get()
			_ = a.sig.revArtist.Get()
			return a.dockShown()
		}, func() {
			a.dock(func() float32 { return min(contentWidth(), 600) })
		})
	})
}

// dockFade is the glide that docks the field, as a fade.
var dockFade = ui.Animation{Duration: heroGlide, Ease: ui.EaseOut}

// dockMotion is the Transition of what the first search shows below the
// field: it comes in as the field rises, on the same curve, so the two are
// one motion.
func (a *App) dockMotion() style.Attr {
	c := ui.Current()
	if !a.PageMotion || c.Now().Sub(a.dockedAt) >= a.tune.scaleDuration(heroGlide) {
		return style.Attr{}
	}
	// Only its opacity: it moves with the field, at once.
	return style.Of(
		style.Enter(style.Opacity(0)),
		ui.Animate(&ui.Transition{Animation: a.tune.slowed(dockFade), Opacity: true}),
	)
}

// homeField is the one field: paste links to download, or type words to
// search Apple Music. Return acts on the chosen result, Cmd+Return starts
// the links, and Down moves keyboard focus into the results grid while
// Left/Right edit text normally. It grows with its text, and its bottom
// edge drags it taller or shorter.
func (a *App) homeField(width func() float32) {
	c := ui.Current()
	s := a.Store
	o := &s.Omni
	winSize := c.Size()

	baseFieldH := func() float32 {
		if a.isPhone() {
			return mobileFieldHeight
		}
		return fieldHeight
	}
	fieldPad := func() float32 {
		if a.isPhone() {
			return mobileFieldPad
		}
		return padField
	}
	isMultiLinks := func() bool {
		_ = a.sig.revOmni.Get()
		return a.isPhone() && len(o.Links) > 0 && strings.Contains(a.sig.fieldTxt.Get(), "\n")
	}
	fieldTextY := func() float32 {
		if isMultiLinks() {
			return 10
		}
		if a.isPhone() {
			return mobileFieldTextY
		}
		return 9
	}
	tallest := func() float32 {
		if isMultiLinks() {
			return mobileLinksMaxH
		}
		return max(winSize.Get().Height/2, baseFieldH())
	}
	over := func() bool {
		return a.sig.linkOver.Get()
	}
	hasText := func() bool {
		return a.sig.fieldTxt.Get() != "" || (a.sig.fieldComposing != nil && a.sig.fieldComposing.Get() != "")
	}

	drawnSig := ui.NewSignal(a.fieldDrawn)
	dragging := ui.NewSignal(false)

	// Clearing the field forgets any manually dragged height.
	ui.Watch(func() bool {
		return strings.TrimSpace(a.sig.fieldTxt.Get()) == "" && (a.sig.fieldComposing == nil || a.sig.fieldComposing.Get() == "")
	}, func(empty, _ bool) {
		if empty {
			a.fieldDrawn = 0
			drawnSig.Set(0)
			dragging.Set(false)
		}
	})

	effectiveDrawn := func() float32 {
		d := drawnSig.Get()
		if d <= 0 {
			return 0
		}
		return min(max(d, baseFieldH()), tallest())
	}

	shade, deep := adaptiveInk.HomeShadowRest, adaptiveInk.HomeShadowLift
	isExpandedDesktop := func() bool {
		if a.isPhone() {
			return false
		}
		return effectiveDrawn() > fieldHeight+1 || strings.Contains(a.sig.fieldTxt.Get(), "\n")
	}
	boxRadius := func() float32 {
		if a.isPhone() {
			// Drop back from full-pill 25 DIP corners to card radius when
			// multi-line URLs expand the box so bottom lines never clip into
			// the large rounded corners.
			if isMultiLinks() {
				return radiusCard
			}
			return mobileFieldRadius
		}
		if isExpandedDesktop() {
			return radiusCard
		}
		return fieldHeight / 2
	}
	shadowOffY := ui.NewAnimated(14, ui.Snappy)
	shadowBlur := ui.NewAnimated(36, ui.Snappy)
	shadowSpread := ui.NewAnimated(-12, ui.Snappy)
	shadowColor := ui.NewAnimatedColor(shade, ui.Snappy)
	ui.Watch(over, func(on, _ bool) {
		if on {
			shadowOffY.Set(22)
			shadowBlur.Set(48)
			shadowSpread.Set(-10)
			shadowColor.Set(deep)
		} else {
			shadowOffY.Set(14)
			shadowBlur.Set(36)
			shadowSpread.Set(-12)
			shadowColor.Set(shade)
		}
	})

	// Links dragged over the window land here: the field rises to them.
	lift := ui.Box().Style(
		style.Width(func() style.Length { return style.Px(width()) }),
		style.Radius(boxRadius),
		style.Pose(func() style.Transform {
			if over() {
				return style.Transform{Y: -3, Scale: 1.01}
			}
			return style.Transform{}
		}),
		ui.Animate(&ui.Transition{Animation: ui.Snappy, Pose: true}),
	).Group()

	initH := ui.Untrack(baseFieldH)
	if d := ui.Untrack(effectiveDrawn); d > 0 {
		initH = d
	}
	heightAnim := ui.NewAnimated(initH, ui.Animation{Duration: heroGlide, Ease: ui.EaseOut})

	lift.Children(func() {
		// Float32 dithered drop shadow behind the search box: 0-FBO against
		// solid Ground when unlit, or backdropAt over wallpapers, radial glow
		// (including outgoing Queue/Album backdrops easing out), or flights.
		widgets.ShowSoftShadow(func() widgets.SoftShadow {
			_ = a.sig.revThemes.Get()
			_ = a.sig.revThemeDraft.Get()
			_ = a.sig.revOmni.Get()
			_ = a.sig.revSearch.Get()
			_ = a.sig.revArtist.Get()
			_ = a.sig.fly.Get()
			ground := adaptiveInk.Ground
			backdropLit := a.backdropLit != nil && a.backdropLit.Get()
			if a.hasWallpaper(c) || a.homePalette().OK || backdropLit || a.fly.moving {
				ground = style.Transparent
			}
			return widgets.SoftShadow{
				OffsetY: shadowOffY.Get(),
				Blur:    shadowBlur.Get(),
				Spread:  shadowSpread.Get(),
				Radius:  boxRadius(),
				Color:   shadowColor.Get(),
				Ground:  ground,
				Pad:     112,
			}
		})
		box := ui.Row().Key("box").Style(
			style.Width(style.Fill),
			style.Height(func() style.Length { return style.Px(heightAnim.Get()) }),
			style.Dynamic(func() style.Attr {
				p := fieldPad()
				gap := float32(12)
				if a.isPhone() {
					gap = 10
				}
				return style.Of(style.Padding(p), style.Gap(gap))
			}),
			style.Radius(boxRadius),
			style.Background(adaptiveInk.Raise),
			style.Overflow(style.Clip),
			style.BorderWidth(func() float32 {
				if over() {
					return 1.5
				}
				return 1
			}),
			style.BorderColor(func() style.Color {
				if over() {
					return adaptiveInk.Accent
				}
				return adaptiveInk.Line2
			}),
			style.BorderStyle(func() style.LineStyle {
				if over() {
					return style.Dashed
				}
				return style.Solid
			}),
			style.Align(func() style.Alignment {
				if !hasText() {
					return style.Center
				}
				return style.Start
			}),
		)
		// A click in the field's room around its text puts the caret in.
		a.glassSurface(box)
		box.OnClick(func() {
			a.searchKeyed = false
			a.syncSearchSel()
			if a.field != nil && a.field.Valid() {
				a.field.Focus()
			}
		})

		var in *ui.TextAreaElement
		box.Children(func() {
			hasLinksOrOver := func() bool {
				_ = a.sig.revOmni.Get()
				return len(o.Links) > 0 || over()
			}
			ui.Box().Key("field-icon-well").Style(
				style.Dynamic(func() style.Attr {
					if a.isPhone() {
						// Account for the 1 DIP border on top and bottom so the
						// well has exact equal 6 DIP clearance on top, left,
						// and bottom with concentric pill/circle curvature.
						well := mobileFieldHeight - 2*mobileFieldPad - 2
						return style.Of(style.Width(well), style.Height(well), style.Radius(well/2))
					}
					// Deduct the 1 DIP border on both sides so the well keeps
					// exact equal 8 DIP padding (9 DIP outer inset) on top,
					// left, and bottom, concentric with the outer capsule or
					// expanded card radius (U-02).
					well := fieldHeight - 2*padField - 2
					rad := well / 2
					if isExpandedDesktop() {
						rad = radiusCard - padField - 1
					}
					return style.Of(style.Width(well), style.Height(well), style.Radius(rad))
				}),
				style.NoShrink(true),
				style.Background(adaptiveInk.Raise2),
				style.Align(style.Center), style.Justify(style.Center),
			).Children(func() {
				ui.Icon(func() *ui.SVG {
					if hasLinksOrOver() {
						return icLink
					}
					return icSearch
				}).Style(
					style.Dynamic(func() style.Attr {
						if a.isPhone() {
							return style.FontSize(18)
						}
						return style.FontSize(20)
					}),
					style.TextColor(func() style.Color {
						if hasLinksOrOver() {
							return adaptiveInk.Accent
						}
						return adaptiveInk.Muted
					}),
				)
			})

			// The room above and below the text is margin: padding would
			// scroll with it, and a scrolled field show a cut line against
			// its border.
			in = ui.TextAreaBase(a.sig.fieldTxt).
				Placeholder(func() string {
					if over() {
						return locales.HomeDropToDownload()
					}
					return locales.HomePlaceholder()
				}).
				Lines(1, fieldMaxLines).
				OnTextKey(a.fieldKey).
				OnChange(func() {
					if a.sig.suppressHoverTip != nil && !a.sig.suppressHoverTip.Peek() {
						a.sig.suppressHoverTip.Set(true)
					}
					if a.sig.fieldComposing != nil {
						if comp := in.ComposingText(); a.sig.fieldComposing.Peek() != comp {
							a.sig.fieldComposing.Set(comp)
						}
					}
					a.cancelPendingRouteJob()
					txt := a.sig.fieldTxt.Peek()
					prevLinks := len(s.Omni.Links)
					prevTxt := s.Omni.Text
					a.fieldTxt = txt
					s.SetOmniText(txt)
					if len(s.Omni.Links) > 0 && (prevLinks == 0 || txt != prevTxt) {
						if st := a.scrolls["home-body"]; st != nil {
							st.ScrollTo(0, 0)
						}
					}
					if s.Search.Artist.ID != "" {
						s.OpenArtist("")
						a.artistFly.reset()
					}
					a.searchSel = ""
					a.searchKeyed = false
					term, _ := a.searchText()
					s.WantSearch(term)
					a.Sync()
				})
			in.OnFocus(func(on bool) {
				if on && a.sig.suppressHoverTip != nil && !a.sig.suppressHoverTip.Peek() {
					a.sig.suppressHoverTip.Set(true)
				}
			})
			a.field = in
			ui.Watch(in.ComposingText, func(comp, _ string) {
				if a.sig.fieldComposing != nil && a.sig.fieldComposing.Peek() != comp {
					a.sig.fieldComposing.Set(comp)
				}
			})
			ui.OnCleanup(func() {
				if a.sig.fieldComposing != nil && a.sig.fieldComposing.Peek() != "" {
					a.sig.fieldComposing.Set("")
				}
			})
			in.Key("field").
				Label(locales.HomePlaceholder()).
				FocusRing(false).
				Style(
					style.Grow(1), style.Shrink(1), style.MinWidth(0),
					style.FontWeight(500),
					style.Dynamic(func() style.Attr {
						ty := fieldTextY()
						fs := float32(22)
						lh := float32(1.27)
						if a.isPhone() {
							if isMultiLinks() {
								fs = 13.5
								lh = 1.32
							} else {
								fs = 16
							}
						}
						attrs := []style.Attr{
							style.Margin(ty, 0, ty, 0),
							style.FontSize(fs),
							style.LineHeight(lh),
						}
						_ = a.sig.revArtist.Get()
						if s.Search.Artist.ID != "" && len(o.Links) > 0 {
							attrs = append(attrs, style.MaxHeight(baseFieldH()-2*fieldPad()-2*ty))
						} else if d := effectiveDrawn(); d > 0 {
							attrs = append(attrs, style.Height(d-2*fieldPad()-2*ty))
						} else if isMultiLinks() {
							attrs = append(attrs, style.MaxHeight(mobileLinksMaxH-2*fieldPad()-2*ty))
						}
						return style.Of(attrs...)
					}),
				)

			ui.Effect(func() {
				_ = a.sig.focusFieldReq.Get()
				if a.sig.screen.Get() != ScreenHome {
					return
				}
				if a.focusField && a.field != nil && a.field.Valid() {
					f := a.field
					f.Focus()
					if f.Focused() {
						a.focusField = false
						return
					}
					ui.AfterFrame(func() {
						if a.focusField && a.Screen == ScreenHome && f.Valid() {
							a.focusField = false
							f.Focus()
						}
					})
				}
			})

			ui.Show(hasText, func() {
				// Mirror-concentric with the leading icon well on every tier
				// (exact 0px clearance asymmetry across top/right/bottom).
				ui.ButtonBase().Key("clear").Style(
					style.NoShrink(true),
					style.Dynamic(func() style.Attr {
						if a.isPhone() {
							well := mobileFieldHeight - 2*mobileFieldPad - 2
							return style.Of(style.Width(well), style.Height(well), style.Radius(well/2), style.Margin(0))
						}
						well := fieldHeight - 2*padField - 2
						rad := well / 2
						if isExpandedDesktop() {
							rad = radiusCard - padField - 1
						}
						return style.Of(style.Width(well), style.Height(well), style.Radius(rad), style.Margin(0))
					}),
					style.Align(style.Center), style.Justify(style.Center),
					style.Background(adaptiveInk.Raise2), style.Hover(style.Background(adaptiveInk.Track)),
					style.Cursor(style.CursorPointer),
				).Label(locales.HomeClearField()).OnClick(func() {
					a.clearField()
				}).Children(func() {
					ui.Icon(icCross).Style(style.FontSize(16), style.TextColor(adaptiveInk.Muted))
				})
			}, func() {
				ui.Show(func() bool { return !a.isTouch() }, func() {
					// Match the vertical inset, including the field's padding and border.
					const hintHeight = 24
					const rightMargin = (fieldHeight-hintHeight)/2 - padField - 1
					ui.Row().Style(
						style.Height(hintHeight), style.Align(style.Center), style.PaddingX(9), style.MarginRight(rightMargin),
						style.Radius(hintHeight/2), style.BorderWidth(1), style.BorderColor(adaptiveInk.Line2),
					).Children(func() {
						fieldShortcutHint(shortcutLabel).Style(style.TextColor(adaptiveInk.Muted))
					})
				})
			})
		})

		// With the glide that docks it, so that what is below a field
		// docking and growing at once moves one way.
		inSize := in.Size()
		ui.Watch(func() float32 {
			bh := baseFieldH()
			if d := effectiveDrawn(); d > 0 {
				return d
			}
			if !hasText() {
				return bh
			}
			fits := inSize.Get().Height
			return min(max(fits+2*fieldPad()+2*fieldTextY(), bh), tallest())
		}, func(target, _ float32) {
			if dragging.Peek() || !a.PageMotion {
				heightAnim.Jump(target)
				return
			}
			heightAnim.Animate(target, a.tune.slowed(ui.Animation{Duration: heroGlide, Ease: ui.EaseOut}))
		})

		a.fieldSuggestions(in, heightAnim.Get)
		focusRingWhenFn(lift, boxRadius, func() bool {
			return in.Focused()
		})

		// The bottom edge, over the field as absolute children are, drags
		// it from where it shows; a double click fits it to its text again,
		// as a column's edge in a Finder list fits its column. Hidden on touch.
		ui.Show(func() bool { return hasText() && !a.isTouch() }, func() {
			var dragLastY float32
			edge := ui.Box().Key("edge").Style(
				style.Position(style.Absolute), style.Left(0), style.Right(0), style.Bottom(-4),
				style.Height(10), style.Cursor(style.CursorResizeNS),
			).Label(locales.HomeFieldHeight())
			edge.OnPointer(func(ev ui.PointerEvent) {
				if ev.Button != 0 && (ev.Kind == ui.PointerPress || ev.Kind == ui.PointerMove) {
					return
				}
				switch ev.Kind {
				case ui.PointerPress:
					if ev.Clicks == 2 {
						a.fieldDrawn = 0
						drawnSig.Set(0)
						dragging.Set(false)
						return
					}
					dragLastY = ev.Window.Y
					dragging.Set(true)
				case ui.PointerMove:
					if !dragging.Peek() {
						return
					}
					dy := ev.Window.Y - dragLastY
					dragLastY = ev.Window.Y
					if dy != 0 {
						cur := a.fieldDrawn
						if cur == 0 {
							cur = lift.Bounds().H
						}
						next := min(max(cur+dy, ui.Untrack(baseFieldH)), ui.Untrack(tallest))
						a.fieldDrawn = next
						drawnSig.Set(next)
						heightAnim.Jump(next)
					}
				case ui.PointerRelease, ui.PointerCancel:
					dragging.Set(false)
				}
			})

			// A grip shows where the edge drags while the pointer is over lift or dragging.
			ui.Row().Key("grip").Style(
				style.Position(style.Absolute), style.Left(0), style.Right(0), style.Bottom(4),
				style.Justify(style.Center),
				style.Opacity(0),
				style.GroupHover(style.Opacity(1)),
				style.When(dragging, style.Opacity(1)),
				ui.Animate(&ui.Transition{Animation: ui.Snappy, Opacity: true}),
			).PassThrough(true).Children(func() {
				ui.Box().Style(style.Width(28), style.Height(4), style.Radius(radiusFull), style.Background(adaptiveInk.Line2))
			})
		})
	})
}

func fieldShortcutHint(label string) ui.Element {
	const size = 11
	key, mac := strings.CutPrefix(label, "⌘")
	if !mac {
		return uikit.Mono(label, size)
	}
	// In the bundled JetBrains Mono, ⌘ spans 71..670 and L spans
	// 0..730 in a 1000-unit em. Match both ink edges on one baseline.
	const commandSize = size * 730.0 / (670 - 71)
	return ui.RichText(func() {
		ui.Text("⌘").Style(style.FontSize(commandSize), style.BaselineShift(-commandSize*71/1000))
		ui.Text(key)
	}).Style(uikit.MonoStyle(size), style.TextBoxTrim(style.TrimBoth), style.TextBoxEdge(style.EdgeCap, style.EdgeAlphabetic))
}

// focusRingWhen paints MyGo's focus ring around el whenever show reports true.
func focusRingWhen(el ui.Element, radius float32, show func() bool) {
	focusRingWhenFn(el, func() float32 { return radius }, show)
}

func focusRingWhenFn(el ui.Element, radius func() float32, show func() bool) {
	on := false
	curRadius := ui.Untrack(radius)
	ui.Effect(func() {
		next := show()
		nextR := radius()
		if next != on || nextR != curRadius {
			on = next
			curRadius = nextR
			el.Repaint()
		}
	})
	el.DrawOver(func(p *ui.Painter, r ui.Rect) {
		if on {
			p.FocusRing(r, curRadius)
		}
	})
}

// fieldKey takes the keys the field hands to search results: Return and
// Down enter the results grid, Cmd+Return starts the links, while Left,
// Right and Up stay with the text editor.
func (a *App) fieldKey(key ui.TextKey) bool {
	if a.suggestionKey(key) {
		return true
	}
	s := a.Store
	term, long := a.searchText()
	browse := (term != "" && !long) || s.Search.Artist.ID != ""
	switch {
	case key.Key == ui.KeyEnter && key.Mods == ui.Cmd:
		if a.dockShown() {
			a.submitLinks()
		} else if browse {
			a.actOnHit()
		}
		return true
	case key.Key == ui.KeyEnter && key.Mods == 0 && a.dockShown() && !strings.Contains(s.Omni.Text, "\n"):
		a.submitLinks()
		return true
	case !browse || key.Mods != 0:
		return false
	case key.Key == ui.KeyEnter:
		a.actOnHit()
		return true
	case key.Key == ui.KeyDown:
		return a.downFromField()
	}
	return false
}

// clearField empties the field and keeps the keyboard in it on desktop.
func (a *App) clearField() {
	a.cancelPendingRouteJob()
	if a.field != nil && a.field.Valid() && a.field.Composing() {
		a.field.ReplaceText(0, math.MaxInt, "")
	}
	if a.sig.fieldComposing != nil && a.sig.fieldComposing.Peek() != "" {
		a.sig.fieldComposing.Set("")
	}
	a.Store.SetOmniText("")
	a.Store.OpenArtist("")
	a.Store.WantSearch("")
	a.artistFly.reset()
	a.searchSel = ""
	a.searchKeyed = false
	if a.autoFocusHome() {
		a.requestFieldFocus()
		return
	}
	a.focusField = false
	a.focusGrid = false
	a.focusTabs = false
	a.focusArtistBack = false
	a.tabsKeyed = false
	a.backKeyed = false
	a.Sync()
}

// homeKeys are home's window keys, for when the keyboard is out of the
// field: the arrows, Return and Escape over results, Cmd+Return to start
// the links, Escape to clear a search.
func (a *App) homeKeys() {
	a.ensureSignals()
	s := a.Store
	ui.Show(func() bool {
		_ = a.sig.revOmni.Get()
		_ = a.sig.revArtist.Get()
		_ = a.sig.fly.Get()
		return a.linksInteractive()
	}, func() {
		ui.Shortcut(ui.Cmd, ui.KeyEnter, func() {
			if ui.Current().ShortcutRepeated() {
				return
			}
			a.submitLinks()
		})
	})
	ui.Show(func() bool {
		_ = a.sig.revOmni.Get()
		_ = a.sig.revArtist.Get()
		term, long := a.searchText()
		return (term != "" && !long) || s.Search.Artist.ID != ""
	}, func() {
		a.searchKeys()
	})
}

// homePalette is the album color home is lit by: the open artist's, else the
// first pasted link's, else the first result's.
func (a *App) homePalette() Palette {
	s := a.Store
	if s.Search.Artist.ID != "" {
		if p := uikit.HitPalette(s.Search.Artist.Artist); p.OK {
			return p
		}
		for _, h := range s.Search.Artist.Albums.Items {
			if p := uikit.HitPalette(h); p.OK {
				return p
			}
		}
	}
	for _, l := range s.Omni.Links {
		if l.State == store.LinkReady {
			lk := l.Lookup
			if p := ParsePalette(lk.ArtworkBgColor, lk.ArtworkTextColor1, lk.ArtworkTextColor2, lk.ArtworkTextColor3, lk.ArtworkTextColor4); p.OK {
				return p
			}
		}
	}
	if len(s.Omni.Links) == 0 {
		for _, h := range s.Search.ShownHits() {
			if p := uikit.HitPalette(h); p.OK {
				return p
			}
		}
	}
	return Palette{}
}
