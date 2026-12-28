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
	// leaving says that a quit is under way that will not be taken back.
	leaving func() bool
	// environment is what this app was started with, and what it is started with again.
	environment []string
	// replaced says that this one launches nothing once it has ended: another program starts the app, or the system asked for the quit.
	replaced func() bool
	show     atomic.Pointer[func()]
	again    atomic.Bool
}

// NewSecondStart is the second start of an app that was started with environment.
func NewSecondStart(leaving func() bool, environment []string) *SecondStart {
	return &SecondStart{leaving: leaving, environment: environment, replaced: nil, show: atomic.Pointer[func()]{}, again: atomic.Bool{}}
}

// Environment is what this app was started with.
func (s *SecondStart) Environment() []string { return s.environment }

// ReplacedBy says what tells that another program starts the app once this one has ended. The host calls it once.
func (s *SecondStart) ReplacedBy(replaced func() bool) {
	if s.replaced != nil {
		panic("the second start is wired twice")
	}
	s.replaced = replaced
}

// Shows says how a window is brought back, once there are windows.
func (s *SecondStart) Shows(show func()) { s.show.Store(&show) }

// Heard is called by Wails, on Windows from a queue of one that the main thread fills: it returns at once.
func (s *SecondStart) Heard(application.SecondInstanceData) {
	if s.leaving != nil && s.leaving() {
		s.again.Store(true)
		return
	}
	if show := s.show.Load(); show != nil {
		go (*show)()
	}
}

// LaunchAgain starts the app anew where a start came while it quit. It is called when nothing of this one holds the state any more.
func (s *SecondStart) LaunchAgain(launch func()) {
	if s.again.Load() && (s.replaced == nil || !s.replaced()) {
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
