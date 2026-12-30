package organization

import (
	"context"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	logging "github.com/omniviewdev/plugin-sdk/log"
)

// keptSettings keeps categories as the settings store does: as JSON.
type keptSettings struct {
	mu   sync.Mutex
	held map[string][]byte
}

func (k *keptSettings) LoadCategory(id string) (map[string]any, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	values := map[string]any{}
	if raw := k.held[id]; raw != nil {
		return values, jsonv2.Unmarshal(raw, &values)
	}
	return values, nil
}

func (k *keptSettings) SaveCategory(id string, values map[string]any) error {
	raw, err := jsonv2.Marshal(values)
	k.mu.Lock()
	defer k.mu.Unlock()
	k.held[id] = raw
	return err
}

func (k *keptSettings) flag(t *testing.T) (string, uint64) {
	t.Helper()
	values, err := k.LoadCategory(flagCategory)
	require.NoError(t, err)
	channel, _ := values[flagChannel].(string)
	revision, _ := values[flagRevision].(float64)
	return channel, uint64(revision)
}

// keptLog keeps what is told of plugins of which not everything is recorded.
type keptLog struct {
	logging.Logger
	mu   sync.Mutex
	kept []string
	// warned are all the warnings, each with what it says.
	warned []string
}

func (k *keptLog) Warnw(_ context.Context, message string, fields ...any) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.warned = append(k.warned, fmt.Sprint(append([]any{message, " "}, fields...)...))
	if len(fields) == 4 && fields[2] == "what" {
		k.kept = append(k.kept, fmt.Sprint(fields[1], " ", fields[3]))
	}
}

func (k *keptLog) told() []string {
	k.mu.Lock()
	defer k.mu.Unlock()
	return slices.Clone(k.kept)
}

// rig is a state root that a host starts on again and again. Nothing is flushed to the disk: a test that ends no process loses nothing by it.
type rig struct {
	t        *testing.T
	dir      string
	settings *keptSettings
	channel  string
	version  string
	now      func() time.Time
	ids      int
	// connectionName is the one of the options, from the next start on.
	connectionName func(plugin, connection, source string) string
	keepers        []string
	log            *keptLog
	caps           limits // the ones of the host when they are zero
	disk           struct {
		sync.Mutex
		flush func(*os.File) error
	}
	*Service
}

func newRig(t *testing.T) *rig {
	t.Helper()
	r := &rig{
		t: t, dir: t.TempDir(), settings: &keptSettings{held: map[string][]byte{}}, channel: "stable", version: "1.0.0", now: time.Now, log: &keptLog{},
	}
	r.flushes(memoryOnly)
	r.start()
	t.Cleanup(func() { r.Close() })
	return r
}

func memoryOnly(*os.File) error { return nil }

// flushes has the disk do this when it is asked to flush a file or a folder.
func (r *rig) flushes(flush func(*os.File) error) {
	r.disk.Lock()
	defer r.disk.Unlock()
	r.disk.flush = flush
}

func (r *rig) sync(f *os.File) error {
	r.disk.Lock()
	flush := r.disk.flush
	r.disk.Unlock()
	return flush(f)
}

func (r *rig) open() (*Service, error) {
	in := files{dir: r.dir, sync: r.sync}
	return open(Options{
		Dir: r.dir, Channel: r.channel, Settings: r.settings, Logger: r.log, ConnectionName: r.connectionName, Keepers: r.keepers,
	}, in, func() time.Time { return r.now() })
}

func (r *rig) start() {
	r.t.Helper()
	service, err := r.open()
	require.NoError(r.t, err)
	r.Service = service
	if r.caps.stored != 0 {
		r.Service.caps = r.caps
	}
	r.Installed(func(string) bool { return true })
}

func (r *rig) restart() {
	r.t.Helper()
	r.Close()
	r.start()
}

func (r *rig) path(name string) string { return filepath.Join(r.dir, name) }

func (r *rig) read(name string) []byte {
	r.t.Helper()
	raw, err := os.ReadFile(r.path(name))
	require.NoError(r.t, err)
	return raw
}

func (r *rig) put(name string, raw []byte) {
	r.t.Helper()
	require.NoError(r.t, os.WriteFile(r.path(name), raw, 0o600))
}

func (r *rig) names() []string {
	r.t.Helper()
	entries, err := os.ReadDir(r.dir)
	require.NoError(r.t, err)
	names := make([]string, len(entries))
	for i, entry := range entries {
		names[i] = entry.Name()
	}
	return names
}

// Listed is a listing of the version of the plugin that runs now.
func (r *rig) Listed(plugin string, listed []Listed) {
	said := slices.Clone(listed)
	for i := range said {
		said[i].Version = r.version
	}
	r.Service.Listed(plugin, said)
}

func (r *rig) doc() *document { return r.Snapshot().doc }

func as(actor Actor) context.Context { return As(context.Background(), actor) }

func (r *rig) change(actor Actor, steps ...Step) (Result, error) {
	r.ids++
	return r.Change(as(actor), Change{Operation: fmt.Sprint("op-", r.ids), Seen: r.Snapshot().Revision(), Steps: steps})
}

// must makes a change that has to be made.
func (r *rig) must(actor Actor, steps ...Step) Result {
	r.t.Helper()
	result, err := r.change(actor, steps...)
	require.NoError(r.t, err)
	require.Empty(r.t, result.Conflicts)
	return result
}

func (r *rig) undoes(actor Actor, revision uint64) error {
	r.ids++
	_, err := r.Undo(as(actor), fmt.Sprint("op-", r.ids), revision)
	return err
}

func raw(v any) jsontext.Value {
	out, err := jsonv2.Marshal(v)
	if err != nil {
		panic(err)
	}
	return out
}

func at(connection string) *AddressKey { return &AddressKey{Plugin: "acme", Connection: connection} }

// sets is a step that sets a field of the card of a connection, as a caller does that read it now.
func (r *rig) sets(connection, field string, to any) Step {
	return Step{Do: Set, At: at(connection), Field: field, Value: raw(to), Was: r.was(connection, field)}
}

func (r *rig) was(connection, field string) *uint64 {
	id, _ := r.Snapshot().At("acme", connection)
	marks, _ := r.Snapshot().Marks(id)
	return new(marks.field(field).stamp().Rev)
}

func (r *rig) marks(connection string) Marks {
	r.t.Helper()
	id, there := r.Snapshot().At("acme", connection)
	require.True(r.t, there, "the connection has no card")
	marks, _ := r.Snapshot().Marks(id)
	return marks
}

func (r *rig) thing(connection string) ThingID {
	r.t.Helper()
	id, there := r.Snapshot().At("acme", connection)
	require.True(r.t, there, "the connection has no card")
	return id
}

func word(id, label string, production bool) Step {
	return Step{Do: PutWord, Field: id, Value: raw(map[string]any{"label": label, "production": production}), Was: new(uint64(0))}
}

// asRead is a document as a reader of its file has it: compared, two are equal when a person sees the same.
func asRead(t *testing.T, d *document) string {
	t.Helper()
	out, err := encode(d)
	require.NoError(t, err)
	return string(out)
}

// syncThatWaits is a disk that says when it is asked, and answers when it is released.
func syncThatWaits(entered chan<- struct{}, release <-chan struct{}) func(*os.File) error {
	return func(*os.File) error {
		entered <- struct{}{}
		<-release
		return nil
	}
}
