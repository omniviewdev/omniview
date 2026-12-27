package query

import (
	"slices"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/problems"
)

// The producer of what the checks found (problems.Source.Name).
const sourceChecks = "checks"

// MaxScopeValues is how many values of one dimension [Query.Within] takes: more than a query's text has terms for.
const MaxScopeValues = 64

// Within narrows the search to the problems whose scope has one of values in dimension, as a scope.<dimension>: term does, whatever the case. What has no such dimension is left out, whatever the values.
func (q *Query) Within(dimension string, values []string) error {
	if dimension == "" || len(values) == 0 || len(values) > MaxScopeValues {
		return &ValueError{Key: scopePrefix + dimension}
	}
	label := scopePrefix + dimension
	q.all = append(q.all, func(r *problems.Record) bool {
		of := r.Labels[label]
		return of != "" && slices.ContainsFunc(values, func(value string) bool { return strings.EqualFold(of, value) })
	})
	return nil
}

// ChecksOf narrows the search to what the checks of plugin found on connection: those whose ids begin with the plugin's, which is not left to the host having run no other there. The count of what the list left out is then that of the checks on
// the connection alone.
func (q *Query) ChecksOf(plugin, connection string) {
	source := problems.Source{Name: sourceChecks, Plugin: plugin, Connection: connection, Window: ""}
	own := plugin + "/"
	q.losses = func(lost problems.Source) bool { return lost == source }
	q.all = append(q.all, func(r *problems.Record) bool {
		return r.Source == source && strings.HasPrefix(r.Labels["check"], own)
	})
}
