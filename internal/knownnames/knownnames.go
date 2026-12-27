// Package knownnames keeps what the host knows the connections of each plugin by, their names and where and as whom they
// sign in, so that a diagnostics bundle can hide it: also after the plugin stopped, and from the command line, where no
// plugin runs.
package knownnames

import (
	"encoding/json"
	"errors"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/omniviewdev/omniview/internal/devdiag"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

const (
	// FileName is the file of a plugin's store that holds what is kept.
	FileName = "connection-redaction-v1"
	version  = 1
	// keptAfterRemoval is how long what a removed connection was known by is kept: as far back as a bundle reads.
	keptAfterRemoval = 7 * 24 * time.Hour
	// MaxBytes is the largest file that is written or read.
	MaxBytes = 4 << 20
	// minName is the shortest value kept: a shorter one stands in too many words to be hidden.
	minName = 3
)

// connectionStores are the files of a plugin's store that only a plugin with connections has.
var connectionStores = []string{ //nolint:gochecknoglobals // A fixed list that nothing writes.
	"resource-authorities-v1", "connection-profiles-v1", "connection-targets-v1", "connection-metadata-v1", namesStore, "connections",
}

// namesStore holds the names a person gave connections (backend/pkg/plugin/resource).
const namesStore = "connection-names-v1"

// File is what is kept of one plugin, by connection.
type File struct {
	Version     int                   `json:"version"`
	Connections map[string]Connection `json:"connections"`
}

// Connection is what one connection is known by, and when it was first missing from the plugin's list, in seconds since
// the epoch; 0 while it is listed.
type Connection struct {
	Names   []string `json:"names"`
	Removed int64    `json:"removed,omitempty"`
}

// Merge is what is kept after the plugin listed listed: every one of them as it is now, and for a while what was listed
// before. It reports whether that differs from old.
func Merge(old File, listed []types.Connection, now time.Time) (File, bool) {
	next := File{Version: version, Connections: make(map[string]Connection, len(listed))}
	for i := range listed {
		next.Connections[listed[i].ID] = Connection{Names: of(&listed[i]), Removed: 0}
	}
	changed := old.Version != version
	for id, kept := range old.Connections {
		current, still := next.Connections[id]
		switch {
		case still:
			changed = changed || kept.Removed != 0 || !slices.Equal(kept.Names, current.Names)
		case kept.Removed == 0:
			kept.Removed = now.Unix()
			next.Connections[id], changed = kept, true
		case now.Sub(time.Unix(kept.Removed, 0)) < keptAfterRemoval:
			next.Connections[id] = kept
		default:
			changed = true
		}
	}
	for id := range next.Connections {
		if _, had := old.Connections[id]; !had {
			changed = true
		}
	}
	return next, changed
}

// of is what a connection is known by: its id and name, what it reaches, what the plugin says of it to name it, and the
// labels that say where it goes and as whom.
func of(c *types.Connection) []string {
	var out []string
	add := func(value string) {
		value = strings.TrimSpace(value)
		if parsed, err := url.Parse(value); err == nil && parsed.Host != "" {
			out = append(out, parsed.Hostname(), parsed.Host)
		}
		// A value that holds a credential is not written down; the credential patterns replace it where it stands.
		if devdiag.Redact(value) == value {
			out = append(out, value)
		}
	}
	add(c.ID)
	add(c.Name)
	add(c.Target)
	for key, value := range c.Data {
		if text, ok := value.(string); ok && !devdiag.SensitiveKey(key) {
			add(text)
		}
	}
	for key, value := range c.Labels {
		if text, ok := value.(string); ok && !devdiag.SensitiveKey(key) && saysWhereOrWho(key) {
			add(text)
		}
	}
	for _, key := range c.Keys {
		add(key.Value)
	}
	out = slices.DeleteFunc(out, func(name string) bool { return !hidden(name) })
	slices.Sort(out)
	return slices.Compact(out)
}

func saysWhereOrWho(label string) bool {
	label = strings.ToLower(label)
	return slices.ContainsFunc([]string{"server", "host", "endpoint", "address", "account", "user", "profile", "role"},
		func(word string) bool { return strings.Contains(label, word) })
}

// hidden says whether a value names something: not a flag, and not the name that everything unnamed has.
func hidden(name string) bool {
	return len(name) >= minName && name != "default" && name != "true" && name != "false"
}

// Read is what every plugin's connections are known by, from the state directory. complete is false where a plugin has
// had connections and what they are known by cannot be told, so that names may be left.
func Read(stateDir string) ([]string, bool) {
	plugins, err := os.ReadDir(filepath.Join(stateDir, "plugins"))
	if err != nil {
		return nil, errors.Is(err, fs.ErrNotExist)
	}
	var names []string
	complete := true
	for _, plugin := range plugins {
		store := filepath.Join(stateDir, "plugins", plugin.Name(), "store")
		var kept File
		switch found, readErr := read(filepath.Join(store, FileName), &kept); {
		case readErr != nil || found && kept.Version != version:
			complete = false
		case !found:
			complete = complete && !hasConnections(store)
		}
		for _, connection := range kept.Connections {
			names = append(names, connection.Names...)
		}
		var given struct {
			Names map[string]string `json:"names"`
		}
		if _, readErr := read(filepath.Join(store, namesStore), &given); readErr != nil {
			complete = false
		}
		for _, name := range given.Names {
			if hidden(name) {
				names = append(names, name)
			}
		}
	}
	slices.Sort(names)
	return slices.Compact(names), complete
}

// read decodes the file at path into v. It reports false, with no error, where there is none.
func read(path string, v any) (bool, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !info.Mode().IsRegular() || info.Size() > MaxBytes {
		return true, errors.New("knownnames: not a file this version wrote")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return true, err
	}
	return true, json.Unmarshal(data, v)
}

func hasConnections(store string) bool {
	return slices.ContainsFunc(connectionStores, func(name string) bool {
		_, err := os.Lstat(filepath.Join(store, name))
		return err == nil
	})
}
