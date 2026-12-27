// Package knownnames keeps what the host knows the connections of each plugin by, their names and where and as whom they
// sign in, so that a diagnostics bundle can hide it: also after the plugin stopped, and from the command line, where no
// plugin runs. See [Matcher] for where a name is hidden.
package knownnames

import (
	"cmp"
	"encoding/json"
	"errors"
	"io/fs"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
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
	// keptAfterRemoval is how long a name that no connection has any more is kept: as far back as a bundle reads.
	keptAfterRemoval = 7 * 24 * time.Hour
	// maxNames and maxNameBytes bound what is kept of one plugin: how many names, and how long each.
	maxNames     = 4096
	maxNameBytes = 512
	// MaxBytes is the largest file that is read: what the bounds allow.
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

// File is what is kept of one plugin: each name, and when no connection had it any more, in seconds since the epoch; 0
// while one has it. Cut says that the bounds left names out.
type File struct {
	Version int              `json:"version"`
	Names   map[string]int64 `json:"names"`
	Cut     bool             `json:"cut,omitempty"`
}

// Merge is what is kept after the plugin listed listed: what its connections are known by now, and for a while what they
// were known by before. It reports whether that differs from old.
func Merge(old File, listed []types.Connection, now time.Time) (File, bool) {
	next := File{Version: version, Names: map[string]int64{}, Cut: false}
	keep := func(name string, gone int64) {
		switch _, had := next.Names[name]; {
		case had:
		case len(name) > maxNameBytes || len(next.Names) >= maxNames:
			next.Cut = true
		default:
			next.Names[name] = gone
		}
	}
	for i := range listed {
		for _, name := range of(&listed[i]) {
			keep(name, 0)
		}
	}
	// The latest to go are kept first.
	before := slices.SortedFunc(maps.Keys(old.Names), func(a, b string) int {
		return cmp.Or(cmp.Compare(since(old.Names[b], now), since(old.Names[a], now)), cmp.Compare(a, b))
	})
	for _, name := range before {
		if gone := since(old.Names[name], now); now.Sub(time.Unix(gone, 0)) < keptAfterRemoval {
			keep(name, gone)
		}
	}
	return next, old.Version != version || old.Cut != next.Cut || !maps.Equal(old.Names, next.Names)
}

// since is when a name that is not listed went: now, for one that was listed until now.
func since(gone int64, now time.Time) int64 {
	if gone == 0 {
		return now.Unix()
	}
	return gone
}

// userinfo is "name:password@" at the start of an address that is written without a scheme.
var userinfo = regexp.MustCompile(`^[^/@\s]*:[^/@\s]*@`)

// of is what a connection is known by: its id and name, what it reaches, and of what the plugin says of it, the values
// that say where it goes and as whom.
func of(c *types.Connection) []string {
	var out []string
	add := func(value string) {
		value = userinfo.ReplaceAllString(strings.TrimSpace(value), "")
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
	for _, said := range []map[string]any{c.Data, c.Labels} {
		for key, value := range said {
			if text, ok := value.(string); ok && !devdiag.SensitiveKey(key) && saysWhereOrWho(key) {
				add(text)
			}
		}
	}
	for _, key := range c.Keys {
		add(key.Value)
	}
	out = slices.DeleteFunc(out, func(name string) bool { return len(name) < minName })
	slices.Sort(out)
	return slices.Compact(out)
}

// Prune drops from every plugin's file the names that went long ago. A file that cannot be read or written is left.
func Prune(stateDir string, now time.Time) {
	for _, store := range stores(stateDir) {
		path := filepath.Join(store.dir, FileName)
		var kept File
		if found, err := read(path, &kept); !found || err != nil || kept.Version != version {
			continue
		}
		before := len(kept.Names)
		maps.DeleteFunc(kept.Names, func(_ string, gone int64) bool {
			return gone != 0 && now.Sub(time.Unix(gone, 0)) >= keptAfterRemoval
		})
		if len(kept.Names) == before {
			continue
		}
		data, err := json.Marshal(kept)
		if err != nil {
			continue
		}
		temp := path + ".tmp"
		if os.WriteFile(temp, data, 0o600) != nil || os.Rename(temp, path) != nil {
			_ = os.Remove(temp)
		}
	}
}

// Known is what every plugin's connections are known by. Complete is false where a plugin has had connections and what
// they are known by cannot be told, so that names may be left. PluginIDs are the installed plugins.
type Known struct {
	Names     []string
	PluginIDs []string
	Complete  bool
}

type store struct{ plugin, dir string }

// stores are the stores of the installed plugins of a state directory.
func stores(stateDir string) []store {
	root := filepath.Join(stateDir, "plugins")
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	var out []store
	for _, entry := range entries {
		// What is no directory, as a file that the desktop leaves, is no plugin; a plugin in development can be a link.
		if info, statErr := os.Stat(filepath.Join(root, entry.Name())); statErr == nil && info.IsDir() {
			out = append(out, store{plugin: entry.Name(), dir: filepath.Join(root, entry.Name(), "store")})
		}
	}
	return out
}

// Read is what is known from the state directory. selected is the plugin whose log is asked for, "" for none: with
// nothing kept of it, as when it is gone or has not listed its connections since the host keeps them, names may be left.
func Read(stateDir, selected string) Known {
	known := readAll(stateDir)
	if selected != "" {
		if _, err := os.Lstat(filepath.Join(stateDir, "plugins", selected, "store", FileName)); err != nil {
			known.Complete = false
		}
	}
	return known
}

func readAll(stateDir string) Known {
	known := Known{Names: nil, PluginIDs: nil, Complete: true}
	if _, err := os.ReadDir(filepath.Join(stateDir, "plugins")); err != nil {
		known.Complete = errors.Is(err, fs.ErrNotExist)
		return known
	}
	for _, s := range stores(stateDir) {
		known.PluginIDs = append(known.PluginIDs, s.plugin)
		var kept File
		switch found, err := read(filepath.Join(s.dir, FileName), &kept); {
		case err != nil || found && (kept.Version != version || kept.Cut):
			known.Complete = false
		case !found:
			known.Complete = known.Complete && !hasConnections(s.dir)
		}
		known.Names = slices.AppendSeq(known.Names, maps.Keys(kept.Names))
		var given struct {
			Names map[string]string `json:"names"`
		}
		if _, err := read(filepath.Join(s.dir, namesStore), &given); err != nil {
			known.Complete = false
		}
		for _, name := range given.Names {
			if len(name) >= minName {
				known.Names = append(known.Names, name)
			}
		}
	}
	slices.Sort(known.Names)
	known.Names = slices.Compact(known.Names)
	return known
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

func hasConnections(dir string) bool {
	return slices.ContainsFunc(connectionStores, func(name string) bool {
		_, err := os.Lstat(filepath.Join(dir, name))
		return err == nil
	})
}
