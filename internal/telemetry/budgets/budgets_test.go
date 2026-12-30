package budgets_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/telemetry/budgets"
	hostregistry "github.com/omniviewdev/omniview/telemetry"
)

func check(t *testing.T, doc string) []string {
	t.Helper()
	f, err := budgets.Parse([]byte("version: 1\nbudgets:\n" + doc))
	require.NoError(t, err)
	policy, err := hostregistry.Policy()
	require.NoError(t, err)
	return budgets.Check(f, policy)
}

func TestTheShippedBudgetsMatchTheRegistry(t *testing.T) {
	f, err := budgets.Load("../../../perf/budgets.yaml")
	require.NoError(t, err)
	require.NotEmpty(t, f.Budgets)
	policy, err := hostregistry.Policy()
	require.NoError(t, err)
	require.Empty(t, budgets.Check(f, policy))
}

func TestAValidBudgetPasses(t *testing.T) {
	require.Empty(t, check(t, `
  - {id: a, owner: core, metric: omniview.binding.duration, quantile: 0.95, unit: ms, tiers: {low: 250, mid: 100}}
  - {id: b, owner: core, metric: omniview.startup.phase.duration, quantile: 0.95, unit: ms, tiers: {low: 3000}, match: {omniview.startup.phase: ui_interactive}}
  - {id: c, owner: core, metric: omniview.ui.frame.duration, quantile: 0.95, unit: refresh_interval, tiers: {low: 2}}
  - {id: d, owner: core, metric: omniview.stall.count, per: omniview.session.count, unit: per1000, tiers: {low: 5}}
`))
}

func TestEachKindOfBadBudgetFails(t *testing.T) {
	cases := []struct {
		name, doc, want string
	}{
		{"undeclared metric", `
  - {id: a, owner: core, metric: omniview.nope, quantile: 0.5, unit: ms, tiers: {low: 1}}`,
			`a: metric "omniview.nope" is not declared`},
		{"undeclared event", `
  - {id: a, owner: core, event: nope, per: omniview.session.count, unit: per1000, tiers: {low: 1}}`,
			`a: event "nope" is not declared`},
		{"threshold is not a bucket bound", `
  - {id: a, owner: core, metric: omniview.binding.duration, quantile: 0.95, unit: ms, tiers: {low: 200}}`,
			`a: tier low threshold 200 is not a bucket bound`},
		{"unit differs from the metric", `
  - {id: a, owner: core, metric: omniview.binding.duration, quantile: 0.95, unit: By, tiers: {low: 250}}`,
			`a: unit "By" does not match metric`},
		{"refresh interval on a byte metric", `
  - {id: a, owner: core, metric: omniview.process.memory.rss, quantile: 0.95, unit: refresh_interval, tiers: {low: 2}}`,
			`a: unit "refresh_interval" does not match`},
		{"rate on a histogram", `
  - {id: a, owner: core, metric: omniview.binding.duration, per: omniview.session.count, unit: per1000, tiers: {low: 5}}`,
			`a: unit per1000 needs a counter`},
		{"missing id", `
  - {owner: core, metric: omniview.binding.duration, quantile: 0.95, unit: ms, tiers: {low: 250}}`,
			`budgets[0]: id is required`},
		{"missing owner", `
  - {id: a, metric: omniview.binding.duration, quantile: 0.95, unit: ms, tiers: {low: 250}}`,
			`a: owner is required`},
		{"duplicate id", `
  - {id: a, owner: core, metric: omniview.binding.duration, quantile: 0.95, unit: ms, tiers: {low: 250}}
  - {id: a, owner: core, metric: omniview.binding.duration, quantile: 0.99, unit: ms, tiers: {low: 250}}`,
			`a: duplicate id`},
		{"no low tier", `
  - {id: a, owner: core, metric: omniview.binding.duration, quantile: 0.95, unit: ms, tiers: {mid: 250}}`,
			`a: tiers.low is required`},
		{"unknown match attribute", `
  - {id: a, owner: core, metric: omniview.binding.duration, quantile: 0.95, unit: ms, tiers: {low: 250}, match: {omniview.nope: x}}`,
			`a: match key "omniview.nope" is not a declared attribute`},
		{"match span not declared", `
  - {id: a, owner: core, metric: omniview.span.duration, quantile: 0.95, unit: ms, tiers: {low: 1}, match: {omniview.span.operation: nope.span}}`,
			`a: match value "nope.span" is not a declared value`},
		{"match value not declared", `
  - {id: a, owner: core, metric: omniview.startup.phase.duration, quantile: 0.95, unit: ms, tiers: {low: 1}, match: {omniview.startup.phase: nope}}`,
			`a: match value "nope" is not a declared value`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			problems := check(t, tc.doc)
			require.NotEmpty(t, problems)
			require.Contains(t, strings.Join(problems, "\n"), tc.want)
		})
	}
}

func TestAnExponentialMetricAcceptsAnyThreshold(t *testing.T) {
	require.Empty(t, check(t, `
  - {id: a, owner: core, metric: omniview.ipc.heartbeat.rtt, quantile: 0.95, unit: ms, tiers: {low: 123.4}}`))
}

func TestUnknownKeysAreRejected(t *testing.T) {
	_, err := budgets.Parse([]byte("version: 1\nbudgets:\n  - {id: a, treshold: 1}\n"))
	require.Error(t, err)
}
