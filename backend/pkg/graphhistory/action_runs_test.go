package graphhistory_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

func sampleActionRun() graphhistory.ActionRun {
	return graphhistory.ActionRun{
		Environment: "cluster", RunID: "r-1", PluginID: "kubernetes", ActionID: "drain",
		DescriptorDigest: strings.Repeat("a", 64), ParamsHash: strings.Repeat("9", 64),
		ActorKind: "agent", SessionLabel: "0123abcd", Outcome: "failed", Started: "9", Finished: "10",
		Incomplete: true, Links: []graphhistory.ActionLink{
			{Node: graphhistory.Ref{Environment: "cluster", Type: "nodes", Name: "worker"}, Role: graphhistory.ActionRoleTarget},
			{Node: graphhistory.Ref{Environment: "cluster", Type: "pods", Scope: "namespace=qa", Name: "web"}, Incarnation: "pod-id", Role: graphhistory.ActionRoleAffected, Disposition: graphhistory.ActionDispositionAccepted},
		},
	}
}

func TestActionRunValidation(t *testing.T) {
	require.NoError(t, sampleActionRun().Validate())
	rollback := sampleActionRun()
	rollback.Admitted = "11"
	require.NoError(t, rollback.Validate(), "an admission stamp may be later than the wall-clock finish")
	unlinked := sampleActionRun()
	unlinked.Links = nil
	require.NoError(t, unlinked.Validate())

	for _, test := range []struct {
		name   string
		change func(*graphhistory.ActionRun)
	}{
		{"unlinked without environment", func(r *graphhistory.ActionRun) { r.Links, r.Environment = nil, "" }},
		{"mixed environments", func(r *graphhistory.ActionRun) { r.Links[1].Node.Environment = "another" }},
		{"no run ID", func(r *graphhistory.ActionRun) { r.RunID = "" }},
		{"no plugin ID", func(r *graphhistory.ActionRun) { r.PluginID = "" }},
		{"no action ID", func(r *graphhistory.ActionRun) { r.ActionID = "" }},
		{"non-UTF-8 action ID", func(r *graphhistory.ActionRun) { r.ActionID = "\xff" }},
		{"uppercase descriptor digest", func(r *graphhistory.ActionRun) { r.DescriptorDigest = strings.Repeat("A", 64) }},
		{"prefixed descriptor digest", func(r *graphhistory.ActionRun) { r.DescriptorDigest = "sha256:" + r.DescriptorDigest }},
		{"absent parameters digest", func(r *graphhistory.ActionRun) { r.ParamsHash = "" }},
		{"non-hex parameters digest", func(r *graphhistory.ActionRun) { r.ParamsHash = strings.Repeat("z", 64) }},
		{"noncanonical start", func(r *graphhistory.ActionRun) { r.Started = "09" }},
		{"noncanonical admission", func(r *graphhistory.ActionRun) { r.Admitted = "09" }},
		{"missing finish", func(r *graphhistory.ActionRun) { r.Finished = "" }},
		{"finish before start", func(r *graphhistory.ActionRun) { r.Finished = "8" }},
		{"full session ID", func(r *graphhistory.ActionRun) { r.SessionLabel = "0123abcd-dead-4000-8000-012345678901" }},
		{"session label with markup", func(r *graphhistory.ActionRun) { r.SessionLabel = "<abcdef>" }},
		{"person with session label", func(r *graphhistory.ActionRun) { r.ActorKind = "person" }},
		{"unknown actor kind", func(r *graphhistory.ActionRun) { r.ActorKind = "system" }},
		{"nonterminal outcome", func(r *graphhistory.ActionRun) { r.Outcome = "running" }},
		{"target with disposition", func(r *graphhistory.ActionRun) { r.Links[0].Disposition = graphhistory.ActionDispositionUncertain }},
		{"affected without disposition", func(r *graphhistory.ActionRun) { r.Links[1].Disposition = "" }},
		{"unknown role", func(r *graphhistory.ActionRun) { r.Links[1].Role = "related" }},
		{"invalid incarnation text", func(r *graphhistory.ActionRun) { r.Links[1].Incarnation = "uid\x00" }},
		{"duplicate identity and role", func(r *graphhistory.ActionRun) { r.Links = append(r.Links, r.Links[1]) }},
	} {
		t.Run(test.name, func(t *testing.T) {
			run := sampleActionRun()
			test.change(&run)
			require.ErrorIs(t, run.Validate(), graphhistory.ErrInvalid)
		})
	}
}

func TestActionRunActionIDUsesRecordBudget(t *testing.T) {
	run := sampleActionRun()
	run.ActionID = strings.Repeat("a", graphhistory.MaxNameBytes+1) + "\x00\n\U0001f680"
	require.NoError(t, run.Validate(), "action IDs use the SDK's UTF-8 grammar, not the graph label limit")

	run.Links = nil
	run.ActionID = strings.Repeat("<", graphhistory.MaxActionRunBytes/6)
	raw, err := json.Marshal(run)
	require.NoError(t, err)
	require.Greater(t, len(raw), graphhistory.MaxActionRunBytes)
	require.ErrorIs(t, run.Validate(), graphhistory.ErrInvalid, "the header alone can exceed the encoded budget")
}

func TestActionRunLinkAndEncodedByteBounds(t *testing.T) {
	run := sampleActionRun()
	link := run.Links[1]
	run.Links = make([]graphhistory.ActionLink, graphhistory.MaxActionLinks+1)
	for i := range run.Links {
		link.Incarnation = fmt.Sprintf("uid-%d", i)
		run.Links[i] = link
	}
	require.ErrorIs(t, run.Validate(), graphhistory.ErrInvalid)
	run.Links = run.Links[:graphhistory.MaxActionLinks]
	require.NoError(t, run.Validate())

	run.Links = run.Links[:1024]
	unescaped := strings.Repeat("x", graphhistory.MaxNameBytes)
	for i := range run.Links {
		run.Links[i].Node.Name = unescaped
	}
	require.NoError(t, run.Validate())
	escaped := strings.Repeat("<", graphhistory.MaxNameBytes)
	base, err := json.Marshal(run)
	require.NoError(t, err)
	remaining := graphhistory.MaxActionRunBytes - len(base)
	// Each '<' replacing an 'x' adds five bytes of JSON escaping.
	for i := range run.Links {
		n := min(remaining/5, len(escaped))
		if n == 0 {
			break
		}
		run.Links[i].Node.Name = escaped[:n] + unescaped[n:]
		remaining -= 5 * n
	}
	require.NoError(t, run.Validate())
	run.Admitted = "11"
	withAdmission, err := json.Marshal(run)
	require.NoError(t, err)
	require.Greater(t, len(withAdmission), graphhistory.MaxActionRunBytes)
	require.ErrorIs(t, run.Validate(), graphhistory.ErrInvalid, "the optional admission stamp counts toward the byte bound")
	run.Admitted = ""
	for i := range run.Links {
		run.Links[i].Node.Name = escaped
	}
	raw, err := json.Marshal(run)
	require.NoError(t, err)
	require.Greater(t, len(raw), graphhistory.MaxActionRunBytes)
	require.ErrorIs(t, run.Validate(), graphhistory.ErrInvalid, "the bound counts escaped JSON bytes, not raw text bytes")
}

func TestActionLinkEncodedBytesIncludesJSONEscapes(t *testing.T) {
	link := sampleActionRun().Links[1]
	link.Node.Name = "<&\"\\\n\t\x01\u2028\u2029\u03bc>"
	raw, err := json.Marshal(link)
	require.NoError(t, err)
	require.Equal(t, len(raw), link.EncodedBytes())
}

func TestActionRunsQueryAndPageValidation(t *testing.T) {
	run := sampleActionRun()
	link := run.Links[1]
	query := graphhistory.ActionRunsQuery{
		Node: link.Node, Incarnation: link.Incarnation, From: "10", To: "11", Limit: 1, Cursor: "prior-page",
		Allow: []graphhistory.Population{{Environment: link.Node.Environment, Type: link.Node.Type, Scope: link.Node.Scope}},
	}
	require.NoError(t, query.Validate())
	for name, change := range map[string]func(*graphhistory.ActionRunsQuery){
		"empty allow":         func(q *graphhistory.ActionRunsQuery) { q.Allow = nil },
		"negative limit":      func(q *graphhistory.ActionRunsQuery) { q.Limit = -1 },
		"limit over max":      func(q *graphhistory.ActionRunsQuery) { q.Limit = graphhistory.MaxActionRuns + 1 },
		"oversize cursor":     func(q *graphhistory.ActionRunsQuery) { q.Cursor = strings.Repeat("A", graphhistory.MaxCursorBytes+1) },
		"invalid cursor text": func(q *graphhistory.ActionRunsQuery) { q.Cursor = "\xff" },
		"empty time window":   func(q *graphhistory.ActionRunsQuery) { q.From = q.To },
	} {
		t.Run(name, func(t *testing.T) {
			invalid := query
			change(&invalid)
			require.ErrorIs(t, invalid.Validate(), graphhistory.ErrInvalid)
		})
	}
	denied := query
	denied.Node.Scope = "namespace=another"
	require.ErrorIs(t, denied.Validate(), graphhistory.ErrNotFound)
	projected := run
	projected.Links = []graphhistory.ActionLink{link}
	page := graphhistory.ActionRunsResult{Runs: []graphhistory.ActionRun{projected}}
	require.NoError(t, page.Validate(query))

	page.Runs[0] = run
	require.ErrorIs(t, page.Validate(query), graphhistory.ErrInvalid, "one authorized link cannot authorize the whole run")
	page.Runs[0] = projected
	query.Incarnation = ""
	require.ErrorIs(t, page.Validate(query), graphhistory.ErrInvalid, "an empty incarnation is not a wildcard")
	query.Incarnation = link.Incarnation
	query.To = run.Finished
	require.ErrorIs(t, page.Validate(query), graphhistory.ErrInvalid, "the end of the window is exclusive")
	query.From, query.To = "", ""
	page.Next = query.Cursor
	require.ErrorIs(t, page.Validate(query), graphhistory.ErrInvalid, "a continuation must advance")
}

func TestActionRunsPageByteBudgetIncludesContinuation(t *testing.T) {
	newer := sampleActionRun()
	link := newer.Links[1]
	newer.Links = []graphhistory.ActionLink{link}
	older := newer
	older.RunID, older.Finished = "r-2", "9"
	query := graphhistory.ActionRunsQuery{
		Node: link.Node, Incarnation: link.Incarnation,
		Allow: []graphhistory.Population{{Environment: link.Node.Environment, Type: link.Node.Type}},
	}
	page := graphhistory.ActionRunsResult{Runs: []graphhistory.ActionRun{newer, older}}
	raw, err := json.Marshal(page)
	require.NoError(t, err)
	page.Runs[0].ActionID += strings.Repeat("x", graphhistory.MaxActionRunsPageBytes-len(raw))
	require.NoError(t, page.Validate(query), "the two rows fit exactly without a continuation")

	page.Next = "<\u2028>"
	raw, err = json.Marshal(page)
	require.NoError(t, err)
	require.Equal(t, len(raw), graphhistory.ActionRunsPageBytes(2, page.Runs[0].EncodedBytes()+older.EncodedBytes(), page.Next))
	require.Greater(t, len(raw), graphhistory.MaxActionRunsPageBytes)
	require.ErrorIs(t, page.Validate(query), graphhistory.ErrInvalid, "the actual escaped cursor counts toward the bound")

	page.Runs = page.Runs[:1]
	raw, err = json.Marshal(page.Runs[0])
	require.NoError(t, err)
	page.Runs[0].ActionID += strings.Repeat("x", graphhistory.MaxActionRunBytes-len(raw))
	require.Equal(t, graphhistory.MaxActionRunBytes, page.Runs[0].EncodedBytes())
	require.NoError(t, page.Validate(query), "one valid row may need the full budget plus envelope and cursor")
}

func TestActionRunsReadOrdersNumericTimeAndProjectsBothRoles(t *testing.T) {
	newer := sampleActionRun()
	affected := newer.Links[1]
	target := affected
	target.Role, target.Disposition = graphhistory.ActionRoleTarget, ""
	newer.Links = []graphhistory.ActionLink{target, affected}
	older := newer
	older.RunID, older.Finished = "r-2", "9"
	query := graphhistory.ActionRunsQuery{
		Node: affected.Node, Incarnation: affected.Incarnation,
		Allow: []graphhistory.Population{{Environment: affected.Node.Environment, Type: affected.Node.Type}},
	}
	page := graphhistory.ActionRunsResult{Runs: []graphhistory.ActionRun{newer, older}}
	require.NoError(t, page.Validate(query), "both roles may describe the same exact identity")
	page.Runs[0], page.Runs[1] = older, newer
	require.ErrorIs(t, page.Validate(query), graphhistory.ErrInvalid, "finish times order numerically, not by text or run ID")
}
