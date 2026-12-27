package fix

import (
	"encoding/json"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/omniview/backend/pkg/checks/settings"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
)

// entryBytes is the most that an entry of the ledger is to hold.
const entryBytes = 64 << 10

// largest is an entry with the most that a run is bound to: every param the settings take, the params of its undo, and
// every change of a preview, each at a path of its own.
func largest() *entry {
	params := make(map[string]json.RawMessage, settings.MaxParams)
	for i := range settings.MaxParams {
		params["p"+strconv.Itoa(i)] = json.RawMessage(`"` + strings.Repeat("v", settings.MaxParamBytes-2) + `"`)
	}
	changes := make([]sdkaction.Change, sdkaction.MaxPreviewChanges)
	for i := range changes {
		path := "/" + strconv.Itoa(i) + strings.Repeat("p", sdkaction.MaxPreviewPathBytes-4)
		changes[i] = sdkaction.Change{Path: path, Op: sdkaction.ChangeReplace, Before: "1", After: "2"}
	}
	return &entry{
		title: strings.Repeat("t", maxTitleBytes),
		bound: boundTo(checks.Judgement{Params: params}),
		undo:  &undo{params: make(json.RawMessage, maxParamsBytes), was: found(changes), wrote: written(changes)},
	}
}

func TestAnEntryOfTheLedgerHoldsAtMostItsBound(t *testing.T) {
	const entries = 32
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	held := make([]*entry, entries)
	for i := range held {
		held[i] = largest()
	}
	runtime.GC()
	runtime.ReadMemStats(&after)
	runtime.KeepAlive(held)

	require.Less(t, (after.HeapAlloc-before.HeapAlloc)/entries, uint64(entryBytes))
}

// The params are told apart by every name and value, and by nothing else.
func TestARunIsBoundToTheValuesOfTheChecksParams(t *testing.T) {
	of := func(params map[string]json.RawMessage) bound { return boundTo(checks.Judgement{Params: params}) }
	one := of(map[string]json.RawMessage{"a": json.RawMessage(`1`), "b": json.RawMessage(`2`)})

	require.Equal(t, one.params, of(map[string]json.RawMessage{"b": json.RawMessage(`2`), "a": json.RawMessage(`1`)}).params)
	for name, other := range map[string]map[string]json.RawMessage{
		"another value":       {"a": json.RawMessage(`1`), "b": json.RawMessage(`3`)},
		"another name":        {"a": json.RawMessage(`1`), "c": json.RawMessage(`2`)},
		"one more":            {"a": json.RawMessage(`1`), "b": json.RawMessage(`2`), "c": json.RawMessage(`3`)},
		"one less":            {"a": json.RawMessage(`1`)},
		"a value into a name": {"a": json.RawMessage(`1"b"`), "": json.RawMessage(`2`)},
		"none":                nil,
	} {
		require.NotEqual(t, one.params, of(other).params, name)
	}
}
