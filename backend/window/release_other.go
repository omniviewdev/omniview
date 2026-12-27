//go:build !linux || android || server || !cgo || gtk3 || purego

package window

import "github.com/wailsapp/wails/v3/pkg/application"

// endPageWithWindow does nothing here: the window's page ends with it.
func endPageWithWindow(*application.WebviewWindow) {}
