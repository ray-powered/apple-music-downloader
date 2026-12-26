package recognize

import (
	"fmt"
	"strings"

	"github.com/SyngUp/amcore-hiro-go/player"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/store"
	uitheme "amdl/apps/desktop/internal/ui/theme"
	"amdl/apps/desktop/internal/ui/uikit"
	"amdl/apps/desktop/internal/widgets"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
)

// A match has the same visual hierarchy as an album. Only the credited song
// supplies catalog actions. An unmapped match keeps its search fallback.
func (a View) recognizeMatchView(res *client.RecognizeResult) {
	r := &a.Store().Recognize
	m, song := res.Match, res.Song
	h := client.SearchHit{Name: m.Title, ArtistName: m.Artist, AlbumName: m.Album, ArtworkURL: m.CoverURL}
	if song != nil {
		h = *song
		h.ArtworkURL = uikit.FirstNonEmptyStr(h.ArtworkURL, m.CoverURL)
	}
	byline := uikit.ArtistByline{Text: h.ArtistName, Storefront: res.Storefront}.WithCredits(h.ArtistCredits)
	if len(h.ArtistCredits) == 0 && h.ArtistID != "" && h.ArtistName != "" {
		byline.Credits = []client.ArtistCredit{{ID: h.ArtistID, Name: h.ArtistName}}
	}
	from := a.RecognizeSourceDisplay(r.FileName, r.ListenSource)
	if m.OffsetSec > 0 {
		from = uikit.JoinParts([]string{locales.RecognizeMatchedAt(formatOffsetSeconds(m.OffsetSec)), from})
	}
	facts := ui.NewMemo(func() string {
		own := ""
		if song != nil {
			own = a.RecognizeOwnershipText(*song)
		}
		return RecognizeFacts(strings.ToUpper(strings.TrimSpace(res.Storefront)), a.SongLength(h.DurationMS), own)
	})
	qualities := uikit.QualityHints(h.AudioTraits)
	ui.DynamicOn(a.IsPhone, func(phone bool) {
		pad := uikit.Pick[float32](phone, 16, uikit.HeroPad)
		ui.Column().Key("recognize-result").Style(style.Width(style.Fill), style.Dynamic(func() style.Attr { return style.Padding(24, pad, 36+a.PageBottomInset(), pad) }), style.Gap(36)).Children(func() {
			row := ui.Row().Style(style.Width(style.Fill), style.Gap(32), style.Align(style.Center))
			if phone {
				row.Style(style.Direction(style.Vertical), style.Gap(20))
			}
			row.Children(func() {
				size := func() float32 {
					if phone {
						return uikit.MobileHeroCover
					}
					return a.HeroCoverSize()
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
						ui.Icon(uitheme.IcRecognize).Style(style.FontSize(16), style.TextColor(uitheme.AdaptiveInk.Muted))
						ui.Text(from).Style(style.FontWeight(600), style.FontSize(12), style.TextColor(uitheme.AdaptiveInk.Muted), style.FontFeatures("tnum"),
							style.SingleLine(true), style.Shrink(1), style.Ellipsis("…")).TooltipTruncated()
					})
					ui.Row().Style(style.Align(style.Center), style.Gap(8), style.MaxWidth(style.Percent(100))).Children(func() {
						title := uikit.Display(h.Name, 32).Style(style.Shrink(1), style.MaxLines(2), style.Ellipsis("…")).TooltipTruncated()
						if phone {
							title.Style(style.TextAlign(style.Center))
						} else {
							title.Style(style.FontSize(func() float32 { return a.HeroTitleSize(h.Name) }))
						}
						if h.ContentRating == "explicit" {
							uikit.ExplicitBadge()
						}
					})
					if byline.Text != "" || h.AlbumName != "" {
						ui.Row().Style(style.MaxWidth(style.Percent(100)), style.Gap(8), style.Align(style.Center)).Children(func() {
							if byline.Text != "" {
								a.ArtistText(func() uikit.ArtistByline { return byline }, func() style.Color { return uitheme.AdaptiveInk.Fg }).Style(style.FontSize(uikit.HeroArtist), style.FontWeight(550)).TooltipTruncated()
							}
							if h.AlbumName != "" {
								if byline.Text != "" {
									uikit.MetaText("·", 16)
								}
								album := ui.Text(h.AlbumName).Style(style.FontSize(16), style.Shrink(1), style.MinWidth(0), style.TextColor(uitheme.AdaptiveInk.Muted), style.SingleLine(true), style.Ellipsis("…")).TooltipTruncated()
								if h.AlbumID != "" {
									album.Style(style.Cursor(style.CursorPointer), style.Hover(style.TextColor(uitheme.AdaptiveInk.Fg))).OnClick(func() { a.OpenRecognizedAlbum(h) })
								}
							}
						})
					}
					ui.Show(func() bool { return facts.Get() != "" || len(qualities) > 0 }, func() {
						ui.Row().Style(style.Align(style.Center), style.Gap(10), style.MaxWidth(style.Percent(100)), style.Wrap(true), style.Justify(uikit.Pick(phone, style.Center, style.Start))).Children(func() {
							for _, q := range qualities {
								uikit.TagFn(uikit.LocalizeQualityHint(q), q == "Hi-Res Lossless", func() style.Color { return uitheme.AdaptiveInk.Muted })
							}
							ui.Show(func() bool { return facts.Get() != "" }, func() {
								ui.Text(facts.Get).Style(uikit.MetaStyle(13), style.TextColor(uitheme.AdaptiveInk.Muted), style.SingleLine(true))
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

func (a View) recognizeActions(song *client.SearchHit, h client.SearchHit, storefront string, phone bool) {
	action := func(primary bool, label string, icon *ui.SVG) ui.Element {
		var b ui.Element
		if primary {
			b = uikit.Button(uikit.ButtonPill, label, icon)
		} else {
			b = recognizeTool(label, icon, false)
		}
		return b.Style(style.Height(40), style.Padding(0, uikit.Pick[float32](phone, 14, 20)), style.MinWidth(uikit.Pick[float32](phone, 84, 104)))
	}
	ui.Row().Style(style.Padding(10, 0, 0, 0), style.Gap(8), style.Align(style.Center), style.Justify(uikit.Pick(phone, style.Center, style.Start)), style.Wrap(true), style.MaxWidth(style.Percent(100))).Children(func() {
		if song == nil {
			action(true, locales.RecognizeSearchCatalog(), uitheme.IcSearch).OnClick(func() {
				a.ClearSearchSelection()
				a.GoHomeRoot(a.AutoFocusHome())
				a.Store().SetOmniText(strings.TrimSpace(h.Name + " " + h.ArtistName))
				a.Sync()
			})
			return
		}
		ui.DynamicOn(func() bool { return a.HasPlayer() && a.CanPlaySong(*song) }, func(canPlay bool) {
			if canPlay {
				action(true, locales.RecognizePlay(), uitheme.IcPlayerPlay).OnClick(func() { a.PlaySongSynced(*song, "", storefront, player.SyncAnchor{}) })
			}
			a.recognizeDownloadAction(*song, !canPlay, phone)
		})
		if h.AlbumID != "" {
			action(false, locales.RecognizeOpenAlbum(), uitheme.IcShelf).OnClick(func() { a.OpenRecognizedAlbum(h) })
		}
	})
}

func (a View) recognizeDownloadAction(song client.SearchHit, primary, phone bool) {
	rooms := []string{locales.ActionDownload(), locales.LinkStarting(), locales.TileInQueue(), locales.ActionResume(), locales.ActionDownloadAgain()}
	ui.DynamicOn(func() uikit.TileControlKey {
		mark, wait := a.RecognizeHitState(song)
		return uikit.TileControlKey{Mark: mark, Wait: wait}
	}, func(ck uikit.TileControlKey) {
		label, disabled := locales.ActionDownload(), false
		switch {
		case ck.Wait:
			label, disabled = locales.LinkStarting(), true
		case ck.Mark == store.MarkActive:
			label = locales.TileInQueue()
		case ck.Mark == store.MarkPaused:
			label = locales.ActionResume()
		case ck.Mark == store.MarkDone:
			label = locales.ActionDownloadAgain()
		}
		var b ui.Element
		if primary {
			b = uikit.ButtonRooms(uikit.ButtonPill, label, uitheme.IcDown, disabled, rooms...)
		} else {
			b = recognizeTool(label, uitheme.IcDown, false, rooms...).Disabled(disabled)
		}
		b.Style(style.Height(40), style.Padding(0, uikit.Pick[float32](phone, 14, 20)), style.MinWidth(uikit.Pick[float32](phone, 84, 104))).
			OnClick(func() {
				if !disabled {
					a.OpenOrDownload(song)
					a.Sync()
				}
			})
	})
}

func (a View) recognizeArtwork(h client.SearchHit, size func() float32, hero bool) {
	c := ui.Current()
	side := func() style.Length { return style.Px(size()) }
	art := ui.Box().Style(style.Width(side), style.Height(side), style.Shrink(0))
	art.Children(func() {
		var open ui.Element
		if h.AlbumID != "" {
			open = ui.ButtonBase().Label(locales.TileOpenItem(uikit.FirstNonEmptyStr(h.AlbumName, h.Name))).
				Style(style.Cursor(style.CursorPointer), style.Hover(style.Scale(1.02)), ui.Animate(&ui.Transition{Pose: true, Animation: ui.Snappy})).
				OnClick(func() { a.OpenRecognizedAlbum(h) })
		} else {
			open = ui.Box()
		}
		if !hero {
			open.Style(style.Shadow(style.BoxShadow{Y: 12, Blur: 28, Spread: -14, Color: style.RGBA(0, 0, 0, .5)}))
		}
		open.Style(style.Width(style.Fill), style.Height(style.Fill), style.Radius(uitheme.RadiusCover)).Children(func() {
			cover := widgets.Cover{
				Image: a.Art().Preview(h.ArtworkURL), ArtTemplate: h.ArtworkURL, ArtPx: uikit.PageCover * 2, HoldArt: a.HoldArt, ArtKey: a.ArtKey,
				Placeholder: uikit.HitPalette(h).Bg, Size: ui.Untrack(size), Radius: uitheme.RadiusCover,
				Color: 1, Border: uikit.LightCoverBorder(),
			}
			fill := style.Of(style.Width(style.Fill), style.Height(style.Fill))
			if hero || h.ArtworkURL == "" {
				cover.Shadow = .55
				cover.Show().Style(fill)
			} else {
				cover.ShowArtwork(func() (string, int) { return h.ArtworkURL, a.TileArtPixels(c, size()) }).Style(fill)
			}
		})
		if hero {
			return
		}
		ui.DynamicOn(func() string { return a.TileHints(h, size()) }, func(q string) {
			if q != "" {
				uikit.QualityHint(q).Style(style.Position(style.Absolute), style.Left(8), style.Bottom(8),
					style.MaxWidth(func() style.Length { return style.Px(max(0, size()-uikit.TileControlSize-24)) })).PassThrough(true)
			}
		})
		a.RecognizeEditionControl(h)
	})
}

func (a View) recognizeEditions(editions []client.SearchHit, songName string, pad float32) {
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
					recognizeTool(uikit.Pick(show, less, more), uikit.Pick(show, uitheme.IcChevronUp, uitheme.IcChevron), false, more, less).
						OnClick(func() { expanded.Set(!show) })
				})
			}
		})
		grid := ui.Row().Style(style.Width(style.Fill), style.Wrap(true), style.Gap(uikit.TileGap))
		width := grid.Size()
		size := func() float32 {
			w := width.Get().Width
			if w <= 0 {
				w = max(1, a.PageWidth()-2*pad)
			}
			return uikit.TileSize(w)
		}
		grid.Children(func() {
			for i, h := range editions {
				ui.Show(func() bool { return i < count || expanded.Get() }, func() {
					tile := ui.Column().Key(fmt.Sprintf("ed-%d-%s", i, h.ID)).Style(style.Width(func() style.Length { return style.Px(size()) }), style.Gap(10))
					if i >= count {
						tile.Style(a.RevealMotion())
					}
					tile.Children(func() {
						a.recognizeArtwork(h, size, false)
						ui.Column().Style(style.Gap(uikit.TileTextGap)).Children(func() {
							album := uikit.FirstNonEmptyStr(h.AlbumName, h.Name)
							title := uikit.TileTitle(album, 1).TooltipTruncated()
							if h.AlbumID != "" {
								title.Style(style.Cursor(style.CursorPointer)).OnClick(func() { a.OpenRecognizedAlbum(h) })
							}
							var details []string
							if h.Name != album && h.Name != songName {
								details = append(details, h.Name)
							}
							if len(h.ReleaseDate) >= 4 {
								details = append(details, h.ReleaseDate[:4])
							}
							details = append(details, a.SongLength(h.DurationMS))
							baseFacts, editionHit := RecognizeFacts(details...), h
							ui.Text(func() string {
								return RecognizeFacts(baseFacts, a.RecognizeOwnershipText(editionHit))
							}).Style(uikit.MetaStyle(12), style.TextColor(uitheme.AdaptiveInk.Muted), style.SingleLine(true), style.Ellipsis("…"), style.FixedLineHeight(uikit.TileSubLineH)).TooltipTruncated()
						})
					})
				})
			}
		})
	})
}

func (a View) recognizeHistory() {
	open := ui.NewSignal(false)
	ui.DynamicOn(func() bool { return a.PageWidth() < 800 }, func(compact bool) {
		trigger := recognizeTool(locales.RecognizeHistory(), uitheme.IcClock, compact).OnClick(func() { open.Set(!open.Peek()) })
		ui.PopoverBase(trigger, open, func(panel ui.Element) {
			panel.Style(a.FadeMotion(uikit.FadeEnter))
			uikit.Card().Key("recognize-history").Style(style.Width(func() style.Length { return style.Px(min(382, a.WinWidth()-32)) }),
				style.Padding(14), style.Gap(8), a.FadeMotion(uikit.FadeExit)).Children(func() {
				ui.Row().Style(style.Align(style.Center)).Children(func() {
					uikit.Display(locales.RecognizeHistory(), 16)
					ui.Spacer()
					recognizeTool(locales.RecognizeClearHistory(), nil, false).OnClick(func() {
						open.Set(false)
						a.Store().ClearRecognizeHistory()
						a.SyncStore()
					})
				})
				uikit.DialogScroll("history-list", style.MaxHeight(func() style.Length { return style.Px(max(80, min(380, a.WinHeight()-210))) })).Children(func() {
					for i, entry := range a.Store().Recognize.History {
						a.recognizeHistoryRow(i, entry, func() { open.Set(false) })
					}
				})
			})
		}, ui.Placement{Side: ui.SideBottom, Align: style.End, Offset: 6, EdgeMargin: 16})
	})
}

func (a View) recognizeHistoryRow(i int, entry store.RecognizeHistoryEntry, dismiss func()) {
	res := entry.Result
	title, sub, art, bg := res.Match.Title, res.Match.Artist, res.Match.CoverURL, uitheme.AdaptiveInk.Raise
	if h := res.Song; h != nil {
		title, sub, art, bg = h.Name, a.SongLine(*h), uikit.FirstNonEmptyStr(h.ArtworkURL, art), uikit.HitPalette(*h).Bg
	}
	ui.ButtonBase().Key(fmt.Sprintf("rec-hist-%d", i)).Label(title).
		Style(style.Width(style.Fill), style.Padding(8), style.Gap(12), style.Align(style.Center), style.Justify(style.Start),
			style.Radius(uitheme.RadiusMenu), style.Cursor(style.CursorPointer), style.Hover(style.Background(uitheme.AdaptiveInk.Wash))).
		OnClick(func() {
			dismiss()
			a.StopMicRecognition()
			a.Store().SelectRecognizeHistory(i)
			a.SyncStore()
		}).Children(func() {
		widgets.Cover{
			Image: a.Art().Preview(art), ArtTemplate: art, ArtPx: 88, HoldArt: a.HoldArt, ArtKey: a.ArtKey,
			Placeholder: bg, Size: 44, Radius: uitheme.RadiusControl, Color: 1, Border: uikit.LightCoverBorder(),
		}.Show()
		ui.Column().Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Gap(3)).Children(func() {
			uikit.TileTitle(title, 1)
			uikit.MetaText(sub, 12).Style(style.TextColor(uitheme.AdaptiveInk.Muted), style.SingleLine(true), style.Ellipsis("…"))
		})
		uikit.MetaText(a.RecognizeSourceDisplay(entry.FileName, entry.Source), 12).Style(style.TextColor(uitheme.AdaptiveInk.Muted), style.MaxWidth(88), style.SingleLine(true), style.Ellipsis("…")).TooltipTruncated()
	})
}
