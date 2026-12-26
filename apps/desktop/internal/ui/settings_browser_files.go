package ui

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/internal/ui/uikit"
	"amdl/apps/desktop/locales"
)

func (a *App) browserFilesStatus() *ui.Signal[BrowserFileStatus] {
	if a.BrowserFiles != nil && a.BrowserFiles.Status != nil {
		return a.BrowserFiles.Status
	}
	return a.set.browserFiles
}

func (a *App) browserFilesPromptBanner() {
	files := a.BrowserFiles
	if files == nil || files.Watch == nil {
		return
	}
	c := ui.Current()
	status := files.SharedStatus()
	op, dismissed := files.EnsureState()
	busy := func() bool { return op.Get().Busy }
	resume := files.RunAction(c, files.Resume)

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
		status = files.SharedStatus()
	}
	op, _ := files.EnsureState()
	busy := func() bool { return op.Get().Busy }
	run := func(action func(func(error))) func() {
		return files.RunAction(c, action)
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
				if op.Get().Failure != "" {
					return locales.BrowserFilesFailed()
				}
				return status.Get().Help()
			}
			ui.Text(help).Tooltip(func() string {
				if msg := op.Get().Failure; msg != "" {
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
				if op.Get().Failure != "" || s.MirrorError != "" || s.ZipError != "" {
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
