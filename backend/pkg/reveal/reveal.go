// Package reveal shows a file in the operating system's file manager (issue #696 step 5: until an editor exists, a click on a file link reveals the file). It starts the
// platform's own program with an argument array and no shell, and it never starts a program that runs, opens or edits the file: macOS `open -R`, Windows
// `explorer.exe /select,`, and on Linux the file manager's own D-Bus interface (org.freedesktop.FileManager1.ShowItems), with the file's PARENT directory opened by `xdg-open`
// only when no file manager answers on D-Bus. The path is one the caller has checked; this package checks nothing but its shape.
package reveal

import (
	"errors"
	"runtime"
)

// Reason says why a file was not revealed.
type Reason string

const (
	// ReasonInvalid: the path is not an absolute path of this system, or holds a control character or a character the platform's program would read as more than a name.
	ReasonInvalid Reason = "invalid"
	// ReasonServerMode: the host runs as a server, with no desktop of its own: a file manager would open on the machine that runs the host, not on the user's.
	ReasonServerMode Reason = "server-mode"
	// ReasonUnsupported: this platform has no way to reveal a file.
	ReasonUnsupported Reason = "unsupported"
	// ReasonFailed: the platform's program could not be started.
	ReasonFailed Reason = "failed"
)

// Result is the answer.
type Result struct {
	Revealed bool
	Reason   Reason
}

// Command is a program to start: its name and arguments, and on Windows the exact command line.
type Command struct {
	Name    string
	Args    []string
	CmdLine string
}

// Revealer reveals files.
type Revealer struct {
	goos       string
	serverMode bool
	launch     func(Command) error
	showItems  func(uris []string) error
}

var errNoFileManager = errors.New("no file manager answers on D-Bus")

// New makes a revealer for this platform.
func New() *Revealer { return &Revealer{} }

// NewWith is a revealer for this platform that starts programs with launch and asks the file manager of D-Bus through showItems (Linux): the seam of the tests, which
// state what the platform would have been asked. A nil showItems says no file manager answers.
func NewWith(launch func(Command) error, showItems func(uris []string) error) *Revealer {
	return &Revealer{goos: runtime.GOOS, launch: launch, showItems: showItems, serverMode: false}
}

// NewServerWith is NewWith for a host that runs as a server: it reveals nothing.
func NewServerWith(launch func(Command) error, showItems func(uris []string) error) *Revealer {
	return &Revealer{goos: runtime.GOOS, launch: launch, showItems: showItems, serverMode: true}
}

// Reveal shows the file or directory at the absolute path in the file manager.
func (r *Revealer) Reveal(_ string) Result { return Result{Revealed: false, Reason: ""} }
