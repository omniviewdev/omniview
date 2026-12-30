package viewdata

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// The table of the resource catalog (StateOfSchema): what the catalog says of a read of a schema, and the one state a reader is told for it.
func TestTheTableOfTheCatalogMapsEveryWordItSaysOntoOneState(t *testing.T) {
	key := schemaKeyOfAudience(t)
	asOf := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for name, test := range map[string]struct {
		finding   AnswerFinding
		degraded  bool
		phase     Phase
		freshness Freshness
		coverage  Coverage
		truncated Truncation
		code      string
	}{
		"nothing read yet":                {AnswerFinding{Pending: true, Status: SchemaAvailable, Code: "", Truncation: ""}, false, PhaseLoading, FreshnessStale, CoverageUnknown, TruncationNone, ""},
		"available":                       {AnswerFinding{Pending: false, Status: SchemaAvailable, Code: "", Truncation: ""}, false, PhaseReady, FreshnessLive, CoverageComplete, TruncationNone, ""},
		"absent is an answer":             {AnswerFinding{Pending: false, Status: SchemaAbsent, Code: "", Truncation: ""}, false, PhaseReady, FreshnessLive, CoverageComplete, TruncationNone, ""},
		"available, window over budget":   {AnswerFinding{Pending: false, Status: SchemaAvailable, Code: "", Truncation: ""}, true, PhaseReady, FreshnessStale, CoverageComplete, TruncationNone, ""},
		"a path cut short by fields":      {AnswerFinding{Pending: false, Status: SchemaAvailable, Code: "", Truncation: SchemaTruncatedFields}, false, PhaseReady, FreshnessLive, CoveragePartial, TruncationLimit, ""},
		"a path cut short by its visits":  {AnswerFinding{Pending: false, Status: SchemaAvailable, Code: "", Truncation: SchemaTruncatedVisits}, false, PhaseReady, FreshnessLive, CoveragePartial, TruncationBudget, ""},
		"a bound that nobody knows":       {AnswerFinding{Pending: false, Status: SchemaAvailable, Code: "", Truncation: "elsewhere"}, false, PhaseReady, FreshnessLive, CoverageUnknown, TruncationNone, ""},
		"unavailable, no code":            {AnswerFinding{Pending: false, Status: SchemaUnavailable, Code: "", Truncation: ""}, false, PhaseUnavailable, FreshnessStale, CoverageUnknown, TruncationNone, "UNAVAILABLE"},
		"unavailable, with its code":      {AnswerFinding{Pending: false, Status: SchemaUnavailable, Code: "TIMEOUT", Truncation: ""}, false, PhaseUnavailable, FreshnessStale, CoverageUnknown, TruncationNone, "TIMEOUT"},
		"unsupported":                     {AnswerFinding{Pending: false, Status: SchemaUnsupported, Code: "UNSUPPORTED", Truncation: ""}, false, PhaseFailed, FreshnessStale, CoverageUnknown, TruncationNone, "UNSUPPORTED"},
		"invalid":                         {AnswerFinding{Pending: false, Status: SchemaInvalid, Code: "INVALID_REQUEST", Truncation: ""}, false, PhaseFailed, FreshnessStale, CoverageUnknown, TruncationNone, "INVALID_REQUEST"},
		"over a limit":                    {AnswerFinding{Pending: false, Status: SchemaLimit, Code: "RESOURCE_LIMIT", Truncation: ""}, false, PhaseFailed, FreshnessStale, CoverageUnknown, TruncationNone, "RESOURCE_LIMIT"},
		"no answer, denied":               {AnswerFinding{Pending: false, Status: "", Code: "FORBIDDEN", Truncation: ""}, false, PhaseDenied, FreshnessStale, CoverageUnknown, TruncationNone, "FORBIDDEN"},
		"no answer, owner not reachable":  {AnswerFinding{Pending: false, Status: "", Code: "CONNECTION_ERROR", Truncation: ""}, false, PhaseUnavailable, FreshnessStale, CoverageUnknown, TruncationNone, "CONNECTION_ERROR"},
		"no answer, anything else":        {AnswerFinding{Pending: false, Status: "", Code: "SOMETHING", Truncation: ""}, false, PhaseFailed, FreshnessStale, CoverageUnknown, TruncationNone, "SOMETHING"},
		"no answer and no code":           {AnswerFinding{Pending: false, Status: "", Code: "", Truncation: ""}, false, PhaseFailed, FreshnessStale, CoverageUnknown, TruncationNone, "INTERNAL"},
		"a status that nobody knows":      {AnswerFinding{Pending: false, Status: "elsewhere", Code: "", Truncation: ""}, false, PhaseFailed, FreshnessStale, CoverageUnknown, TruncationNone, "INTERNAL"},
		"a status that nobody knows live": {AnswerFinding{Pending: false, Status: "elsewhere", Code: "", Truncation: ""}, true, PhaseFailed, FreshnessStale, CoverageUnknown, TruncationNone, "INTERNAL"},
	} {
		state := StateOfSchema(key, test.finding, asOf, test.degraded)
		require.Equal(t, test.phase, state.Phase, name)
		require.Equal(t, test.freshness, state.Freshness, name)
		require.Equal(t, test.coverage, state.Coverage, name)
		require.Equal(t, test.truncated, state.Truncated, name)
		require.Equal(t, asOf, state.AsOf, name)
		require.Equal(t, StateSource{Owner: OwnerCatalog, Key: key.String()}, state.Source, name)
		if test.code == "" {
			require.Nil(t, state.Error, name)
			continue
		}
		require.NotNil(t, state.Error, name)
		require.Equal(t, test.code, state.Error.Code, name)
		require.NotEmpty(t, state.Error.Message, name)
		if state.Phase != PhaseReady {
			require.Equal(t, CoverageUnknown, state.Coverage, "%s: a failure says nothing of how much of the data there is", name)
		}
	}
}

func TestTheTableOfTheCatalogNeverReadsAWordThatThePluginWrote(t *testing.T) {
	key := schemaKeyOfAudience(t)
	// The code of an answer that the catalog calls unavailable, and the code of a read that made none, may be anything: the sentence of the state is the host's own either way.
	for _, finding := range []AnswerFinding{
		{Pending: false, Status: SchemaUnavailable, Code: "the plugin says: connect to 10.0.0.1 failed", Truncation: ""},
		{Pending: false, Status: "", Code: "the plugin says: connect to 10.0.0.1 failed", Truncation: ""},
	} {
		state := StateOfSchema(key, finding, time.Time{}, false)
		require.NotContains(t, state.Error.Message, "10.0.0.1")
	}
}
