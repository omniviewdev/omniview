package keymap

import (
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
)

// The built-in schemes are files, schemes/<id>.json, each holding only what differs from its parent: the root scheme holds everything.
//
//	{ "version": 1, "id", "title", "parent"?, "commands"?, "folders"?, "bindings": [Row], "unbound"?: [command] }
//
// A command that a scheme's "bindings" has a row for takes all of that scheme's rows for it and none of its ancestors' (the rows are replaced, not merged); a command that
// "unbound" names has no chord at all. "commands" names each command (titles) and "folders" each group of the Keyboard page by command id prefix; both are the root's, and a
// child adds titles only for commands it adds. Go checks the whole set once, on first use.

//go:embed schemes/*.json
var schemeFiles embed.FS

// RootScheme is the scheme that every other one derives from, and the one the window answers when nothing else is chosen.
const RootScheme = "omniview"

const schemeVersion = 1

// Scheme is one built-in scheme as its file holds it: the changes to its parent's rows.
type Scheme struct {
	ID       string            `json:"id"`
	Title    string            `json:"title"`
	Parent   string            `json:"parent,omitempty"`
	Commands map[string]string `json:"commands,omitempty"`
	Folders  map[string]string `json:"folders,omitempty"`
	Bindings []Row             `json:"bindings"`
	Unbound  []string          `json:"unbound,omitempty"`

	Version int `json:"version"`
}

// builtins is the set of the built-in schemes, in the order of their ids in the root's file first, then the order below.
type builtins struct {
	order []string
	byID  map[string]Scheme
}

// loaded checks and holds the built-in schemes for the life of the process.
//
//nolint:gochecknoglobals // the embedded files are parsed once
var loaded = sync.OnceValues(loadSchemes)

// schemeOrder is the order the Keyboard page lists the built-in schemes in.
func schemeOrder() []string { return []string{RootScheme, "macos", "vscode", "jetbrains"} }

func loadSchemes() (builtins, error) {
	order := schemeOrder()
	set := builtins{order: order, byID: make(map[string]Scheme, len(order))}
	for _, id := range order {
		data, err := schemeFiles.ReadFile("schemes/" + id + ".json")
		if err != nil {
			return builtins{}, err
		}
		scheme, err := ParseScheme(data)
		if err != nil {
			return builtins{}, fmt.Errorf("scheme %s: %w", id, err)
		}
		if scheme.ID != id {
			return builtins{}, fmt.Errorf("scheme %s: the file holds the id %q", id, scheme.ID)
		}
		set.byID[id] = scheme
	}
	if err := set.check(); err != nil {
		return builtins{}, err
	}
	return set, nil
}

// check reads the schemes against each other: one root, parents that exist and no cycle, titles for every command a child binds, and unbinds of commands that exist.
func (b builtins) check() error {
	for _, id := range b.order {
		if err := b.checkScheme(id); err != nil {
			return err
		}
	}
	return nil
}

// checkScheme reads one scheme against the others: its accelerators, its parent, and the titles of the commands it binds or unbinds.
func (b builtins) checkScheme(id string) error {
	if err := b.checkAccelerators(id); err != nil {
		return err
	}
	scheme := b.byID[id]
	if (scheme.Parent == "") != (id == RootScheme) {
		return fmt.Errorf("scheme %s: only %s has no parent", id, RootScheme)
	}
	chain, err := b.chain(id)
	if err != nil {
		return err
	}
	titles := map[string]bool{}
	for _, link := range chain {
		for command := range link.Commands {
			titles[command] = true
		}
	}
	for _, row := range scheme.Bindings {
		if !titles[row.Command] {
			return fmt.Errorf("scheme %s: %s has no title", id, row.Command)
		}
	}
	for _, command := range scheme.Unbound {
		if !titles[command] {
			return fmt.Errorf("scheme %s: unbinds %s, which no scheme names", id, command)
		}
	}
	return nil
}

// checkAccelerators refuses a scheme in which a chord that a native menu binds is also a chord of another command's row on an overlapping platform: the menu would take the key
// from the window.
func (b builtins) checkAccelerators(id string) error {
	rows, err := b.rows(id)
	if err != nil {
		return err
	}
	for _, row := range rows {
		bound := false
		for _, mode := range row.Menu {
			bound = bound || Mode(mode) == Accelerator
		}
		if !bound {
			continue
		}
		for _, other := range rows {
			if other.Command != row.Command && other.Chord == row.Chord && (row.Platform == "" || other.Platform == "" || row.Platform == other.Platform) {
				return fmt.Errorf("scheme %s: %s is the menu accelerator of %s and a chord of %s", id, row.Chord, row.Command, other.Command)
			}
		}
	}
	return nil
}

// chain is the scheme followed by its ancestors, the root last.
func (b builtins) chain(id string) ([]Scheme, error) {
	var chain []Scheme
	for id != "" {
		scheme, ok := b.byID[id]
		if !ok {
			return nil, fmt.Errorf("scheme %s is not built in", id)
		}
		if slices.ContainsFunc(chain, func(s Scheme) bool { return s.ID == id }) {
			return nil, fmt.Errorf("scheme %s derives from itself", id)
		}
		chain = append(chain, scheme)
		id = scheme.Parent
	}
	return chain, nil
}

func mustLoaded() builtins {
	set, err := loaded()
	if err != nil {
		panic("keymap: the built-in schemes are not valid: " + err.Error())
	}
	return set
}

// SchemeIDs lists the built-in schemes in the order a page shows them, the root first.
func SchemeIDs() []string { return slices.Clone(mustLoaded().order) }

// Lookup returns the built-in scheme with this id as its file holds it.
func Lookup(id string) (Scheme, bool) {
	scheme, ok := mustLoaded().byID[id]
	return scheme, ok
}

// IsBuiltin says whether id names a built-in scheme.
func IsBuiltin(id string) bool {
	_, ok := Lookup(id)
	return ok
}

// ParseScheme reads and checks one scheme file by itself: what its rows hold, not how it stands to the other schemes.
func ParseScheme(data []byte) (Scheme, error) {
	var scheme Scheme
	if err := json.Unmarshal(data, &scheme); err != nil {
		return Scheme{}, err
	}
	if scheme.Version != schemeVersion {
		return Scheme{}, fmt.Errorf("version %d is not known", scheme.Version)
	}
	if scheme.ID == "" || strings.TrimSpace(scheme.Title) == "" {
		return Scheme{}, errors.New("a scheme has an id and a title")
	}
	bound, err := checkRows(scheme)
	if err != nil {
		return Scheme{}, err
	}
	if err = checkCommands(scheme, bound); err != nil {
		return Scheme{}, err
	}
	return scheme, nil
}

// checkRows reads the rows of a scheme, each by itself and against the earlier ones, and returns the commands they bind.
func checkRows(scheme Scheme) (map[string]bool, error) {
	seen := make(map[string]bool, len(scheme.Bindings))
	bound := make(map[string]bool, len(scheme.Bindings))
	for i, row := range scheme.Bindings {
		if err := row.validate(); err != nil {
			return nil, fmt.Errorf("row %d (%s %s): %w", i, row.Command, row.Chord, err)
		}
		key := strings.Join([]string{row.Command, row.Context, row.Chord, row.Platform, row.Window}, "\x00")
		if seen[key] {
			return nil, fmt.Errorf("row %d (%s %s) repeats an earlier row", i, row.Command, row.Chord)
		}
		seen[key] = true
		bound[row.Command] = true
	}
	return bound, nil
}

// checkCommands reads the unbound commands, the titles and the folders of a scheme against the commands its rows bind.
func checkCommands(scheme Scheme, bound map[string]bool) error {
	for _, command := range scheme.Unbound {
		if bound[command] {
			return fmt.Errorf("%s is both bound and unbound", command)
		}
	}
	for command, title := range scheme.Commands {
		if strings.TrimSpace(title) == "" || !bound[command] {
			return fmt.Errorf("command %s has no title or no row", command)
		}
	}
	// A command a row binds needs a title, here or in an ancestor: the root has them all, so the root's own rows must all be titled.
	if scheme.Parent == "" {
		for command := range bound {
			if strings.TrimSpace(scheme.Commands[command]) == "" {
				return fmt.Errorf("command %s has a row and no title", command)
			}
		}
	}
	for prefix, title := range scheme.Folders {
		if prefix == "" || strings.TrimSpace(title) == "" {
			return errors.New("a folder has a command prefix and a title")
		}
	}
	return nil
}

// Rows returns the effective rows of a built-in scheme: for each command, the rows of the nearest scheme of the chain (the scheme, its parent, and so on) that binds or
// unbinds it. The order is the root's, with a command a child adds after them.
func Rows(id string) ([]Row, error) { return mustLoaded().rows(id) }

func (b builtins) rows(id string) ([]Row, error) {
	chain, err := b.chain(id)
	if err != nil {
		return nil, err
	}
	owner := make(map[string]int)
	var order []string
	for i := len(chain) - 1; i >= 0; i-- {
		link := chain[i]
		for _, row := range link.Bindings {
			if _, ok := owner[row.Command]; !ok {
				order = append(order, row.Command)
			}
			owner[row.Command] = i
		}
		for _, command := range link.Unbound {
			owner[command] = i
		}
	}
	var rows []Row
	for _, command := range order {
		for _, row := range chain[owner[command]].Bindings {
			if row.Command == command {
				rows = append(rows, row)
			}
		}
	}
	return rows, nil
}

// Titles returns what each command of a built-in scheme is called: the commands of the whole chain.
func Titles(id string) (map[string]string, error) {
	return merged(id, func(s Scheme) map[string]string { return s.Commands })
}

// Folders returns the Keyboard page's folders of a built-in scheme: a command id prefix and the folder's title.
func Folders(id string) (map[string]string, error) {
	return merged(id, func(s Scheme) map[string]string { return s.Folders })
}

func merged(id string, pick func(Scheme) map[string]string) (map[string]string, error) {
	chain, err := mustLoaded().chain(id)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for i := len(chain) - 1; i >= 0; i-- {
		for key, value := range pick(chain[i]) {
			out[key] = value
		}
	}
	return out, nil
}
