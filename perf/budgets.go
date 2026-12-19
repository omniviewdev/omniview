// Package perf embeds budgets.yaml, the one file that defines "too slow" per machine tier, so the
// host can read the budget of the tier it runs on.
package perf

import _ "embed"

// Budgets is the content of budgets.yaml.
//
//go:embed budgets.yaml
var Budgets []byte
