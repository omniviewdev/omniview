//go:build !wkperf

package wkperf

import (
	"github.com/wailsapp/wails/v3/pkg/application"
)

// StartStatus does nothing: a build without the wkperf tag has no recorder to tell the windows of.
func StartStatus(*application.App, *Recorder) {}
