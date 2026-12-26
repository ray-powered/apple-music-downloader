package ui

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/SyngUp/amcore-hiro-go/ampapi"
	"github.com/egoist/mygo/plugins/glass"
	mygostyle "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/store"
	"amdl/apps/desktop/internal/ui/orderlist"
	"amdl/apps/desktop/internal/widgets"
	"amdl/apps/desktop/locales"
	"amdl/internal/client"
	"amdl/internal/domain"
	"amdl/internal/format"
)

// The result grids, in DIPs.
const (
	// tileGap is the room between tiles, and tileMin the narrowest tile
	// before a row holds one fewer.
	tileGap = 16
	tileMin = 160
	// songMin is the narrowest song card before a row holds one fewer.
	songMin = 300
	// songHeight is a song card's height around its padTile-inset cover.
	songHeight         = 64
	videoTileMin       = 260
	videoRadius        = 14
	videoCaptionGap    = 9
	videoCaptionHeight = 40
)

// A video always keeps its landscape column.
// Grid bands, paging, placeholders and arrow keys must all use this count.
func groupColumns(group string, width float32) int {
	switch group {
	case "music-videos":
		return max(1, int((width+tileGap)/(videoTileMin+tileGap)))
	case "songs":
		return songColumns(width)
	default:
		return tileColumns(width)
	}
}

// tileColumns is how many tiles a row width wide holds (at least two on
// narrow phone screens under 520 DIP, three otherwise).
func tileColumns(width float32) int { return tileFit(width, tileMin) }

func tileFit(width, min float32) int {
	minCols := 3
	if width < 520 {
		minCols = 2
	}
	return max(minCols, int((width+tileGap)/(min+tileGap)))
}

// gridCellWidth returns the largest float32 width for cols cells separated by
// gap whose running float32 sum never exceeds width, matching flex Wrap's
// left-to-right accumulation so float32 rounding never wraps the last cell onto
// a new row.
func gridCellWidth(width, gap float32, cols int) float32 {
	if cols <= 1 {
		return width
	}
	w := (width - float32(cols-1)*gap) / float32(cols)
	fits := func(cell float32) bool {
		sum := cell
		for i := 1; i < cols; i++ {
			sum += gap
			sum += cell
		}
		return sum <= width
	}
	for w > 0 && !fits(w) {
		w = math.Nextafter32(w, 0)
	}
	return w
}

// tileSize is the width of one tile in a row filling width at tileColumns(width).
func tileSize(width float32) float32 {
	return gridCellWidth(width, tileGap, tileColumns(width))
}

// songGap is the room between song cards.
const songGap = 12

// songColumns is how many song cards a row width wide holds.
func songColumns(width float32) int { return max(1, int((width+songGap)/(songMin+songGap))) }

const (
	// tileNearExtraRows and songNearExtraRows bound the viewport-visible extra
	// band below Overview's shared rows so departing subtab content blurs out
	// as ONE single GPU layer (well under MyGo's 8192 px maxEffectLayer) while
	// off-screen rows below the fold unmount at 0 ms with zero layer cost.
	tileNearExtraRows = 3
	songNearExtraRows = 8
)

type keyedHitKey struct {
	key string
	url string
}

type indexedHit struct {
	hit client.SearchHit
	idx int
}

type indexedHits struct {
	hits  []client.SearchHit
	keys  []keyedHitKey
	byKey map[string]indexedHit
}

func videoFileSpecEqual(a, b *domain.VideoFileSpec) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return *a == *b
}

func resourceMarkEqual(a, b *domain.ResourceMark) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return a.Kind == b.Kind &&
		a.ID == b.ID &&
		a.State == b.State &&
		a.TracksDone == b.TracksDone &&
		a.TracksWanted == b.TracksWanted &&
		a.WithheldCount == b.WithheldCount &&
		a.WantedAll == b.WantedAll &&
		a.ActiveJobID == b.ActiveJobID &&
		a.Paused == b.Paused &&
		a.SongState == b.SongState &&
		videoFileSpecEqual(a.File, b.File)
}

func searchHitEqual(a, b client.SearchHit) bool {
	return a.ID == b.ID &&
		a.Type == b.Type &&
		a.Name == b.Name &&
		a.URL == b.URL &&
		a.ArtworkURL == b.ArtworkURL &&
		a.ArtworkBgColor == b.ArtworkBgColor &&
		a.ArtworkTextColor1 == b.ArtworkTextColor1 &&
		a.ArtworkTextColor2 == b.ArtworkTextColor2 &&
		a.ArtworkTextColor3 == b.ArtworkTextColor3 &&
		a.ArtworkTextColor4 == b.ArtworkTextColor4 &&
		a.ArtistName == b.ArtistName &&
		a.ArtistID == b.ArtistID &&
		a.AlbumName == b.AlbumName &&
		a.AlbumID == b.AlbumID &&
		a.LyricSnippet == b.LyricSnippet &&
		a.ReleaseDate == b.ReleaseDate &&
		a.Genre == b.Genre &&
		a.TrackCount == b.TrackCount &&
		a.DurationMS == b.DurationMS &&
		a.ContentRating == b.ContentRating &&
		a.AppleDigitalMaster == b.AppleDigitalMaster &&
		a.ReleaseKind == b.ReleaseKind &&
		boolPtrEqual(a.InAppleLibrary, b.InAppleLibrary) &&
		resourceMarkEqual(a.Resource, b.Resource) &&
		slices.Equal(a.AudioTraits, b.AudioTraits) &&
		slices.Equal(a.ArtistCredits, b.ArtistCredits)
}

func indexedHitsEqual(a, b indexedHits) bool {
	if len(a.keys) != len(b.keys) || len(a.hits) != len(b.hits) {
		return false
	}
	for i := range a.keys {
		if a.keys[i] != b.keys[i] || !searchHitEqual(a.hits[i], b.hits[i]) {
			return false
		}
	}
	return true
}

// indexHits builds the deduplicated key slice and an O(1) lookup map once per
// rowHits update instead of reallocating and scanning per tile (O(N^2)).
func (a *App) indexHits(hits []client.SearchHit) indexedHits {
	n := len(hits)
	if n == 0 {
		return indexedHits{}
	}
	copied := make([]client.SearchHit, n)
	keys := make([]keyedHitKey, n)
	byKey := make(map[string]indexedHit, n)
	seen := make(map[string]int, n)
	for i, h := range hits {
		copied[i] = h
		hk := a.hitKey(h)
		k := hk
		if c := seen[hk]; c > 0 {
			k = fmt.Sprintf("%s#%d", hk, c)
		}
		seen[hk]++
		keys[i] = keyedHitKey{key: k, url: h.URL}
		byKey[k] = indexedHit{hit: h, idx: i}
	}
	return indexedHits{hits: copied, keys: keys, byKey: byKey}
}

const maxSearchGridCols = 16

type searchGridRow struct {
	key   string
	count int
	keys  [maxSearchGridCols]keyedHitKey
}

func searchGridRowMatchesSel(r searchGridRow, sel string) bool {
	if sel == "" {
		return false
	}
	for i := range r.count {
		k := r.keys[i].key
		if k == sel || (len(k) > len(sel) && strings.HasPrefix(k, sel) && k[len(sel)] == '#') {
			return true
		}
	}
	return false
}

// virtualGridList renders a responsive multi-column grid of search or artist
// hits as ui.List rows in the home or artist scroll view. Only nearby,
// selected or focused cards stay mounted.
func (a *App) virtualGridList(
	listKey, group string,
	rowHits func() []client.SearchHit,
	colsFn func() int,
	rowHeightFn func() float32,
	colGap, rowGap float32,
	width func() float32,
	extraAttr mygostyle.Attr,
	inArtistLayer bool,
	renderItem func(h client.SearchHit, live func() client.SearchHit, itemKey string),
) {
	colsMemo := ui.NewMemo(func() int {
		return min(max(colsFn(), 1), maxSearchGridCols)
	})
	rowH := ui.NewMemo(rowHeightFn)
	idxMemo := ui.NewMemoFunc(func() indexedHits {
		return a.indexHits(rowHits())
	}, indexedHitsEqual)

	var curRows []searchGridRow
	rowsMemo := ui.NewMemoFunc(func() []searchGridRow {
		idx := idxMemo.Get()
		cols := colsMemo.Get()
		n := len(idx.keys)
		if n == 0 {
			curRows = nil
			return nil
		}
		nRows := (n + cols - 1) / cols
		rows := make([]searchGridRow, 0, nRows)
		for r := range nRows {
			slice := idx.keys[r*cols : min(n, (r+1)*cols)]
			var row searchGridRow
			row.count = len(slice)
			var sb strings.Builder
			fmt.Fprintf(&sb, "%s:%d:", group, cols)
			for i, it := range slice {
				row.keys[i] = it
				sb.WriteString(it.key)
				sb.WriteByte('\x00')
				sb.WriteString(it.url)
				sb.WriteByte(',')
			}
			row.key = sb.String()
			rows = append(rows, row)
		}
		curRows = rows
		return rows
	}, slices.Equal)

	list := ui.List(rowsMemo, func(r searchGridRow) string { return r.key }, func(r searchGridRow, _ ui.ListRow) {
		rowItemsMemo := ui.NewMemoFunc(func() [maxSearchGridCols]client.SearchHit {
			idx := idxMemo.Get()
			var out [maxSearchGridCols]client.SearchHit
			for i := range r.count {
				if ih, ok := idx.byKey[r.keys[i].key]; ok {
					out[i] = ih.hit
				}
			}
			return out
		}, func(a, b [maxSearchGridCols]client.SearchHit) bool {
			for i := range r.count {
				if !searchHitEqual(a[i], b[i]) {
					return false
				}
			}
			return true
		})
		initItems := ui.Untrack(rowItemsMemo.Get)
		ui.Row().Style(
			mygostyle.Width(mygostyle.Fill),
			mygostyle.Gap(colGap),
			mygostyle.Align(mygostyle.Start),
		).Children(func() {
			for i := range r.count {
				slot := i
				it := r.keys[slot]
				h := initItems[slot]
				liveHit := func() client.SearchHit {
					cur := rowItemsMemo.Get()[slot]
					if cur.ID != "" || cur.Name != "" || cur.URL != "" {
						return cur
					}
					return h
				}
				renderItem(h, liveHit, group+":"+it.key)
			}
		})
	}).RowHeight(ui.Untrack(rowH.Get)).
		MadeWhileShown(func(searchGridRow) bool { return true }).
		RowStyle(mygostyle.Attr{})

	listAttrs := []mygostyle.Attr{
		mygostyle.Overflow(mygostyle.Visible),
		mygostyle.Width(func() mygostyle.Length { return mygostyle.Px(width()) }),
		mygostyle.Height(func() mygostyle.Length {
			n := len(rowsMemo.Get())
			if n == 0 {
				return mygostyle.Px(0)
			}
			return mygostyle.Px(float32(n)*rowH.Get() + float32(n-1)*rowGap)
		}),
		mygostyle.Gap(rowGap),
	}
	if extraAttr != (mygostyle.Attr{}) {
		listAttrs = append(listAttrs, extraAttr)
	}
	list.Key(listKey).Style(listAttrs...)

	ui.Watch(rowH.Get, func(h, _ float32) {
		list.RowHeight(h)
	})

	// Keep any keyboard-selected offscreen row mounted at its layout position
	// so its ScrollIntoView effect scrolls the outer ScrollView into view.
	selectedRowMemo := ui.NewMemo(func() int {
		if a.sig.artistActive.Get() != inArtistLayer {
			return -1
		}
		sel := a.sig.searchSel.Get()
		if sel == "" {
			return -1
		}
		rows := rowsMemo.Get()
		for i, r := range rows {
			if searchGridRowMatchesSel(r, sel) {
				return i
			}
		}
		return -1
	})
	keptRow := ui.Untrack(selectedRowMemo.Get)
	keepFn := func() []int {
		if keptRow >= 0 && keptRow < len(curRows) {
			return []int{keptRow}
		}
		return nil
	}
	list.Keep(keepFn)
	ui.Watch(selectedRowMemo.Get, func(idx, _ int) {
		keptRow = idx
		list.Keep(keepFn)
	})

	if inArtistLayer {
		a.artistSlide.gridList = list
		ui.OnCleanup(func() {
			if a.artistSlide.gridList == list {
				a.artistSlide.gridList = nil
			}
		})
	} else {
		a.searchSlide.gridList = list
		ui.OnCleanup(func() {
			if a.searchSlide.gridList == list {
				a.searchSlide.gridList = nil
			}
		})
	}
}

func sliceHits(all []client.SearchHit, start, end int) []client.SearchHit {
	if start < 0 {
		start = 0
	}
	if end > len(all) {
		end = len(all)
	}
	if start >= end {
		return nil
	}
	return all[start:end]
}

// tileGrid lays hits out as tiles of their covers, rows filling width at
// tileColumns(width) across Overview, single-group tabs, and artist pages.
//
// Search grids split into three vertically stacked bands inside the same gap:
//   - head-row: the shared Overview row that glides with switchGlide on
//     Overview <-> subtab switches.
//   - near-extra: the next tileNearExtraRows viewport-visible rows wrapped in
//     one container so returning to Overview blurs them out as 1 GPU layer
//     instead of 15-30+ per-card blur layers.
//   - far-extra: off-screen rows below the fold, unmounting at 0 ms.
func (a *App) tileGrid(key string, hits func() []client.SearchHit, skelCount func() int, width func() float32, inArtistLayer bool, stageExiting *ui.Signal[bool]) {
	sizeFn := func() float32 {
		w := width()
		if key == "music-videos" {
			return gridCellWidth(w, tileGap, groupColumns(key, w))
		}
		return tileSize(w)
	}
	round := key == "artists"
	skelN := func() int {
		if skelCount == nil {
			return 0
		}
		return skelCount()
	}
	headCount := func() int {
		xs := hits()
		if inArtistLayer {
			return len(xs)
		}
		cols := groupColumns(key, width())
		if key != "music-videos" && cols == 2 {
			return min(len(xs), 4)
		}
		return min(len(xs), cols)
	}
	nearEnd := func() int {
		xs := hits()
		if inArtistLayer {
			return len(xs)
		}
		hc := headCount()
		return min(len(xs), hc+tileNearExtraRows*groupColumns(key, width()))
	}

	renderRow := func(rowKey string, rowHits func() []client.SearchHit, extraAttr mygostyle.Attr, withCardMotion bool) {
		rowAttrs := []mygostyle.Attr{
			mygostyle.Width(func() mygostyle.Length { return mygostyle.Px(width()) }),
			mygostyle.Wrap(true), mygostyle.GapX(tileGap), mygostyle.GapY(24),
		}
		if extraAttr != (mygostyle.Attr{}) {
			rowAttrs = append(rowAttrs, extraAttr)
		}
		ui.Row().Key(rowKey).Style(rowAttrs...).Children(func() {
			rowIdx := ui.NewMemoFunc(func() indexedHits {
				return a.indexHits(rowHits())
			}, indexedHitsEqual)
			rowKeys := ui.NewMemoFunc(func() []keyedHitKey {
				return rowIdx.Get().keys
			}, slices.Equal)
			ui.For(rowKeys.Get, func(it keyedHitKey) string {
				return key + ":" + it.key + "\x00" + it.url
			}, func(it keyedHitKey) {
				if ih, ok := ui.Untrack(rowIdx.Get).byKey[it.key]; ok {
					h := ih.hit
					liveHit := func() client.SearchHit {
						if cur, ok := rowIdx.Get().byKey[it.key]; ok {
							return cur.hit
						}
						return h
					}
					if key == "music-videos" {
						a.videoSearchTile(h, liveHit, key+":"+it.key, sizeFn, inArtistLayer, withCardMotion)
						return
					}
					a.hitTile(h, liveHit, key+":"+it.key, sizeFn, inArtistLayer, withCardMotion)
				}
			})
		})
	}

	tileColsFn := func() int { return groupColumns(key, width()) }
	tileRowHeightFn := func() float32 {
		sz := sizeFn()
		if key == "music-videos" {
			return sz*9/16 + videoCaptionGap + videoCaptionHeight
		}
		return sz + 10 + tileTextBlockH
	}
	renderVirtualTile := func(h client.SearchHit, liveHit func() client.SearchHit, itemKey string) {
		if key == "music-videos" {
			a.videoSearchTile(h, liveHit, itemKey, sizeFn, inArtistLayer, false)
			return
		}
		a.hitTile(h, liveHit, itemKey, sizeFn, inArtistLayer, false)
	}

	renderSkelBlock := func(blockKey string, countFn func() int, withBlockMotion bool) {
		ui.Show(func() bool { return countFn() > 0 }, func() {
			blockAttrs := []mygostyle.Attr{
				mygostyle.Width(func() mygostyle.Length { return mygostyle.Px(width()) }),
				mygostyle.Wrap(true), mygostyle.GapX(tileGap), mygostyle.GapY(24),
			}
			if withBlockMotion {
				blockAttrs = append(blockAttrs, a.skeletonBlockMotion())
			}
			ui.Row().Key(blockKey).Style(blockAttrs...).Children(func() {
				ui.DynamicOn(countFn, func(n int) {
					for i := range n {
						if key == "music-videos" {
							videoSkeleton(i+1, sizeFn)
						} else {
							a.skeletonTileCard(i+1, round, sizeFn)
						}
					}
				})
			})
		})
	}

	headSkelCount := func() int {
		if len(hits()) > 0 {
			return 0
		}
		return skelN()
	}
	hasNearExtra := func() bool {
		return !inArtistLayer && nearEnd() > headCount()
	}
	extraSkelCount := func() int {
		if len(hits()) == 0 || hasNearExtra() {
			return 0
		}
		return skelN()
	}
	farSkelCount := func() int {
		if len(hits()) == 0 || !hasNearExtra() {
			return 0
		}
		return skelN()
	}

	ui.Column().Style(
		mygostyle.Width(func() mygostyle.Length { return mygostyle.Px(width()) }),
		mygostyle.Gap(24),
	).Children(func() {
		visibleAttrs := []mygostyle.Attr{
			mygostyle.Width(func() mygostyle.Length { return mygostyle.Px(width()) }),
			mygostyle.Gap(24),
		}
		if !inArtistLayer {
			visibleAttrs = append(visibleAttrs, a.stageBlurOutMotion(stageExiting))
		}
		ui.Column().Key("visible").Style(visibleAttrs...).Children(func() {
			renderSkelBlock("head-sk", headSkelCount, true)
			if inArtistLayer {
				ui.Show(func() bool { return len(hits()) > 0 }, func() {
					a.virtualGridList("artist-grid", key, hits, tileColsFn, tileRowHeightFn, tileGap, 24, width, a.headRowEnterMotion(true), true, renderVirtualTile)
				})
				renderSkelBlock("extra-sk", extraSkelCount, false)
				return
			}
			ui.Show(func() bool { return headCount() > 0 }, func() {
				renderRow("head-row", func() []client.SearchHit {
					return sliceHits(hits(), 0, headCount())
				}, a.headRowEnterMotion(false), true)
			})
			ui.Show(hasNearExtra, func() {
				renderRow("near-extra", func() []client.SearchHit {
					return sliceHits(hits(), headCount(), nearEnd())
				}, a.nearExtraMotion(), false)
			})
			renderSkelBlock("extra-sk", extraSkelCount, true)
		})
		ui.Show(func() bool { return !inArtistLayer && len(hits()) > nearEnd() }, func() {
			a.virtualGridList("far-extra", key, func() []client.SearchHit {
				return sliceHits(hits(), nearEnd(), len(hits()))
			}, tileColsFn, tileRowHeightFn, tileGap, 24, width, mygostyle.Attr{}, false, renderVirtualTile)
		})
		renderSkelBlock("far-sk", farSkelCount, false)
	})
}

// A poster is a navigation target, with the running time at bottom-right and an
// independent playback button at bottom-left; the download/library action
// always occupies the same slot beside the title below.
func (a *App) videoPoster(h client.SearchHit, size func() float32, click func()) ui.Element {
	c := ui.Current()
	var open ui.Element
	ui.Box().Style(
		mygostyle.Width(func() mygostyle.Length { return mygostyle.Px(size()) }),
		mygostyle.Height(func() mygostyle.Length { return mygostyle.Px(size() * 9 / 16) }),
	).Group().Children(func() {
		open = ui.ButtonBase().Key("open").Label(h.Name).OnClick(click).Style(
			mygostyle.Width(mygostyle.Fill), mygostyle.Height(mygostyle.Fill),
			mygostyle.Radius(videoRadius), mygostyle.Cursor(mygostyle.CursorPointer),
		)
		open.Children(func() {
			widgets.Cover{
				HoldArt: a.holdArt, ArtKey: artKey, Placeholder: hitPalette(h).Bg,
				Size: ui.Untrack(size), Wide: true, Radius: videoRadius, Color: 1, Border: lightCoverBorder(),
			}.ShowArtwork(func() (string, int) {
				return h.ArtworkURL, a.tileArtPixels(c, size())
			}).Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(mygostyle.Fill))
			videoTimecode(a.songLength(h.DurationMS), false)
		})
		a.videoPosterPlayButton(h.ID, false, func() { a.playVideoHit(h) })
	})
	return open
}

func videoTimecode(length string, compact bool) {
	if length == "" {
		return
	}
	inset, height, font := float32(10), float32(21), float32(12)
	if compact {
		inset, height, font = 4, 16, 10
	}
	ui.Row().Key("timecode").Style(
		mygostyle.Position(mygostyle.Absolute), mygostyle.Right(inset), mygostyle.Bottom(inset),
		mygostyle.Background(mygostyle.RGBA(0, 0, 0, .74)), mygostyle.Radius(5),
		mygostyle.Height(height), mygostyle.PaddingX(6), mygostyle.Align(mygostyle.Center),
	).PassThrough(true).Children(func() {
		ui.Text(length).Style(mygostyle.FontSize(font), mygostyle.FontFeatures("tnum"),
			mygostyle.SingleLine(true), mygostyle.TextColor(mygostyle.RGB(255, 255, 255)))
	})
}

func videoCaption(h client.SearchHit, subtitle func() string, action func()) {
	ui.Row().Key("caption").Style(
		mygostyle.Height(videoCaptionHeight), mygostyle.Align(mygostyle.Center), mygostyle.Gap(6),
	).Children(func() {
		ui.Column().Style(mygostyle.Grow(1), mygostyle.Shrink(1), mygostyle.MinWidth(0), mygostyle.Gap(2)).Children(func() {
			ui.Row().Style(mygostyle.Gap(6), mygostyle.Align(mygostyle.Center)).Children(func() {
				tileTitle(h.Name, 1).Style(mygostyle.FontSize(14), mygostyle.Shrink(1))
				if h.ContentRating == "explicit" {
					explicitBadge()
				}
			})
			ui.Text(subtitle).Style(appleTileSubtitle, mygostyle.FixedLineHeight(tileSubLineH), mygostyle.TextColor(adaptiveInk.Muted))
		})
		action()
	})
}

func videoSkeleton(slot int, size func() float32) {
	ui.Column().Key(slot).Style(
		mygostyle.Width(func() mygostyle.Length { return mygostyle.Px(size()) }), mygostyle.Gap(videoCaptionGap),
	).Children(func() {
		skeleton(1, 1).Style(mygostyle.Width(mygostyle.Fill), mygostyle.Radius(videoRadius),
			mygostyle.Height(func() mygostyle.Length { return mygostyle.Px(size() * 9 / 16) }))
		ui.Row().Style(mygostyle.Height(videoCaptionHeight), mygostyle.Align(mygostyle.Center)).Children(func() {
			ui.Column().Style(mygostyle.Grow(1), mygostyle.Gap(8)).Children(func() {
				skeleton(1, 11).Style(mygostyle.Width(func() mygostyle.Length { return mygostyle.Px(size() * .58) }))
				skeleton(1, 9).Style(mygostyle.Width(func() mygostyle.Length { return mygostyle.Px(size() * .38) }))
			})
			skeleton(tileControlSize, tileControlSize).Style(mygostyle.Radius(radiusFull))
		})
	})
}

func (a *App) videoSearchTile(h client.SearchHit, live func() client.SearchHit, key string, size func() float32, inArtistLayer, motion bool) {
	hk := a.hitKey(h)
	card := ui.Column().Key(key).Style(
		mygostyle.Width(func() mygostyle.Length { return mygostyle.Px(size()) }), mygostyle.Gap(videoCaptionGap),
	)
	if motion && inArtistLayer {
		card.Style(a.artistHitMotion())
	} else if motion {
		card.Style(a.hitMotion())
	}
	card.Children(func() {
		selected := func() bool { return a.sig.searchSelIdx.Is(hk) && a.sig.artistActive.Get() == inArtistLayer }
		isRoving := func() bool { return a.sig.rovingHitIdx.Is(hk) && a.sig.artistActive.Get() == inArtistLayer }
		var open ui.Element
		openClick := func() {
			a.rememberSearchDetailReturn(hk, inArtistLayer, open.FocusVisible())
			a.actOnVideo(ui.Untrack(live))
		}
		actionClick := func() {
			a.rememberSearchDetailReturn(hk, inArtistLayer, open.FocusVisible())
			a.actOnVideoDownload(ui.Untrack(live))
		}
		open = a.videoPoster(h, size, openClick).FocusRing(false)
		if sub := a.tileLine(h); sub != "" {
			open.Description(sub)
		}
		a.bindSearchHitCard(inArtistLayer, hk, open, card, selected, isRoving)
		focusRingWhen(open, videoRadius, func() bool {
			if !selected() {
				return false
			}
			_ = a.sig.fly.Get()
			return a.keyedRing() && open.Focused()
		})
		state := ui.NewMemo(func() tileControlKey {
			_ = a.sig.revJobStatus.Get()
			_ = a.sig.revRecords.Get()
			mark, _ := a.Store.HitMark(live())
			start, starting := a.Store.Search.Starting[hk]
			return tileControlKey{mark: mark, wait: a.waited(starting, start)}
		})
		videoCaption(h, func() string {
			if state.Get().mark == store.MarkDone {
				if spec := a.savedVideoText(h.ID, a.Store.HitRecord(live())); spec != "" {
					return videoFacts(h.ArtistName, spec)
				}
			}
			return a.tileLine(h)
		}, func() {
			label := func() string {
				switch st := state.Get(); {
				case st.mark == store.MarkDone:
					return locales.TileInLibraryOpenLabel()
				case st.mark == store.MarkActive:
					return locales.TileInQueueOpenLabel()
				case st.mark == store.MarkPaused:
					return locales.TilePausedClickResumeTip()
				case st.wait:
					return locales.LinkStarting()
				default:
					return a.tileActionLabel(tileLabelDownload, h.Name)
				}
			}
			ui.ButtonBase().Key("action").TabStop(false).Label(label).Tooltip(label).OnClick(actionClick).Style(
				mygostyle.Width(tileControlSize), mygostyle.Height(tileControlSize), mygostyle.NoShrink(true),
				mygostyle.Radius(radiusFull), mygostyle.Background(adaptiveInk.Wash),
				mygostyle.Hover(mygostyle.Background(adaptiveInk.Track)), mygostyle.Cursor(mygostyle.CursorPointer),
				mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center),
			).Children(func() {
				ui.DynamicOn(state.Get, func(st tileControlKey) {
					ic, ink := icDown, adaptiveInk.Fg
					switch {
					case st.mark == store.MarkDone:
						ic, ink = icCheck, adaptiveInk.OK
					case st.mark == store.MarkPaused:
						ic = icPause
					case st.mark == store.MarkActive:
						ic, ink = icClock, adaptiveInk.Accent
					case st.wait:
						ui.Spinner().Style(mygostyle.FontSize(16), mygostyle.TextColor(adaptiveInk.Muted))
						return
					}
					ui.Icon(ic).Style(mygostyle.FontSize(18), mygostyle.TextColor(ink))
				})
			})
		})
	})
}

func (a *App) savedVideoText(id string, mark *domain.ResourceMark) string {
	if mark != nil && mark.File != nil {
		return a.videoFileText(&store.Record{VideoFile: mark.File}, nil)
	}
	_ = a.sig.revQueue.Get()
	ref := domain.ResourceRef{Kind: domain.ResourceMusicVideo, ID: id}
	r := a.Store.Queue.Find(ref)
	if r != nil && r.VideoFile != nil {
		return a.videoFileText(r, nil)
	}
	_ = a.sig.revJobStatus.Get()
	return a.videoFileText(r, a.Store.LastRun(ref))
}

// actOnVideo opens the music video preview detail page (or its existing
// download/library detail page when already active, paused, or saved) without
// silently starting a download on card body click.
func (a *App) actOnVideo(h client.SearchHit) {
	mark, job := a.Store.HitMark(h)
	switch mark {
	case store.MarkActive, store.MarkDone, store.MarkPaused:
		a.openVideoJob(h.ID, job, a.Store.HitRecord(h))
	default:
		a.openVideoPreview(h)
	}
}

// actOnVideoDownload handles the explicit download icon button on an MV card,
// enqueueing the download directly when not already active or completed.
func (a *App) actOnVideoDownload(h client.SearchHit) {
	mark, job := a.Store.HitMark(h)
	switch mark {
	case store.MarkActive, store.MarkDone:
		a.openVideoJob(h.ID, job, a.Store.HitRecord(h))
	default:
		if _, starting := a.Store.Search.Starting[a.hitKey(h)]; !starting {
			a.download(h)
		}
	}
}

func (a *App) openVideoPreview(h client.SearchHit) {
	account := ""
	if a.Screen == ScreenLibrary {
		account = a.appleLibraryAccount()
	}
	a.openVideoPreviewFor(h, account)
}

func (a *App) openVideoJob(id, job string, mark *domain.ResourceMark) {
	// Historical records may no longer have a run in the live snapshot.
	// Use the queue's fallback fetch rather than offering to re-download.
	r := &store.Record{Ref: domain.ResourceRef{Kind: domain.ResourceMusicVideo, ID: id}, ActiveJobID: job}
	if mark != nil {
		r.VideoFile = mark.File
		r.Paused = mark.Paused
		r.Rollup.State = mark.State
	}
	a.showDetails(r, nil, "")
}

// hitTile is an album's, a playlist's or an artist's tile: the cover large,
// its title and one line of facts under it. An album's cover opens its page
// and a playlist's downloads it, or opens the download a mark names; both
// carry the best quality and one control, which downloads it or says it is
// in the queue or the library (tileControl). An artist's opens its albums.
// bindSearchHitCard wires a result card's primary button into the single-stop
// roving tabindex group, real keyboard focus transfer, virtualized row reveal,
// and 2D grid navigation keys.
func (a *App) bindSearchHitCard(inArtistLayer bool, hk string, open, revealTarget ui.Element, isSelected, isRoving func() bool) {
	c := ui.Current()
	a.registerSearchHitEl(inArtistLayer, hk, open)
	a.bindGridKeys(open)
	open.TabStop(ui.Untrack(isRoving))
	ui.Effect(func() {
		open.TabStop(isRoving())
	})
	open.OnFocus(func(focused bool) {
		if !focused {
			if a.searchKeyed && !a.focusGrid && !a.resultsGridFocused() {
				a.searchKeyed = false
				a.syncSearchSel()
			}
			return
		}
		keyed := open.FocusVisible()
		if a.searchSel != hk {
			a.searchColAnchorSet = false
			a.searchSel = hk
			a.searchKeyed = keyed
			a.syncSearchSel()
			return
		}
		if a.searchKeyed != keyed {
			a.searchKeyed = keyed
			a.syncSearchSel()
		}
	})
	ui.Effect(func() {
		if !isSelected() {
			return
		}
		_ = a.sig.searchReveal.Get()
		_ = a.sig.gridFocusReq.Get()
		_ = a.sig.fly.Get()
		if a.artistFly.moving {
			return
		}
		if a.searchReveal {
			revealTarget.ScrollIntoView(ui.ScrollIntoViewOptions{})
			a.searchReveal = false
		}
		if a.focusGrid {
			a.focusGrid = false
			if a.inputSeq == a.gridFocusSeq && !c.FocusInOverlay() && (!open.Focused() || !open.FocusVisible()) {
				open.Focus(ui.FocusOptions{FocusVisible: true, PreventScroll: true})
			}
		}
	})
}

func (a *App) hitTile(h client.SearchHit, liveHit func() client.SearchHit, key string, size func() float32, inArtistLayer bool, withCardMotion bool) {
	hk, from := a.hitKey(h), a.hitFrom(h)
	round := h.Type == "artist"
	c := ui.Current()
	artPixels := func() int { return a.tileArtPixels(c, size()) }
	radius := float32(radiusCover)
	if round {
		radius = radiusFull
	}
	isSelected := func() bool {
		return a.sig.searchSelIdx.Is(hk) && a.sig.artistActive.Get() == inArtistLayer
	}
	isRoving := func() bool {
		return a.sig.rovingHitIdx.Is(hk) && a.sig.artistActive.Get() == inArtistLayer
	}

	tileAttrs := []mygostyle.Attr{
		mygostyle.Width(func() mygostyle.Length { return mygostyle.Px(size()) }),
		mygostyle.Gap(10),
	}
	if withCardMotion {
		if !inArtistLayer {
			tileAttrs = append(tileAttrs, a.hitMotion())
		} else {
			tileAttrs = append(tileAttrs, a.artistHitMotion())
		}
	}
	tile := ui.Column().Key(key).Style(tileAttrs...)
	tile.Children(func() {
		hover := ui.NewSignal(false)
		art := ui.Box().Key("art").Style(
			mygostyle.Width(func() mygostyle.Length { return mygostyle.Px(size()) }),
			mygostyle.Height(func() mygostyle.Length { return mygostyle.Px(size()) }),
		)
		art.OnHover(func(in bool) { hover.Set(in) })
		art.Children(func() {
			open := ui.ButtonBase().Key("open").Style(
				mygostyle.Width(func() mygostyle.Length { return mygostyle.Px(size()) }),
				mygostyle.Height(func() mygostyle.Length { return mygostyle.Px(size()) }),
				mygostyle.Radius(radius),
				mygostyle.Shadow(mygostyle.BoxShadow{X: 0, Y: 12, Blur: 28, Spread: -14, Color: mygostyle.RGBA(0, 0, 0, 0.5)}),
				mygostyle.Cursor(mygostyle.CursorPointer),
			).Label(h.Name).FocusRing(false)
			if sub := a.tileLine(h); sub != "" {
				open.Description(sub)
			}
			a.bindSearchHitCard(inArtistLayer, hk, open, open, isSelected, isRoving)

			focusRingWhen(open, radius, func() bool {
				if !isSelected() {
					return false
				}
				_ = a.sig.fly.Get()
				return a.keyedRing() && open.Focused()
			})

			open.OnClick(func() {
				cur := ui.Untrack(liveHit)
				switch cur.Type {
				case "artist":
					a.artistOpenedByKeys = open.FocusVisible()
					a.openArtist(cur, open.Bounds(), ui.Untrack(artPixels))
					a.Sync()
				case "album", "playlist":
					a.rememberSearchDetailReturn(hk, inArtistLayer, open.FocusVisible())
					a.openingFrom("hit:" + hk)
					a.OpenAlbum(cur)
				default:
					a.rememberSearchDetailReturn(hk, inArtistLayer, open.FocusVisible())
					a.openingFrom("hit:" + hk)
					a.openOrDownload(cur)
					a.Sync()
				}
			})

			// The cover flies, not the button: its shadow stays with the
			// screen, which fades it out and back in as the page comes and
			// goes, so the tile has it when the cover lands (flyCover).
			open.Children(func() {
				coverBorder := lightCoverBorder()
				cover := widgets.Cover{
					HoldArt:     a.holdArt,
					ArtKey:      artKey,
					Placeholder: hitPalette(h).Bg,
					Size:        ui.Untrack(size),
					Radius:      radius,
					Color:       1,
					Border:      coverBorder,
				}.ShowArtwork(func() (string, int) { return h.ArtworkURL, artPixels() }).Style(
					mygostyle.Width(mygostyle.Fill), mygostyle.Height(mygostyle.Fill),
				)
				if round {
					a.artistFlySource(cover, from, ui.Untrack(artPixels))
				} else {
					a.inScreen(ScreenHome, func() {
						a.flySourceCover(cover, from, radius, 1, 0, 0, coverBorder)
					})
				}
			})

			if round {
				return
			}
			ui.DynamicOn(func() string {
				return a.tileHints(liveHit(), size())
			}, func(hints string) {
				if hints == "" {
					return
				}
				hint := qualityHint(hints).Style(
					mygostyle.Position(mygostyle.Absolute),
					mygostyle.Left(8), mygostyle.Bottom(8),
					mygostyle.MaxWidth(func() mygostyle.Length {
						return mygostyle.Px(max(0, size()-tileControlSize-24))
					}),
				).PassThrough(true)
				a.inScreen(ScreenHome, func() {
					a.flySourceBadge(hint, from, partHint, func() ui.Element { return qualityHint(hints) })
				})
			})
			a.tileControlReactive(h, liveHit, func() bool { return hover.Get() || isSelected() }, nil, false)
		})

		textAttrs := []mygostyle.Attr{
			mygostyle.Height(tileTextBlockH),
			mygostyle.Gap(tileTextGap),
		}
		if round {
			textAttrs = append(textAttrs, mygostyle.Align(mygostyle.Center))
		}
		ui.Column().Style(textAttrs...).Children(func() {
			ui.Row().Style(
				mygostyle.Height(tileTitleLineH),
				mygostyle.Gap(6), mygostyle.Align(mygostyle.Center),
				mygostyle.MaxWidth(func() mygostyle.Length { return mygostyle.Px(size()) }),
			).Children(func() {
				tileTitle(hitName(h), 1).Style(mygostyle.Shrink(1))
				if h.ContentRating == "explicit" {
					explicitBadge()
				}
			})
			if sub := a.tileLine(h); sub != "" {
				ui.Text(sub).Style(
					mygostyle.FontSize(12), mygostyle.FixedLineHeight(tileSubLineH), mygostyle.TextColor(adaptiveInk.Muted),
					mygostyle.SingleLine(true), mygostyle.Ellipsis("…"),
					mygostyle.MaxWidth(func() mygostyle.Length { return mygostyle.Px(size()) }),
				)
			}
		})
	})
}

const (
	tileTitleLineH = 18
	tileSubLineH   = 17
	tileTextGap    = 3
	tileTextBlockH = tileTitleLineH + tileTextGap + tileSubLineH
)

// tileTitle is a tile's title under its cover, on up to lines lines.
func tileTitle(name string, lines int) ui.Element {
	if lines <= 1 {
		return ui.Text(name).Style(
			mygostyle.FontSize(13), mygostyle.FontWeight(600), mygostyle.FixedLineHeight(tileTitleLineH),
			mygostyle.Ellipsis("…"), mygostyle.SingleLine(true),
		)
	}
	return ui.Text(name).Style(
		mygostyle.FontSize(13), mygostyle.FontWeight(600), mygostyle.FixedLineHeight(tileTitleLineH),
		mygostyle.Ellipsis("…"), mygostyle.MaxLines(lines),
	)
}

// qualityHint is a tile's glass pill of its best quality.
func qualityHint(s string) ui.Element {
	return ui.Row().Style(mygostyle.Height(22), mygostyle.Padding(0, 8, 0, 8), mygostyle.Radius(radiusInner), mygostyle.Align(mygostyle.Center)).Material(glass.Glass{}).
		Children(func() { hintText(s, adaptiveInk.Fg) })
}

// hintText is what a quality hint says, in ink.
func hintText(s string, ink mygostyle.Color) ui.Element {
	return ui.Text(s).Style(mygostyle.FontSize(11), mygostyle.FontWeight(650), mygostyle.TextColor(ink), mygostyle.SingleLine(true), mygostyle.Ellipsis("…"), mygostyle.Shrink(1), mygostyle.MinWidth(0))
}

// tileControlSize is the round control in an album tile's corner.
const tileControlSize = 32

type tileControlKey struct {
	mark store.MarkState
	wait bool
}

// tileControlReactive is an album tile's one control, in its bottom corner: a
// download button that shows while the tile is pointed at or chosen; the
// queue's mark while a download of the album runs, which opens its page;
// the library's check, which turns into a download button while pointed at,
// to fetch the tracks missing from disk (those on disk are skipped).
func (a *App) tileControlReactive(h client.SearchHit, liveHit func() client.SearchHit, shown func() bool, openActive func(), tabStop bool) {
	s := a.Store
	hk, from := a.hitKey(h), a.hitFrom(h)

	pointed := ui.NewSignal(false)

	shownOp := ui.AnimateTo(func() float32 {
		_ = a.sig.revSearch.Get()
		_ = a.sig.revJobStatus.Get()
		_ = a.sig.revRecords.Get()
		mark, _ := s.HitMark(liveHit())
		_, starting := s.Search.Starting[hk]
		if mark != store.MarkNone || shown() || starting {
			return 1
		}
		if a.isTouch() {
			return 0.85
		}
		return 0
	}, ui.Animation{Duration: 120 * time.Millisecond, Ease: ui.EaseOut})

	checkAnim := ui.AnimateTo(func() float32 {
		_ = a.sig.revSearch.Get()
		_ = a.sig.revJobStatus.Get()
		_ = a.sig.revRecords.Get()
		mark, _ := s.HitMark(liveHit())
		if mark == store.MarkDone && !pointed.Get() {
			return 1
		}
		return 0
	}, ui.Animation{Duration: 120 * time.Millisecond, Ease: ui.EaseOut})

	partialText := func() string {
		_ = a.sig.revSearch.Get()
		_ = a.sig.revJobStatus.Get()
		_ = a.sig.revRecords.Get()
		if pointed.Get() {
			return ""
		}
		cur := liveHit()
		r := s.HitRecord(cur)
		if r == nil {
			return ""
		}
		if total := store.MarkTotal(r, cur.TrackCount); total > 0 && (r.WantedAll || cur.TrackCount > 0 || total > r.TracksDone) {
			return fmt.Sprintf("%d/%d", r.TracksDone, total)
		}
		return ""
	}

	ui.DynamicOn(func() tileControlKey {
		_ = a.sig.revSearch.Get()
		_ = a.sig.revJobStatus.Get()
		_ = a.sig.revRecords.Get()
		mark, _ := s.HitMark(liveHit())
		startedAt, starting := s.Search.Starting[hk]
		return tileControlKey{mark: mark, wait: a.waited(starting, startedAt)}
	}, func(ck tileControlKey) {
		look := markLook{ic: icDown, fg: adaptiveInk.Fg, glass: true}
		switch {
		case ck.wait:
			look.ic = nil
		case ck.mark == store.MarkActive:
			look = markLook{bg: adaptiveInk.Accent, fg: adaptiveInk.AccentInk, ic: icDown}
		case ck.mark == store.MarkPaused:
			look = markLook{bg: adaptiveInk.Raise2, fg: adaptiveInk.Fg, ic: icPause, interactive: true}
		case ck.mark == store.MarkPartial:
			look.interactive = true
		case ck.mark == store.MarkDone:
			look.interactive = true
			look.ok = adaptiveInk.OK
		default:
			look.interactive = true
		}

		attrs := []mygostyle.Attr{
			mygostyle.Height(tileControlSize), mygostyle.MinWidth(tileControlSize),
			mygostyle.Radius(radiusFull), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center),
			mygostyle.Position(mygostyle.Absolute), mygostyle.Right(8), mygostyle.Bottom(8),
			mygostyle.Cursor(mygostyle.CursorPointer),
			ui.LiveOpacity(shownOp),
		}
		if ck.mark == store.MarkPartial {
			attrs = append(attrs,
				mygostyle.PaddingX(func() float32 {
					if partialText() != "" {
						return 10
					}
					return 0
				}),
				mygostyle.Width(func() mygostyle.Length {
					if partialText() != "" {
						return mygostyle.Auto
					}
					return mygostyle.Px(tileControlSize)
				}),
			)
		} else {
			attrs = append(attrs, mygostyle.Width(tileControlSize))
		}

		b := ui.ButtonBase().Key("control").TabStop(tabStop).Style(attrs...).
			Hidden(func() bool { return shownOp.Get() < 0.01 }).
			Label(func() string {
				_ = a.sig.revSearch.Get()
				_ = a.sig.revJobStatus.Get()
				_ = a.sig.revRecords.Get()
				switch {
				case ck.wait:
					return a.tileActionLabel(tileLabelStarting, h.Name)
				case ck.mark == store.MarkActive:
					return a.tileActionLabel(tileLabelInQueue, h.Name)
				case ck.mark == store.MarkPaused:
					return a.tileActionLabel(tileLabelPaused, h.Name)
				case ck.mark == store.MarkPartial:
					cur := liveHit()
					r := s.HitRecord(cur)
					done, total := 0, cur.TrackCount
					if r != nil {
						done, total = r.TracksDone, store.MarkTotal(r, cur.TrackCount)
					}
					return locales.TilePartialLabel(cur.Name, done, total)
				case ck.mark == store.MarkDone:
					return a.tileActionLabel(tileLabelInLibraryAgain, h.Name)
				default:
					return a.tileActionLabel(tileLabelDownload, h.Name)
				}
			}).
			Tooltip(func() string {
				_ = a.sig.revSearch.Get()
				_ = a.sig.revJobStatus.Get()
				_ = a.sig.revRecords.Get()
				switch ck.mark {
				case store.MarkActive:
					return locales.TileInQueue()
				case store.MarkPaused:
					return locales.TilePaused()
				case store.MarkPartial:
					if pointed.Get() {
						cur := liveHit()
						if r := s.HitRecord(cur); r != nil {
							return locales.TilePartialTip(r.TracksDone, store.MarkTotal(r, cur.TrackCount))
						}
					}
					return ""
				case store.MarkDone:
					if pointed.Get() {
						return locales.ActionDownloadAgain()
					}
					return ""
				default:
					return ""
				}
			})

		b.OnHover(func(in bool) { pointed.Set(in) })
		ui.OnCleanup(func() { pointed.Set(false) })
		look.style(b)

		a.inScreen(ScreenHome, func() {
			a.flySourceBadge(b, from, partMark, func() ui.Element {
				snap := look
				snap.op = shownOp.Peek()
				if ck.mark == store.MarkDone {
					snap.check = checkAnim.Peek()
				}
				if ck.mark == store.MarkPartial {
					snap.text = ui.Untrack(partialText)
				}
				return snap.copy()
			})
		})

		b.OnClick(func() {
			if _, starting := s.Search.Starting[hk]; starting {
				return
			}
			cur := ui.Untrack(liveHit)
			mark, _ := s.HitMark(cur)
			switch {
			case mark == store.MarkActive && (cur.Type == "album" || cur.Type == "playlist"):
				if openActive != nil {
					openActive()
					return
				}
				a.openingFrom("hit:" + hk)
				a.OpenAlbum(cur)
			case mark == store.MarkActive:
				a.openOrDownload(cur)
				a.Sync()
			default:
				a.download(cur)
				a.Sync()
			}
		})

		b.Children(func() {
			if ck.mark == store.MarkPartial {
				ui.Show(func() bool { return partialText() != "" }, func() {
					ui.Text(partialText).Style(
						mygostyle.Font(MonoFont), mygostyle.FontSize(11), mygostyle.FontWeight(700),
						mygostyle.FontFeatures("tnum"), mygostyle.TextColor(look.fg), mygostyle.SingleLine(true),
					)
				}, func() {
					ui.Icon(look.ic).Style(mygostyle.FontSize(15), mygostyle.TextColor(look.fg))
				})
			} else {
				look.glyph()
			}
			if ck.mark == store.MarkDone {
				ui.Show(func() bool { return checkAnim.Get() > 0.001 }, func() {
					ui.Box().Style(
						mygostyle.Position(mygostyle.Absolute),
						mygostyle.Top(0), mygostyle.Left(0), mygostyle.Right(0), mygostyle.Bottom(0),
						mygostyle.Radius(radiusFull), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center),
						mygostyle.Background(look.ok),
						mygostyle.Shadow(mygostyle.BoxShadow{X: 0, Y: 2, Blur: 6, Spread: 0, Color: mygostyle.RGBA(0, 0, 0, 0.3)}),
						ui.LiveOpacity(checkAnim),
					).Children(func() {
						ui.Icon(icCheck).Style(mygostyle.FontSize(15), mygostyle.TextColor(mygostyle.RGB(255, 255, 255)))
					})
				})
			}
		})
	})
}

// tileCorner is the round control in a tile's bottom corner, over its
// cover.
func tileCorner() ui.Element {
	return ui.ButtonBase().Key("control").Style(
		mygostyle.Width(tileControlSize), mygostyle.Height(tileControlSize),
		mygostyle.Radius(radiusFull), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center),
		mygostyle.Position(mygostyle.Absolute), mygostyle.Right(8), mygostyle.Bottom(8),
	)
}

// markLook is how a tile's control looks: on glass, interactive while it
// is a button, or on bg with a shadow; its glyph, ic or a wait's ellipsis,
// in fg; and how opaque it is.
type markLook struct {
	bg                 mygostyle.Color
	glass, interactive bool
	ic                 *ui.SVG
	text               string
	fg                 mygostyle.Color
	op                 float32
	// check is how much an album in the library shows its check over the
	// button, on ok.
	check float32
	ok    mygostyle.Color
}

// show styles b as m looks and sets how opaque it is: shown, at once, or
// hidden where it waits for the pointer (wait).
func (m *markLook) show(b ui.Element, shown, wait bool) {
	m.style(b)
	m.op = 1
	if wait && !shown {
		m.op = 0
	}
	b.Style(ui.LiveOpacity(m.op)).Hidden(m.op < 0.01)
}

// fill draws m's glyph and check in b.
func (m markLook) fill(b ui.Element) {
	b.Children(func() {
		m.glyph()
		m.doneCheck()
	})
}

func (m markLook) style(el ui.Element) {
	if m.glass {
		el.Material(glass.Glass{Interactive: m.interactive})
		return
	}
	el.Style(
		mygostyle.Background(m.bg),
		mygostyle.Shadow(mygostyle.BoxShadow{X: 0, Y: 2, Blur: 6, Spread: 0, Color: mygostyle.RGBA(0, 0, 0, 0.3)}),
	)
}

func (m markLook) glyph() {
	if m.text != "" {
		mono(m.text, 11).Style(mygostyle.FontWeight(700), mygostyle.TextColor(m.fg), mygostyle.SingleLine(true))
		return
	}
	if m.ic == nil {
		ui.Text("…").Style(mygostyle.FontSize(13), mygostyle.FontWeight(700), mygostyle.TextColor(m.fg))
		return
	}
	ui.Icon(m.ic).Style(mygostyle.FontSize(15), mygostyle.TextColor(m.fg))
}

// doneCheck is the check of an album in the library, as much as it shows,
// over the control.
func (m markLook) doneCheck() {
	if m.check <= 0.001 {
		return
	}
	ui.Box().Style(
		mygostyle.Position(mygostyle.Absolute),
		mygostyle.Top(0), mygostyle.Left(0), mygostyle.Right(0), mygostyle.Bottom(0),
		mygostyle.Radius(radiusFull), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center),
		mygostyle.Background(m.ok),
		mygostyle.Shadow(mygostyle.BoxShadow{X: 0, Y: 2, Blur: 6, Spread: 0, Color: mygostyle.RGBA(0, 0, 0, 0.3)}),
		mygostyle.Opacity(m.check),
	).Children(func() {
		ui.Icon(icCheck).Style(mygostyle.FontSize(15), mygostyle.TextColor(mygostyle.RGB(255, 255, 255)))
	})
}

// copy builds the control again as it looks, for the flight to carry.
func (m markLook) copy() ui.Element {
	attrs := []mygostyle.Attr{
		mygostyle.Height(tileControlSize), mygostyle.MinWidth(tileControlSize),
		mygostyle.Radius(radiusFull), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center),
		mygostyle.Opacity(m.op),
	}
	if m.text != "" {
		attrs = append(attrs, mygostyle.PaddingX(9))
	} else {
		attrs = append(attrs, mygostyle.Width(tileControlSize))
	}
	el := ui.Box().Style(attrs...)
	// When the opaque done-check overlay completely covers the control, skip
	// the underlying glass pill and download arrow so fading the flying badge
	// never bleeds the hidden arrow through the green check.
	if m.check < 0.999 {
		m.style(el)
	}
	el.Children(func() {
		if m.check < 0.999 {
			m.glyph()
		}
		m.doneCheck()
	})
	return el
}

// songGrid lays songs out as cards, rows filling width, split into the same
// 3-band single-layer block blur structure as tileGrid (shared Overview rows,
// viewport-visible near-extra block blurred as 1 layer on exit, and off-screen
// far-extra unmounting at 0 ms).
func (a *App) songGrid(group string, hits func() []client.SearchHit, skelCount func() int, width func() float32, inArtistLayer bool, stageExiting *ui.Signal[bool]) {
	cw := func() float32 {
		w := width()
		return gridCellWidth(w, songGap, songColumns(w))
	}
	skelN := func() int {
		if skelCount == nil {
			return 0
		}
		return skelCount()
	}
	headCount := func() int {
		xs := hits()
		if inArtistLayer {
			return len(xs)
		}
		return min(len(xs), overviewCount(group, width()))
	}
	nearEnd := func() int {
		xs := hits()
		if inArtistLayer {
			return len(xs)
		}
		hc := headCount()
		return min(len(xs), hc+songNearExtraRows*songColumns(width()))
	}

	renderRow := func(rowKey string, rowHits func() []client.SearchHit, extraAttr mygostyle.Attr, withCardMotion bool) {
		rowAttrs := []mygostyle.Attr{
			mygostyle.Width(func() mygostyle.Length { return mygostyle.Px(width()) }),
			mygostyle.Wrap(true), mygostyle.Gap(songGap),
		}
		if extraAttr != (mygostyle.Attr{}) {
			rowAttrs = append(rowAttrs, extraAttr)
		}
		ui.Row().Key(rowKey).Style(rowAttrs...).Children(func() {
			rowIdx := ui.NewMemoFunc(func() indexedHits {
				return a.indexHits(rowHits())
			}, indexedHitsEqual)
			rowKeys := ui.NewMemoFunc(func() []keyedHitKey {
				return rowIdx.Get().keys
			}, slices.Equal)
			ui.For(rowKeys.Get, func(it keyedHitKey) string {
				return group + ":" + it.key + "\x00" + it.url
			}, func(it keyedHitKey) {
				if ih, ok := ui.Untrack(rowIdx.Get).byKey[it.key]; ok {
					h := ih.hit
					liveHit := func() client.SearchHit {
						if cur, ok := rowIdx.Get().byKey[it.key]; ok {
							return cur.hit
						}
						return h
					}
					a.songCard(h, liveHit, group+":"+it.key, cw, inArtistLayer, withCardMotion)
				}
			})
		})
	}

	songColsFn := func() int { return songColumns(width()) }
	songRowHeightFn := func() float32 { return songHeight }
	renderVirtualSong := func(h client.SearchHit, liveHit func() client.SearchHit, itemKey string) {
		a.songCard(h, liveHit, itemKey, cw, inArtistLayer, false)
	}

	renderSkelBlock := func(blockKey string, countFn func() int, withBlockMotion bool) {
		ui.Show(func() bool { return countFn() > 0 }, func() {
			blockAttrs := []mygostyle.Attr{
				mygostyle.Width(func() mygostyle.Length { return mygostyle.Px(width()) }),
				mygostyle.Wrap(true), mygostyle.Gap(songGap),
			}
			if withBlockMotion {
				blockAttrs = append(blockAttrs, a.skeletonBlockMotion())
			}
			ui.Row().Key(blockKey).Style(blockAttrs...).Children(func() {
				ui.DynamicOn(countFn, func(n int) {
					for i := range n {
						a.skeletonSongCard(i+1, cw)
					}
				})
			})
		})
	}

	headSkelCount := func() int {
		if len(hits()) > 0 {
			return 0
		}
		return skelN()
	}
	hasNearExtra := func() bool {
		return !inArtistLayer && nearEnd() > headCount()
	}
	extraSkelCount := func() int {
		if len(hits()) == 0 || hasNearExtra() {
			return 0
		}
		return skelN()
	}
	farSkelCount := func() int {
		if len(hits()) == 0 || !hasNearExtra() {
			return 0
		}
		return skelN()
	}

	ui.Column().Style(
		mygostyle.Width(func() mygostyle.Length { return mygostyle.Px(width()) }),
		mygostyle.Gap(songGap),
	).Children(func() {
		visibleAttrs := []mygostyle.Attr{
			mygostyle.Width(func() mygostyle.Length { return mygostyle.Px(width()) }),
			mygostyle.Gap(songGap),
		}
		if !inArtistLayer {
			visibleAttrs = append(visibleAttrs, a.stageBlurOutMotion(stageExiting))
		}
		ui.Column().Key("visible").Style(visibleAttrs...).Children(func() {
			renderSkelBlock("head-sk", headSkelCount, true)
			ui.Show(func() bool { return headCount() > 0 }, func() {
				renderRow("head-row", func() []client.SearchHit {
					return sliceHits(hits(), 0, headCount())
				}, a.headRowEnterMotion(inArtistLayer), true)
			})
			ui.Show(hasNearExtra, func() {
				renderRow("near-extra", func() []client.SearchHit {
					return sliceHits(hits(), headCount(), nearEnd())
				}, a.nearExtraMotion(), false)
			})
			renderSkelBlock("extra-sk", extraSkelCount, true)
		})
		ui.Show(func() bool { return !inArtistLayer && len(hits()) > nearEnd() }, func() {
			a.virtualGridList("far-extra", group, func() []client.SearchHit {
				return sliceHits(hits(), nearEnd(), len(hits()))
			}, songColsFn, songRowHeightFn, songGap, songGap, width, mygostyle.Attr{}, false, renderVirtualSong)
		})
		renderSkelBlock("far-sk", farSkelCount, false)
	})
}

// songCard is a song: its cover, title, artist and album, and its mark or
// download button.
func (a *App) songCard(h client.SearchHit, liveHit func() client.SearchHit, key string, width func() float32, inArtistLayer bool, withCardMotion bool) {
	s := a.Store
	hk := a.hitKey(h)
	isSelected := func() bool {
		return a.sig.searchSelIdx.Is(hk) && a.sig.artistActive.Get() == inArtistLayer
	}
	isRoving := func() bool {
		return a.sig.rovingHitIdx.Is(hk) && a.sig.artistActive.Get() == inArtistLayer
	}

	cardAttrs := []mygostyle.Attr{
		stSongCardBase,
		mygostyle.Width(func() mygostyle.Length { return mygostyle.Px(width()) }),
	}
	if withCardMotion && !inArtistLayer {
		cardAttrs = append(cardAttrs, a.hitMotion())
	}
	card := ui.Row().Key(key).Style(cardAttrs...).Group()

	card.Children(func() {
		openBtn := ui.ButtonBase().Key("open").FocusRing(false).Style(
			mygostyle.Grow(1), mygostyle.Shrink(1), mygostyle.MinWidth(0),
			mygostyle.Gap(12), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Start),
			mygostyle.Cursor(mygostyle.CursorPointer),
		).Label(a.tileActionLabel(tileLabelOpen, h.Name))
		if sub := a.songLine(h); sub != "" {
			openBtn.Description(sub)
		}
		a.bindSearchHitCard(inArtistLayer, hk, openBtn, card, isSelected, isRoving)
		focusRingWhen(card, radiusTile, func() bool {
			if !isSelected() {
				return false
			}
			_ = a.sig.fly.Get()
			return a.keyedRing() && openBtn.Focused()
		})
		openBtn.OnClick(func() {
			a.openSongCard(ui.Untrack(liveHit), inArtistLayer, openBtn.FocusVisible())
		})
		palette := hitPalette(h)
		sleeve := a.recordSlip(card, palette)
		openBtn.Children(func() {
			coverBorder := lightCoverBorder()
			cover := widgets.Cover{
				ArtTemplate: h.ArtworkURL,
				ArtPx:       96,
				HoldArt:     a.holdArt,
				ArtKey:      artKey,
				Placeholder: palette.Bg,
				Size:        songHeight - 2*padTile,
				Radius:      radiusControl,
				Color:       1,
				Border:      coverBorder,
			}.Show()
			if sleeve != nil {
				cover.Style(ui.LivePose(sleeve))
			}
			a.inScreen(ScreenHome, func() {
				a.flySourceCover(cover, "song:"+hk, radiusControl, 1, 0, 0, coverBorder)
			})
			ui.Column().Style(mygostyle.Grow(1), mygostyle.Shrink(1), mygostyle.MinWidth(0), mygostyle.Gap(3)).Children(func() {
				ui.Row().Style(mygostyle.Gap(6), mygostyle.Align(mygostyle.Center)).Children(func() {
					// A lyric query can return several recordings with the same
					// title and excerpt. Keep the performer on the title line.
					ui.Text(func() string {
						cur := liveHit()
						if cur.LyricSnippet != "" && cur.ArtistName != "" {
							return cur.Name + " · " + cur.ArtistName
						}
						return cur.Name
					}).Style(mygostyle.FontSize(13), mygostyle.FontWeight(600), mygostyle.Ellipsis("…"), mygostyle.SingleLine(true), mygostyle.Shrink(1))
					if h.ContentRating == "explicit" {
						explicitBadge()
					}
				})
				ui.Text(func() string {
					cur := liveHit()
					if cur.LyricSnippet != "" {
						return "“" + cur.LyricSnippet + "”"
					}
					return a.songLine(cur)
				}).Style(mygostyle.FontSize(12), mygostyle.TextColor(adaptiveInk.Muted), mygostyle.Ellipsis("…"), mygostyle.SingleLine(true))
			})
		})

		a.playerSearch(h, sleeve)
		songState := func() (mark store.MarkState, job string, wait, startingOn bool) {
			_ = a.sig.revSearch.Get()
			_ = a.sig.revJobStatus.Get()
			_ = a.sig.revRecords.Get()
			mark, job = s.HitMark(liveHit())
			startedAt, startingOn := s.Search.Starting[hk]
			wait = a.waited(startingOn, startedAt)
			return mark, job, wait, startingOn
		}

		act := ui.ButtonBase().Key("action").TabStop(false).Style(
			mygostyle.Dynamic(func() mygostyle.Attr {
				if a.isPhone() {
					return mygostyle.Of(mygostyle.Width(38), mygostyle.Height(38))
				}
				return mygostyle.Of(mygostyle.Width(32), mygostyle.Height(32))
			}),
			mygostyle.Radius(radiusFull), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center),
			mygostyle.NoShrink(true), mygostyle.Cursor(mygostyle.CursorPointer),
			mygostyle.Background(func() mygostyle.Color {
				mark, _, wait, _ := songState()
				switch {
				case mark == store.MarkDone:
					return adaptiveInk.OK
				case mark == store.MarkActive:
					return adaptiveInk.Accent
				case wait:
					return adaptiveInk.Raise2
				default:
					return adaptiveInk.Raise2
				}
			}),
			mygostyle.When(func() bool {
				mark, _, wait, _ := songState()
				return mark != store.MarkDone && mark != store.MarkActive && !wait
			}, mygostyle.Hover(mygostyle.Background(adaptiveInk.Track))),
			ui.Animate(&ui.Transition{Animation: orderlist.OrderMotion, Colors: true}),
		).Label(func() string {
			mark, _, wait, _ := songState()
			switch {
			case mark == store.MarkDone:
				return locales.TileInLibraryOpenLabel()
			case mark == store.MarkPaused:
				return a.tileActionLabel(tileLabelPaused, h.Name)
			case mark == store.MarkActive:
				return locales.TileInQueueOpenLabel()
			case wait:
				return locales.LinkStarting()
			default:
				return a.tileActionLabel(tileLabelDownload, h.Name)
			}
		}).Tooltip(func() string {
			mark, _, wait, _ := songState()
			switch {
			case mark == store.MarkDone:
				return locales.TileInLibrary()
			case mark == store.MarkPaused:
				return locales.TilePausedClickResumeTip()
			case mark == store.MarkActive:
				return locales.TileInQueue()
			case wait:
				return locales.LinkStarting()
			default:
				return locales.ActionDownload()
			}
		})
		act.OnClick(func() {
			cur := ui.Untrack(liveHit)
			mark, job := s.HitMark(cur)
			_, startingOn := s.Search.Starting[hk]
			switch {
			case mark == store.MarkDone:
				a.openingFrom("song:" + hk)
				a.openSongPlace(cur, job)
			case mark == store.MarkPaused:
				a.download(cur)
				a.Sync()
			case mark == store.MarkActive:
				a.openingFrom("song:" + hk)
				a.OpenJob(job)
			default:
				if !startingOn {
					a.download(cur)
					a.Sync()
				}
			}
		})
		act.Children(func() {
			ui.Show(func() bool {
				mark, _, wait, _ := songState()
				return mark != store.MarkDone && mark != store.MarkPaused && mark != store.MarkActive && wait
			}, func() {
				ui.Text("…").Style(mygostyle.FontSize(13), mygostyle.FontWeight(700), mygostyle.TextColor(adaptiveInk.Muted))
			}, func() {
				ui.Icon(func() *ui.SVG {
					mark, _, _, _ := songState()
					switch mark {
					case store.MarkDone:
						return icCheck
					case store.MarkPaused:
						return icPause
					default:
						return icDown
					}
				}).Style(
					mygostyle.FontSize(15),
					mygostyle.TextColor(func() mygostyle.Color {
						mark, _, _, _ := songState()
						switch mark {
						case store.MarkDone:
							return mygostyle.RGB(255, 255, 255)
						case store.MarkActive:
							return adaptiveInk.AccentInk
						default:
							return adaptiveInk.Fg
						}
					}),
				)
			})
		})
	})
}

func explicitBadge() ui.Element {
	return ui.Box().Style(
		mygostyle.Width(15), mygostyle.Height(15),
		mygostyle.Radius(radiusInner), mygostyle.Background(adaptiveInk.Faint.Alpha(0.35)),
		mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center),
	).Children(func() {
		ui.Text("E").Style(mygostyle.FontSize(9.5), mygostyle.FontWeight(700), mygostyle.TextColor(adaptiveInk.Fg))
	})
}

// tileFacts is a tile's line of facts: an album's artist and year, an
// artist's genre.
func tileFacts(h client.SearchHit) []string {
	var out []string
	if h.Type == "artist" {
		if h.Genre != "" {
			out = append(out, h.Genre)
		}
		return out
	}
	if h.ArtistName != "" {
		out = append(out, h.ArtistName)
	}
	if h.Type == "album" {
		if label := releaseKindBadge(h); label != "" {
			out = append(out, label)
		}
	}
	if len(h.ReleaseDate) >= 4 {
		out = append(out, h.ReleaseDate[:4])
	}
	return out
}

// releaseKindBadge returns a concise release-type tag for an album tile.
// When the backend provided the native Apple Music shelf (ReleaseKind), it
// takes precedence over title-suffix heuristics so Live albums, Compilations,
// Appears On and un-hyphenated EPs (e.g. "ninelie EP") are labeled accurately.
func releaseKindBadge(h client.SearchHit) string {
	switch h.ReleaseKind {
	case domain.ArtistIncludeAlbums:
		return ""
	case domain.ArtistIncludeSingles:
		if kind, _ := store.AlbumKind(h.Name); kind == "EP" {
			return locales.KindEP()
		}
		if strings.HasSuffix(strings.ToLower(strings.TrimSpace(h.Name)), " ep") {
			return locales.KindEP()
		}
		return locales.KindSingle()
	case domain.ArtistIncludeLive:
		return locales.KindLive()
	case domain.ArtistIncludeCompilations:
		return locales.KindCompilation()
	case domain.ArtistIncludeAppearsOn:
		// Appears On only renders inside its dedicated shelf and already carries
		// the primary artist name, so repeating "Appears On" truncates the year.
		return ""
	}
	if kind, _ := store.AlbumKind(h.Name); kind != "Album" {
		return locales.MediaKind(kind)
	}
	return ""
}

// hitName is what a hit is called: an album's title without its kind's
// suffix (store.AlbumKind), as everywhere else.
func hitName(h client.SearchHit) string {
	if h.Type == "album" {
		_, name := store.AlbumKind(h.Name)
		return name
	}
	return h.Name
}

// hitFacts is a song card's line of facts: its artist, album and length.
func hitFacts(h client.SearchHit) []string {
	var out []string
	_, album := store.AlbumKind(h.AlbumName)
	for _, v := range []string{h.ArtistName, album} {
		if v != "" {
			out = append(out, v)
		}
	}
	if h.DurationMS > 0 {
		out = append(out, format.Duration(time.Duration(h.DurationMS)*time.Millisecond))
	}
	return out
}

// qualityHints names what a hit's audio traits promise, best lossless
// first, then Atmos, as the web console does.
func qualityHints(traits []string) []string {
	has := map[string]bool{}
	for _, t := range traits {
		has[t] = true
	}
	var out []string
	switch {
	case has["hi-res-lossless"]:
		out = append(out, "Hi-Res Lossless")
	case has["lossless"]:
		out = append(out, "Lossless")
	}
	if has["atmos"] {
		out = append(out, "Dolby Atmos")
	}
	return out
}

func localizeQualityHint(h string) string {
	switch h {
	case "Hi-Res Lossless":
		return locales.QualityHiResLossless()
	case "Lossless":
		return locales.QualityLossless()
	case "Dolby Atmos":
		return locales.QualityDolbyAtmos()
	default:
		return h
	}
}

// shortHints is the chip on a tile's cover: the best quality in short, and
// Atmos beside it on a tile wide enough.
func shortHints(traits []string, size float32) string {
	hints := qualityHints(traits)
	if len(hints) > 1 && size < 180 {
		hints = hints[:1]
	}
	for i, h := range hints {
		switch h {
		case "Hi-Res Lossless":
			hints[i] = locales.QualityHiRes()
		case "Lossless":
			hints[i] = locales.QualityLossless()
		case "Dolby Atmos":
			hints[i] = locales.QualityAtmos()
		}
	}
	return strings.Join(hints, " · ")
}

func hitPalette(h client.SearchHit) Palette {
	return ParsePalette(h.ArtworkBgColor, h.ArtworkTextColor1, h.ArtworkTextColor2, h.ArtworkTextColor3, h.ArtworkTextColor4)
}

// skeletonMoreRows is how many placeholder rows a focused search subtab shows
// while its next page loads.
func skeletonMoreRows(g string) int {
	if isSongRowGroup(g) {
		return 4
	}
	return 2
}

// skeletonMoreHeight estimates the vertical height of the trailing skeleton
// rows at width so auto-pagination triggers at the same real-content threshold.
func skeletonMoreHeight(g string, width float32) float32 {
	rows := float32(skeletonMoreRows(g))
	if g == "music-videos" {
		w := gridCellWidth(width, tileGap, groupColumns(g, width))
		return rows*(w*9/16+videoCaptionGap+videoCaptionHeight) + (rows-1)*24
	}
	if isSongRowGroup(g) {
		return rows*songHeight + (rows-1)*songGap
	}
	sz := tileSize(width)
	return rows*(sz+10+tileTextBlockH) + (rows-1)*24 + 10
}

func (a *App) skeletonTileCard(slot int, round bool, sizeFn func() float32) {
	radius := float32(radiusCover)
	if round {
		radius = radiusFull
	}
	titleFrac := float32(0.58 + float64((slot*17)%22)/100.0)
	subFrac := float32(0.38 + float64((slot*23)%18)/100.0)
	tileAttrs := []mygostyle.Attr{
		mygostyle.Width(func() mygostyle.Length { return mygostyle.Px(sizeFn()) }),
		mygostyle.Gap(10),
	}
	textAttrs := []mygostyle.Attr{
		mygostyle.Height(tileTextBlockH),
		mygostyle.Gap(tileTextGap),
	}
	if round {
		tileAttrs = append(tileAttrs, mygostyle.Align(mygostyle.Center))
		textAttrs = append(textAttrs, mygostyle.Align(mygostyle.Center))
	}
	ui.Column().Key(slot).Style(tileAttrs...).Children(func() {
		skeleton(1, 1).Style(
			mygostyle.Width(func() mygostyle.Length { return mygostyle.Px(sizeFn()) }),
			mygostyle.Height(func() mygostyle.Length { return mygostyle.Px(sizeFn()) }),
			mygostyle.Radius(radius),
		)
		ui.Column().Style(textAttrs...).Children(func() {
			ui.Row().Style(
				mygostyle.Height(tileTitleLineH),
				mygostyle.Align(mygostyle.Center),
			).Children(func() {
				skeleton(1, 10).Style(
					mygostyle.Width(func() mygostyle.Length { return mygostyle.Px(sizeFn() * titleFrac) }),
				)
			})
			if !round {
				ui.Row().Style(
					mygostyle.Height(tileSubLineH),
					mygostyle.Align(mygostyle.Center),
				).Children(func() {
					skeleton(1, 8).Style(
						mygostyle.Width(func() mygostyle.Length { return mygostyle.Px(sizeFn() * subFrac) }),
					)
				})
			}
		})
	})
}

func (a *App) skeletonSongCard(slot int, cwFn func() float32) {
	cardAttrs := []mygostyle.Attr{
		mygostyle.Width(func() mygostyle.Length { return mygostyle.Px(cwFn()) }),
		mygostyle.Height(songHeight), mygostyle.Padding(padTile),
		mygostyle.Gap(12), mygostyle.Radius(radiusTile), mygostyle.Align(mygostyle.Center),
		mygostyle.Background(adaptiveInk.Wash),
	}
	ui.Row().Key(slot).Style(cardAttrs...).Children(func() {
		skeleton(songHeight-2*padTile, songHeight-2*padTile).Style(mygostyle.Radius(radiusControl))
		ui.Column().Style(mygostyle.Grow(1), mygostyle.Shrink(1), mygostyle.MinWidth(0), mygostyle.Gap(8)).Children(func() {
			skeleton(float32(110+(slot*37)%60), 10).Style(mygostyle.MaxWidth(mygostyle.Percent(100)))
			skeleton(float32(150+(slot*53)%70), 8).Style(mygostyle.MaxWidth(mygostyle.Percent(100)))
		})
	})
}

// catalogAlbumURL builds a canonical Apple Music album URL when storefront and
// albumID are present, preserving storefront without leaking a track URL onto
// AlbumPage.Hit.URL.
func catalogAlbumURL(storefront, albumID string) string {
	sf := strings.ToLower(strings.TrimSpace(storefront))
	if len(sf) != 2 || sf[0] < 'a' || sf[0] > 'z' || sf[1] < 'a' || sf[1] > 'z' || albumID == "" {
		return ""
	}
	return "https://music.apple.com/" + sf + "/album/" + albumID
}

func (a *App) songAlbumHit(h client.SearchHit, albumID, sf string, r *domain.ResourceMark) client.SearchHit {
	if sf == "" && a.Store.Search.Result != nil {
		sf = a.Store.Search.Result.Storefront
	}
	return client.SearchHit{
		Type: "album", ID: albumID, URL: catalogAlbumURL(sf, albumID),
		Name: firstNonEmptyStr(h.AlbumName, h.Name), ArtistName: h.ArtistName, ArtistID: h.ArtistID,
		ArtistCredits: h.ArtistCredits, ArtworkURL: h.ArtworkURL,
		ArtworkBgColor: h.ArtworkBgColor, ArtworkTextColor1: h.ArtworkTextColor1, ArtworkTextColor2: h.ArtworkTextColor2,
		ArtworkTextColor3: h.ArtworkTextColor3, ArtworkTextColor4: h.ArtworkTextColor4, Resource: r,
	}
}

// openSongCard opens a song card's active job, downloaded place, or
// parent album page when its metadata or URL carries an album id, else downloads it.
func (a *App) openSongCard(h client.SearchHit, inArtistLayer, byKeys bool) {
	hk := a.hitKey(h)
	mark, job := a.Store.HitMark(h)
	a.rememberSearchDetailReturn(hk, inArtistLayer, byKeys)
	a.openingFrom("song:" + hk)
	defer a.Sync()
	switch mark {
	case store.MarkActive:
		if job != "" {
			a.OpenJob(job)
			return
		}
	case store.MarkDone:
		a.openSongPlace(h, job)
		return
	}
	albumID, sf := h.AlbumID, store.LinkStorefront(h.URL)
	if u, err := ampapi.ParseURL(h.URL, "album"); err == nil && u.Type == ampapi.TypeAlbum && u.ID != "" {
		albumID = cmp.Or(albumID, u.ID)
		sf = cmp.Or(u.Storefront, sf)
	}
	if albumID != "" {
		a.OpenAlbum(a.songAlbumHit(h, albumID, sf, nil))
		return
	}
	a.download(h)
}

// openSongPlace opens what a song in the library opens: the run this app
// finished for it, else its album's page.
func (a *App) openSongPlace(h client.SearchHit, job string) {
	if job != "" {
		a.OpenJob(job)
		return
	}
	if r := a.Store.HitRecord(h); r != nil {
		switch r.Kind {
		case domain.ResourceAlbum:
			a.OpenAlbum(a.songAlbumHit(h, r.ID, store.LinkStorefront(h.URL), r))
		}
	}
}
