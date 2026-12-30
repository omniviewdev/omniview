package data

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	"github.com/omniviewdev/omniview/internal/appstate"
	logging "github.com/omniviewdev/plugin-sdk/log"
)

// dataFilePerm is the permission for plugin data files.
const dataFilePerm os.FileMode = 0o600

// Snapshot pairs a stored JSON value with its content revision.
// An empty revision means absent; a stored JSON null has a nonempty revision.
type Snapshot struct {
	Value    any    `json:"value"`
	Revision string `json:"revision"`
}

// maxValueBytes is the most that CompareAndSwap stores under a key: 8 MiB of the value's compact JSON text. It is a limit of the host's own, to keep one write from filling memory and disk, and it is
// far above the 512 KiB that the runtime's pluginData refuses a value at before it asks, so a plugin always hears that limit first and in its own words. Set is not bounded.
const maxValueBytes = 8 * 1024 * 1024

// ErrValueTooLarge is what CompareAndSwap answers for a value over maxValueBytes. Nothing is written.
var ErrValueTooLarge = errors.New("the value is over the 8 MiB that the host's plugin data holds under one key")

// checkSize refuses a value whose compact JSON text is over maxValueBytes. HTML is not escaped, so the count is the one a page's JSON.stringify makes.
func checkSize(value any) error {
	var text bytes.Buffer
	encoder := json.NewEncoder(&text)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(value); err != nil {
		return err
	}
	// Encode ends the text with a newline.
	if text.Len()-1 > maxValueBytes {
		return ErrValueTooLarge
	}
	return nil
}

// ChangedEvent is what the host tells every window after a write changed a key of a plugin's data. A window that shows the key reads it again.
const ChangedEvent = "plugin/data/changed"

// Changed names the key that a successful write changed. It holds no value: the window asks the store for it.
type Changed struct {
	PluginID string `json:"pluginID"`
	Key      string `json:"key"`
}

// Controller provides a JSON key-value store for plugins to persist arbitrary data.
// Each key is stored as a separate JSON file under <stateRoot>/plugins/{pluginID}/data/.
type Controller interface {
	ServiceStartup(ctx context.Context, options application.ServiceOptions) error
	ServiceShutdown() error
	Get(pluginID, key string) (any, error)
	GetSnapshot(pluginID, key string) (Snapshot, error)
	CompareAndSwap(pluginID, key, expectedRevision string, value any) (bool, error)
	Set(pluginID, key string, value any) error
	Delete(pluginID, key string) error
	Keys(pluginID string) ([]string, error)
}

var _ Controller = (*controller)(nil)

type controller struct {
	mu      sync.Mutex
	logger  logging.Logger
	state   PluginDataState
	changed func(Changed)
	// failing are the files that could not be read the last time, each with what was said of it: that is said once, however often it is read.
	failing map[Changed]string
}

// PluginDataState is the app state surface the controller needs.
type PluginDataState interface {
	// PluginData opens, creating on demand, a plugin's data directory. Used by writes.
	PluginData(id string) (*appstate.ScopedRoot, error)
	// PluginDataIfExists opens a plugin's data directory only if it exists. Used by reads.
	PluginDataIfExists(id string) (*appstate.ScopedRoot, bool, error)
}

// NewController creates a new data store controller. Writes (Set, Delete,
// CompareAndSwap) create plugin data directories on demand; reads (Get,
// GetSnapshot, Keys) only open directories that already exist, so a missing
// directory reads as an empty store.
//
// changed is told of every key that a successful write changed (a swap that
// was refused, a delete of nothing and a failed write change none), once the
// write is committed and the store is free again, so that a window reads the new
// value and a slow window never holds up the next write. It may be nil.
func NewController(logger logging.Logger, state PluginDataState, changed func(Changed)) Controller {
	return &controller{
		logger:  logger.Named("DataController"),
		state:   state,
		changed: changed,
		failing: map[Changed]string{},
	}
}

// tell passes a changed key on. The callers run it after they have released mu.
func (c *controller) tell(pluginID, key string) {
	if c.changed != nil {
		c.changed(Changed{PluginID: pluginID, Key: key})
	}
}

func (c *controller) ServiceStartup(_ context.Context, _ application.ServiceOptions) error {
	return nil
}

func (c *controller) ServiceShutdown() error {
	return nil
}

func (c *controller) Get(pluginID, key string) (any, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	value, _, err := c.read(pluginID, key)
	return value, err
}

func (c *controller) GetSnapshot(pluginID, key string) (Snapshot, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	value, data, err := c.read(pluginID, key)
	if err != nil {
		return Snapshot{}, err
	}
	if data == nil {
		return Snapshot{}, nil
	}
	revision := revisionBytes(data)
	return Snapshot{Value: value, Revision: string(revision[:])}, nil
}

func revisionBytes(data []byte) [sha256.Size * 2]byte {
	hash := sha256.Sum256(data)
	var revision [sha256.Size * 2]byte
	hex.Encode(revision[:], hash[:])
	return revision
}

// maxFailing is of how many files it is remembered that they cannot be read: a plugin can ask for any key. What is over that is said at each read.
const maxFailing = 1024

// note says what became of a read, where it is not what became of the last one. The caller holds mu.
func (c *controller) note(file Changed, message string, err error) {
	was, failing := c.failing[file]
	logger := c.logger.With(logging.Any("pluginID", file.PluginID), logging.Any("key", file.Key))
	if err == nil {
		if failing {
			delete(c.failing, file)
			logger.Infow(context.Background(), "a data file can be read again")
		}
		return
	}
	cause := message + ": " + err.Error() // It can hold a path, and is not logged.
	if was == cause {
		return
	}
	if failing || len(c.failing) < maxFailing {
		c.failing[file] = cause
	}
	telemetryutil.LogError(context.Background(), logger, logging.LevelError, message, err)
}

// read requires mu to be held. Missing files return nil bytes.
func (c *controller) read(pluginID, key string) (any, []byte, error) {
	file := Changed{PluginID: pluginID, Key: key}
	root, ok, err := c.state.PluginDataIfExists(pluginID)
	if err != nil {
		return nil, nil, err
	}
	if !ok {
		delete(c.failing, file) // It is gone, and one of that name that comes later is another.
		return nil, nil, nil
	}
	data, err := root.ReadFile(key + ".json")
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			delete(c.failing, file)
			return nil, nil, nil
		}
		c.note(file, "failed to read data file", err)
		return nil, nil, err
	}

	var value any
	if err = json.Unmarshal(data, &value); err != nil {
		c.note(file, "failed to unmarshal data", err)
		return nil, nil, err
	}

	c.note(file, "", nil)
	return value, data, nil
}

func (c *controller) Set(pluginID, key string, value any) error {
	if err := c.set(pluginID, key, value); err != nil {
		return err
	}
	c.tell(pluginID, key)
	return nil
}

func (c *controller) set(pluginID, key string, value any) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.write(pluginID, key, value)
}

// CompareAndSwap writes only when expectedRevision matches the current raw JSON, and only a value of at most maxValueBytes.
func (c *controller) CompareAndSwap(pluginID, key, expectedRevision string, value any) (bool, error) {
	if err := checkSize(value); err != nil {
		return false, err
	}
	swapped, err := c.compareAndSwap(pluginID, key, expectedRevision, value)
	if swapped {
		c.tell(pluginID, key)
	}
	return swapped, err
}

func (c *controller) compareAndSwap(pluginID, key, expectedRevision string, value any) (bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	_, data, err := c.read(pluginID, key)
	if err != nil {
		return false, err
	}
	if data == nil {
		if expectedRevision != "" {
			return false, nil
		}
	} else {
		revision := revisionBytes(data)
		if expectedRevision != string(revision[:]) {
			return false, nil
		}
	}
	if err := c.write(pluginID, key, value); err != nil {
		return false, err
	}
	return true, nil
}

// write requires mu to be held.
func (c *controller) write(pluginID, key string, value any) error {
	logger := c.logger.With(logging.Any("pluginID", pluginID), logging.Any("key", key))

	root, err := c.state.PluginData(pluginID)
	if err != nil {
		return err
	}
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		telemetryutil.LogError(context.Background(), logger, logging.LevelError, "failed to marshal data", err)
		return err
	}

	temporary := filepath.Join(filepath.Dir(key), ".data-write.tmp")
	defer func() { _ = root.Remove(temporary) }()
	if err = root.WriteFile(temporary, data, dataFilePerm); err != nil {
		telemetryutil.LogError(context.Background(), logger, logging.LevelError, "failed to write temporary data file", err)
		return err
	}
	if err = root.Rename(temporary, key+".json"); err != nil {
		telemetryutil.LogError(context.Background(), logger, logging.LevelError, "failed to replace data file", err)
		return err
	}

	return nil
}

func (c *controller) Delete(pluginID, key string) error {
	removed, err := c.remove(pluginID, key)
	if removed {
		c.tell(pluginID, key)
	}
	return err
}

// remove reports whether it removed a file: a delete of a key that is not there changes nothing.
func (c *controller) remove(pluginID, key string) (bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	logger := c.logger.With(logging.Any("pluginID", pluginID), logging.Any("key", key))

	root, err := c.state.PluginData(pluginID)
	if err != nil {
		return false, err
	}
	if err = root.Remove(key + ".json"); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		telemetryutil.LogError(context.Background(), logger, logging.LevelError, "failed to delete data file", err)
		return false, err
	}

	return true, nil
}

func (c *controller) Keys(pluginID string) ([]string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	logger := c.logger.With(logging.Any("pluginID", pluginID))

	root, ok, err := c.state.PluginDataIfExists(pluginID)
	if err != nil {
		return nil, err
	}
	if !ok {
		return []string{}, nil
	}
	entries, err := root.ReadDir(".")
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return []string{}, nil
		}
		telemetryutil.LogError(context.Background(), logger, logging.LevelError, "failed to read data dir", err)
		return nil, err
	}

	keys := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if strings.HasSuffix(name, ".json") {
			keys = append(keys, strings.TrimSuffix(name, ".json"))
		}
	}

	return keys, nil
}
