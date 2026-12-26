package ui

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/ui/uikit"
	"amdl/apps/desktop/locales"
)

// BrowserFiles saves the standalone browser's in-memory downloads. Neither
// the picked directory's display name nor the scratch path is a config value.
type BrowserFiles struct {
	Watch                func(change func(BrowserFileStatus)) (initial BrowserFileStatus, stop func())
	Pick, Resume, Forget func(done func(error))
	RetryZip             func(id string) func()
	operation            *ui.Signal[browserFileOperation]
	status               *ui.Signal[BrowserFileStatus]
	dismissedPrompt      *ui.Signal[bool]
}

// A permission prompt can outlive the settings screen.
type browserFileOperation struct {
	busy    bool
	failure string
}

type BrowserFileStatus struct {
	Supported             bool
	State, Name           string
	Count, Pending        int
	MirrorError, ZipError string
}

func (s BrowserFileStatus) help() string {
	switch {
	case s.ZipError != "":
		return locales.BrowserFilesFailed()
	case s.MirrorError != "":
		return locales.BrowserFilesWriteFailed(s.Name)
	case !s.Supported:
		return locales.BrowserFilesZipOnly()
	case s.State == "prompt":
		return locales.BrowserFilesPrompt(s.Name)
	case s.State != "granted":
		return locales.BrowserFilesHint()
	case s.Pending > 0:
		return locales.BrowserFilesWriting(s.Name)
	default:
		return s.Name
	}
}

// Share one subscription across the window when mounted in App.View, falling
// back to a local subscription for standalone widget tests.
func (files *BrowserFiles) watchStatus() *ui.Signal[BrowserFileStatus] {
	c := ui.Current()
	var status *ui.Signal[BrowserFileStatus]
	mounted := true
	initial, stop := files.Watch(func(s BrowserFileStatus) {
		c.Post(func() {
			if mounted {
				status.Set(s)
			}
		})
	})
	status = ui.NewSignal(initial)
	ui.OnCleanup(func() {
		mounted = false
		stop()
	})
	return status
}

func (files *BrowserFiles) sharedStatus() *ui.Signal[BrowserFileStatus] {
	if files.status != nil {
		return files.status
	}
	return files.watchStatus()
}

func (files *BrowserFiles) ensureState() (*ui.Signal[browserFileOperation], *ui.Signal[bool]) {
	if files.operation == nil {
		files.operation = ui.NewSignal(browserFileOperation{})
	}
	if files.dismissedPrompt == nil {
		files.dismissedPrompt = ui.NewSignal(false)
	}
	return files.operation, files.dismissedPrompt
}

func (files *BrowserFiles) runAction(c *ui.Context, action func(func(error))) func() {
	op, _ := files.ensureState()
	return func() {
		if action == nil || op.Peek().busy {
			return
		}
		op.Set(browserFileOperation{busy: true})
		action(func(err error) {
			c.Post(func() {
				var result browserFileOperation
				if err != nil {
					result.failure = err.Error()
				}
				op.Set(result)
			})
		})
	}
}

// bindBrowserFiles keeps a single window-scoped subscription so Queue,
// Settings navigation marks, mobile tab indicators, and Settings rows react
// together when browser folder permissions change or expire in the background.
func (a *App) bindBrowserFiles() {
	files := a.BrowserFiles
	if files == nil || files.Watch == nil {
		return
	}
	status := files.watchStatus()
	_, dismissed := files.ensureState()
	files.status = status
	ui.OnCleanup(func() {
		if files.status == status {
			files.status = nil
		}
	})
	ui.Watch(func() string { return status.Get().State }, func(next, _ string) {
		if next != "prompt" && dismissed.Peek() {
			dismissed.Set(false)
		}
	})
}

func (a *App) browserFilesStatus() *ui.Signal[BrowserFileStatus] {
	if a.BrowserFiles != nil && a.BrowserFiles.status != nil {
		return a.BrowserFiles.status
	}
	return a.set.browserFiles
}

func (a *App) browserFilesPromptBanner() {
	files := a.BrowserFiles
	if files == nil || files.Watch == nil {
		return
	}
	c := ui.Current()
	status := files.sharedStatus()
	op, dismissed := files.ensureState()
	busy := func() bool { return op.Get().busy }
	resume := files.runAction(c, files.Resume)

	show := func() bool {
		if dismissed.Get() {
			return false
		}
		s := status.Get()
		return s.Supported && s.State == "prompt"
	}
	ui.Show(show, func() {
		// Retain the last known folder name so the exit collapse keeps steady copy.
		lastFolder := ui.Untrack(func() string { return status.Peek().Name })
		folder := func() string {
			if n := status.Get().Name; n != "" {
				lastFolder = n
			}
			return lastFolder
		}
		dismissBtn := func() {
			ui.ButtonBase().Key("dismiss-browser-files-prompt").Label(locales.ActionClose()).Style(
				style.Width(26), style.Height(26), style.Radius(radiusInner),
				style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true),
				style.Cursor(style.CursorPointer), style.Hover(style.Background(adaptiveInk.Wash)),
			).OnClick(func() {
				dismissed.Set(true)
			}).Children(func() {
				ui.Icon(icCross).Style(style.FontSize(12), style.TextColor(adaptiveInk.Muted))
			})
		}
		ui.Box().Key("browser-files-prompt-wrap").Style(
			style.Dynamic(func() style.Attr {
				if a.isPhone() {
					return style.Padding(10, 16, 0, 16)
				}
				return style.Padding(10, 18, 0, 18)
			}),
			a.revealMotion(),
		).Children(func() {
			ui.DynamicOn(a.isPhone, func(phone bool) {
				if phone {
					uikit.InlineBannerColumn("browser-files-prompt-banner", bannerWarn,
						style.Radius(radiusTile), style.Padding(12, 14), style.Gap(10),
					).Children(func() {
						ui.Row().Style(style.Width(style.Fill), style.Gap(10), style.Align(style.Center)).Children(func() {
							ui.Icon(icDisk).Style(style.FontSize(15), style.TextColor(adaptiveInk.Warn), style.NoShrink(true))
							ui.Column().Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Gap(2)).Children(func() {
								ui.Text(func() string { return locales.BrowserFilesPromptBannerTitle(folder()) }).Style(
									style.FontSize(13), style.FontWeight(600), style.TextColor(adaptiveInk.Fg),
									style.SingleLine(true), style.Ellipsis("…"),
								)
								ui.Text(locales.BrowserFilesPromptBannerBody()).Style(
									style.FontSize(12), style.TextColor(adaptiveInk.Muted), style.LineHeight(1.35),
								)
							})
							dismissBtn()
						})
						ui.Row().Style(style.Width(style.Fill), style.Justify(style.End)).Children(func() {
							button(buttonPrimary, locales.BrowserFilesResume(), nil).
								Style(style.Height(30), style.Padding(0, 12)).
								Disabled(busy).
								OnClick(resume)
						})
					})
					return
				}
				uikit.InlineBanner("browser-files-prompt-banner", bannerWarn,
					style.Radius(radiusTile), style.Padding(10, 14), style.Gap(12), style.Align(style.Center),
				).Children(func() {
					ui.Icon(icDisk).Style(style.FontSize(15), style.TextColor(adaptiveInk.Warn), style.NoShrink(true))
					ui.Column().Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Gap(2)).Children(func() {
						ui.Text(func() string { return locales.BrowserFilesPromptBannerTitle(folder()) }).Style(
							style.FontSize(13), style.FontWeight(600), style.TextColor(adaptiveInk.Fg),
							style.SingleLine(true), style.Ellipsis("…"),
						)
						ui.Text(locales.BrowserFilesPromptBannerBody()).Style(
							style.FontSize(12), style.TextColor(adaptiveInk.Muted),
							style.SingleLine(true), style.Ellipsis("…"),
						)
					})
					ui.Row().Style(style.Gap(6), style.Align(style.Center), style.NoShrink(true)).Children(func() {
						button(buttonPrimary, locales.BrowserFilesResume(), nil).
							Style(style.Height(30), style.Padding(0, 12)).
							Disabled(busy).
							OnClick(resume)
						dismissBtn()
					})
				})
			})
		})
	})
}

func (a *App) browserFilesRow(files *BrowserFiles) {
	if files.Watch == nil {
		uikit.SettingsRow(locales.BrowserFilesTitle(), locales.BrowserFilesUnavailable, func() {})
		return
	}
	c := ui.Current()
	status := a.browserFilesStatus()
	if status == nil {
		status = files.sharedStatus()
	}
	op, _ := files.ensureState()
	busy := func() bool { return op.Get().busy }
	run := func(action func(func(error))) func() {
		return files.runAction(c, action)
	}

	// Keep the same two lines through permission, write and export changes.
	// On narrower screens the controls move below, not over, the folder name.
	ui.Row().Key("browser-files").Style(style.Padding(10, 0), style.Gap(8), style.Align(style.Center),
		style.Columns(func() style.TrackList {
			if a.settingsWidth() < 680 {
				return style.Tracks(style.Fr(1))
			}
			if !status.Get().Supported {
				return style.Tracks(style.Fr(1))
			}
			return style.Tracks(style.Fr(1), style.Fixed(280))
		})).Children(func() {
		ui.Column().Style(style.MinWidth(0), style.Gap(2)).Children(func() {
			ui.Row().Style(style.Align(style.Center), style.Gap(8)).Children(func() {
				ui.Text(locales.BrowserFilesTitle()).Style(style.FontSize(13), style.FontWeight(600))
				ui.Text(func() string {
					if count := status.Get().Count; count > 0 {
						return locales.BrowserFilesCount(count)
					}
					return ""
				}).Style(style.FontSize(12), style.TextColor(adaptiveInk.Muted), style.SingleLine(true))
			})
			help := func() string {
				if op.Get().failure != "" {
					return locales.BrowserFilesFailed()
				}
				return status.Get().help()
			}
			ui.Text(help).Tooltip(func() string {
				if msg := op.Get().failure; msg != "" {
					return msg
				}
				if msg := status.Get().ZipError; msg != "" {
					return msg
				}
				if msg := status.Get().MirrorError; msg != "" {
					return msg
				}
				return help()
			}).Style(style.FontSize(12), uikit.SettingsHelpTextStyle(), style.TextColor(func() style.Color {
				s := status.Get()
				if op.Get().failure != "" || s.MirrorError != "" || s.ZipError != "" {
					return adaptiveInk.Bad
				}
				if s.Supported && s.State == "prompt" {
					return adaptiveInk.Warn
				}
				return adaptiveInk.Muted
			}))
		})
		ui.Show(func() bool { return status.Get().Supported }, func() {
			ui.Row().Style(style.Gap(8), style.Justify(style.End)).Children(func() {
				selected := func() bool {
					s := status.Get()
					return s.State == "granted" || s.State == "prompt"
				}
				ui.Show(selected, func() {
					button(buttonGhost, locales.BrowserFilesForget(), nil).
						Style(style.Padding(0, 8), a.fadePresence()).
						Disabled(func() bool { return busy() || status.Get().Pending > 0 }).
						OnClick(run(files.Forget))
				})
				ui.DynamicOn(selected, func(change bool) {
					label := locales.BrowserFilesChoose()
					if change {
						label = locales.FieldConfirmFolderVerb()
					}
					uikit.ButtonRooms(buttonPlain, label, nil, false, locales.BrowserFilesChoose(), locales.FieldConfirmFolderVerb()).
						Style(style.Padding(0, 8)).
						Disabled(busy).OnClick(run(files.Pick))
				})
				ui.Show(func() bool {
					s := status.Get()
					return s.Supported && s.State == "prompt"
				}, func() {
					button(buttonPrimary, locales.BrowserFilesResume(), nil).
						Style(style.Padding(0, 10), a.fadePresence()).
						Disabled(busy).OnClick(run(files.Resume))
				})
			})
		})
	})
}
