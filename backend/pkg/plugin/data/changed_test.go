package data

import (
	"encoding/json"
	"errors"
	"reflect"
	"sync"
	"testing"

	"github.com/omniviewdev/omniview/internal/appstate"
	logging "github.com/omniviewdev/plugin-sdk/log"
)

// heard collects what a controller tells its windows, in order.
type heard struct {
	mu      sync.Mutex
	changes []Changed
}

func (h *heard) tell(change Changed) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.changes = append(h.changes, change)
}

// take answers what was told since the last call.
func (h *heard) take() []Changed {
	h.mu.Lock()
	defer h.mu.Unlock()
	changes := h.changes
	h.changes = nil
	return changes
}

func TestSuccessfulWritesTellTheKey(t *testing.T) {
	var told heard
	c := NewController(logging.NewNop(), appstate.NewTestService(t), told.tell)
	check := func(what string, want ...Changed) {
		t.Helper()
		if got := told.take(); !reflect.DeepEqual(got, want) {
			t.Fatalf("%s told %v, want %v", what, got, want)
		}
	}
	counts := Changed{PluginID: "test", Key: "counts"}

	if err := c.Set("test", "counts", 1); err != nil {
		t.Fatal(err)
	}
	check("Set", counts)
	first, err := c.GetSnapshot("test", "counts")
	if err != nil {
		t.Fatal(err)
	}
	check("a read")
	if ok, err := c.CompareAndSwap("test", "counts", first.Revision, 2); err != nil || !ok {
		t.Fatalf("swap on the current revision: %v, %v", ok, err)
	}
	check("a swap that wrote", counts)
	if err := c.Delete("test", "counts"); err != nil {
		t.Fatal(err)
	}
	check("Delete of a key that was there", counts)

	// The page reads these two names from the event.
	wire, err := json.Marshal(counts)
	if err != nil || string(wire) != `{"pluginID":"test","key":"counts"}` {
		t.Fatalf("the event's payload is %s, %v", wire, err)
	}
}

func TestWritesThatChangedNothingTellNothing(t *testing.T) {
	var told heard
	state := appstate.NewTestService(t)
	c := NewController(logging.NewNop(), state, told.tell)
	if err := c.Set("test", "counts", 1); err != nil {
		t.Fatal(err)
	}
	stale, err := c.GetSnapshot("test", "counts")
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Set("test", "counts", 2); err != nil {
		t.Fatal(err)
	}
	told.take()

	if ok, err := c.CompareAndSwap("test", "counts", stale.Revision, 3); err != nil || ok {
		t.Fatalf("swap on a stale revision: %v, %v", ok, err)
	}
	if err := c.Delete("test", "never-written"); err != nil {
		t.Fatal(err)
	}
	root, err := state.PluginData("test")
	if err != nil {
		t.Fatal(err)
	}
	if err := root.WriteFile("corrupt.json", []byte("{broken json"), dataFilePerm); err != nil {
		t.Fatal(err)
	}
	if ok, err := c.CompareAndSwap("test", "corrupt", "", 1); err == nil || ok {
		t.Fatalf("swap over an unreadable key: %v, %v", ok, err)
	}
	broken := NewController(logging.NewNop(), brokenState{err: errors.New("scoped root unavailable")}, told.tell)
	if broken.Set("test", "counts", 1) == nil || broken.Delete("test", "counts") == nil {
		t.Fatal("a store that cannot be opened accepted a write")
	}

	if got := told.take(); len(got) != 0 {
		t.Fatalf("a refused swap, a delete of nothing and failed writes told %v", got)
	}
}

func TestKeyIsToldOnceTheStoreIsFreeAndWritten(t *testing.T) {
	var c *controller
	var committed []string
	c = NewController(logging.NewNop(), appstate.NewTestService(t), func(change Changed) {
		// A window reads the key as soon as it is told: it must find the new value, and must not wait for the store.
		if !c.mu.TryLock() {
			t.Errorf("told of %s while the store was still held", change.Key)
			return
		}
		defer c.mu.Unlock()
		_, data, err := c.read(change.PluginID, change.Key)
		if err != nil {
			t.Errorf("read of %s: %v", change.Key, err)
		}
		committed = append(committed, string(data))
	}).(*controller)

	if err := c.Set("test", "counts", 7); err != nil {
		t.Fatal(err)
	}
	snapshot, err := c.GetSnapshot("test", "counts")
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := c.CompareAndSwap("test", "counts", snapshot.Revision, 8); err != nil || !ok {
		t.Fatalf("swap: %v, %v", ok, err)
	}
	if want := []string{"7", "8"}; !reflect.DeepEqual(committed, want) {
		t.Fatalf("the files read when the windows were told: %q, want %q", committed, want)
	}
}
