package problemsource_test

import (
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/omniview/backend/pkg/checks/memports"
	"github.com/omniviewdev/omniview/backend/pkg/checks/problemsource"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
	"github.com/omniviewdev/plugin-sdk/pkg/severity"
)

// The list's rebuild of one connection of 20,000 findings, of which one says another thing than before.
func BenchmarkRebuildOneChange(b *testing.B) {
	// As many as a plugin may hold: four checks, each at its own limit.
	const objectsOfEach = checks.MaxOpenFindings
	r := newRig(b)
	packed := make([]check.Check, checks.MaxPluginFindings/objectsOfEach)
	for i := range packed {
		packed[i] = check.Check{
			ID: plugin + "/failed-" + strconv.Itoa(i), Version: "1.0.0", Title: "Widget has failed", Category: check.CategoryReliability,
			Severity: severity.Error, Maturity: check.MaturityStable, Target: check.Target{Provider: plugin, Type: "widget"},
			When: `self.facts.status == "failed"`, Message: "the widget has failed",
		}
	}
	require.Empty(b, r.engine.LoadPacks(plugin, []check.Pack{{Schema: check.PackSchema, Checks: packed}}))
	objects := make([]memports.Object, objectsOfEach)
	for i := range objects {
		objects[i] = failed("w"+strconv.Itoa(i), "failed")
	}
	rebuild := func() {
		r.source.Changed(plugin, connection)
		problemsource.Flush(r.source)
	}
	r.put(objects...)
	rebuild()
	listed := len(r.registry.Snapshot().Records)
	require.GreaterOrEqual(b, listed, checks.MaxPluginFindings)
	b.ReportAllocs()
	for i := 0; b.Loop(); i++ {
		b.StopTimer()
		status := "failed"
		if i%2 == 0 {
			status = "fine"
		}
		objects[0] = failed("w0", status)
		r.put(objects...)
		b.StartTimer()
		rebuild()
	}
	b.ReportMetric(float64(listed), "rows")
}
