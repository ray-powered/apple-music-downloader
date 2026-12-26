package ui

import (
	"fmt"
	"strings"

	"github.com/SyngUp/amcore-hiro-go/player"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/store"
	"amdl/apps/desktop/internal/ui/uikit"
	"amdl/apps/desktop/internal/widgets"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
)

// A match has the same visual hierarchy as an album. Only the credited song
// supplies catalog actions. An unmapped match keeps its search fallback.
func (a *App) recognizeMatchView(res *client.RecognizeResult) {
	r := &a.Store.Recognize
	m, song := res.Match, res.Song
	h := client.SearchHit{Name: m.Title, ArtistName: m.Artist, AlbumName: m.Album, ArtworkURL: m.CoverURL}
	if song != nil {
		h = *song
		h.ArtworkURL = firstNonEmptyStr(h.ArtworkURL, m.CoverURL)
	}
	byline := artistByline{text: h.ArtistName, storefront: res.Storefront}.withCredits(h.ArtistCredits)
	if len(h.ArtistCredits) == 0 && h.ArtistID != "" && h.ArtistName != "" {
		byline.credits = []client.ArtistCredit{{ID: h.ArtistID, Name: h.ArtistName}}
	}
	from := a.recognizeSourceDisplay(r.FileName, r.ListenSource)
	if m.OffsetSec > 0 {
		from = joinParts([]string{locales.RecognizeMatchedAt(formatOffsetSeconds(m.OffsetSec)), from})
	}
	facts := ui.NewMemo(func() string {
		own := ""
		if song != nil {
			own = a.recognizeOwnershipText(*song)
		}
		return recognizeFacts(strings.ToUpper(strings.TrimSpace(res.Storefront)), a.songLength(h.DurationMS), own)
	})
	qualities := qualityHints(h.AudioTraits)
	ui.DynamicOn(a.isPhone, func(phone bool) {
		pad := uikit.Pick[float32](phone, 16, heroPad)
		ui.Column().Key("recognize-result").Style(style.Width(style.Fill), style.Dynamic(func() style.Attr { return style.Padding(24, pad, 36+a.pageBottomInset(), pad) }), style.Gap(36)).Children(func() {
			row := ui.Row().Style(style.Width(style.Fill), style.Gap(32), style.Align(style.Center))
			if phone {
				row.Style(style.Direction(style.Vertical), style.Gap(20))
			}
			row.Children(func() {
				size := func() float32 {
					if phone {
						return mobileHeroCover
					}
					return pageHero(a.pageWidth(), a.heroCompact()).cover
				}
				a.recognizeArtwork(h, size, true)
				col := ui.Column().Style(style.MinWidth(0), style.Gap(12))
				if phone {
					col.Style(style.Width(style.Fill), style.Align(style.Center))
				} else {
					col.Style(style.Grow(1), style.Shrink(1))
				}
				col.Children(func() {
					ui.Row().Style(style.Align(style.Center), style.Gap(6), style.MaxWidth(style.Percent(100))).Children(func() {
						ui.Icon(icRecognize).Style(style.FontSize(16), style.TextColor(adaptiveInk.Muted))
						ui.Text(from).Style(style.FontWeight(600), style.FontSize(12), style.TextColor(adaptiveInk.Muted), style.FontFeatures("tnum"),
							style.SingleLine(true), style.Shrink(1), style.Ellipsis("…")).TooltipTruncated()
					})
					ui.Row().Style(style.Align(style.Center), style.Gap(8), style.MaxWidth(style.Percent(100))).Children(func() {
						title := uikit.Display(h.Name, 32).Style(style.Shrink(1), style.MaxLines(2), style.Ellipsis("…")).TooltipTruncated()
						if phone {
							title.Style(style.TextAlign(style.Center))
						} else {
							title.Style(style.FontSize(func() float32 { return pageHero(a.pageWidth(), a.heroCompact()).titleFor(h.Name) }))
						}
						if h.ContentRating == "explicit" {
							explicitBadge()
						}
					})
					if byline.text != "" || h.AlbumName != "" {
						ui.Row().Style(style.MaxWidth(style.Percent(100)), style.Gap(8), style.Align(style.Center)).Children(func() {
							if byline.text != "" {
								a.artistText(func() artistByline { return byline }, func() style.Color { return adaptiveInk.Fg }).Style(style.FontSize(heroArtist), style.FontWeight(550)).TooltipTruncated()
							}
							if h.AlbumName != "" {
								if byline.text != "" {
									uikit.MetaText("·", 16)
								}
								album := ui.Text(h.AlbumName).Style(style.FontSize(16), style.Shrink(1), style.MinWidth(0), style.TextColor(adaptiveInk.Muted), style.SingleLine(true), style.Ellipsis("…")).TooltipTruncated()
								if h.AlbumID != "" {
									album.Style(style.Cursor(style.CursorPointer), style.Hover(style.TextColor(adaptiveInk.Fg))).OnClick(func() { a.openRecognizedAlbum(h) })
								}
							}
						})
					}
					ui.Show(func() bool { return facts.Get() != "" || len(qualities) > 0 }, func() {
						ui.Row().Style(style.Align(style.Center), style.Gap(10), style.MaxWidth(style.Percent(100)), style.Wrap(true), style.Justify(uikit.Pick(phone, style.Center, style.Start))).Children(func() {
							for _, q := range qualities {
								uikit.TagFn(localizeQualityHint(q), q == "Hi-Res Lossless", func() style.Color { return adaptiveInk.Muted })
							}
							ui.Show(func() bool { return facts.Get() != "" }, func() {
								ui.Text(facts.Get).Style(uikit.MetaStyle(13), style.TextColor(adaptiveInk.Muted), style.SingleLine(true))
							})
						})
					})
					a.recognizeActions(song, h, res.Storefront, phone)
				})
			})
			if len(res.Editions) > 0 {
				a.recognizeEditions(res.Editions, h.Name, pad)
			}
		})
	})
}

func (a *App) recognizeActions(song *client.SearchHit, h client.SearchHit, storefront string, phone bool) {
	action := func(primary bool, label string, icon *ui.SVG) ui.Element {
		var b ui.Element
		if primary {
			b = button(buttonPill, label, icon)
		} else {
			b = recognizeTool(label, icon, false)
		}
		return b.Style(style.Height(40), style.Padding(0, uikit.Pick[float32](phone, 14, 20)), style.MinWidth(uikit.Pick[float32](phone, 84, 104)))
	}
	ui.Row().Style(style.Padding(10, 0, 0, 0), style.Gap(8), style.Align(style.Center), style.Justify(uikit.Pick(phone, style.Center, style.Start)), style.Wrap(true), style.MaxWidth(style.Percent(100))).Children(func() {
		if song == nil {
			action(true, locales.RecognizeSearchCatalog(), icSearch).OnClick(func() {
				a.clearSearchSelection()
				a.goHomeRoot(a.autoFocusHome())
				a.Store.SetOmniText(strings.TrimSpace(h.Name + " " + h.ArtistName))
				a.Sync()
			})
			return
		}
		ui.DynamicOn(func() bool { return a.Player != nil && a.canPlaySong(*song) }, func(canPlay bool) {
			if canPlay {
				action(true, locales.RecognizePlay(), icPlayerPlay).OnClick(func() { a.playSongSynced(*song, "", storefront, player.SyncAnchor{}) })
			}
			a.recognizeDownloadAction(*song, !canPlay, phone)
		})
		if h.AlbumID != "" {
			action(false, locales.RecognizeOpenAlbum(), icShelf).OnClick(func() { a.openRecognizedAlbum(h) })
		}
	})
}

func (a *App) recognizeDownloadAction(song client.SearchHit, primary, phone bool) {
	rooms := []string{locales.ActionDownload(), locales.LinkStarting(), locales.TileInQueue(), locales.ActionResume(), locales.ActionDownloadAgain()}
	ui.DynamicOn(func() tileControlKey {
		mark, wait := a.recognizeHitState(song)
		return tileControlKey{mark: mark, wait: wait}
	}, func(ck tileControlKey) {
		label, disabled := locales.ActionDownload(), false
		switch {
		case ck.wait:
			label, disabled = locales.LinkStarting(), true
		case ck.mark == store.MarkActive:
			label = locales.TileInQueue()
		case ck.mark == store.MarkPaused:
			label = locales.ActionResume()
		case ck.mark == store.MarkDone:
			label = locales.ActionDownloadAgain()
		}
		var b ui.Element
		if primary {
			b = uikit.ButtonRooms(buttonPill, label, icDown, disabled, rooms...)
		} else {
			b = recognizeTool(label, icDown, false, rooms...).Disabled(disabled)
		}
		b.Style(style.Height(40), style.Padding(0, uikit.Pick[float32](phone, 14, 20)), style.MinWidth(uikit.Pick[float32](phone, 84, 104))).
			OnClick(func() {
				if !disabled {
					a.openOrDownload(song)
					a.Sync()
				}
			})
	})
}

func (a *App) recognizeArtwork(h client.SearchHit, size func() float32, hero bool) {
	c := ui.Current()
	side := func() style.Length { return style.Px(size()) }
	art := ui.Box().Style(style.Width(side), style.Height(side), style.Shrink(0))
	art.Children(func() {
		var open ui.Element
		if h.AlbumID != "" {
			open = ui.ButtonBase().Label(locales.TileOpenItem(firstNonEmptyStr(h.AlbumName, h.Name))).
				Style(style.Cursor(style.CursorPointer), style.Hover(style.Scale(1.02)), ui.Animate(&ui.Transition{Pose: true, Animation: ui.Snappy})).
				OnClick(func() { a.openRecognizedAlbum(h) })
		} else {
			open = ui.Box()
		}
		if !hero {
			open.Style(style.Shadow(style.BoxShadow{Y: 12, Blur: 28, Spread: -14, Color: style.RGBA(0, 0, 0, .5)}))
		}
		open.Style(style.Width(style.Fill), style.Height(style.Fill), style.Radius(radiusCover)).Children(func() {
			cover := widgets.Cover{
				Image: a.Art.Preview(h.ArtworkURL), ArtTemplate: h.ArtworkURL, ArtPx: pageCover * 2, HoldArt: a.holdArt, ArtKey: artKey,
				Placeholder: hitPalette(h).Bg, Size: ui.Untrack(size), Radius: radiusCover,
				Color: 1, Border: lightCoverBorder(),
			}
			fill := style.Of(style.Width(style.Fill), style.Height(style.Fill))
			if hero || h.ArtworkURL == "" {
				cover.Shadow = .55
				cover.Show().Style(fill)
			} else {
				cover.ShowArtwork(func() (string, int) { return h.ArtworkURL, a.tileArtPixels(c, size()) }).Style(fill)
			}
		})
		if hero {
			return
		}
		ui.DynamicOn(func() string { return a.tileHints(h, size()) }, func(q string) {
			if q != "" {
				qualityHint(q).Style(style.Position(style.Absolute), style.Left(8), style.Bottom(8),
					style.MaxWidth(func() style.Length { return style.Px(max(0, size()-tileControlSize-24)) })).PassThrough(true)
			}
		})
		a.recognizeEditionControl(h)
	})
}

func (a *App) recognizeEditionControl(h client.SearchHit) {
	itemName := firstNonEmptyStr(h.AlbumName, h.Name)
	pointed := ui.NewSignal(false)
	ui.DynamicOn(func() tileControlKey {
		mark, wait := a.recognizeHitState(h)
		return tileControlKey{mark: mark, wait: wait}
	}, func(ck tileControlKey) {
		look := markLook{glass: true, interactive: true, ic: icDown, fg: adaptiveInk.Fg}
		label, tip := locales.ActionDownload()+" · "+itemName, locales.ActionDownload()
		switch {
		case ck.wait:
			look = markLook{glass: true, fg: adaptiveInk.Fg}
			label, tip = a.tileActionLabel(tileLabelStarting, itemName), locales.LinkStarting()
		case ck.mark == store.MarkActive:
			look = markLook{bg: adaptiveInk.Accent, fg: adaptiveInk.AccentInk, ic: icDown}
			label, tip = a.tileActionLabel(tileLabelInQueue, itemName), locales.TileInQueue()
		case ck.mark == store.MarkPaused:
			look = markLook{bg: adaptiveInk.Raise2, fg: adaptiveInk.Fg, ic: icPause, interactive: true}
			label, tip = a.tileActionLabel(tileLabelPaused, itemName), locales.TilePaused()
		case ck.mark == store.MarkDone:
			look.ok, look.check = adaptiveInk.OK, 1
			label, tip = a.tileActionLabel(tileLabelInLibraryAgain, itemName), locales.ActionDownloadAgain()
		}
		download := tileCorner().Label(label).Tooltip(tip).
			Style(style.Cursor(style.CursorPointer)).
			OnHover(func(in bool) { pointed.Set(in) }).
			OnClick(func() {
				if !ck.wait {
					a.openOrDownload(h)
					a.Sync()
				}
			})
		ui.OnCleanup(func() { pointed.Set(false) })
		look.style(download)
		download.Children(func() {
			look.glyph()
			if ck.mark == store.MarkDone {
				ui.Show(func() bool { return !pointed.Get() }, func() { look.doneCheck() })
			}
		})
	})
}

func (a *App) recognizeEditions(editions []client.SearchHit, songName string, pad float32) {
	expanded := ui.NewSignal(false)
	count := min(len(editions), recognizeCollapsedEditions)
	ui.Column().Style(style.Width(style.Fill), style.Gap(14)).Children(func() {
		ui.Row().Style(style.Align(style.Center)).Children(func() {
			uikit.Display(locales.RecognizeOtherEditions(), 19).Style(style.SingleLine(true))
			ui.Spacer()
			if count < len(editions) {
				more := locales.RecognizeShowMoreEditions(fmt.Sprint(len(editions) - count))
				less := locales.RecognizeShowLessEditions()
				ui.DynamicOn(expanded.Get, func(show bool) {
					recognizeTool(uikit.Pick(show, less, more), uikit.Pick(show, icChevronUp, icChevron), false, more, less).
						OnClick(func() { expanded.Set(!show) })
				})
			}
		})
		grid := ui.Row().Style(style.Width(style.Fill), style.Wrap(true), style.Gap(tileGap))
		width := grid.Size()
		size := func() float32 {
			w := width.Get().Width
			if w <= 0 {
				w = max(1, a.pageWidth()-2*pad)
			}
			return tileSize(w)
		}
		grid.Children(func() {
			for i, h := range editions {
				ui.Show(func() bool { return i < count || expanded.Get() }, func() {
					tile := ui.Column().Key(fmt.Sprintf("ed-%d-%s", i, h.ID)).Style(style.Width(func() style.Length { return style.Px(size()) }), style.Gap(10))
					if i >= count {
						tile.Style(a.revealMotion())
					}
					tile.Children(func() {
						a.recognizeArtwork(h, size, false)
						ui.Column().Style(style.Gap(tileTextGap)).Children(func() {
							album := firstNonEmptyStr(h.AlbumName, h.Name)
							title := tileTitle(album, 1).TooltipTruncated()
							if h.AlbumID != "" {
								title.Style(style.Cursor(style.CursorPointer)).OnClick(func() { a.openRecognizedAlbum(h) })
							}
							var details []string
							if h.Name != album && h.Name != songName {
								details = append(details, h.Name)
							}
							if len(h.ReleaseDate) >= 4 {
								details = append(details, h.ReleaseDate[:4])
							}
							details = append(details, a.songLength(h.DurationMS))
							baseFacts, editionHit := recognizeFacts(details...), h
							ui.Text(func() string {
								return recognizeFacts(baseFacts, a.recognizeOwnershipText(editionHit))
							}).Style(uikit.MetaStyle(12), style.TextColor(adaptiveInk.Muted), style.SingleLine(true), style.Ellipsis("…"), style.FixedLineHeight(tileSubLineH)).TooltipTruncated()
						})
					})
				})
			}
		})
	})
}

func (a *App) recognizeHistory() {
	open := ui.NewSignal(false)
	ui.DynamicOn(func() bool { return a.pageWidth() < 800 }, func(compact bool) {
		trigger := recognizeTool(locales.RecognizeHistory(), icClock, compact).OnClick(func() { open.Set(!open.Peek()) })
		ui.PopoverBase(trigger, open, func(panel ui.Element) {
			panel.Style(a.fadeMotion(uikit.FadeEnter))
			uikit.Card().Key("recognize-history").Style(style.Width(func() style.Length { return style.Px(min(382, a.winWidth()-32)) }),
				style.Padding(14), style.Gap(8), a.fadeMotion(uikit.FadeExit)).Children(func() {
				ui.Row().Style(style.Align(style.Center)).Children(func() {
					uikit.Display(locales.RecognizeHistory(), 16)
					ui.Spacer()
					recognizeTool(locales.RecognizeClearHistory(), nil, false).OnClick(func() {
						open.Set(false)
						a.Store.ClearRecognizeHistory()
						a.SyncStore()
					})
				})
				dialogScroll("history-list", style.MaxHeight(func() style.Length { return style.Px(max(80, min(380, a.winHeight()-210))) })).Children(func() {
					for i, entry := range a.Store.Recognize.History {
						a.recognizeHistoryRow(i, entry, func() { open.Set(false) })
					}
				})
			})
		}, ui.Placement{Side: ui.SideBottom, Align: style.End, Offset: 6, EdgeMargin: 16})
	})
}

func (a *App) recognizeHistoryRow(i int, entry store.RecognizeHistoryEntry, dismiss func()) {
	res := entry.Result
	title, sub, art, bg := res.Match.Title, res.Match.Artist, res.Match.CoverURL, adaptiveInk.Raise
	if h := res.Song; h != nil {
		title, sub, art, bg = h.Name, a.songLine(*h), firstNonEmptyStr(h.ArtworkURL, art), hitPalette(*h).Bg
	}
	ui.ButtonBase().Key(fmt.Sprintf("rec-hist-%d", i)).Label(title).
		Style(style.Width(style.Fill), style.Padding(8), style.Gap(12), style.Align(style.Center), style.Justify(style.Start),
			style.Radius(radiusMenu), style.Cursor(style.CursorPointer), style.Hover(style.Background(adaptiveInk.Wash))).
		OnClick(func() {
			dismiss()
			a.stopMicRecognition()
			a.Store.SelectRecognizeHistory(i)
			a.SyncStore()
		}).Children(func() {
		widgets.Cover{
			Image: a.Art.Preview(art), ArtTemplate: art, ArtPx: 88, HoldArt: a.holdArt, ArtKey: artKey,
			Placeholder: bg, Size: 44, Radius: radiusControl, Color: 1, Border: lightCoverBorder(),
		}.Show()
		ui.Column().Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Gap(3)).Children(func() {
			tileTitle(title, 1)
			uikit.MetaText(sub, 12).Style(style.TextColor(adaptiveInk.Muted), style.SingleLine(true), style.Ellipsis("…"))
		})
		uikit.MetaText(a.recognizeSourceDisplay(entry.FileName, entry.Source), 12).Style(style.TextColor(adaptiveInk.Muted), style.MaxWidth(88), style.SingleLine(true), style.Ellipsis("…")).TooltipTruncated()
	})
}
