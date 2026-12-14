package categories

import (
	"encoding/json"
	"io"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf16"
)

// The one-time move of the column choices an earlier build of the next shell kept in two other places: one key of each
// plugin's saved data, and the `columns` slot of the main window in the window service's saved state. Both held the same
// document, `{ version: 1, lists: { [scope]: { columns: [{ id, hidden?, width? }] } } }`, and the layout document holds
// every list of it under `<owner>/<scope>`. This file is the only code that names those places. Nothing reads them after
// the move, and the move deletes nothing: a delete that fails half-way could lose a choice, and nothing can read the old
// data again.
//
// The limits are the ones the window's store applies when it reads (`ui-next/page/columnLayout/document.ts`): a column
// that is not `{ id, hidden?, width? }`, an id over 256 characters, a repeated id, a column past the 512th of a list and a
// list left with no column are dropped, a width is a positive whole number of at most 8,192 pixels, and a scope is 1 to
// 1,100 characters. A document of another version is not converted.

const (
	// hostTablesOwner is the owner of the host's own tables. A plugin's id has no colon, so no plugin's lists are filed under it.
	hostTablesOwner = "host:tables"
	// mainWindowName and columnsSlot name the slot of the window service's saved state that held the host's own tables' choices.
	mainWindowName = "main"
	columnsSlot    = "columns"
	// sessionFileName is the window service's saved state in the state root (backend/window: SessionFileName).
	sessionFileName = "windows.json"
	// tableLayoutKey is the key of a plugin's saved data that held the choices of the plugin's lists.
	tableLayoutKey = "host.table-layout.v1"

	oldLayoutVersion = 1
	maxLayoutID      = 256
	maxLayoutColumns = 512
	maxLayoutScope   = 1100
	maxLayoutOwner   = 128
	maxLayoutWidth   = 8192
	// oldLayoutFileLimit is the most a stored document of the earlier build was: the window store never wrote more.
	oldLayoutFileLimit = 256 << 10
)

type layoutColumn struct {
	ID     string `json:"id"`
	Hidden bool   `json:"hidden,omitempty"`
	Width  int    `json:"width,omitempty"`
}

type layoutList struct {
	Columns []layoutColumn `json:"columns"`
}

type layoutFile struct {
	Version  int                   `json:"version"`
	Revision uint64                `json:"revision"`
	Lists    map[string]layoutList `json:"lists"`
	Details  map[string]any        `json:"details"`
	Chrome   map[string]any        `json:"chrome"`
}

func (d layoutFile) encode() []byte {
	data, err := json.Marshal(d)
	if err != nil {
		// Only plain strings, numbers and maps of them are encoded.
		return []byte(layoutDefaultDocument)
	}
	return data
}

// MigrateLayout returns the one-time move of the earlier column choices into the layout category. It runs only while the
// category holds no document, and then always writes one, so it runs once whether or not there was anything to move.
// Dropping the move is a one-line change: leave this migration out of the host's `Migrations`.
func MigrateLayout(stateRoot string) func(map[string]any) (map[string]any, bool) {
	return func(values map[string]any) (map[string]any, bool) {
		if held, _ := values["document"].(string); strings.TrimSpace(held) != "" {
			return values, false
		}
		moved := make(map[string]layoutList)
		for owner, document := range earlierChoices(stateRoot) {
			for scope, list := range readEarlierDocument(document) {
				key := owner + "/" + scope
				if utf16Length(key) <= maxLayoutOwner+1+maxLayoutScope {
					moved[key] = list
				}
			}
		}
		migrated := make(map[string]any, len(values)+1)
		for key, value := range values {
			migrated[key] = value
		}
		migrated["document"] = string(fitLayout(moved))
		return migrated, true
	}
}

// fitLayout is the new document of the lists, left with the lists that fit in the document's limit, in the order of their keys.
func fitLayout(lists map[string]layoutList) []byte {
	document := layoutFile{Version: layoutDocumentVersion, Revision: 0, Lists: lists, Details: map[string]any{}, Chrome: map[string]any{}}
	encoded := document.encode()
	if len(encoded) <= layoutDocumentLimit {
		return encoded
	}
	keys := make([]string, 0, len(lists))
	for key := range lists {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for len(keys) > 0 && len(encoded) > layoutDocumentLimit {
		delete(lists, keys[len(keys)-1])
		keys = keys[:len(keys)-1]
		encoded = document.encode()
	}
	return encoded
}

// earlierChoices reads the texts of the earlier documents by owner: the plugins' (the owner is the plugin's id) and the
// host's own tables' (`host:tables`). A file or slot that cannot be read holds no choices.
func earlierChoices(stateRoot string) map[string][]byte {
	documents := make(map[string][]byte)
	entries, err := os.ReadDir(filepath.Join(stateRoot, "plugins"))
	if err == nil {
		for _, entry := range entries {
			if !entry.IsDir() || entry.Name() == hostTablesOwner || utf16Length(entry.Name()) > maxLayoutOwner {
				continue
			}
			if data, ok := readPluginChoices(filepath.Join(stateRoot, "plugins", entry.Name(), "data")); ok {
				documents[entry.Name()] = data
			}
		}
	}
	if data, ok := readHostChoices(stateRoot); ok {
		documents[hostTablesOwner] = data
	}
	return documents
}

// readPluginChoices reads the key of one plugin's saved data without leaving the plugin's directory.
func readPluginChoices(dataDirectory string) ([]byte, bool) {
	root, err := os.OpenRoot(dataDirectory)
	if err != nil {
		return nil, false
	}
	defer root.Close()
	file, err := root.Open(tableLayoutKey + ".json")
	if err != nil {
		return nil, false
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, oldLayoutFileLimit+1))
	if err != nil || len(data) > oldLayoutFileLimit {
		return nil, false
	}
	return data, true
}

// readHostChoices reads the `columns` slot of the main window out of the window service's saved state.
func readHostChoices(stateRoot string) ([]byte, bool) {
	data, err := os.ReadFile(filepath.Join(stateRoot, sessionFileName))
	if err != nil {
		return nil, false
	}
	var session struct {
		States map[string]map[string]string `json:"states"`
	}
	if json.Unmarshal(data, &session) != nil {
		return nil, false
	}
	slot, held := session.States[mainWindowName][columnsSlot]
	if !held || len(slot) > oldLayoutFileLimit {
		return nil, false
	}
	return []byte(slot), true
}

// readEarlierDocument reads the lists of one earlier document, by scope. What the window store would drop is dropped.
func readEarlierDocument(data []byte) map[string]layoutList {
	var document struct {
		Version float64                    `json:"version"`
		Lists   map[string]json.RawMessage `json:"lists"`
	}
	if json.Unmarshal(data, &document) != nil || document.Version != oldLayoutVersion {
		return nil
	}
	lists := make(map[string]layoutList, len(document.Lists))
	for scope, raw := range document.Lists {
		if scope == "" || utf16Length(scope) > maxLayoutScope {
			continue
		}
		if list, ok := readEarlierList(raw); ok {
			lists[scope] = list
		}
	}
	return lists
}

func readEarlierList(raw json.RawMessage) (layoutList, bool) {
	var stored struct {
		Columns []json.RawMessage `json:"columns"`
	}
	if json.Unmarshal(raw, &stored) != nil {
		return layoutList{Columns: nil}, false
	}
	seen := make(map[string]struct{}, len(stored.Columns))
	columns := make([]layoutColumn, 0, len(stored.Columns))
	for _, entry := range stored.Columns {
		var column struct {
			ID     any `json:"id"`
			Hidden any `json:"hidden"`
			Width  any `json:"width"`
		}
		id, named := "", false
		if json.Unmarshal(entry, &column) == nil {
			id, named = column.ID.(string)
		}
		if _, repeated := seen[id]; !named || id == "" || utf16Length(id) > maxLayoutID || repeated || len(columns) >= maxLayoutColumns {
			continue
		}
		seen[id] = struct{}{}
		hidden, _ := column.Hidden.(bool)
		columns = append(columns, layoutColumn{ID: id, Hidden: hidden, Width: earlierWidth(column.Width)})
	}
	return layoutList{Columns: columns}, len(columns) > 0
}

// earlierWidth is a width the table can use: a positive whole number of pixels, cut at the widest a column has. Anything else is no width.
func earlierWidth(value any) int {
	width, ok := value.(float64)
	if !ok || math.IsNaN(width) || math.IsInf(width, 0) {
		return 0
	}
	pixels := math.Round(width)
	if pixels <= 0 {
		return 0
	}
	return int(math.Min(pixels, maxLayoutWidth))
}

// utf16Length is the length the window's store measures a text by: JavaScript counts UTF-16 code units.
func utf16Length(text string) int {
	length := 0
	for _, r := range text {
		length += max(utf16.RuneLen(r), 1)
	}
	return length
}
