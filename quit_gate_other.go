//go:build !ui_next || !darwin || !cgo || ios || server || purego

package main

import "github.com/wailsapp/wails/v3/pkg/application"

func installQuitGate(_ *application.Options) *quitGate { return nil }
