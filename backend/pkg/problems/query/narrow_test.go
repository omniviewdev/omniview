package query

import (
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/problems"
	"github.com/omniviewdev/plugin-sdk/pkg/severity"
)

// A search may be narrowed by what its text cannot carry, such as more values of one dimension than a query has terms.
func TestSearchNarrowedToScopeValues(t *testing.T) {
	registry := fixture(t)
	keys := func(narrow func(q *Query) error) []string {
		q, err := Parse("", now, nil)
		require.NoError(t, err)
		require.NoError(t, narrow(&q))
		answer, err := Search(registry.Snapshot(), all(), q, "", 0)
		require.NoError(t, err)
		found := []string{}
		for _, record := range answer.Rows {
			found = append(found, record.Key)
		}
		return found
	}
	within := func(dimension string, values ...string) func(q *Query) error {
		return func(q *Query) error { return q.Within(dimension, values) }
	}

	assert.ElementsMatch(t, []string{"crash"}, keys(within("zone", "A")))
	many := []string{"a", "b"}
	for i := range MaxScopeValues - 2 {
		many = append(many, "none-"+strconv.Itoa(i))
	}
	assert.ElementsMatch(t, []string{"crash", "disk"}, keys(within("zone", many...)))
	assert.Empty(t, keys(within("other", "a")))
	// What has no such dimension is left out, also where the empty text is asked for.
	assert.Empty(t, keys(within("other", "")))

	q := Query{}
	require.Error(t, q.Within("", []string{"a"}))
	require.Error(t, q.Within("zone", nil))
	require.Error(t, q.Within("zone", append(many, "one-too-many")))
}

// Only a check whose id begins with the plugin's is one of its checks: not another plugin's on the same connection, not a person's.
// What the list left out is counted of the findings of checks on that connection alone.
func TestSearchNarrowedToTheChecksOfAPluginLeavesOutAllOthers(t *testing.T) {
	registry := problems.New(nil)
	t.Cleanup(registry.Close)
	record := func(key, check string) problems.Record {
		return problems.Record{
			Key: key, Severity: severity.Error, Label: "Cannot start", Title: key + " cannot start.",
			Subject: problems.Subject{Kind: problems.SubjectResource, Plugin: "p", Connection: "c", AddressKey: key},
			Labels:  map[string]string{"check": check},
		}
	}
	// A key past its bound is left out of the list, and counted as lost of its source.
	lost := record(strings.Repeat("k", 1<<16), "p/start")
	registry.Publish(problems.Source{Name: "checks", Plugin: "p", Connection: "c"}, []problems.Record{
		record("own", "p/start"), record("third", "karpenter/drift"), record("alike", "p-other/start"), record("mine", "user/mine"), lost,
	}, nil)
	registry.Publish(problems.Source{Name: "checks", Plugin: "p", Connection: "other"}, []problems.Record{record("elsewhere", "p/start"), lost}, nil)
	registry.Publish(problems.Source{Name: "alerts"}, []problems.Record{lost}, nil)

	q := Query{}
	q.ChecksOf("p", "c")
	answer, err := Search(registry.Snapshot(), all(), q, "", 0)
	require.NoError(t, err)
	require.Len(t, answer.Rows, 1)
	assert.Equal(t, "own", answer.Rows[0].Key)
	assert.Equal(t, 1, answer.LeftOut)

	whole, err := Search(registry.Snapshot(), all(), Query{}, "", 0)
	require.NoError(t, err)
	assert.Equal(t, 3, whole.LeftOut)
}
