package ui

import (
	"strconv"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/store"
	"amdl/apps/desktop/internal/ui/uikit"
	"amdl/apps/desktop/locales"
)

func appleDownloadAllLabel(kind, q string) string {
	if strings.TrimSpace(q) != "" {
		return locales.LibraryDownloadFiltered()
	}
	switch kind {
	case "songs":
		return locales.LibraryDownloadAllSongs()
	case "playlists":
		return locales.LibraryDownloadAllPlaylists()
	case "music-videos":
		return locales.LibraryDownloadAllMusicVideos()
	default:
		return locales.LibraryDownloadAllAlbums()
	}
}

func appleBulkTitle(kind string) string {
	switch kind {
	case "songs":
		return locales.LibraryBulkTitleSongs()
	case "playlists":
		return locales.LibraryBulkTitlePlaylists()
	case "music-videos":
		return locales.LibraryBulkTitleMusicVideos()
	default:
		return locales.LibraryBulkTitleAlbums()
	}
}

// appleDownloadAllVisible reports whether the Library header bulk-download
// action should be shown for the active query q. POST /apple-library/download
// scans the entire server cache while the desktop list loads in paginated
// batches (capped at 50*200 items), so zero local matches only hides the
// action once the client holds the complete, settled list.
func (a *App) appleDownloadAllVisible(q string) bool {
	l := &a.Store.Library
	if len(l.Apple.Items) == 0 {
		return false
	}
	if strings.TrimSpace(q) == "" {
		return true
	}
	complete := l.AppleStatus == store.SearchReady &&
		!l.AppleLoadingMore &&
		!l.AppleSyncing() &&
		len(l.Apple.Items) >= l.Apple.Total
	if !complete {
		return true
	}
	return hasAppleFilterMatch(l.Apple.Items, q)
}

// appleDownloadAllButton renders the Library header action that previews and
// queues all (or currently filtered) cached Apple Music items of the active
// kind.
func (a *App) appleDownloadAllButton() {
	s := a.Store
	f := &a.lib
	f.ensureSignals()
	curQ := func() string {
		return strings.TrimSpace(f.currentFilter(true))
	}
	ui.Show(func() bool {
		_ = a.sig.revLibrary.Get()
		_ = a.sig.revLibraryUI.Get()
		return a.appleDownloadAllVisible(curQ())
	}, func() {
		ui.DynamicOn(func() struct {
			label string
			phone bool
		} {
			_ = a.sig.revLibrary.Get()
			_ = a.sig.revLibraryUI.Get()
			return struct {
				label string
				phone bool
			}{
				label: appleDownloadAllLabel(s.Library.AppleKind, curQ()),
				phone: a.isPhone(),
			}
		}, func(st struct {
			label string
			phone bool
		}) {
			var btn ui.Element
			if st.phone {
				btn = button(buttonPlain, "", icDown).Label(st.label).Tooltip(st.label).
					Style(style.Width(38), style.Height(38), style.Padding(0))
			} else {
				btn = button(buttonPlain, st.label, icDown)
			}
			btn.OnClick(func() {
				q := strings.TrimSpace(f.currentFilter(false))
				s.PreviewAppleBulkDownload(s.Library.AppleKind, s.Library.AppleAccount, q)
				a.Sync()
			})
		})
	})
}

type bulkDialogSnap struct {
	open               bool
	kind               string
	q                  string
	loading            bool
	submitting         bool
	submitInFlight     bool
	err                string
	hasPreview         bool
	total              int
	eligible           int
	skippedDownloaded  int
	skippedActive      int
	skippedUnavailable int
	syncing            bool
}

// libraryBulkDownloadDialog previews dry-run counts from
// POST /api/v1/apple-library/download and confirms bulk queueing.
func (a *App) libraryBulkDownloadDialog() {
	s := a.Store
	f := &a.lib
	f.ensureSignals()
	ui.Watch(func() bool {
		_ = a.sig.revLibrary.Get()
		return s.Library.Bulk.Open
	}, func(open, _ bool) {
		f.bulkOpen.Set(open)
	})
	ui.Watch(f.bulkOpen.Get, func(open, prev bool) {
		if prev && !open && s.Library.Bulk.Open {
			if s.Library.Bulk.Submitting {
				f.bulkOpen.Set(true)
				return
			}
			s.CloseAppleBulkDownload()
			a.Sync()
		}
	})

	snap := func() bulkDialogSnap {
		_ = a.sig.revLibrary.Get()
		b := &s.Library.Bulk
		out := bulkDialogSnap{
			open:           b.Open,
			kind:           b.Kind,
			q:              b.Q,
			loading:        b.Loading,
			submitting:     b.Submitting,
			submitInFlight: b.SubmitInFlight(),
			err:            b.Err,
			syncing:        s.Library.AppleSyncing(),
		}
		if b.Preview != nil {
			out.hasPreview = true
			out.total = b.Preview.Total
			out.eligible = b.Preview.Eligible
			out.skippedDownloaded = b.Preview.SkippedDownloaded
			out.skippedActive = b.Preview.SkippedActive
			out.skippedUnavailable = b.Preview.SkippedUnavailable
		}
		return out
	}

	a.dialogBase(f.bulkOpen, func(_, panel ui.Element) {
		panel.Key("library-bulk-download").Label(func() string {
			return appleBulkTitle(snap().kind)
		}).Style(a.dialogWidth(460), style.Gap(16))
		ui.DynamicOn(snap, func(st bulkDialogSnap) {
			if !st.open {
				return
			}

			// Tier 1: Title + subtitle grouped tightly (4px gap) so the header reads as one unit.
			ui.Column().Style(style.Gap(5)).Children(func() {
				ui.Row().Style(style.Gap(8), style.Align(style.Center), style.Wrap(true)).Children(func() {
					ui.Text(appleBulkTitle(st.kind)).Style(style.FontSize(15.5), style.FontWeight(650), style.Grow(1), style.Shrink(1), style.MinWidth(0))
					if st.q != "" {
						ui.Text(locales.LibraryBulkFilterScope(st.q)).Style(style.FontSize(12), style.TextColor(adaptiveInk.Muted), style.NoShrink(true))
					}
				})
				switch {
				case !st.loading && st.hasPreview && st.eligible == 0:
					ui.Text(locales.LibraryBulkNothingToQueue()).Style(style.FontSize(12.5), style.TextColor(adaptiveInk.Muted), style.LineHeight(1.45))
				case !st.loading && st.hasPreview && st.kind == "albums" && st.eligible > 0:
					ui.Text(locales.LibraryBulkAlbumsNote()).Style(style.FontSize(12.5), style.TextColor(adaptiveInk.Muted), style.LineHeight(1.45))
				}
			})

			// Loading state.
			if st.loading {
				ui.Row().Style(style.Gap(8), style.Align(style.Center), style.Padding(4, 0)).Children(func() {
					ui.Spinner().Style(style.FontSize(14), style.TextColor(adaptiveInk.Muted))
					ui.Text(locales.LibraryBulkChecking()).Style(style.FontSize(12.5), style.TextColor(adaptiveInk.Muted))
				})
			}

			// Error state.
			if st.err != "" {
				ui.Column().Style(style.Gap(10)).Children(func() {
					ui.Text(st.err).Style(style.FontSize(12.5), style.TextColor(adaptiveInk.Bad), style.LineHeight(1.5))
					if !st.hasPreview {
						ui.Row().Children(func() {
							button(buttonPlain, locales.ActionRetry(), nil).OnClick(func() {
								b := &s.Library.Bulk
								s.PreviewAppleBulkDownload(b.Kind, b.Account, b.Q)
								a.Sync()
							})
						})
					}
				})
			}

			// Tier 2: Hairline-delimited summary table (no nested box, no pill clusters).
			// Primary action count leads in accent/semibold; skipped breakdown aligns cleanly below.
			if !st.loading && st.hasPreview {
				type statRow struct {
					label string
					count int
					color style.Color
				}
				var skipped []statRow
				if st.skippedDownloaded > 0 {
					skipped = append(skipped, statRow{locales.LibraryBulkLabelDownloaded(), st.skippedDownloaded, adaptiveInk.OK})
				}
				if st.skippedActive > 0 {
					skipped = append(skipped, statRow{locales.LibraryBulkLabelActive(), st.skippedActive, adaptiveInk.Accent})
				}
				if st.skippedUnavailable > 0 {
					skipped = append(skipped, statRow{locales.LibraryBulkLabelUnavailable(), st.skippedUnavailable, adaptiveInk.Warn})
				}
				if st.eligible > 0 || len(skipped) > 0 {
					ui.Column().Style(
						style.BorderWidth(1, 0, 1, 0), style.BorderColor(adaptiveInk.Line),
						style.Padding(12, 0), style.Gap(8),
					).Children(func() {
						if st.eligible > 0 {
							ui.Row().Style(style.Align(style.Center)).Children(func() {
								ui.Text(locales.LibraryBulkQueueLabel()).Style(style.FontSize(13), style.FontWeight(600), style.TextColor(adaptiveInk.Fg))
								ui.Spacer()
								ui.Text(appleKindCount(st.kind, st.eligible)).Style(style.FontSize(14), style.FontWeight(650), style.TextColor(adaptiveInk.Accent))
							})
						}
						if len(skipped) > 0 {
							padTop := float32(0)
							if st.eligible > 0 {
								padTop = 4
							}
							ui.Column().Style(style.Padding(padTop, 0, 0, 0), style.Gap(5)).Children(func() {
								for _, row := range skipped {
									ui.Row().Style(style.Align(style.Center)).Children(func() {
										ui.Text(row.label).Style(style.FontSize(12.5), style.TextColor(adaptiveInk.Muted))
										ui.Spacer()
										uikit.Mono(strconv.Itoa(row.count), 12.5).Style(style.FontWeight(500), style.TextColor(row.color))
									})
								}
							})
						}
					})
				}
				if st.syncing {
					ui.Text(locales.LibraryBulkSyncingNote()).Style(style.FontSize(11.5), style.TextColor(adaptiveInk.Faint), style.LineHeight(1.45))
				}
			}

			// Tier 3: Footer actions.
			ui.Row().Style(style.Gap(8), style.Wrap(true), style.Justify(style.End), style.Padding(2, 0, 0, 0)).Children(func() {
				button(buttonPlain, locales.ActionCancel(), nil).Disabled(st.submitting).OnClick(func() {
					if s.Library.Bulk.Submitting {
						return
					}
					s.CloseAppleBulkDownload()
					a.Sync()
				})
				busy := st.submitting || st.submitInFlight
				confirmLabel := locales.LibraryBulkConfirm()
				roomLabel := locales.LibraryBulkQueueing()
				if busy {
					confirmLabel, roomLabel = roomLabel, confirmLabel
				}
				uikit.ButtonRoom(buttonPrimary, confirmLabel, roomLabel, nil, st.loading || busy || !st.hasPreview || st.eligible == 0).OnClick(func() {
					s.ConfirmAppleBulkDownload()
					a.Sync()
				})
			})
		})
	})
}
