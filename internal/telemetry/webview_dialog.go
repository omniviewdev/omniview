//go:build darwin || (linux && !server && !android && cgo && !purego)

package telemetry

import "github.com/wailsapp/wails/v3/pkg/application"

// askToReload says in a native dialog of window, which called names, that its page keeps ending, and calls reload if the
// person asks for it.
func askToReload(window application.Window, called string, reload func()) {
	dialog := application.Get().Dialog.Warning().SetTitle(called + " keeps crashing").
		SetMessage("It stopped three times in ten minutes.").AttachToWindow(window)
	dialog.AddButton("Reload window").OnClick(reload)
	dialog.SetCancelButton(dialog.AddButton("Cancel"))
	dialog.Show()
}
