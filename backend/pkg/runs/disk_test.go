package runs

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/appstate"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

var (
	errDead = errors.New("the process is dead")
	start   = time.Date(2027, 1, 2, 10, 0, 0, 0, time.UTC) //nolint:gochecknoglobals // The fixed time of these tests.
)

// disk is a folder whose changes are single steps. before is asked before each one: with errDead nothing works any more,
// with another error only that step fails.
type disk struct {
	dir    string
	before func(step string) error
	dead   bool
	steps  []string
}

func newDisk(t *testing.T) *disk {
	t.Helper()
	return &disk{dir: t.TempDir()}
}

func (d *disk) step(what, name string) error {
	if d.dead {
		return errDead
	}
	step := what + " " + name
	if d.before != nil {
		if err := d.before(step); err != nil {
			d.dead = errors.Is(err, errDead)
			return err
		}
	}
	d.steps = append(d.steps, step)
	return nil
}

func (d *disk) at(name string) string { return filepath.Join(d.dir, name) }

func (d *disk) ReadFile(name string) ([]byte, error)       { return os.ReadFile(d.at(name)) }
func (d *disk) ReadDir(name string) ([]fs.DirEntry, error) { return os.ReadDir(d.at(name)) }
func (d *disk) Lstat(name string) (fs.FileInfo, error)     { return os.Lstat(d.at(name)) }

func (d *disk) MkdirAll(name string, mode fs.FileMode) error {
	if err := d.step("mkdir", name); err != nil {
		return err
	}
	return os.MkdirAll(d.at(name), mode)
}

func (d *disk) Remove(name string) error {
	if err := d.step("remove", name); err != nil {
		return err
	}
	return os.Remove(d.at(name))
}

func (d *disk) SyncDirectory(name string) error { return d.step("sync", name) }

// ReplaceFile has the steps of appstate.ScopedRoot.ReplaceFile.
func (d *disk) ReplaceFile(name string, data []byte) error {
	part := name + ".x.tmp"
	if err := d.step("create", name); err != nil {
		return err
	}
	if err := os.WriteFile(d.at(part), nil, 0o600); err != nil {
		return err
	}
	defer func() {
		if !d.dead {
			_ = os.Remove(d.at(part))
		}
	}()
	if err := d.step("write", name); err != nil {
		_ = os.WriteFile(d.at(part), data[:len(data)/2], 0o600)
		return err
	}
	if err := os.WriteFile(d.at(part), data, 0o600); err != nil {
		return err
	}
	if err := d.step("rename", name); err != nil {
		return err
	}
	if err := os.Rename(d.at(part), d.at(name)); err != nil {
		return err
	}
	if err := d.SyncDirectory(filepath.ToSlash(filepath.Dir(name))); err != nil {
		return errors.Join(appstate.ErrDirectoryNotSynced, err)
	}
	return nil
}

// restart is the next process on the same folder.
func (d *disk) restart(t *testing.T, now time.Time) (*Store, *disk) {
	t.Helper()
	next := &disk{dir: d.dir}
	s, err := open(next, now)
	require.NoError(t, err)
	return s, next
}

func (d *disk) put(t *testing.T, name string, data []byte) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(d.at(name)), 0o700))
	require.NoError(t, os.WriteFile(d.at(name), data, 0o600))
}

func (d *disk) names(t *testing.T) []string {
	t.Helper()
	var out []string
	require.NoError(t, filepath.WalkDir(d.dir, func(path string, e fs.DirEntry, err error) error {
		if err == nil && !e.IsDir() {
			name, _ := filepath.Rel(d.dir, path)
			out = append(out, filepath.ToSlash(name))
		}
		return err
	}))
	return out
}

func failAt(match string, with error) func(string) error {
	return func(step string) error {
		if strings.Contains(step, match) {
			return with
		}
		return nil
	}
}

const (
	press1 = "press-0000000000000000000001"
	press2 = "press-0000000000000000000002"
)

func run(id, press, lane string) File {
	values := []string{"shop"}
	return File{
		RunID: id, Press: press, Asked: "asked", Plugin: "store", By: ByPerson, Began: start.UnixMilli(), Heard: start.UnixMilli(), Lane: lane,
		Head: resourcev2.WriteHead{
			Route: resourcev2.AccessRoute{Connection: "one"}, RunID: id, Verb: "create", Name: "db-1",
			Target: resourcev2.TypeActionTarget{Provider: "p", Authority: "a1", Type: "database", Scope: resourcev2.QueryScope{
				{Dimension: "area", Match: resourcev2.ScopeOneOf, Values: &values},
			}},
		},
		Effects: []resourcev2.SideEffect{{ID: "snap", Does: "creates", Label: "Final snapshot", Costs: resourcev2.Yes}},
		Open:    true, Effect: "unknown",
	}
}

func reference(id string) *resourcev2.ResourceReference {
	return &resourcev2.ResourceReference{Address: resourcev2.ResourceAddress{
		Provider: "p", Authority: "a1", Type: "database", ID: id, Scope: []resourcev2.ScopeEntry{{Dimension: "area", Value: "shop"}},
	}, Incarnation: new("u1")}
}

func full(id, press string) File {
	f := run(id, press, LaneWrite)
	f.Head.Place, f.System, f.Hint, f.Moved = "acct", "sys", "hint", "move"
	f.Waits, f.Code, f.Paths, f.Warnings = []string{"disk"}, "CONFLICT", []string{"size"}, []string{"old"}
	f.Reference, f.More, f.Looks, f.FirstLook, f.Paused = reference("db-1"), 3, 2, 5, PausedLooking
	f.Objects = []resourcev2.RunObject{{Reference: reference("s-1"), Label: "Final snapshot s-1", Change: "created", Effect: "snap"}}
	f.Handle = &Handle{Format: 1, Data: []byte("job-42")}
	return f
}

func ended(outcome resourcev2.Outcome, effect resourcev2.Effect, at time.Time) func(*File) {
	return func(f *File) {
		f.Open, f.Outcome, f.Effect, f.Ended, f.EndedBy = false, string(outcome), string(effect), at.UnixMilli(), EndedByPlugin
	}
}

func object(t *testing.T, raw []byte) map[string]any {
	t.Helper()
	var m map[string]any
	require.NoError(t, json.Unmarshal(raw, &m))
	return m
}

func encode(t *testing.T, v any) []byte {
	t.Helper()
	raw, err := json.Marshal(v)
	require.NoError(t, err)
	return raw
}

func ids(files []File) []string {
	out := []string{}
	for _, f := range files {
		out = append(out, f.RunID)
	}
	return out
}

func parts(names []string) []string {
	return slices.DeleteFunc(slices.Clone(names), func(n string) bool { return !strings.HasSuffix(n, partSuffix) })
}
