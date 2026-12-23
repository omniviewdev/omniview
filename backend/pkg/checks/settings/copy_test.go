package settings_test

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/omniviewdev/omniview/backend/pkg/checks/settings"
)

// What For gives out is the caller's: changing it changes nothing that is in force, also while the write waits.
func TestAChangedAnswerDoesNotChangeWhatIsInForce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		db := &database{}
		store := settings.Open(db)
		hold := make(chan struct{})
		db.held = hold
		done := make(chan error)
		go func() {
			done <- store.SetCheck("p", "one", "p/c", settings.Check{
				Enabled: no(), Params: map[string]json.RawMessage{"a": json.RawMessage(`1`)},
			})
		}()
		synctest.Wait()
		given := store.For("p", "one").Checks["p/c"]
		*given.Enabled = true
		given.Params["a"][0] = '2'
		delete(given.Params, "a")
		now := store.For("p", "one").Checks["p/c"]
		if *now.Enabled || string(now.Params["a"]) != "1" {
			t.Errorf("in force: enabled %v, params %s", *now.Enabled, now.Params["a"])
		}
		close(hold)
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	})
}

// The bound is of the document as it is written, which escapes no HTML.
func TestTheSizeBoundMeasuresWhatIsWritten(t *testing.T) {
	store := settings.Open(&database{})
	params := map[string]json.RawMessage{}
	for i := range settings.MaxParams {
		params["p"+strconv.Itoa(i)] = json.RawMessage(`"` + strings.Repeat("<", settings.MaxParamBytes-2) + `"`)
	}
	for i := range 3 {
		if err := store.SetCheck("p", "one", "p/c"+strconv.Itoa(i), settings.Check{Params: params}); err != nil {
			t.Fatalf("check %d: %v", i, err)
		}
	}
}

func TestAMemberNamedTwiceWithinTheChecksIsDamaged(t *testing.T) {
	for name, checks := range map[string]string{
		"a check":           `{"p/c":{"enabled":false},"p/c":{"enabled":true}}`,
		"a member":          `{"p/c":{"enabled":false,"enabled":true}}`,
		"a member respelt":  `{"p/c":{"enabled":false,"Enabled":true}}`,
		"a parameter":       `{"p/c":{"params":{"a":1,"a":2}}}`,
		"a member of parms": `{"p/c":{"params":{},"params":{"a":2}}}`,
	} {
		store := settings.Open(&database{values: map[string]any{"1:pone": `{"version":1,"off":false,"checks":` + checks + `}`}})
		if !store.For("p", "one").Off {
			t.Errorf("%s: read as on", name)
		}
	}
	store := settings.Open(&database{values: map[string]any{
		"1:pone": `{"version":1,"off":false,"suppressions":[{"id":"s","scope":"check","scope":"connection"}]}`,
	}})
	if !store.For("p", "one").Off {
		t.Error("a member of a suppression: read as on")
	}
}
