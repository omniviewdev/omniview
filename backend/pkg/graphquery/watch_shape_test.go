package graphquery

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// The answers of a watch, as a window is sent them, pinned byte for byte with every member set, and the nudge that reaches every page, which has none. The runtime reads the same files
// as its hand-written types, so that the two cannot drift.
func TestEveryAnswerOfAWatchKeepsItsShape(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("testdata", "resource.json"))
	require.NoError(t, err)
	var resource Resource
	require.NoError(t, json.Unmarshal(data, &resource))
	const (
		earlier = Instant("1699999999000000")
		later   = Instant("1700000000000000")
	)
	delta := Delta{
		Cursor: "cursor", More: true, Settled: later,
		Coverage: Coverage{
			Partial: true, Unobserved: []Population{{Connection: "c1", Type: "pods", Scope: ""}}, UnobservedTotal: 1, HistoryStart: earlier, BeforeHistoryStart: true,
			Skipped: []Skipped{{Plugin: "kubernetes", Connection: "c2", Reason: SkipNotConnected}},
		},
		Truncation: Truncation{Truncated: true, Causes: []Cause{CauseRows}},
		Nodes:      []NodeChange{{Kind: ChangeModified, At: later, AtGap: earlier, Resource: resource}},
		Edges: []EdgeChange{{
			Kind: ChangeAdded, At: later, AtGap: earlier, Source: resource, Target: resource, Type: "uses", Label: "uses", Sense: SenseForward, Origin: OriginKeys,
			Via: &Via{Kind: "ip", Value: "", Rule: "rule-1", Strength: "strong"},
		}},
		Keys: []KeyChange{{Kind: ChangeAdded, At: later, AtGap: earlier, Resource: resource, KeyKind: "ip", Relationship: "joins"}},
		Runs: []RunChange{{
			RunID: "run", ActionID: "restart", ActorKind: "agent", SessionLabel: "a1b2c3d4", ParamsHash: "digest", Started: earlier, Finished: later, Outcome: "succeeded", Incomplete: true,
			Links: []RunLink{{Resource: resource, Role: "affected", Disposition: "accepted"}},
		}},
		Reset: &Reset{Cause: ResetReach, Connections: []WatchedConnection{{Plugin: "kubernetes", Connection: "c1"}}},
		State: StateFlags{Recording: true, Record: true},
	}
	for name, answer := range map[string]any{
		"watch":      Watch{Token: "token", Cursor: "cursor"},
		"watchDelta": delta,
		"watchNudge": Nudge{Token: "token", Data: true, Recording: true, Record: true, Ended: EndRoom},
		// The one that reaches every page: nothing is on the wire.
		"watchNudgeBare": Nudge{Token: "", Data: false, Recording: false, Record: false, Ended: ""},
	} {
		encoded, marshalErr := json.MarshalIndent(answer, "", "  ")
		require.NoError(t, marshalErr)
		requireGolden(t, name+".json", string(encoded))
	}
}
