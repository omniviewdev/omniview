package settings_test

import (
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/omniviewdev/omniview/backend/pkg/checks/settings"
)

// held runs calls with every write held, each call asked before the next one, and then lets the writes land.
func held(t *testing.T, db *database, calls ...func() error) []error {
	t.Helper()
	hold := make(chan struct{})
	db.held = hold
	results := make([]chan error, len(calls))
	for i, call := range calls {
		results[i] = make(chan error, 1)
		go func() { results[i] <- call() }()
		synctest.Wait()
	}
	close(hold)
	out := make([]error, len(calls))
	for i := range results {
		out[i] = <-results[i]
	}
	db.held = nil
	return out
}

func TestTheLastOffWins(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		db := &database{}
		store := settings.Open(db)
		var calls []func() error
		for _, off := range []bool{true, false, true, false, true} {
			calls = append(calls, func() error { return store.SetOff("p", "one", off) })
		}
		if err := errors.Join(held(t, db, calls...)...); err != nil {
			t.Fatal(err)
		}
		if !store.For("p", "one").Off || !settings.Open(db).For("p", "one").Off {
			t.Fatal("the last off was lost")
		}
	})
}

func TestAnErasureKeepsWhatWasAskedAfterIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for name, erase := range map[string]func(*settings.Store) error{
			"one":    func(s *settings.Store) error { return s.Erase("p", "one") },
			"plugin": func(s *settings.Store) error { return s.ErasePlugin("p") },
		} {
			db := &database{}
			store := settings.Open(db)
			if err := store.SetCheck("p", "one", "p/c", settings.Check{Enabled: no()}); err != nil {
				t.Fatal(err)
			}
			err := errors.Join(held(t, db,
				// A write under way, so that the erasure waits its turn.
				func() error { return store.SetOff("p", "one", false) },
				func() error { return erase(store) },
				func() error { return store.SetOff("p", "one", true) },
			)...)
			if err != nil {
				t.Fatal(err)
			}
			if !store.For("p", "one").Off || !settings.Open(db).For("p", "one").Off {
				t.Fatalf("%s: the off asked after the erasure is gone", name)
			}
		}
	})
}

// A widening that waits counts against the bounds, and off is never refused for them.
func TestNearABoundOffIsStillTaken(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var chosen []string
		for i := range settings.MaxChecks - 1 {
			chosen = append(chosen, `"p/c`+strconv.Itoa(i)+`":{"enabled":false}`)
		}
		db := &database{values: map[string]any{"1:pfull": `{"version":1,"off":false,"checks":{` + strings.Join(chosen, ",") + `}}`}}
		store := settings.Open(db)
		results := held(t, db,
			func() error { return store.SetCheck("p", "full", "p/in", settings.Check{Enabled: yes()}) },
			func() error { return store.SetCheck("p", "full", "p/over", settings.Check{Enabled: no()}) },
		)
		if results[0] != nil || !errors.Is(results[1], settings.ErrInvalid) {
			t.Fatalf("results = %v", results)
		}
		if n := len(store.For("p", "full").Checks); n > settings.MaxChecks {
			t.Fatalf("%d checks held", n)
		}
		if err := store.SetOff("p", "full", true); err != nil || !store.For("p", "full").Off {
			t.Fatalf("off: %v", err)
		}
	})
}

func TestEveryConnectionTheHostAcceptsCanBeTurnedOff(t *testing.T) {
	db := &database{}
	store := settings.Open(db)
	long := "a\tb\u200d" + strings.Repeat("c", 4000)
	if err := store.SetOff("p", long, true); err != nil {
		t.Fatal(err)
	}
	if !settings.Open(db).For("p", long).Off {
		t.Fatal("not written")
	}
	for name, connection := range map[string]string{
		"empty": "", "too long": strings.Repeat("c", 4097), "no text": "\xff",
	} {
		if !store.For("p", connection).Off {
			t.Errorf("%s: a connection the store cannot hold reads as on", name)
		}
		if err := store.SetOff("p", connection, false); !errors.Is(err, settings.ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestAWriteErrorSaysNothingOfTheDisk(t *testing.T) {
	cause := errors.New("open /Users/someone/settings.db: no space")
	store := settings.Open(&failing{cause: cause})
	for name, err := range map[string]error{
		"off": store.SetOff("p", "one", true), "on": store.SetOff("p", "one", false), "erase": store.Erase("p", "one"),
	} {
		if !errors.Is(err, cause) || strings.Contains(err.Error(), "someone") {
			t.Errorf("%s: %v", name, err)
		}
	}
}

type failing struct {
	database
	cause error
}

func (f *failing) SaveCategory(string, map[string]any) error { return f.cause }

func TestADocumentThatDoesNotSayOneThingIsDamaged(t *testing.T) {
	for name, stored := range map[string]string{
		"no off":           `{"version":1}`,
		"a null off":       `{"version":1,"off":null}`,
		"off twice":        `{"version":1,"off":true,"off":false}`,
		"off spelt twice":  `{"version":1,"off":true,"Off":false}`,
		"a version twice":  `{"version":2,"version":1,"off":false}`,
		"too many checks":  `{"version":1,"off":false,"checks":{` + manyChecks(settings.MaxChecks+1) + `}}`,
		"a long parameter": `{"version":1,"off":false,"checks":{"p/c":{"params":{"a":"` + strings.Repeat("v", settings.MaxParamBytes) + `"}}}}`,
	} {
		store := settings.Open(&database{values: map[string]any{"1:pone": stored}})
		if !store.For("p", "one").Off {
			t.Errorf("%s: read as on", name)
		}
	}
}

func manyChecks(n int) string {
	var out []string
	for i := range n {
		out = append(out, `"c`+strconv.Itoa(i)+`":{}`)
	}
	return strings.Join(out, ",")
}

func TestWhatIsKeptIsText(t *testing.T) {
	store := settings.Open(&database{})
	bad := settings.Check{Params: map[string]json.RawMessage{"a": json.RawMessage("\"\xff\"")}}
	if err := store.SetCheck("p", "one", "p/c", bad); !errors.Is(err, settings.ErrInvalid) {
		t.Errorf("a parameter that is no text: %v", err)
	}
	// The key of a subject is as long as its address makes it.
	long := suppression("s")
	long.Subject = strings.Repeat("k", 8<<10)
	if err := store.PutSuppression("p", "one", long); err != nil {
		t.Errorf("a long subject key: %v", err)
	}
	// A key is the one spelling of its pair.
	spelt := settings.Open(&database{values: map[string]any{"01:pone": `{"version":1,"off":true}`}})
	if spelt.For("p", "one").Off {
		t.Error("a second spelling of a key was read")
	}
}
