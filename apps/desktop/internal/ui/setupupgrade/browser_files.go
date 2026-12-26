package setupupgrade

import (
	"github.com/egoist/mygo/ui"

	"amdl/apps/desktop/locales"
)

// BrowserFiles saves the standalone browser's in-memory downloads. Neither
// the picked directory's display name nor the scratch path is a config value.
type BrowserFiles struct {
	Watch                func(change func(BrowserFileStatus)) (initial BrowserFileStatus, stop func())
	Pick, Resume, Forget func(done func(error))
	RetryZip             func(id string) func()
	operation            *ui.Signal[browserFileOperation]
	Status               *ui.Signal[BrowserFileStatus]
	dismissedPrompt      *ui.Signal[bool]
}

// A permission prompt can outlive the settings screen.
type browserFileOperation struct {
	Busy    bool
	Failure string
}

type BrowserFileStatus struct {
	Supported             bool
	State, Name           string
	Count, Pending        int
	MirrorError, ZipError string
}

func (s BrowserFileStatus) Help() string {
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

func (files *BrowserFiles) SharedStatus() *ui.Signal[BrowserFileStatus] {
	if files.Status != nil {
		return files.Status
	}
	return files.watchStatus()
}

func (files *BrowserFiles) EnsureState() (*ui.Signal[browserFileOperation], *ui.Signal[bool]) {
	if files.operation == nil {
		files.operation = ui.NewSignal(browserFileOperation{})
	}
	if files.dismissedPrompt == nil {
		files.dismissedPrompt = ui.NewSignal(false)
	}
	return files.operation, files.dismissedPrompt
}

func (files *BrowserFiles) RunAction(c *ui.Context, action func(func(error))) func() {
	op, _ := files.EnsureState()
	return func() {
		if action == nil || op.Peek().Busy {
			return
		}
		op.Set(browserFileOperation{Busy: true})
		action(func(err error) {
			c.Post(func() {
				var result browserFileOperation
				if err != nil {
					result.Failure = err.Error()
				}
				op.Set(result)
			})
		})
	}
}

// BindBrowserFiles keeps a single window-scoped subscription so Queue,
// Settings navigation marks, mobile tab indicators, and Settings rows react
// together when browser folder permissions change or expire in the background.
func (a View) BindBrowserFiles() {
	files := a.BrowserFiles()
	if files == nil || files.Watch == nil {
		return
	}
	status := files.watchStatus()
	_, dismissed := files.EnsureState()
	files.Status = status
	ui.OnCleanup(func() {
		if files.Status == status {
			files.Status = nil
		}
	})
	ui.Watch(func() string { return status.Get().State }, func(next, _ string) {
		if next != "prompt" && dismissed.Peek() {
			dismissed.Set(false)
		}
	})
}
