package viewdata

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const problemsHead = `{"binding":"omniview.binding/v1","source":"problems"`

func TestAProblemsBindingIsReadWithItsDefaultsAndWritesBack(t *testing.T) {
	plain := mustDecode(t, problemsHead+`}`)
	assert.Equal(t, ProblemsBinding{Plugin: "", Filter: "", Limit: DefaultProblemRows}, plain)
	assert.Equal(t, keyOf(t, windowAudience(), plain), keyOf(t, windowAudience(), mustDecode(t, problemsHead+`,"limit":50}`)),
		"a limit that is written and the default are one upstream")

	full := mustDecode(t, problemsHead+`,"plugin":"acme","filter":"severity:>=warning is:open","limit":500}`)
	encoded, err := json.Marshal(full)
	require.NoError(t, err)
	assert.Equal(t, full, mustDecode(t, string(encoded)))
	assert.NotEqual(t, keyOf(t, windowAudience(), full), keyOf(t, windowAudience(),
		mustDecode(t, problemsHead+`,"filter":"severity:>=warning is:open","limit":500}`)), "a plugin's rows are not the window's")
}

func TestAProblemsBindingIsRefusedWithoutItsValues(t *testing.T) {
	for name, test := range map[string]struct{ members, field string }{
		"a limit over the most":       {`,"limit":501`, "limit"},
		"a limit of none":             {`,"limit":0`, "limit"},
		"a negative limit":            {`,"limit":-1`, "limit"},
		"a key the search has not":    {`,"filter":"SENTINEL:1"`, "filter"},
		"a value a key does not take": {`,"filter":"severity:SENTINEL"`, "filter"},
		"a filter that is too long":   {`,"filter":"` + string(make([]byte, 3000)) + `"`, ""},
		"a member of another source":  {`,"connection":"SENTINEL"`, "connection"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := Decode([]byte(problemsHead + test.members + `}`))
			require.Error(t, err)
			code, sentence := refusal(t, err)
			assert.Equal(t, "INVALID_REQUEST", code)
			assert.Contains(t, sentence, test.field)
			assert.NotContains(t, sentence, "SENTINEL")
		})
	}
}

func TestTheStateOfProblemsSaysWhatItDoesNotHold(t *testing.T) {
	key := keyOf(t, windowAudience(), mustDecode(t, problemsHead+`}`))
	one := []ProblemRow{{}} //nolint:exhaustruct // Only counted.
	for name, test := range map[string]struct {
		answer    ProblemsPayload
		coverage  Coverage
		truncated Truncation
	}{
		"all of them":           {ProblemsPayload{Rows: one, Total: 1}, CoverageComplete, TruncationNone},
		"none, all checked":     {ProblemsPayload{}, CoverageComplete, TruncationNone},
		"cut at the limit":      {ProblemsPayload{Rows: one, Total: 2}, CoveragePartial, TruncationLimit},
		"one not confirmed":     {ProblemsPayload{Rows: one, Unsure: 1}, CoveragePartial, TruncationNone},
		"some had no room":      {ProblemsPayload{LeftOut: 1}, CoveragePartial, TruncationNone},
		"checks not yet spoken": {ProblemsPayload{Checking: true}, CoveragePartial, TruncationNone},
		"a connection not read": {ProblemsPayload{Unread: 1}, CoveragePartial, TruncationNone},
	} {
		state := StateOfProblems(key, findingOfProblems(test.answer), time.Time{}, false)
		assert.Equal(t, PhaseReady, state.Phase, name)
		assert.Equal(t, test.coverage, state.Coverage, name)
		assert.Equal(t, test.truncated, state.Truncated, name)
		assert.Equal(t, OwnerProblems, state.Source.Owner, name)
	}
}
