package settings_test

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/omniview/backend/pkg/checks/settings"
	settingsstore "github.com/omniviewdev/omniview/internal/settings/store"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
	"github.com/omniviewdev/plugin-sdk/pkg/severity"
)

var errWrite = errors.New("the disk is full")

// database is a settings database in memory that can fail and can hold a write.
type database struct {
	mu     sync.Mutex
	values map[string]any
	fail   bool
	unread bool
	writes int
	// held, when set, is received from before each write lands.
	held chan struct{}
}

func (d *database) LoadCategory(string) (map[string]any, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.unread {
		return nil, errWrite
	}
	out := map[string]any{}
	for k, v := range d.values {
		out[k] = v
	}
	return out, nil
}

func (d *database) SaveCategory(category string, values map[string]any) error {
	d.mu.Lock()
	held := d.held
	d.mu.Unlock()
	if held != nil {
		<-held
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if category != settings.Category {
		return errors.New("another category")
	}
	if d.fail {
		return errWrite
	}
	d.writes++
	d.values = values
	return nil
}

func yes() *bool { v := true; return &v }
func no() *bool  { v := false; return &v }

func suppression(id string) settings.Suppression {
	return settings.Suppression{
		Suppression: checks.Suppression{ID: id, Scope: checks.SuppressByCheck, Check: "p/c", Reason: checks.SuppressOther},
		Author:      "someone", Note: "known", Created: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC),
	}
}

func stable(id string) checks.CheckInfo {
	return checks.CheckInfo{ID: id, Maturity: check.MaturityStable}
}

func TestWhatIsSetIsThereAfterReopening(t *testing.T) {
	db, err := settingsstore.Open(filepath.Join(t.TempDir(), "settings.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	first := settings.Open(db)
	choice := settings.Check{
		Enabled: yes(), Params: map[string]json.RawMessage{"limit": json.RawMessage(`9007199254740993`)},
		Severity: severity.Error,
	}
	err = errors.Join(
		first.SetCheck("p", "one", "p/c", choice), first.PutSuppression("p", "one", suppression("s1")),
		first.SetOff("p", "two", true),
	)
	if err != nil {
		t.Fatal(err)
	}
	again := settings.Open(db)
	got := again.For("p", "one")
	effective := got.Check(stable("p/c"), false)
	if !effective.Enabled || effective.Severity != severity.Error || string(effective.Params["limit"]) != "9007199254740993" {
		t.Fatalf("check = %+v", effective)
	}
	if len(got.Suppressions) != 1 || got.Suppressions[0] != suppression("s1") {
		t.Fatalf("suppressions = %+v", got.Suppressions)
	}
	if !again.For("p", "two").Off || again.For("p", "three").Off || again.For("q", "two").Off {
		t.Fatal("off is of one connection of one plugin, and a connection is on by default")
	}
}

func TestTheDefaultsFollowTheMaturity(t *testing.T) {
	var d settings.Document
	for _, row := range []struct {
		maturity    check.Maturity
		development bool
		want        bool
	}{
		{check.MaturityStable, false, true},
		{check.MaturityIncubating, true, false},
		{check.MaturitySandbox, false, false},
		{check.MaturitySandbox, true, true},
	} {
		info := checks.CheckInfo{ID: "p/c", Maturity: row.maturity}
		if got := d.Check(info, row.development).Enabled; got != row.want {
			t.Errorf("%s, development %v: enabled = %v", row.maturity, row.development, got)
		}
	}
}

func TestEveryBoundRefusesWhatIsPastIt(t *testing.T) {
	store := settings.Open(&database{})
	params := func(n, size int) map[string]json.RawMessage {
		out := map[string]json.RawMessage{}
		for i := range n {
			out["p"+strconv.Itoa(i)] = json.RawMessage(`"` + strings.Repeat("v", size-2) + `"`)
		}
		return out
	}
	noted := func(note string) settings.Suppression {
		s := suppression("noted")
		s.Note = note
		return s
	}
	for name, err := range map[string]error{
		"too many params": store.SetCheck("p", "c", "p/c", settings.Check{Params: params(settings.MaxParams+1, 3)}),
		"a long param":    store.SetCheck("p", "c", "p/c", settings.Check{Params: params(1, settings.MaxParamBytes+1)}),
		"a param that is no JSON": store.SetCheck("p", "c", "p/c",
			settings.Check{Params: map[string]json.RawMessage{"a": json.RawMessage(`{`)}}),
		"a severity":    store.SetCheck("p", "c", "p/c", settings.Check{Severity: "urgent"}),
		"a long id":     store.SetCheck("p", "c", strings.Repeat("i", 129), settings.Check{Enabled: no()}),
		"a long note":   store.PutSuppression("p", "c", noted(strings.Repeat("n", settings.MaxNoteBytes+1))),
		"a control":     store.PutSuppression("p", "c", noted("a\nb")),
		"a format":      store.PutSuppression("p", "c", noted("a\u202eb")),
		"an empty id":   store.PutSuppression("p", "c", suppression("")),
		"no plugin":     store.SetOff("", "c", true),
		"no connection": store.SetOff("p", "", true),
	} {
		if !errors.Is(err, settings.ErrInvalid) {
			t.Errorf("%s: %v, want refused", name, err)
		}
	}
	// A document that is full: one suppression and one check short of the bounds, filled by the store.
	var suppressions, chosen []string
	for i := range settings.MaxSuppressions - 1 {
		suppressions = append(suppressions, `{"id":"s`+strconv.Itoa(i)+`","scope":"check"}`)
	}
	for i := range settings.MaxChecks - 1 {
		chosen = append(chosen, `"p/c`+strconv.Itoa(i)+`":{"enabled":false}`)
	}
	store = settings.Open(&database{values: map[string]any{"1:pfull": `{"version":1,"off":false,"checks":{` +
		strings.Join(chosen, ",") + `},"suppressions":[` + strings.Join(suppressions, ",") + `]}`}})
	err := errors.Join(
		store.PutSuppression("p", "full", suppression("last")),
		store.SetCheck("p", "full", "p/last", settings.Check{Enabled: no()}),
	)
	if err != nil {
		t.Fatal(err)
	}
	if over := store.PutSuppression("p", "full", suppression("over")); !errors.Is(over, settings.ErrInvalid) {
		t.Errorf("one suppression too many: %v", over)
	}
	if over := store.SetCheck("p", "full", "p/over", settings.Check{Enabled: no()}); !errors.Is(over, settings.ErrInvalid) {
		t.Errorf("one check too many: %v", over)
	}
	// The document: params that are each within their bound.
	for i := 0; err == nil && i < 10; i++ {
		err = store.SetCheck("p", "large", "p/c"+strconv.Itoa(i), settings.Check{Params: params(settings.MaxParams, settings.MaxParamBytes)})
	}
	if !errors.Is(err, settings.ErrInvalid) {
		t.Errorf("a document past its bound: %v", err)
	}
}

func TestADamagedOrNewerDocumentReadsAsOffAndIsNotOverwritten(t *testing.T) {
	for name, stored := range map[string]any{
		"not JSON":         "{",
		"a newer version":  `{"version":2,"off":false}`,
		"an unknown field": `{"version":1,"silenced":true}`,
		"not a document":   42.0,
		"a bad value":      `{"version":1,"checks":{"p/c":{"severity":"urgent"}}}`,
	} {
		db := &database{values: map[string]any{"1:pone": stored}}
		store := settings.Open(db)
		if !store.For("p", "one").Off {
			t.Errorf("%s: read as on", name)
		}
		if store.For("p", "two").Off {
			t.Errorf("%s: another connection is off", name)
		}
		for _, err := range []error{
			store.SetOff("p", "one", false), store.SetOff("p", "one", true),
			store.PutSuppression("p", "one", suppression("s")),
		} {
			if !errors.Is(err, settings.ErrDamaged) {
				t.Errorf("%s: a write gave %v", name, err)
			}
		}
		if err := store.SetOff("p", "two", true); err != nil {
			t.Fatal(err)
		}
		if db.values["1:pone"] != stored {
			t.Errorf("%s: the document became %v", name, db.values["1:pone"])
		}
		if err := store.Erase("p", "one"); err != nil || store.For("p", "one").Off {
			t.Errorf("%s: erased: %v, off = %v", name, err, store.For("p", "one").Off)
		}
	}
}

func TestADatabaseThatCannotBeReadIsOffAndTakesNoWrite(t *testing.T) {
	var closed *settingsstore.Store
	for name, db := range map[string]settings.Database{"unread": &database{unread: true}, "none": nil, "not open": closed} {
		store := settings.Open(db)
		if !store.For("p", "one").Off {
			t.Errorf("%s: read as on", name)
		}
		if err := store.SetOff("p", "one", false); !errors.Is(err, settings.ErrUnavailable) {
			t.Errorf("%s: a write gave %v", name, err)
		}
		if got := store.For("p", "one").Check(stable("p/c"), false); got.Enabled {
			t.Errorf("%s: a check runs", name)
		}
	}
}

func TestAFailedWriteNeverWidens(t *testing.T) {
	db := &database{}
	store := settings.Open(db)
	if err := store.PutSuppression("p", "one", suppression("kept")); err != nil {
		t.Fatal(err)
	}
	db.fail = true
	for name, err := range map[string]error{
		"off":      store.SetOff("p", "one", true),
		"disable":  store.SetCheck("p", "two", "p/c", settings.Check{Enabled: no()}),
		"suppress": store.PutSuppression("p", "two", suppression("new")),
	} {
		if !errors.Is(err, errWrite) {
			t.Errorf("%s: %v", name, err)
		}
	}
	two := store.For("p", "two")
	if !store.For("p", "one").Off || two.Check(stable("p/c"), false).Enabled || len(two.Suppressions) != 1 {
		t.Fatalf("a narrowing that could not be written did not hold: %+v, %+v", store.For("p", "one"), two)
	}
	for name, err := range map[string]error{
		"on":     store.SetOff("p", "one", false),
		"enable": store.SetCheck("p", "two", "p/c", settings.Check{Enabled: yes()}),
		"lift":   store.RemoveSuppression("p", "one", "kept"),
		"erase":  store.Erase("p", "one"),
	} {
		if !errors.Is(err, errWrite) {
			t.Errorf("%s: %v", name, err)
		}
	}
	two = store.For("p", "two")
	one := store.For("p", "one")
	if !one.Off || two.Check(stable("p/c"), false).Enabled || len(one.Suppressions) != 1 {
		t.Fatalf("a widening that could not be written held: %+v, %+v", one, two)
	}
	// The next write that lands takes what failed with it.
	db.fail = false
	if err := store.SetOff("p", "one", true); err != nil {
		t.Fatal(err)
	}
	if !settings.Open(db).For("p", "one").Off {
		t.Fatal("off was not written")
	}
}

// A narrowing holds, and is told, while its write and an earlier widening are still under way, and the widening does
// not undo it when it lands.
func TestANarrowingHoldsBeforeAnyWriteLands(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		db := &database{}
		store := settings.Open(db)
		if err := store.SetOff("p", "one", true); err != nil {
			t.Fatal(err)
		}
		held := make(chan struct{})
		db.held = held
		told := 0
		store.Watch(func(string, string) { told++ })
		done := make(chan error, 2)
		go func() { done <- store.SetOff("p", "one", false) }()
		synctest.Wait()
		if !store.For("p", "one").Off || !store.Off("p", "one") || told != 0 {
			t.Fatal("a widening held before its write")
		}
		go func() { done <- store.SetCheck("p", "one", "p/c", settings.Check{Enabled: no()}) }()
		synctest.Wait()
		if store.For("p", "one").Check(stable("p/c"), false).Enabled || told != 1 {
			t.Fatalf("the narrowing is not held and told before the write: told %d", told)
		}
		held <- struct{}{}
		synctest.Wait()
		if store.For("p", "one").Check(stable("p/c"), false).Enabled || store.For("p", "one").Off {
			t.Fatalf("after the widening landed: %+v", store.For("p", "one"))
		}
		held <- struct{}{}
		for range 2 {
			if err := <-done; err != nil {
				t.Fatal(err)
			}
		}
		got := settings.Open(db).For("p", "one")
		if got.Off || got.Check(stable("p/c"), false).Enabled {
			t.Fatalf("written = %+v", got)
		}
	})
}

// An erasure for a removed connection is in force before it is written, also for the answer of Off.
func TestAnErasureToBeWrittenLaterIsInForceAtOnce(t *testing.T) {
	db := &database{}
	store := settings.Open(db)
	if err := store.SetOff("p", "one", true); err != nil {
		t.Fatal(err)
	}

	write := store.EraseLater("p", "one")

	if store.Off("p", "one") || store.For("p", "one").Off || !settings.Open(db).For("p", "one").Off {
		t.Fatal("the erasure is not in force before its write, or wrote early")
	}
	if err := write(); err != nil {
		t.Fatal(err)
	}
	if settings.Open(db).For("p", "one").Off {
		t.Fatal("the erasure was not written")
	}
}

// A widening that waits its turn to be written was asked for before the narrowing made meanwhile: the narrowing stands.
func TestALaterNarrowingStandsOverAWaitingWidening(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		db := &database{}
		store := settings.Open(db)
		held := make(chan struct{})
		db.held = held
		done := make(chan error, 3)
		go func() { done <- store.SetCheck("p", "one", "p/c", settings.Check{Enabled: yes()}) }()
		synctest.Wait()
		go func() { done <- store.SetOff("p", "one", false) }()
		synctest.Wait()
		go func() { done <- store.SetOff("p", "one", true) }()
		synctest.Wait()
		if !store.Off("p", "one") || store.Off("p", "two") {
			t.Fatal("a narrowing that waits for its write is not in force for its connection alone")
		}
		close(held)
		for range 3 {
			if err := <-done; err != nil {
				t.Fatal(err)
			}
		}
		if !store.Off("p", "one") || !store.For("p", "one").Off || !settings.Open(db).For("p", "one").Off {
			t.Fatal("the widening undid the narrowing made after it")
		}
	})
}

// A watcher reads and writes the store from inside its call.
func TestAWatcherIsToldOutsideTheLock(t *testing.T) {
	store := settings.Open(&database{})
	var seen []string
	stop := store.Watch(func(plugin, connection string) {
		seen = append(seen, plugin+"/"+connection+" off="+strconv.FormatBool(store.For(plugin, connection).Off))
		if connection == "one" {
			if err := store.SetOff(plugin, "two", true); err != nil {
				t.Error(err)
			}
		}
	})
	if err := store.SetOff("p", "one", true); err != nil {
		t.Fatal(err)
	}
	stop()
	if err := store.SetOff("p", "one", false); err != nil {
		t.Fatal(err)
	}
	if want := []string{"p/one off=true", "p/two off=true"}; !slices.Equal(seen, want) {
		t.Fatalf("told %v, want %v", seen, want)
	}
}

func TestErasingAPluginForgetsItsConnectionsAlone(t *testing.T) {
	db := &database{}
	store := settings.Open(db)
	err := errors.Join(store.SetOff("p", "one", true), store.SetOff("p", "two", true), store.SetOff("pp", "one", true))
	if err != nil {
		t.Fatal(err)
	}
	var told []string
	store.Watch(func(plugin, connection string) { told = append(told, plugin+"/"+connection) })
	if erased := store.ErasePlugin("p"); erased != nil {
		t.Fatal(erased)
	}
	slices.Sort(told)
	if store.For("p", "one").Off || !store.For("pp", "one").Off || !slices.Equal(told, []string{"p/one", "p/two"}) {
		t.Fatalf("told %v", told)
	}
	if again := settings.Open(db); again.For("p", "two").Off || !again.For("pp", "one").Off {
		t.Fatal("what was erased is still written")
	}
}

func TestWritersAndReadersAtOnce(t *testing.T) {
	db := &database{}
	store := settings.Open(db)
	stop := store.Watch(func(plugin, connection string) { store.For(plugin, connection) })
	defer stop()
	var wg sync.WaitGroup
	for n := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			connection := "c" + strconv.Itoa(n%2)
			id := "s" + strconv.Itoa(n)
			err := errors.Join(
				store.PutSuppression("p", connection, suppression(id)), store.SetOff("p", connection, n%3 == 0),
				store.SetCheck("p", connection, "p/c"+id, settings.Check{Enabled: no()}),
				store.RemoveSuppression("p", connection, id),
			)
			if err != nil {
				t.Error(err)
			}
			store.For("p", connection)
		}()
	}
	wg.Wait()
	for _, connection := range []string{"c0", "c1"} {
		memory, written := store.For("p", connection), settings.Open(db).For("p", connection)
		if memory.Off != written.Off || len(memory.Checks) != 4 || len(written.Checks) != 4 || len(written.Suppressions) != 0 {
			t.Fatalf("%s: memory %+v, written %+v", connection, memory, written)
		}
	}
}
