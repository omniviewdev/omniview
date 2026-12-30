package desktop_test

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/omniview/backend/pkg/checks/desktop"
	"github.com/omniviewdev/omniview/backend/pkg/checks/memports"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
)

// BenchmarkListOnePage is one page of 10,000 findings.
func BenchmarkListOnePage(b *testing.B) {
	inputs, held := memports.NewInputs(), new(host)
	engine := checks.New(b.Context(), checks.Ports{
		Inputs: inputs, Settings: memports.NewSettings(), Clock: checks.SystemClock(), Sink: new(memports.Sink),
		Redactor: memports.NewRedactor(),
	}, checks.Options{Workers: 1, Turn: 0, PluginFindings: 100_000, MinClockStep: 0})
	b.Cleanup(func() { require.NoError(b, engine.Close()) })
	require.Empty(b, engine.LoadPacks(plugin, []check.Pack{{Schema: check.PackSchema, Checks: []check.Check{widgetCheck()}}}))
	observed := checks.Connection{ID: connectionID("one"), Provider: plugin}
	require.NoError(b, engine.Observe(observed))
	held.watched = []resource.CheckWatched{{PluginID: plugin, Connection: "one", Provider: plugin, ID: observed.ID}}
	objects := make([]memports.Object, 10_000)
	for i := range objects {
		objects[i] = failed(fmt.Sprintf("w%05d", i))
	}
	inputs.Put(observed, widgetType, objects...)
	engine.Flush()
	service, err := desktop.New(desktop.Config{
		Engine: engine, Host: held, Windows: &windows{refuse: nil}, Events: desktop.NewEvents(func(string, string) {}),
		Settings: new(kept), Packs: new(kept), Fixes: new(fixer), Press: press,
	})
	require.NoError(b, err)

	b.ReportAllocs()
	for b.Loop() {
		answer, listErr := service.List(b.Context(), `{"limit":500}`)
		if listErr != nil || len(answer.Findings) != 500 {
			b.Fatal(listErr)
		}
	}
}
