//go:build darwin || (linux && !server && !android && cgo && !purego)

package telemetry

import "github.com/wailsapp/wails/v3/pkg/application"

// The words of the dialog of a crash loop: those of the page's notice (ui-next, webviewNotice.ts).
const (
	crashLoopTitle   = "Omniview’s window keeps crashing"
	crashLoopMessage = "It stopped three times in ten minutes."
)

// askToReload says in a native dialog of window that its page keeps ending, and calls reload if the person asks for it.
func askToReload(window application.Window, reload func()) {
	dialog := application.Get().Dialog.Warning().SetTitle(crashLoopTitle).SetMessage(crashLoopMessage).AttachToWindow(window)
	dialog.AddButton("Reload window").OnClick(reload)
	dialog.SetCancelButton(dialog.AddButton("Cancel"))
	dialog.Show()
}
