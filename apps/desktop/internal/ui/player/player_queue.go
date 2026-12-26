package player

import (
	"fmt"
	"strconv"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/listening"
	"amdl/apps/desktop/internal/store"
	uitheme "amdl/apps/desktop/internal/ui/theme"
	"amdl/apps/desktop/internal/ui/uikit"
	"amdl/apps/desktop/locales"
	"amdl/internal/format"
)

type queueEntryKey struct {
	index                                  int
	entry, id, title, artist, album, cover string
	duration                               time.Duration
}

type queueEntry struct {
	index int
	track listening.Track
}

func (e queueEntry) key() queueEntryKey {
	return queueEntryKey{e.index, e.track.Entry, e.track.ID, e.track.Title, e.track.Artist, e.track.Album, e.track.Cover, e.track.Duration}
}

type queueRowsOpts struct {
	initialFocus  bool
	initialKeyed  bool
	initialTabSeq uint64
	trapTab       bool
	inputSeq      func() uint64
	tabSeq        func() uint64
	lastTabShift  func() bool
	isOpen        func() bool
}

// Both views address occurrences, not catalog IDs: a song can be queued twice.
func (p *Playback) queueRows(pitch float32, index func() int, opts queueRowsOpts, draw func(ui.Element, queueEntry, func() bool)) ui.Element {
	list := ui.NewMemoFunc(func() []queueEntry {
		q := p.Order.Get()
		items := make([]queueEntry, len(q))
		for i, t := range q {
			items[i] = queueEntry{i, t}
		}
		return items
	}, nil)
	curSeq := func() uint64 {
		if opts.inputSeq != nil {
			return opts.inputSeq()
		}
		return 0
	}
	stillOpen := func() bool {
		return opts.isOpen == nil || opts.isOpen()
	}
	rowEls := map[int]ui.Element{}
	keptIdx := -1
	pendingFocus := -1
	pendingKeyed := false
	var pendingSeq uint64
	var rows *ui.ListElement[queueEntry, queueEntryKey]
	keepFn := func() []int {
		if keptIdx >= 0 && keptIdx < len(p.Order.Peek()) {
			return []int{keptIdx}
		}
		return nil
	}
	focusRow := func(target int, keyed bool) {
		n := len(p.Order.Peek())
		if n == 0 {
			return
		}
		target = min(max(target, 0), n-1)
		keptIdx = target
		if rows != nil {
			rows.Keep(keepFn)
			rows.ScrollTo(target, 0)
		}
		if el, ok := rowEls[target]; ok && el.Valid() {
			pendingFocus = -1
			el.Focus(ui.FocusOptions{PreventScroll: true, FocusVisible: keyed, NoRing: !keyed})
			return
		}
		pendingFocus = target
		pendingKeyed = keyed
		pendingSeq = curSeq()
	}
	rows = ui.List(list, queueEntry.key, func(e queueEntry, _ ui.ListRow) {
		active := func() bool { return e.index == index() }
		b := ui.ButtonBase().Key(fmt.Sprint("up-next-", e.index)).Label(e.track.Title).Group().Style(
			s.Height(pitch), s.Width(s.Fill), s.Justify(s.Start), s.Align(s.Center),
			s.Cursor(s.CursorPointer), s.Pressed(s.Opacity(.7)))
		rowEls[e.index] = b
		ui.OnCleanup(func() {
			if cur, ok := rowEls[e.index]; ok && cur == b {
				delete(rowEls, e.index)
			}
		})
		if pendingFocus == e.index {
			keyed := pendingKeyed
			wantSeq := pendingSeq
			pendingFocus = -1
			if curSeq() == wantSeq && stillOpen() {
				uikit.AfterNextFrame(func() {
					if curSeq() == wantSeq && stillOpen() && b.Valid() {
						b.Focus(ui.FocusOptions{PreventScroll: true, FocusVisible: keyed, NoRing: !keyed})
					}
				})
			}
		}
		b.OnKey(func(k ui.KeyEvent) bool {
			if opts.trapTab && k.Key == ui.KeyTab && k.Mods&^ui.Shift == 0 {
				if n := len(p.Order.Peek()); n > 0 {
					next := (e.index + 1) % n
					if k.Mods&ui.Shift != 0 {
						next = (e.index - 1 + n) % n
					}
					focusRow(next, true)
				}
				return true
			}
			if k.Mods != 0 {
				return false
			}
			switch k.Key {
			case ui.KeyDown:
				focusRow(e.index+1, true)
			case ui.KeyUp:
				focusRow(e.index-1, true)
			case ui.KeyHome:
				focusRow(0, true)
			case ui.KeyEnd:
				focusRow(len(p.Order.Peek())-1, true)
			case ui.KeyEnter:
				if active() {
					p.Toggle()
				} else {
					p.playFrom(e.index)
				}
			case ui.KeySpace:
				if !k.Repeat && p.Active() {
					p.Toggle()
				}
			default:
				return false
			}
			return true
		})
		b.OnClick(func() {
			if active() {
				p.Toggle()
			} else {
				p.playFrom(e.index)
			}
		})
		draw(b, e, active)
	}).EstimatedRowHeight(pitch)
	rows.Keep(keepFn)
	uikit.PrepareAppleRows(rows)
	ui.Watch(index, func(i, _ int) { rows.ScrollTo(i, s.Center) })
	if opts.initialFocus {
		wantTabSeq := opts.initialTabSeq
		uikit.AfterNextFrame(func() {
			if !stillOpen() || rows.FocusWithin() {
				return
			}
			n := len(p.Order.Peek())
			if n == 0 {
				return
			}
			target := ui.Untrack(index)
			if target < 0 || target >= n {
				target = 0
			}
			keyed := opts.initialKeyed
			if opts.tabSeq != nil {
				if steps := int(opts.tabSeq() - wantTabSeq); steps > 0 {
					keyed = true
					if opts.lastTabShift != nil && opts.lastTabShift() {
						target = (target - steps%n + n) % n
					} else {
						target = (target + steps) % n
					}
				}
			}
			focusRow(target, keyed)
		})
	}
	return rows.Style(s.Grow(1), s.MinHeight(0)).Element
}

const miniQueuePitch, miniQueueInset = 32, 6

func (p *Playback) miniQueueHeight() float32 {
	// Centering the current song needs an odd number of rows to avoid
	// clipping half a title at both ends.
	return 2*miniQueueInset + miniQueuePitch*float32(min(5, len(p.Order.Get())))
}

func (a View) miniQueueWithHeight(heightFn func() float32, keyed bool, openTabSeq uint64, isOpen func() bool) {
	p := a.Player()
	if heightFn == nil {
		heightFn = p.miniQueueHeight
	}
	miniCard().Key("player-mini-queue").Label(locales.PlayerQueue()).Style(
		s.Padding(miniQueueInset), s.MinHeight(0), s.Shrink(1),
		s.Height(func() s.Length { return s.Px(heightFn()) }),
	).Children(func() {
		index := ui.NewMemo(func() int { return p.Status.Get().Index })
		numberWidth := ui.NewMemo(func() s.Length {
			return s.Px(7 * float32(max(2, len(strconv.Itoa(len(p.Order.Get()))))))
		})
		rows := p.queueRows(miniQueuePitch, index.Get, queueRowsOpts{
			initialFocus:  true,
			initialKeyed:  keyed,
			initialTabSeq: openTabSeq,
			trapTab:       true,
			inputSeq:      func() uint64 { return a.InputSeq() },
			tabSeq:        func() uint64 { return a.TabSeq() },
			lastTabShift:  func() bool { return a.LastInputMods()&ui.Shift != 0 },
			isOpen:        isOpen,
		}, func(b ui.Element, e queueEntry, active func() bool) {
			b.Description(e.track.Artist).Style(s.Padding(0, 7), s.Gap(6), s.Radius(uitheme.RadiusInner)).Children(func() {
				ink := s.When(active, s.TextColor(uitheme.AdaptiveInk.Accent))
				uikit.Mono(strconv.Itoa(e.index+1), 11).Style(s.Width(numberWidth.Get), s.TextAlign(s.Center), s.NoShrink(true), s.TextColor(uitheme.AdaptiveInk.Muted), ink)
				ui.Text(e.track.Title).Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"),
					s.FontSize(12), s.FontWeight(550), s.TextColor(uitheme.AdaptiveInk.Fg), ink)
				if e.track.IsVideo {
					uikit.Mono("MV", 9.5).Style(s.NoShrink(true), s.Padding(1, 4), s.Radius(uitheme.RadiusInner),
						s.Background(uitheme.AdaptiveInk.Track), s.TextColor(uitheme.AdaptiveInk.Muted), s.FontWeight(700))
				}
				if e.track.Duration > 0 {
					uikit.Mono(format.Duration(e.track.Duration), 10.5).Style(s.NoShrink(true), s.TextColor(uitheme.AdaptiveInk.Muted), ink)
				}
			})
		})
		st := ui.NewScrollState()
		a.FadeEdges(rows.TrackScroll(st), st)
	})
}

// An album needs one cover and one artist credit. Mixed queues keep these
// per track.
type playbackQueueLayout struct {
	album                             string
	artwork, artists, compact, narrow bool
}

func (a View) PlayerQueue() {
	p := a.Player()
	c := ui.Current()
	index := ui.NewMemo(func() int { return p.Status.Get().Index })
	ui.DynamicOn(func() playbackQueueLayout {
		sz := c.Size().Get()
		r := playbackQueueLayout{
			compact: sz.Height < 720 || sz.Width < 500,
			narrow:  sz.Width < 500,
		}
		q := p.Order.Get()
		for i, t := range q {
			if i == 0 {
				r.album = t.Album
			}
			if t.Album != q[0].Album || t.Cover != q[0].Cover {
				r.album, r.artwork = "", true
			}
			r.artists = r.artists || t.Artist != q[0].Artist
		}
		return r
	}, func(layout playbackQueueLayout) {
		font, pitch := float32(17), float32(56)
		if layout.compact {
			font, pitch = 14, 43
		}
		if layout.narrow {
			font, pitch = 13.5, 46
		}
		if layout.artwork || layout.artists {
			pitch += 12
		}
		ui.Column().Style(s.Height(func() s.Length { return s.Px(54 + pitch*float32(len(p.Order.Get()))) }),
			s.MinHeight(0), s.Shrink(1), s.Gap(12)).Children(func() {
			ui.Row().Style(s.Height(42), s.Gap(12), s.Align(s.Center), s.Padding(0, 16)).Children(func() {
				ui.Text(func() string {
					if layout.album != "" {
						_, albumName := store.AlbumKind(layout.album)
						return albumName
					}
					return locales.CountSongs(len(p.Order.Get()))
				}).Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.FontSize(font*1.35), s.FontWeight(700), s.SingleLine(true), s.Ellipsis("…"))
				uikit.MonoFn(func() string { return fmt.Sprintf("%d / %d", index.Get()+1, len(p.Order.Get())) }, font*.8).Style(s.TextColor(DeckMuted))
			})
			p.queueRows(pitch, index.Get, queueRowsOpts{
				inputSeq: func() uint64 { return a.InputSeq() },
			}, func(b ui.Element, e queueEntry, active func() bool) {
				// Only the current occurrence gets a backdrop. Hover lifts the ink
				// without suggesting a second selection or replacing the number.
				ink := func(rest s.Color) s.Attr {
					return s.Of(s.TextColor(rest), s.GroupHover(s.TextColor(DeckWhite)), s.When(active, s.TextColor(DeckWhite)))
				}
				b.Style(s.Gap(12), s.Padding(0, 16), s.Radius(14),
					s.When(active, s.Background(deckWash)))
				b.Children(func() {
					ui.Box().Style(s.Width(26), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
						uikit.Mono(strconv.Itoa(e.index+1), font*.8).Style(ink(DeckMuted))
					})
					if layout.artwork {
						a.playerCover(e.track, pitch-14)
					}
					ui.Column().Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.Gap(3)).Children(func() {
						ui.Row().Style(s.Gap(6), s.Align(s.Center), s.MinWidth(0)).Children(func() {
							ui.Text(e.track.Title).Style(s.FontSize(font), s.FontWeight(600), s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0), ink(DeckWhite.Alpha(.86)))
							if e.track.IsVideo {
								uikit.Mono("MV", 10).Style(s.NoShrink(true), s.Padding(1, 5), s.Radius(uitheme.RadiusInner),
									s.Background(DeckWhite.Alpha(.14)), s.TextColor(DeckWhite.Alpha(.84)), s.FontWeight(700))
							}
						})
						if layout.artists {
							ui.Text(e.track.Artist).Style(s.FontSize(font*.84), s.SingleLine(true), s.Ellipsis("…"), s.TextColor(DeckMuted))
						}
					})
					if e.track.Duration > 0 {
						uikit.Mono(format.Duration(e.track.Duration), font*.8).Style(ink(DeckMuted))
					}
				})
			})
		})
	})
}
