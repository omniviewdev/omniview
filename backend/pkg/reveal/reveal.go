// Package reveal shows a file in the operating system's file manager (issue #696 step 5: until an editor exists, a click on a file link reveals the file). It starts the
// platform's own program with an argument array and no shell, and it never starts a program that runs, opens or edits the file: macOS `open -R`, Windows
// `explorer.exe /select,`, and on Linux the file manager's own D-Bus interface (org.freedesktop.FileManager1.ShowItems), with the file's PARENT directory opened by `xdg-open`
// only when no file manager answers on D-Bus. The path is one the caller has checked; this package checks nothing but its shape.
package reveal

import (
	"errors"
	"net/url"
	"path"
	"runtime"
	"strings"
	"unicode/utf8"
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
	// ReasonTimeout: the file manager did not answer in time. Nothing else is tried: it may still show the file.
	ReasonTimeout Reason = "file-manager-timeout"
	// ReasonFailed: the platform's program could not be started.
	ReasonFailed Reason = "failed"
)

// maxPath is the longest path that is revealed, in bytes.
const maxPath = 4096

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

var (
	errNoFileManager = errors.New("no file manager answers on D-Bus")
	errTimeout       = errors.New("the file manager did not answer in time")
)

// New makes a revealer for this platform: programs are started for real, and on Linux the file manager is asked over the session bus.
func New() *Revealer {
	return &Revealer{goos: runtime.GOOS, serverMode: serverMode, launch: start, showItems: showItemsOverDBus}
}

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
func (r *Revealer) Reveal(target string) Result {
	if r.serverMode {
		return Result{Revealed: false, Reason: ReasonServerMode}
	}
	if !validPath(r.goos, target) {
		return Result{Revealed: false, Reason: ReasonInvalid}
	}
	var err error
	switch r.goos {
	case "darwin":
		err = r.launch(Command{Name: "open", Args: []string{"-R", target}, CmdLine: ""})
	case "windows":
		err = r.launch(Command{Name: "explorer.exe", Args: []string{"/select," + target}, CmdLine: `explorer.exe /select,"` + target + `"`})
	case "linux":
		err = r.revealOnLinux(target)
	default:
		return Result{Revealed: false, Reason: ReasonUnsupported}
	}
	switch {
	case errors.Is(err, errTimeout):
		return Result{Revealed: false, Reason: ReasonTimeout}
	case err != nil:
		return Result{Revealed: false, Reason: ReasonFailed}
	}
	return Result{Revealed: true, Reason: ""}
}

// revealOnLinux asks the file manager over D-Bus to show the item. Only when no file manager is there is the PARENT directory opened with xdg-open, which shows a directory
// and runs nothing; the file itself is never handed to a program that opens it.
func (r *Revealer) revealOnLinux(target string) error {
	err := errNoFileManager
	if r.showItems != nil {
		err = r.showItems([]string{fileURI(target)})
	}
	if !errors.Is(err, errNoFileManager) {
		return err // including a timeout: the file manager may be showing the file, and a second way would show it twice
	}
	return r.launch(Command{Name: "xdg-open", Args: []string{parentOf(target)}, CmdLine: ""})
}

// parentOf is the parent directory with a trailing slash, as xdg-open is given it: `dir/` names a directory only, so if the directory was swapped for a file, a .desktop file or a
// script after the path was resolved, xdg-open finds nothing it can open (a path with a trailing slash does not name a file: stat fails with ENOTDIR, and xdg-open reports that the
// file does not exist) instead of running it. The root is `/`.
func parentOf(target string) string {
	dir := path.Dir(target)
	if dir == "/" {
		return dir
	}
	return dir + "/"
}

// fileURI is the `file://` URI of an absolute path, with every byte that a URI does not hold as it is escaped.
func fileURI(target string) string {
	return (&url.URL{Scheme: "file", Path: target}).String()
}

// validPath is whether the text is an absolute path of the platform and holds nothing that a program would read as more than a name: no control character, no NUL, valid UTF-8,
// at most 4,096 bytes, and on Windows a drive letter and a backslash, and no quote and no trailing backslash (either would end the quoting of the name on the command line: `\"` reads as an escaped quote).
func validPath(goos, target string) bool {
	if target == "" || len(target) > maxPath || !utf8.ValidString(target) {
		return false
	}
	for _, c := range target {
		if c < 0x20 || c == 0x7f || (c >= 0x80 && c < 0xa0) {
			return false
		}
	}
	if goos == "windows" {
		if strings.Contains(target, `"`) || strings.HasSuffix(target, `\`) || len(target) < 3 || target[1] != ':' || target[2] != '\\' {
			return false
		}
		drive := target[0]
		return (drive >= 'a' && drive <= 'z') || (drive >= 'A' && drive <= 'Z')
	}
	return strings.HasPrefix(target, "/")
}
