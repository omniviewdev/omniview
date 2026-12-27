package main

import (
	"context"
	"os"
	"os/exec"
	"sync/atomic"
	"syscall"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// secondStart takes the word of a second start of the app: it brings the main window back, or, where the app is quitting, has it start again once
// this one has ended.
type secondStart struct {
	// leaving says that a quit is under way that will not be taken back.
	leaving func() bool
	// environment is what this app was started with, and what it is started with again.
	environment []string
	// replaced says that another program starts the app once this one has ended.
	replaced func() bool
	show     atomic.Pointer[func()]
	again    atomic.Bool
}

// shows says how a window is brought back, once there are windows.
func (s *secondStart) shows(show func()) { s.show.Store(&show) }

// heard is called by Wails, on Windows from a queue of one that the main thread fills: it returns at once.
func (s *secondStart) heard(application.SecondInstanceData) {
	if s.leaving != nil && s.leaving() {
		s.again.Store(true)
		return
	}
	if show := s.show.Load(); show != nil {
		go (*show)()
	}
}

// launchAgain starts the app anew where a start came while it quit. It is called when nothing of this one holds the state any more.
func (s *secondStart) launchAgain(launch func()) {
	if s.again.Load() && (s.replaced == nil || !s.replaced()) {
		launch()
	}
}

// launchSelf starts this program as it was started.
func launchSelf(environment []string, say func(error)) {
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

// becomeSelf runs this program anew in this process's place, for a quit that is cut off: what the process holds is let go as it does, so
// the app that starts finds nothing held. It returns only where that cannot be done, as on Windows.
func becomeSelf(environment []string, say func(error)) {
	program, err := self()
	if err == nil {
		err = syscall.Exec(program, os.Args, environment) //nolint:gosec // This program, with its own arguments.
	}
	say(err)
}

// self is the file of this program. An AppImage is started by its file: what runs is in a mount that ends with it.
func self() (string, error) {
	if image := os.Getenv("APPIMAGE"); image != "" {
		return image, nil
	}
	return os.Executable()
}
