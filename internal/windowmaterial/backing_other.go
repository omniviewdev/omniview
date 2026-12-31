//go:build (!darwin && !linux) || server || !cgo || purego || ios || android || (linux && gtk3)

package windowmaterial

import "github.com/wailsapp/wails/v3/pkg/application"

// backWebViews does nothing: elsewhere a window has the page's color from its first frame.
func backWebViews(*application.App, *application.WebviewWindowOptions) {}
