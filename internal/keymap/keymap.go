// Package keymap holds the host's built-in key binding schemes (schemes/*.json, see schemes.go). The files are embedded here (the native menu's accelerators come from
// them) and the window's own keymap imports the root one (ui-next/shell/core/keymap/defaults.ts), so what the menu shows and what the window answers are never two lists.
//
// A row binds one chord to one host command in one context. Chords are the SDK's notation (plugin-sdk/pkg/action/chord.go), with Mod standing for Command on a Mac and
// Control elsewhere. The other fields say where the row applies and how the native menu uses it:
//
//   - platform: "mac" or "other"; absent, both.
//   - window: "app" or "browser", the page being in the app's own window or in a browser tab; absent, both.
//   - alternate: the chord a browser tab answers where it keeps the native one for itself; it also answers in the app's own window.
//   - match: "character" reads the letter a key made, not the physical key (the layout-aware chords of Search and of the Settings window).
//   - menu: what each system's menu does with the row: "accelerator" binds it, "text" draws it after the label where the menu cannot bind it (Windows).
//   - menuOnly: only the native menu answers it; the window leaves the key alone.
//
// The root scheme also names each command in "commands": the title the Keyboard page uses where nothing else in the window knows the command (a binding that
// conflicts with one the palette does not list). The menu keeps its own labels; Go checks that every command of a row has a title and every title a row.
package keymap

import (
	"errors"
	"fmt"
	"slices"
	"strings"
)

// The two classes of system that the rows tell apart: a Mac, and every other.
const (
	classMac   = "mac"
	classOther = "other"
)

// The systems a menu is built for: what a row's menu says is said for each of them.
const (
	systemMac     = "mac"
	systemWindows = "windows"
	systemLinux   = "linux"
)

// Mode is what a native menu does with a chord.
type Mode string

const (
	// None binds and draws nothing.
	None Mode = ""
	// Accelerator binds the chord to the item.
	Accelerator Mode = "accelerator"
	// Text draws the chord after the item's label and binds nothing.
	Text Mode = "text"
)

// Row is one default binding.
type Row struct {
	Command   string            `json:"command"`
	Context   string            `json:"context"`
	Chord     string            `json:"chord"`
	Platform  string            `json:"platform,omitempty"`
	Window    string            `json:"window,omitempty"`
	Alternate bool              `json:"alternate,omitempty"`
	Match     string            `json:"match,omitempty"`
	Menu      map[string]string `json:"menu,omitempty"`
	MenuOnly  bool              `json:"menuOnly,omitempty"`
}

// Contexts is the closed set of places a binding applies in.
//
//nolint:gochecknoglobals // a closed set that nothing writes
var Contexts = []string{"global", "list", "detail", "panel", "terminal", "editor", "palette", "tabs", "settings"}

//nolint:gochecknoglobals // the systems a menu is built for, which nothing writes
var systems = []string{systemMac, systemWindows, systemLinux}

func (r Row) validate() error {
	switch {
	case !strings.HasPrefix(r.Command, "host."):
		return errors.New("a command of the host starts with \"host.\"")
	case !slices.Contains(Contexts, r.Context):
		return fmt.Errorf("context %q is not one of %s", r.Context, strings.Join(Contexts, ", "))
	case r.Chord == "" || strings.ContainsAny(r.Chord, " \t"):
		return errors.New("the chord is empty or holds a space")
	case r.Platform != "" && r.Platform != classMac && r.Platform != classOther:
		return fmt.Errorf("platform %q is not mac or other", r.Platform)
	case r.Window != "" && r.Window != "app" && r.Window != "browser":
		return fmt.Errorf("window %q is not app or browser", r.Window)
	case r.Match != "" && r.Match != "character":
		return fmt.Errorf("match %q is not character", r.Match)
	case r.Alternate && r.MenuOnly:
		return errors.New("a row only the menu answers has no browser alternate")
	}
	for system, mode := range r.Menu {
		if !slices.Contains(systems, system) || (Mode(mode) != Accelerator && Mode(mode) != Text) {
			return fmt.Errorf("menu %s: %s is not a system or a mode", system, mode)
		}
	}
	return nil
}

// appliesToMenu says whether the row is one the menu of a system of this class (mac or other) can use: a menu belongs to the app's own window.
func (r Row) appliesToMenu(class string) bool {
	return (r.Platform == "" || r.Platform == class) && r.Window != "browser"
}

// Bound is what a person chose for host commands, by command: a chord, or nil for a command they left without one. A command that is absent is as the scheme has it.
type Bound map[string]*string

// Keymap is a scheme's rows with what a person chose over them.
type Keymap struct {
	rows     []Row
	bound    Bound
	contexts map[string][]string
}

// New joins the rows of the root scheme and a person's choices.
func New(bound Bound) Keymap {
	return NewSelection(Selection{Scheme: RootScheme, Bound: bound}) //nolint:exhaustruct // optional fields stay at their zero value
}

// NewSelection joins the effective rows of a built-in scheme and a person's choices over them. A scheme that is not built in is the root scheme.
func NewSelection(selection Selection) Keymap {
	rows, err := Rows(selection.Scheme)
	if err != nil {
		rows, _ = Rows(RootScheme)
	}
	return Keymap{rows: rows, bound: selection.Bound, contexts: selection.Contexts}
}

// Menu answers what the native menu of goos does for a command, and the chord it does it with: the person's chord where they chose one, and the scheme row's
// otherwise. A person's chord is bound or drawn the way the default row is on that system. A command with no row for the system has nothing there whatever they
// chose, because its chord belongs to the page (Close Tab on a Mac).
func (k Keymap) Menu(command, goos string) (Mode, string) {
	class, system := classOther, systemLinux
	switch goos {
	case "darwin":
		class, system = classMac, systemMac
	case "windows":
		system = systemWindows
	}
	for _, row := range k.rows {
		if row.Command != command || !row.appliesToMenu(class) || Mode(row.Menu[system]) == None {
			continue
		}
		chord := row.Chord
		if bound, ok := k.bound[command]; ok && k.chosenIn(command, row.Context) {
			if bound == nil {
				return None, ""
			}
			chord = *bound
		}
		return Mode(row.Menu[system]), chord
	}
	return None, ""
}

// chosenIn says whether what a person chose for a command applies to a row of the context: it does where they named no contexts, and where they named this one.
func (k Keymap) chosenIn(command, context string) bool {
	contexts, ok := k.contexts[command]
	return !ok || slices.Contains(contexts, context)
}
