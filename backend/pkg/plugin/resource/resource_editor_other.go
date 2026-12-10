//go:build !darwin || ios || !cgo || server

package resource

import (
	"io/fs"

	"github.com/wailsapp/wails/v3/pkg/application"
)

const nativeResourceEditor = false

func newResourceEditorSurface(*application.WebviewWindow, fs.FS, *resourceEditorSession) resourceEditorSurface {
	return nil
}
