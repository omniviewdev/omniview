// Package keymap holds the host's default key bindings. One file, defaults.json, is embedded here (the native menu's accelerators come from it) and is the file the
// window's own keymap imports (ui-next/shell/core/keymap/defaults.ts), so what the menu shows and what the window answers are never two lists.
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
// The file also names each command in "commands": the title the Keyboard page uses where nothing else in the window knows the command (a binding that
// conflicts with one the palette does not list). The menu keeps its own labels; Go checks that every command of a row has a title and every title a row.
package keymap

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"

	_ "embed"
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

//go:embed defaults.json
var defaultsJSON []byte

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

type file struct {
	Version  int               `json:"version"`
	Commands map[string]string `json:"commands"`
	Bindings []Row             `json:"bindings"`
}

//nolint:gochecknoglobals // the embedded file is parsed once
var defaults = sync.OnceValues(func() ([]Row, error) { return Parse(defaultsJSON) })

// Defaults returns the host's default bindings, in the order of the file. The embedded file is checked by this package's tests, so a file that does not parse is a
// build that was never released.
func Defaults() []Row {
	rows, err := defaults()
	if err != nil {
		panic("keymap: defaults.json is not valid: " + err.Error())
	}
	return slices.Clone(rows)
}

// Parse reads and checks a file of rows.
func Parse(data []byte) ([]Row, error) {
	var parsed file
	if err := json.Unmarshal(data, &parsed); err != nil {
		return nil, err
	}
	if parsed.Version != 1 {
		return nil, fmt.Errorf("version %d is not known", parsed.Version)
	}
	seen := make(map[string]bool, len(parsed.Bindings))
	titled := make(map[string]bool, len(parsed.Commands))
	for i, row := range parsed.Bindings {
		if err := row.validate(); err != nil {
			return nil, fmt.Errorf("row %d (%s %s): %w", i, row.Command, row.Chord, err)
		}
		key := strings.Join([]string{row.Command, row.Context, row.Chord, row.Platform, row.Window}, "\x00")
		if seen[key] {
			return nil, fmt.Errorf("row %d (%s %s) repeats an earlier row", i, row.Command, row.Chord)
		}
		seen[key] = true
		if strings.TrimSpace(parsed.Commands[row.Command]) == "" {
			return nil, fmt.Errorf("row %d (%s %s): the command has no title", i, row.Command, row.Chord)
		}
		titled[row.Command] = true
	}
	for command := range parsed.Commands {
		if !titled[command] {
			return nil, fmt.Errorf("command %s has a title and no row", command)
		}
	}
	return parsed.Bindings, nil
}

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

// Bound is what a person chose for host commands, by command: a chord, or nil for a command they left without one. A command that is absent is as the defaults have it.
type Bound map[string]*string

type entry struct {
	Kind    string  `json:"kind"`
	Command string  `json:"command"`
	Chord   *string `json:"chord"`
}

// ParseBound reads the host commands out of the value of the keymap.bindings setting. Entries it cannot read, and the ones that bind actions, are not its to use.
func ParseBound(document string) Bound {
	var parsed struct {
		Bindings []json.RawMessage `json:"bindings"`
	}
	if json.Unmarshal([]byte(document), &parsed) != nil {
		return nil
	}
	bound := make(Bound)
	for _, raw := range parsed.Bindings {
		var one entry
		if json.Unmarshal(raw, &one) != nil || one.Kind != "command" || one.Command == "" {
			continue
		}
		bound[one.Command] = one.Chord
	}
	return bound
}

// Keymap is the defaults with what a person chose over them.
type Keymap struct {
	rows  []Row
	bound Bound
}

// New joins the defaults and a person's choices.
func New(bound Bound) Keymap {
	return Keymap{rows: Defaults(), bound: bound}
}

// Menu answers what the native menu of goos does for a command, and the chord it does it with: the person's chord where they chose one, and the default row's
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
		if bound, ok := k.bound[command]; ok {
			if bound == nil {
				return None, ""
			}
			chord = *bound
		}
		return Mode(row.Menu[system]), chord
	}
	return None, ""
}
