package ui

import (
	"cmp"
	"strconv"
	"strings"

	"github.com/SyngUp/amcore-hiro-go/ampapi"
	"github.com/egoist/mygo/plugins/glass"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/store"
	"amdl/apps/desktop/internal/ui/uikit"
	"amdl/apps/desktop/internal/widgets"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
	"amdl/internal/domain"
)

// The dock, the glass bar that starts the pasted links.
const (
	dockHeight = 64
	// dockBottom is the room under it.
	dockBottom = 20
	// dockPad is the room inside it around its pill button.
	dockPad = 8

	// Compact phone dock geometry leaving balanced room for covers, summary
	// text, and CTA inside winW - 32 (328..358 DIP).
	mobileDockHeight = 58
	mobileDockBottom = 12
	mobileDockPad    = 6
)

// metaTextStyle returns the text style used by metaText, for reactive ui.Text bindings.
func metaTextStyle(size float32) style.Attr {
	if isCJK() {
		return style.Of(style.FontSize(size), style.FontWeight(500), style.FontFeatures("tnum"), style.SingleLine(true))
	}
	return style.Of(style.Font(MonoFont), style.FontSize(size), style.FontWeight(500), style.FontFeatures("tnum"), style.SingleLine(true))
}

// linkCards preview the pasted links before they start: one row per link,
// as wide as the field above them, with its catalog cover and facts and
// whether it can start.
func (a *App) linkCards(width func() float32) {
	ui.Column().Style(
		style.Width(func() style.Length { return style.Px(width()) }),
		style.Gap(12),
	).Children(func() {
		ui.ForStore(a.omniLinksListStore(), func(l omniLinkSnap) string {
			return l.URL
		}, func(item *ui.Store[omniLinkSnap]) {
			a.linkCard(item, width)
		})
	})
}

type linkCoverKey struct {
	phone    bool
	ready    bool
	openable bool
	artist   bool
	video    bool
	duration int
}

type linkPillKey struct {
	kind     int
	openable bool
}

const (
	linkPillNotConnected = iota
	linkPillLookingUp
	linkPillUnsupported
	linkPillNotFound
	linkPillFailed
	linkPillRunning
	linkPillHeld
	linkPillNoShelves
	linkPillRefused
	linkPillReady
)

func (a *App) linkCard(item *ui.Store[omniLinkSnap], width func() float32) {
	url := item.Peek().URL
	findLive := func() *store.Link {
		for _, l := range a.Store.Omni.Links {
			if l.URL == url {
				return l
			}
		}
		return nil
	}
	coverKeyMemo := item.Select(func(l *omniLinkSnap) linkCoverKey {
		return linkCoverKey{
			ready:    l.State == store.LinkReady,
			openable: l.Openable,
			artist:   l.LookupType == "artist",
			video:    l.LookupType == "music-video" || l.State != store.LinkReady && strings.Contains(url, "/music-video/"),
			duration: l.DurationMS,
		}
	})
	coverArtMemo := item.Select(func(l *omniLinkSnap) struct {
		artURL, bg, t1, t2, t3, t4 string
	} {
		return struct {
			artURL, bg, t1, t2, t3, t4 string
		}{
			artURL: l.ArtworkURL,
			bg:     l.BgColor,
			t1:     l.TextColor1,
			t2:     l.TextColor2,
			t3:     l.TextColor3,
			t4:     l.TextColor4,
		}
	})
	textMemo := item.Select(func(l *omniLinkSnap) [2]string {
		t, m := linkTextSnap(*l)
		return [2]string{t, m}
	})
	heldVideo := item.Select(func(l *omniLinkSnap) string {
		if l.LookupType == "music-video" && l.Held && !l.Running {
			return l.LookupID
		}
		return ""
	})
	openLink := func() {
		if l := findLive(); l != nil {
			if open := a.linkOpenAction(l); open != nil {
				open()
			}
		}
	}
	explicitMemo := item.Select(func(l *omniLinkSnap) bool { return l.ContentRating == "explicit" })
	refusedMemo := item.Select(func(l *omniLinkSnap) string { return l.Refused })
	failedMemo := item.Select(func(l *omniLinkSnap) bool {
		return l.State == store.LinkFailed || (l.State == store.LinkReady && l.LookupType == "artist" && l.Err != "")
	})
	pillKeyMemo := item.Select(func(l *omniLinkSnap) linkPillKey {
		switch {
		case l.State == store.LinkPending && !l.HasClient:
			return linkPillKey{kind: linkPillNotConnected}
		case l.State == store.LinkPending:
			return linkPillKey{kind: linkPillLookingUp}
		case l.State == store.LinkUnsupported:
			return linkPillKey{kind: linkPillUnsupported}
		case l.State == store.LinkFailed && l.ErrCode == "catalog_not_found":
			return linkPillKey{kind: linkPillNotFound}
		case l.State == store.LinkFailed:
			return linkPillKey{kind: linkPillFailed}
		case l.State == store.LinkReady && l.LookupType == "artist" && l.Err != "" && l.ErrCode == "catalog_not_found":
			return linkPillKey{kind: linkPillNotFound}
		case l.State == store.LinkReady && l.LookupType == "artist" && l.Err != "":
			return linkPillKey{kind: linkPillFailed}
		case l.Running:
			return linkPillKey{kind: linkPillRunning, openable: l.LookupType == "music-video" && l.Openable}
		case l.Held:
			return linkPillKey{kind: linkPillHeld, openable: l.Openable}
		case l.ArtistNoShelves:
			return linkPillKey{kind: linkPillNoShelves}
		case l.Refused != "":
			return linkPillKey{kind: linkPillRefused}
		default:
			return linkPillKey{kind: linkPillReady}
		}
	})
	pillKey := func() linkPillKey {
		pk := pillKeyMemo.Get()
		if pk.kind == linkPillReady {
			snap := item.Get()
			if snap.State == store.LinkReady && snap.LookupType == "artist" && snap.ArtistShelfCount == 0 {
				_ = a.sig.revOmni.Get()
				if live := findLive(); live != nil {
					switch {
					case live.ArtistShelvesFailed() && live.ErrCode == "catalog_not_found":
						return linkPillKey{kind: linkPillNotFound}
					case live.ArtistShelvesFailed():
						return linkPillKey{kind: linkPillFailed}
					case !live.ArtistShelvesLoaded():
						if !snap.HasClient {
							return linkPillKey{kind: linkPillNotConnected}
						}
						return linkPillKey{kind: linkPillLookingUp}
					case live.ArtistInclude() == "":
						return linkPillKey{kind: linkPillNoShelves}
					}
				}
			}
		}
		return pk
	}
	shelvesMemo := item.Select(func(l *omniLinkSnap) struct {
		ready bool
		count int
		items [maxOmniArtistShelves]omniArtistShelfSnap
	} {
		return struct {
			ready bool
			count int
			items [maxOmniArtistShelves]omniArtistShelfSnap
		}{
			ready: l.State == store.LinkReady && l.LookupType == "artist" && l.ArtistShelfCount > 0,
			count: l.ArtistShelfCount,
			items: l.ArtistShelves,
		}
	})

	renderPill := func(inButton bool) {
		ui.DynamicOn(pillKey, func(pk linkPillKey) {
			switch pk.kind {
			case linkPillNotConnected:
				uikit.Pill(pillWait, nil, locales.LinkNotConnected())
			case linkPillLookingUp:
				uikit.Pill(pillWait, nil, locales.LinkLookingUp())
			case linkPillUnsupported:
				uikit.Pill(pillBad, icCross, locales.LinkNotSupported())
			case linkPillNotFound:
				uikit.Pill(pillBad, icCross, locales.LinkNotFound())
			case linkPillFailed:
				uikit.Pill(pillBad, icCross, locales.LinkLookupFailed())
			case linkPillRunning:
				if pk.openable && !inButton {
					ui.ButtonBase().Key("open-running").Style(style.Radius(radiusInner), style.Cursor(style.CursorPointer)).
						Label(locales.TileInQueueOpenLabel()).OnClick(openLink).Children(func() {
						uikit.Pill(pillRun, icClock, locales.LinkAlreadyRunning())
					})
				} else {
					uikit.Pill(pillWarn, icWarn, locales.LinkAlreadyRunning())
				}
			case linkPillHeld:
				if pk.openable && !inButton {
					btn := ui.ButtonBase().Key("open-held").Style(
						style.Radius(radiusInner), style.Cursor(style.CursorPointer),
					).Label(func() string {
						return locales.LinkOpenInLibrary(textMemo.Get()[0])
					}).Tooltip(locales.LinkOpenInLibraryTip()).OnClick(openLink)
					btn.Children(func() { uikit.Pill(pillWait, icCheck, locales.LinkInYourLibrary()) })
				} else {
					uikit.Pill(pillWait, icCheck, locales.LinkInYourLibrary())
				}
			case linkPillNoShelves:
				uikit.Pill(pillWarn, icWarn, locales.LinkNoShelvesSelected())
			case linkPillRefused:
				uikit.Pill(pillBad, icCross, locales.LinkRefused())
			default:
				uikit.Pill(pillOK, icCheck, locales.LinkReady())
			}
		})
	}
	coverDims := func(video bool) (float32, float32) {
		if a.isPhone() {
			if video {
				return 72, 40
			}
			return 48, 48
		}
		if video {
			return 96, 54
		}
		return 64, 64
	}

	ui.Column().Key(url).Style(
		style.Width(func() style.Length { return style.Px(width()) }),
		style.Dynamic(func() style.Attr {
			if a.isPhone() {
				return style.Of(style.Padding(10))
			}
			return style.Of(style.Padding(padTile), style.PaddingEnd(10))
		}),
		style.Radius(radiusTile), style.Align(style.Stretch),
		style.Background(adaptiveInk.Raise), style.BorderWidth(1), style.BorderColor(adaptiveInk.Line),
	).Children(func() {
		ui.Row().Style(
			style.Width(style.Fill),
			style.Dynamic(func() style.Attr {
				if a.isPhone() {
					return style.Of(style.Gap(10))
				}
				return style.Of(style.Gap(12))
			}),
			style.Align(style.Center),
		).Children(func() {
			facts := func() string {
				meta := textMemo.Get()[1]
				if snap := item.Get(); snap.State == store.LinkReady && snap.LookupType == "artist" && snap.Err == "" {
					_ = a.sig.revOmni.Get()
					if l := findLive(); l != nil {
						sf := a.Store.ArtistLinkStorefront(l)
						if sf != "" && sf != snap.Storefront {
							rel, trk, mv := snap.ArtistReleases, snap.ArtistTracks, snap.ArtistVideos
							if snap.ArtistShelfCount == 0 {
								rel, trk, mv = l.ArtistSelectedCounts()
							}
							_, meta = linkArtistText(l, sf, rel, trk, mv)
						}
					}
					return meta
				}
				if id := heldVideo.Get(); id != "" {
					_ = a.sig.revOmni.Get()
					_ = a.sig.revRecords.Get()
					if l := findLive(); l != nil {
						return videoFacts(meta, a.savedVideoText(id, a.Store.ResourceFor(l.Lookup)))
					}
				}
				return meta
			}
			renderCover := func(ck linkCoverKey) {
				if ck.ready {
					drawCover := func() {
						widgets.ShowCover(func() widgets.Cover {
							cv := coverArtMemo.Get()
							pal := ParsePalette(cv.bg, cv.t1, cv.t2, cv.t3, cv.t4)
							cw, _ := coverDims(ck.video)
							rad := float32(radiusControl)
							if ck.artist {
								rad = radiusFull
							}
							return widgets.Cover{
								ArtTemplate: cv.artURL,
								ArtPx:       int(cw * 2),
								HoldArt:     a.holdArt,
								ArtKey:      artKey,
								Placeholder: pal.Bg,
								Size:        cw,
								Wide:        ck.video,
								Radius:      rad,
								Color:       1,
								Border:      lightCoverBorder(),
							}
						})
						if ck.video {
							videoTimecode(a.songLength(ck.duration), true)
						}
					}
					if ck.video {
						ui.Box().Key("preview").Label(locales.AlbumArtworkLabel()).Style(
							style.Dynamic(func() style.Attr {
								cw, ch := coverDims(true)
								return style.Of(style.Width(cw), style.Height(ch))
							}),
							style.NoShrink(true),
						).Children(drawCover)
					} else {
						drawCover()
					}
				} else {
					ic := icLink
					if ck.video || strings.Contains(url, "/music-video/") {
						ic = icVideo
					}
					ui.Box().Style(
						style.Dynamic(func() style.Attr {
							cw, ch := coverDims(ck.video)
							return style.Of(style.Width(cw), style.Height(ch))
						}),
						style.NoShrink(true),
						style.Radius(radiusControl), style.Background(adaptiveInk.Raise2),
						style.Align(style.Center), style.Justify(style.Center),
					).Children(func() {
						ui.Icon(ic).Style(style.FontSize(20), style.TextColor(adaptiveInk.Faint))
					})
				}
			}
			renderText := func(inButton bool, clickableTitle bool) {
				ui.Column().Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Gap(4)).Children(func() {
					ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
						if clickableTitle && !inButton {
							titleBtn := ui.ButtonBase().Key("open-title").
								Label(func() string { return textMemo.Get()[0] }).
								Tooltip(func() string { return locales.LinkOpen(textMemo.Get()[0]) }).
								Group().
								Style(
									style.Gap(4), style.Align(style.Center),
									style.Radius(radiusInner), style.Cursor(style.CursorPointer),
									style.Shrink(1), style.MinWidth(0),
								).OnClick(openLink)
							titleBtn.Children(func() {
								ui.Text(func() string {
									return textMemo.Get()[0]
								}).Style(
									style.FontSize(13.5), style.FontWeight(600),
									style.TextColor(adaptiveInk.Fg),
									style.GroupHover(style.TextColor(adaptiveInk.Accent)),
									style.Ellipsis("…"), style.SingleLine(true), style.Shrink(1), style.MinWidth(0),
								)
								ui.Icon(icForward).Style(
									style.FontSize(13), style.TextColor(adaptiveInk.Faint),
									style.GroupHover(style.TextColor(adaptiveInk.Accent)),
									style.NoShrink(true),
								)
							})
						} else {
							ui.Text(func() string {
								return textMemo.Get()[0]
							}).Style(style.FontSize(13.5), style.FontWeight(600), style.Ellipsis("…"), style.SingleLine(true), style.Shrink(1), style.MinWidth(0))
						}
						ui.Show(explicitMemo.Get, func() {
							explicitBadge()
						})
					})
					ui.Text(facts).Style(metaTextStyle(11), style.TextColor(adaptiveInk.Faint), style.Ellipsis("…"), style.SingleLine(true))
					ui.Show(func() bool { return refusedMemo.Get() != "" }, func() {
						ui.Row().Style(style.Gap(8), style.Align(style.Center), style.MinWidth(0)).Children(func() {
							ui.Text(refusedMemo.Get).Style(style.FontSize(12), style.TextColor(adaptiveInk.Bad), style.Ellipsis("…"), style.SingleLine(true), style.Shrink(1), style.MinWidth(0))
							ui.Show(func() bool { return refusedMemo.Get() == locales.DownloadErrNoAccount() }, func() {
								button(buttonPlain, locales.PlayerVideoPreviewSignIn(), nil).Key("link-signin").Style(style.Height(24), style.Padding(0, 8), style.NoShrink(true)).OnClick(func() {
									a.GoSettings("account")
								})
							})
						})
					})
					// On phone place the status pill beneath the facts line so long
					// localized statuses never crush the title down to zero width.
					ui.Show(a.isPhone, func() {
						ui.Row().Style(style.Padding(2, 0, 0, 0), style.MaxWidth(style.Percent(100))).Children(func() { renderPill(inButton) })
					})
				})
			}

			ui.DynamicOn(func() linkCoverKey {
				ck := coverKeyMemo.Get()
				ck.phone = a.isPhone()
				return ck
			}, func(ck linkCoverKey) {
				if !ck.ready || !ck.openable {
					renderCover(ck)
					renderText(false, false)
					return
				}
				lbl := func() string { return locales.LinkOpen(textMemo.Get()[0]) }
				coverRadius := float32(radiusControl)
				if ck.artist && !ck.phone {
					coverRadius = radiusFull
				}
				btn := ui.ButtonBase().Key("open-cover").Label(lbl).Tooltip(lbl).OnClick(openLink).
					Style(style.Radius(coverRadius), style.Cursor(style.CursorPointer))
				if !ck.phone {
					btn.Style(style.NoShrink(true)).Children(func() { renderCover(ck) })
					renderText(false, ck.artist)
					return
				}
				btn.Description(func() string {
					status := locales.LinkReady()
					switch pillKey().kind {
					case linkPillNotConnected:
						status = locales.LinkNotConnected()
					case linkPillLookingUp:
						status = locales.LinkLookingUp()
					case linkPillNotFound:
						status = locales.LinkNotFound()
					case linkPillFailed:
						status = locales.LinkLookupFailed()
					case linkPillRunning:
						status = locales.LinkAlreadyRunning()
					case linkPillHeld:
						status = locales.LinkInYourLibrary()
					case linkPillNoShelves:
						status = locales.LinkNoShelvesSelected()
					case linkPillRefused:
						status = locales.LinkRefused() + " · " + refusedMemo.Get()
					}
					return facts() + " · " + status
				}).Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Gap(10),
					style.Align(style.Center), style.Justify(style.Start), style.Pressed(style.Opacity(0.75)),
				).Children(func() { renderCover(ck); renderText(true, false) })
			})

			ui.Show(func() bool { return !a.isPhone() }, func() { renderPill(false) })

			ui.Show(failedMemo.Get, func() {
				ui.ButtonBase().Key("retry").Style(
					style.Dynamic(func() style.Attr {
						sz := float32(28)
						if a.isPhone() {
							sz = 40
						}
						return style.Of(style.Width(sz), style.Height(sz))
					}),
					style.NoShrink(true),
					style.Radius(radiusFull),
					style.Align(style.Center), style.Justify(style.Center),
					style.Hover(style.Background(adaptiveInk.Track)),
					style.Cursor(style.CursorPointer),
				).Label(locales.ActionRetry).Tooltip(locales.ActionRetry).OnClick(func() {
					a.Store.RetryLink(url)
					a.Sync()
				}).Children(func() {
					ui.Icon(icSync).Style(style.FontSize(13), style.TextColor(adaptiveInk.Muted))
				})
			})

			ui.ButtonBase().Key("remove").Style(
				style.Dynamic(func() style.Attr {
					sz := float32(28)
					if a.isPhone() {
						sz = 40
					}
					return style.Of(style.Width(sz), style.Height(sz))
				}),
				style.NoShrink(true),
				style.Radius(radiusFull),
				style.Align(style.Center), style.Justify(style.Center),
				style.Hover(style.Background(adaptiveInk.Track)),
				style.Cursor(style.CursorPointer),
			).Label(func() string {
				return locales.LinkRemove(textMemo.Get()[0])
			}).OnClick(func() {
				a.removeLink(url)
			}).Children(func() {
				ui.Icon(icCross).Style(style.FontSize(13), style.TextColor(adaptiveInk.Muted))
			})
		})

		ui.Show(func() bool { return shelvesMemo.Get().ready }, func() {
			ui.DynamicOn(shelvesMemo.Get, func(sh struct {
				ready bool
				count int
				items [maxOmniArtistShelves]omniArtistShelfSnap
			}) {
				if !sh.ready || sh.count <= 0 {
					return
				}
				ui.Row().Key("artist-shelves").Style(
					style.Width(style.Fill),
					style.Margin(10, 0, 0, 0),
					style.Padding(10, 0, 0, 0),
					style.BorderWidth(1, 0, 0, 0),
					style.BorderColor(adaptiveInk.Line),
					style.Gap(6),
					style.Wrap(true),
					style.Align(style.Center),
				).Children(func() {
					for i := range sh.count {
						sec := sh.items[i]
						secID := sec.ID
						label := locales.ArtistSectionLabel(sec.ID, firstNonEmptyStr(sec.Label, domain.ArtistSectionLabel(sec.ID)))
						selected := sec.Selected
						bg := adaptiveInk.Wash
						border := adaptiveInk.Line
						fg := adaptiveInk.Muted
						countFg := adaptiveInk.Faint
						weight := 500
						if selected {
							bg = adaptiveInk.AccentSoft
							border = adaptiveInk.Accent.Alpha(0.32)
							fg = adaptiveInk.Accent
							countFg = adaptiveInk.Accent.Alpha(0.78)
							weight = 550
						}
						chip := ui.ButtonBase().Key("shelf-"+secID).Label(label).Checked(selected).Style(
							style.Dynamic(func() style.Attr {
								if a.isPhone() {
									return style.Of(style.Height(34), style.Padding(0, 12))
								}
								return style.Of(style.Height(26), style.Padding(0, 10))
							}),
							style.Gap(5), style.Radius(radiusFull),
							style.Align(style.Center), style.Justify(style.Center),
							style.Background(bg), style.BorderWidth(1), style.BorderColor(border),
							style.Hover(style.Opacity(0.88)),
							style.Cursor(style.CursorPointer),
						).OnClick(func() {
							a.Store.ToggleLinkShelf(url, secID)
							a.Sync()
						})
						chip.Children(func() {
							if selected {
								ui.Icon(icCheck).Style(style.FontSize(11), style.TextColor(fg), style.NoShrink(true))
							}
							ui.Text(label).Style(style.FontSize(11.5), style.FontWeight(weight), style.TextColor(fg), style.SingleLine(true))
							ui.Text(strconv.Itoa(sec.Count)).Style(metaTextStyle(10.5), style.TextColor(countFg))
						})
					}
				})
			})
		})
	})
}

func linkTextSnap(l omniLinkSnap) (title, meta string) {
	link := &store.Link{
		URL:     l.URL,
		State:   l.State,
		Err:     l.Err,
		ErrCode: l.ErrCode,
		Lookup: client.Lookup{
			Type:        l.LookupType,
			ID:          l.LookupID,
			Title:       l.Title,
			ArtistName:  l.ArtistName,
			CuratorName: l.CuratorName,
			TrackCount:  l.TrackCount,
			Storefront:  l.Storefront,
		},
	}
	if l.State == store.LinkReady && l.LookupType == "artist" && l.Err != "" {
		return firstNonEmptyStr(l.Title, l.ArtistName), linkFailedReason(l.ErrCode, l.Err)
	}
	if l.LookupType == "artist" && l.ArtistShelfCount > 0 {
		return linkArtistText(link, "", l.ArtistReleases, l.ArtistTracks, l.ArtistVideos)
	}
	return linkText(link)
}

// linkOpenAction returns an action that opens a resolved link card's album or
// playlist page (or a downloaded song's album page), or nil when none applies.
func (a *App) linkOpenAction(l *store.Link) func() {
	if l.State != store.LinkReady {
		return nil
	}
	lk := l.Lookup
	switch lk.Type {
	case "music-video":
		if id := a.Store.RunningID(l); id != "" {
			return func() { a.openVideoJob(lk.ID, id, a.Store.ResourceFor(lk)) }
		}
		if lk.ID != "" && a.Store.Held(l) {
			return func() { a.openVideoJob(lk.ID, "", a.Store.ResourceFor(lk)) }
		}
		if lk.ID != "" {
			hit := client.SearchHit{
				Type: "music-video", ID: lk.ID, Name: lk.Title, ArtistName: lk.ArtistName,
				ArtistID: cmp.Or(lk.ArtistID, ampapi.ArtistIDFromURL(lk.ArtistURL)),
				URL:      l.URL, ArtworkURL: lk.ArtworkURL, ArtworkBgColor: lk.ArtworkBgColor,
				ArtworkTextColor1: lk.ArtworkTextColor1, ArtworkTextColor2: lk.ArtworkTextColor2,
				ArtworkTextColor3: lk.ArtworkTextColor3, ArtworkTextColor4: lk.ArtworkTextColor4,
				DurationMS: lk.DurationMS, ContentRating: lk.ContentRating, Resource: lk.Resource,
			}
			return func() { a.openVideoPreview(hit) }
		}
	case "album", "playlist":
		if lk.ID == "" {
			return nil
		}
		artistID := ""
		if lk.Type == "album" {
			artistID = cmp.Or(lk.ArtistID, ampapi.ArtistIDFromURL(lk.ArtistURL))
		}
		hit := client.SearchHit{
			Type: lk.Type, ID: lk.ID, Name: lk.Title, ArtistName: firstNonEmptyStr(lk.ArtistName, lk.CuratorName),
			ArtistID: artistID, ArtistCredits: lk.ArtistCredits,
			URL: l.URL, ArtworkURL: lk.ArtworkURL, ArtworkBgColor: lk.ArtworkBgColor,
			ArtworkTextColor1: lk.ArtworkTextColor1, ArtworkTextColor2: lk.ArtworkTextColor2,
			ArtworkTextColor3: lk.ArtworkTextColor3, ArtworkTextColor4: lk.ArtworkTextColor4,
			TrackCount: lk.TrackCount, ContentRating: lk.ContentRating, Resource: lk.Resource,
		}
		return func() { a.OpenAlbum(hit) }
	case "song":
		if lk.Resource != nil && lk.Resource.Kind == domain.ResourceAlbum && lk.Resource.ID != "" {
			sf := cmp.Or(lk.Storefront, store.LinkStorefront(l.URL))
			hit := client.SearchHit{
				Type: "album", ID: lk.Resource.ID, URL: catalogAlbumURL(sf, lk.Resource.ID),
				Name: firstNonEmptyStr(lk.AlbumName, lk.Title), ArtistName: lk.ArtistName,
				ArtistID:      cmp.Or(lk.ArtistID, ampapi.ArtistIDFromURL(lk.ArtistURL)),
				ArtistCredits: lk.ArtistCredits,
				ArtworkURL:    lk.ArtworkURL, ArtworkBgColor: lk.ArtworkBgColor,
				ArtworkTextColor1: lk.ArtworkTextColor1, ArtworkTextColor2: lk.ArtworkTextColor2,
				ArtworkTextColor3: lk.ArtworkTextColor3, ArtworkTextColor4: lk.ArtworkTextColor4,
				Resource: lk.Resource,
			}
			return func() { a.OpenAlbum(hit) }
		}
	case "artist":
		if lk.ID == "" {
			return nil
		}
		hit := client.SearchHit{
			Type: "artist", ID: lk.ID, Name: firstNonEmptyStr(lk.Title, lk.ArtistName),
			URL: firstNonEmptyStr(lk.ArtistURL, l.URL), Genre: lk.Genre,
			ArtworkURL: lk.ArtworkURL, ArtworkBgColor: lk.ArtworkBgColor,
			ArtworkTextColor1: lk.ArtworkTextColor1, ArtworkTextColor2: lk.ArtworkTextColor2,
			ArtworkTextColor3: lk.ArtworkTextColor3, ArtworkTextColor4: lk.ArtworkTextColor4,
		}
		sf := cmp.Or(a.Store.ArtistLinkStorefront(l), lk.Storefront)
		return func() { a.openArtistDirect(hit, sf) }
	}
	return nil
}

func title(l *store.Link) string {
	t, _ := linkText(l)
	return t
}

// removeLink takes url out of the field, which keeps the other links one
// to a line.
func (a *App) removeLink(url string) {
	var rest []string
	for _, l := range a.Store.Omni.Links {
		if l.URL != url {
			rest = append(rest, l.URL)
		}
	}
	a.Store.SetOmniText(strings.Join(rest, "\n"))
	a.Sync()
}

func linkFailedReason(errCode, errMsg string) string {
	if errCode == "catalog_not_found" {
		return locales.ErrCatalogNotFound()
	}
	errText := strings.TrimPrefix(errMsg, "read Apple Music catalog: ")
	errText = store.FriendlyDownloadError(errText)
	if errText == "" {
		return locales.LinkCouldNotLookUp()
	}
	return errText
}

func linkArtistText(l *store.Link, storefront string, releases, tracks, videos int) (title, meta string) {
	lk := l.Lookup
	title = firstNonEmptyStr(lk.Title, lk.ArtistName)
	parts := []string{locales.MediaKind("artist")}
	if releases > 0 {
		parts = append(parts, locales.CountReleases(releases))
	}
	if tracks > 0 {
		parts = append(parts, locales.CountTracks(tracks))
	}
	if videos > 0 {
		parts = append(parts, locales.CountMusicVideos(videos))
	}
	if sf := cmp.Or(storefront, l.ArtistStorefront, lk.StorefrontRead, lk.Storefront); sf != "" {
		parts = append(parts, sf)
	}
	return title, strings.Join(parts, " · ")
}

// linkText is a link card's title and its line of facts.
func linkText(l *store.Link) (title, meta string) {
	lk := l.Lookup
	if l.State != store.LinkReady {
		u := l.URL
		if i := strings.Index(u, "music.apple.com/"); i >= 0 {
			u = u[i+len("music.apple.com/"):]
		}
		switch l.State {
		case store.LinkUnsupported:
			return locales.LinkNotDownloadable(), u
		case store.LinkFailed:
			return u, linkFailedReason(l.ErrCode, l.Err)
		}
		return locales.LinkLookingUp(), u
	}
	if lk.Type == "artist" {
		if l.Err != "" {
			return firstNonEmptyStr(lk.Title, lk.ArtistName), linkFailedReason(l.ErrCode, l.Err)
		}
		releases, tracks, videos := l.ArtistSelectedCounts()
		return linkArtistText(l, "", releases, tracks, videos)
	}
	parts := []string{}
	if by := firstNonEmptyStr(lk.ArtistName, lk.CuratorName); by != "" {
		parts = append(parts, by)
	}
	title, kind := lk.Title, lk.Type
	if kind == "album" {
		kind, title = store.AlbumKind(title)
	}
	parts = append(parts, locales.MediaKind(kind))
	if lk.TrackCount > 0 && kind != "music-video" {
		parts = append(parts, locales.CountTracks(lk.TrackCount))
	}
	if lk.Storefront != "" {
		parts = append(parts, lk.Storefront)
	}
	return title, strings.Join(parts, " · ")
}

// refused is the backend's reason for not starting l in the last submit,
// or "".
func refused(s *store.Store, l *store.Link) string {
	r := s.Omni.Result
	if r == nil {
		return ""
	}
	for _, res := range r.Results {
		if res.URL == l.URL && res.Error != nil {
			return store.FriendlyDownloadError(res.Error.Message)
		}
	}
	return ""
}

// dockShown reports whether home shows the dock: while links are pasted and
// no artist page is open over them.
func (a *App) dockShown() bool {
	return a.Screen == ScreenHome && len(a.Store.Omni.Links) > 0 && a.Store.Search.Artist.ID == ""
}

// linksInteractive reports whether the link dock is visible and unobstructed on
// Home so dock clicks and keyboard shortcuts share one gate.
func (a *App) linksInteractive() bool {
	return a.dockShown() && !a.playerExpanded() && !a.sidebarDrawerOpen() && !a.fly.moving && !a.artistFly.moving
}

func (a *App) submitLinks() bool {
	if !a.linksInteractive() || !a.Store.CanSubmit() {
		return false
	}
	a.Store.Submit()
	a.Sync()
	return true
}

type dockSummary struct {
	start          []*store.Link
	tracks         int
	artistReleases int
	artistVideos   int
	unknownArtists int
	kinds          map[string]int
	notes          []string
}

func (a *App) dockStats() dockSummary {
	s := a.Store
	ds := dockSummary{
		start: s.Startable(),
		kinds: map[string]int{},
	}
	for _, l := range ds.start {
		ds.kinds[l.Lookup.Type]++
		if l.Lookup.Type == "artist" {
			releases, tracks, videos := l.ArtistSelectedCounts()
			ds.artistReleases += releases
			ds.tracks += tracks
			ds.artistVideos += videos
			if releases == 0 && tracks == 0 && videos == 0 {
				ds.unknownArtists++
			}
			continue
		}
		ds.tracks += l.Lookup.TrackCount
	}
	var running, unsupported, failed, held, noShelves int
	for _, l := range s.Omni.Links {
		switch {
		case l.State == store.LinkUnsupported:
			unsupported++
		case l.State == store.LinkFailed || l.ArtistShelvesFailed():
			failed++
		case s.RunningID(l) != "":
			running++
		case s.Held(l):
			held++
		case l.State == store.LinkReady && l.Lookup.Type == "artist" && l.ArtistShelvesLoaded() && l.ArtistInclude() == "":
			noShelves++
		}
	}
	if noShelves > 0 {
		ds.notes = append(ds.notes, locales.LinkNoShelvesSelected())
	}
	if running > 0 {
		ds.notes = append(ds.notes, locales.LinkSummaryAlreadyRunning(running))
	}
	if held > 0 {
		ds.notes = append(ds.notes, locales.LinkSummaryInLibrary(held))
	}
	if unsupported > 0 {
		ds.notes = append(ds.notes, locales.LinkSummaryNotSupported(unsupported))
	}
	if failed > 0 {
		ds.notes = append(ds.notes, locales.LinkSummaryNotFound(failed))
	}
	if pending := len(s.Omni.Links) - len(ds.start) - running - unsupported - failed - held - noShelves; pending > 0 {
		ds.notes = append(ds.notes, locales.LinkSummaryNotReady(pending))
	}
	return ds
}

// dock is the glass bar over home's cards: what will start on the left,
// the one button on the right.
func (a *App) dock(width func() float32) {
	s := a.Store
	ui.Row().Key("dock-lane").Style(
		style.Position(style.Absolute), style.Left(0), style.Right(0),
		style.Bottom(func() style.Length {
			inset := a.pageBottomInset()
			if a.isPhone() {
				return style.Px(mobileDockBottom + inset)
			}
			return style.Px(dockBottom + inset)
		}),
		style.Justify(style.Center),
	).PassThrough(true).Children(func() {
		ui.Box().Style(
			style.Width(func() style.Length { return style.Px(width()) }),
			style.Dynamic(func() style.Attr {
				if a.isPhone() {
					return style.Height(mobileDockHeight)
				}
				return style.Height(dockHeight)
			}),
		).Children(func() {
			widgets.ShowSoftShadow(func() widgets.SoftShadow {
				h := float32(dockHeight)
				if a.isPhone() {
					h = mobileDockHeight
				}
				return widgets.SoftShadow{
					OffsetY: 18,
					Blur:    40,
					Spread:  -14,
					Radius:  h / 2,
					Color:   style.RGBA(0, 0, 0, 0.4),
					Ground:  style.Transparent,
				}
			})
			bar := ui.Row().Key("dock").Style(
				style.Width(style.Fill),
				style.Height(style.Fill),
				style.Dynamic(func() style.Attr {
					if a.isPhone() {
						return style.Of(
							style.Padding(mobileDockPad),
							style.PaddingStart(10),
							style.Gap(8),
						)
					}
					return style.Of(
						style.Padding(dockPad),
						style.PaddingStart(14),
						style.Gap(12),
					)
				}),
				style.Radius(radiusFull), style.Align(style.Center),
				style.BorderWidth(1), style.BorderColor(adaptiveInk.Line),
			).Material(glass.Glass{})
			bar.Children(func() {
				ui.Row().Style(style.NoShrink(true)).Children(func() {
					ui.DynamicOn(func() [3]string {
						_ = a.sig.revOmni.Get()
						_ = a.sig.revJobStatus.Get()
						_ = a.sig.revRecords.Get()
						var urls [3]string
						start := s.Startable()
						for i := 0; i < len(start) && i < 3; i++ {
							urls[i] = start[i].URL
						}
						return urls
					}, func(urls [3]string) {
						for i, u := range urls {
							if u == "" {
								break
							}
							idx := i
							url := u
							cv := widgets.ShowCover(func() widgets.Cover {
								_ = a.sig.revOmni.Get()
								_ = a.sig.revJobStatus.Get()
								_ = a.sig.revRecords.Get()
								var artURL, bg string
								for _, l := range s.Omni.Links {
									if l.URL == url {
										artURL, bg = l.Lookup.ArtworkURL, l.Lookup.ArtworkBgColor
										break
									}
								}
								sz := float32(36)
								if a.isPhone() {
									sz = 28
								}
								pal := ParsePalette(bg, "", "", "", "")
								return widgets.Cover{
									ArtTemplate: artURL,
									ArtPx:       72,
									HoldArt:     a.holdArt,
									ArtKey:      artKey,
									Placeholder: pal.Bg,
									Size:        sz,
									Radius:      radiusControl,
									Color:       1,
								}
							})
							attrs := []style.Attr{style.BorderWidth(1.5), style.BorderColor(adaptiveInk.Raise)}
							if idx > 0 {
								attrs = append(attrs, style.Dynamic(func() style.Attr {
									if a.isPhone() {
										return style.Margin(0, 0, 0, -14)
									}
									return style.Margin(0, 0, 0, -12)
								}))
							}
							cv.Style(attrs...)
						}
					})
				})
				ui.Column().Style(style.When(a.isPhone, style.Grow(1)), style.Shrink(1), style.MinWidth(0), style.Gap(1)).Children(func() {
					ui.Text(func() string {
						_ = a.sig.revOmni.Get()
						_ = a.sig.revJobStatus.Get()
						_ = a.sig.revRecords.Get()
						return summaryText(a.dockStats())
					}).Style(style.FontSize(13.5), style.FontWeight(650), style.SingleLine(true), style.Ellipsis("…"))
					ui.Show(func() bool {
						_ = a.sig.revOmni.Get()
						_ = a.sig.revJobStatus.Get()
						_ = a.sig.revRecords.Get()
						return len(a.dockStats().notes) > 0
					}, func() {
						ui.Text(func() string {
							_ = a.sig.revOmni.Get()
							_ = a.sig.revJobStatus.Get()
							_ = a.sig.revRecords.Get()
							return strings.Join(a.dockStats().notes, " · ")
						}).Style(metaTextStyle(11), style.TextColor(adaptiveInk.Muted), style.SingleLine(true), style.Ellipsis("…"))
					})
				})
				ui.Show(func() bool { return !a.isPhone() }, func() { ui.Spacer() })
				buttonText := func() string {
					_ = a.sig.revOmni.Get()
					_ = a.sig.revJobStatus.Get()
					_ = a.sig.revRecords.Get()
					ds := a.dockStats()
					// A submit that answers within a frame shows no Starting… and no
					// dimmed button.
					if a.waited(s.Omni.Submitting, s.Omni.SubmitSince) {
						return locales.LinkStarting()
					}
					if n := len(ds.start); n > 0 {
						return locales.LinkDownloadWithNoun(summaryNoun(ds.kinds, n))
					}
					return locales.ActionDownload()
				}
				isReady := func() bool {
					_ = a.sig.revOmni.Get()
					_ = a.sig.revJobStatus.Get()
					_ = a.sig.revRecords.Get()
					wait := a.waited(s.Omni.Submitting, s.Omni.SubmitSince)
					return len(s.Startable()) > 0 && !wait
				}
				// On desktop a minimum width keeps the button's edge still as its
				// words change; on phone drop it so summary counts stay readable.
				b := ui.ButtonBase().Key("go").Style(
					style.NoShrink(true),
					style.Dynamic(func() style.Attr {
						if a.isPhone() {
							return style.Of(
								style.Height(mobileDockHeight-2*mobileDockPad),
								style.MinWidth(0),
								style.Padding(0, 14, 0, 14),
								style.Gap(6),
							)
						}
						return style.Of(
							style.Height(dockHeight-2*dockPad),
							style.MinWidth(180),
							style.Padding(0, 20, 0, 20),
							style.Gap(10),
						)
					}),
					style.Radius(radiusFull),
					style.Align(style.Center), style.Justify(style.Center),
					style.Background(adaptiveInk.Pill), uikit.StPointerCursor,
					style.Hover(style.Opacity(0.92)),
					style.Disabled(style.Opacity(0.45)),
				).Disabled(func() bool { return !isReady() }).Label(buttonText)
				b.OnClick(func() {
					a.submitLinks()
				})
				b.Children(func() {
					ui.Text(buttonText).Style(
						style.Dynamic(func() style.Attr {
							if a.isPhone() {
								return style.FontSize(13)
							}
							return style.FontSize(14)
						}),
						style.FontWeight(650), style.TextColor(adaptiveInk.PillInk), style.SingleLine(true),
					)
					ui.Show(func() bool { return !a.isTouch() }, func() {
						uikit.Mono(submitLabel, 11).Style(style.TextColor(adaptiveInk.PillInk.Alpha(0.6)))
					})
				})
			})
		})
	})
}

// summaryText sums up what will start: "1 album · 12 tracks", or for artist
// and mixed batches includes selected release, track, and music-video scale so
// pasted artists are never silently counted as 0.
func summaryText(ds dockSummary) string {
	n := 0
	for _, v := range ds.kinds {
		n += v
	}
	if n == 0 {
		return locales.LinkNothingReady()
	}
	noun := summaryNoun(ds.kinds, n)
	if ds.artistReleases == 0 && ds.artistVideos == 0 && ds.unknownArtists == 0 {
		if ds.tracks > 0 {
			return locales.LinkSummaryWithTracks(noun, locales.CountTracks(ds.tracks))
		}
		return noun
	}
	parts := []string{noun}
	if ds.artistReleases > 0 {
		parts = append(parts, locales.CountReleases(ds.artistReleases))
	}
	if ds.tracks > 0 {
		parts = append(parts, locales.CountTracks(ds.tracks))
	}
	if ds.artistVideos > 0 {
		parts = append(parts, locales.CountMusicVideos(ds.artistVideos))
	}
	if ds.unknownArtists > 0 && len(ds.kinds) > 1 {
		parts = append(parts, locales.LinkSummaryIncludesArtists(locales.CountArtists(ds.unknownArtists)))
	}
	return strings.Join(parts, " · ")
}

// summaryNoun names n links by their type when they share one: "2 albums",
// else "3 links".
func summaryNoun(kinds map[string]int, n int) string {
	if len(kinds) == 1 {
		for t := range kinds {
			return locales.CountByType(t, n)
		}
	}
	return locales.CountLinks(n)
}

func firstNonEmptyStr(s ...string) string {
	for _, v := range s {
		if v != "" {
			return v
		}
	}
	return ""
}
