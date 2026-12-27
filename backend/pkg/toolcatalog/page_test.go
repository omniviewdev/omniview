package toolcatalog

import (
	"math/rand/v2"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
)

// randomCatalog is entries with titles, ids and connections of many lengths, so that pages are cut both by their limit and
// by their size.
func randomCatalog(random *rand.Rand) Snapshot {
	nouns := []string{"widget", "gadget", "gizmo", "lever"}
	verbs := []string{"get", "check", "drain", "scale"}
	effects := []sdkaction.Effect{sdkaction.EffectRead, sdkaction.EffectWrite, sdkaction.EffectDestructive}
	var entries []*Entry
	for i := range 20 + random.IntN(60) {
		noun, verb := nouns[random.IntN(len(nouns))], verbs[random.IntN(len(verbs))]
		var connections []string
		for c := range random.IntN(7) {
			connections = append(connections, "c"+strconv.Itoa(c)+strings.Repeat("x", random.IntN(2)*180))
		}
		entry := &Entry{
			ID:     "fixture-plugin/" + noun + "/" + verb + "/" + strconv.Itoa(1000+i) + strings.Repeat("i", random.IntN(3)*100),
			Plugin: "fixture-plugin", Lane: LaneOp, Name: verb, Title: noun + " " + verb + strings.Repeat(" long", random.IntN(12)),
			Summary: strings.Repeat("s", random.IntN(160)), Effect: effects[random.IntN(len(effects))], Connections: connections,
			Resource: &ResourceFacet{Type: "t:" + noun, Kind: noun, ActionsIndexed: true},
		}
		entries = append(entries, made(entry))
	}
	return snapshotOf(entries...)
}

// A shorter page of a result is what the search with that limit answers: its rows, its cursor and what it says of the
// whole, on every page of every query.
func TestAShorterPageIsTheSearchOfThatLimit(t *testing.T) {
	random := rand.New(rand.NewPCG(7, 11))
	queries := []Query{
		{Text: "widget"}, {Text: "widget check"}, {Text: "wigdet drian"}, {Text: "gadget -drain -scale"}, {Text: "effect:read"},
		{Text: "plugin:fixture-plugin -lever"}, {Plugin: "fixture-plugin"}, {Text: "get", Hint: Hint{Type: "t:gizmo"}}, {},
	}
	var pages int
	for range 40 {
		snapshot := randomCatalog(random)
		query := queries[random.IntN(len(queries))]
		query.Limit = 1 + random.IntN(maxRows)
		for {
			whole, err := Search(snapshot, open(), query)
			require.NoError(t, err)
			for _, limit := range []int{20, 10, 9, 8, 5, 2, 1} {
				if limit > query.Limit {
					continue
				}
				asked := query
				asked.Limit = limit
				want, wantErr := Search(snapshot, open(), asked)
				require.NoError(t, wantErr)
				got := whole.Shorter(limit)
				require.Equal(t, want.Rows, got.Rows, "%+v of %d", asked, query.Limit)
				require.Equal(t, want.Cursor, got.Cursor, "%+v of %d", asked, query.Limit)
				assert.Equal(t, want.Total, got.Total)
				assert.Equal(t, want.Complete, got.Complete)
				assert.Equal(t, want.Reading, got.Reading)
				pages++
			}
			if whole.Cursor == "" {
				break
			}
			query.Cursor = whole.Cursor
		}
	}
	assert.Greater(t, pages, 200, "the table has pages to compare")
}

func TestAQueryLeavesOutNoMoreThanItsBound(t *testing.T) {
	snapshot := snapshotOf(widget("a", "fixture-plugin", sdkaction.EffectRead, "c1"))
	terms := func(n int, term string) string {
		var out strings.Builder
		out.WriteString("widget")
		for i := range n {
			out.WriteString(" " + term + strconv.Itoa(i))
		}
		return out.String()
	}
	for name, one := range map[string]struct {
		text string
		want error
	}{
		"words left out at the bound":   {terms(maxQueryTerms, "-q"), nil},
		"one past it":                   {terms(maxQueryTerms+1, "-q"), ErrQueryTerms},
		"keys count with them":          {terms(maxQueryTerms, "-q") + " lane:op", ErrQueryTerms},
		"keys left out":                 {terms(maxQueryTerms+1, "-kind:q"), ErrQueryTerms},
		"many words are read as before": {terms(40, "w"), nil},
	} {
		_, err := Search(snapshot, open(), Query{Text: one.text})
		if one.want == nil {
			require.NoError(t, err, name)
			continue
		}
		require.ErrorIs(t, err, one.want, name)
		assert.Contains(t, err.Error(), strconv.Itoa(maxQueryTerms), "the refusal names the bound")
	}
}

// A search whose caller went away stops where it stands.
func TestACancelledSearchStops(t *testing.T) {
	entries := make([]*Entry, 5000)
	for i := range entries {
		entries[i] = widget("e"+strconv.Itoa(10000+i), "fixture-plugin", sdkaction.EffectRead, "c1")
	}
	snapshot := snapshotOf(entries...)
	for name, query := range map[string]Query{"a search": {Text: "widget"}, "the overview": {}} {
		done, asked := make(chan struct{}), 0
		access := open()
		access.Entry = func(*Entry) bool {
			if asked++; asked == 1 {
				close(done)
			}
			return true
		}
		query.Done = done
		result, err := Search(snapshot, access, query)
		require.ErrorIs(t, err, ErrStopped, name)
		assert.Zero(t, result, name)
		assert.Less(t, asked, len(entries), name)
	}
}
