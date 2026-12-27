package query

import (
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A search may be narrowed by what its text cannot carry: more values of one dimension than a query has terms, and the plugin whose checks found the problems.
func TestSearchNarrowedToScopeValuesAndToTheChecksOfAPlugin(t *testing.T) {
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

	of := func(plugin, connection string) []string {
		return keys(func(q *Query) error { q.ChecksOf(plugin, connection); return nil })
	}
	assert.NotEmpty(t, of("fixture-plugin", "c1"))
	assert.Empty(t, of("another", "c1"))
	assert.Empty(t, of("fixture-plugin", "another"))

	q := Query{}
	assert.Error(t, q.Within("", []string{"a"}))
	assert.Error(t, q.Within("zone", nil))
	assert.Error(t, q.Within("zone", append(many, "one-too-many")))
}
