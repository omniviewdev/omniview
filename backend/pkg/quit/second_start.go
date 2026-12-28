package quit

import (
	"context"
	"os"
	"os/exec"
	"sync/atomic"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// SecondStart takes the word of a second start of the app: it brings the main window back, or, where the app is quitting, has it start again once
// this one has ended.
type SecondStart struct {
	// Leaving says that a quit is under way that will not be taken back.
	Leaving func() bool
	// Environment is what this app was started with, and what it is started with again.
	Environment []string
	// Replaced says that this one launches nothing once it has ended: another program starts the app, or the system asked for the quit.
	Replaced func() bool
	Show     atomic.Pointer[func()]
	Again    atomic.Bool
}

// Shows says how a window is brought back, once there are windows.
func (s *SecondStart) Shows(show func()) { s.Show.Store(&show) }

// Heard is called by Wails, on Windows from a queue of one that the main thread fills: it returns at once.
func (s *SecondStart) Heard(application.SecondInstanceData) {
	if s.Leaving != nil && s.Leaving() {
		s.Again.Store(true)
		return
	}
	if show := s.Show.Load(); show != nil {
		go (*show)()
	}
}

// LaunchAgain starts the app anew where a start came while it quit. It is called when nothing of this one holds the state any more.
func (s *SecondStart) LaunchAgain(launch func()) {
	if s.Again.Load() && (s.Replaced == nil || !s.Replaced()) {
		launch()
	}
}

// LaunchSelf starts this program as it was started.
func LaunchSelf(environment []string, say func(error)) {
	program, err := self()
	if err == nil {
		started := exec.CommandContext(context.Background(), program, os.Args[1:]...) //nolint:gosec // This program, with its own arguments.
		started.Env = environment
		err = started.Start()
	}
	if err != nil {
		say(err)
	}
}

// self is the file of this program. An AppImage is started by its file: what runs is in a mount that ends with it.
func self() (string, error) {
	if image := os.Getenv("APPIMAGE"); image != "" {
		return image, nil
	}
	return os.Executable()
}
