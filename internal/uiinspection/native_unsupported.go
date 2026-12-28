//go:build !darwin || server || !cgo

package uiinspection

import "github.com/wailsapp/wails/v3/pkg/application"

// Install does nothing: only the native macOS windows have this policy.
func Install(*application.App, bool) {}
