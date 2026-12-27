package query

import (
	"slices"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/problems"
)

// The producer of what the checks found (problems.Source.Name), and what the id of a person's check begins with.
const (
	sourceChecks = "checks"
	personChecks = "user/"
)

// MaxScopeValues is how many values of one dimension [Query.Within] takes: more than a query's text has terms for.
const MaxScopeValues = 64

// Within narrows the search to the problems whose scope has one of values in dimension, as a scope.<dimension>: term does, whatever the case.
func (q *Query) Within(dimension string, values []string) error {
	if dimension == "" || len(values) == 0 || len(values) > MaxScopeValues {
		return &ValueError{Key: scopePrefix + dimension}
	}
	label := scopePrefix + dimension
	q.all = append(q.all, func(r *problems.Record) bool {
		of := r.Labels[label]
		return slices.ContainsFunc(values, func(value string) bool { return strings.EqualFold(of, value) })
	})
	return nil
}

// ChecksOf narrows the search to what the checks of plugin found on connection: not what a person's checks found there.
func (q *Query) ChecksOf(plugin, connection string) {
	q.all = append(q.all, func(r *problems.Record) bool {
		return r.Source.Name == sourceChecks && r.Source.Plugin == plugin && r.Source.Connection == connection && !strings.HasPrefix(r.Labels["check"], personChecks)
	})
}
