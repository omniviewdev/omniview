package plugin

import (
	"context"
	"slices"
	"sync"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/lifecycle"
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	lc "github.com/omniviewdev/plugin-sdk/pkg/v1/lifecycle"
)

// sensitiveLiteralsTimeout bounds one plugin's answer. A slow plugin must not hold a report back.
const sensitiveLiteralsTimeout = 500 * time.Millisecond

type literalTarget struct {
	id     string
	client *lc.Client
}

// literalTargets lists the lifecycle clients of the running plugins, holding the inventory lock only while copying.
func (pm *pluginManager) literalTargets() []literalTarget {
	pm.recordsMu.RLock()
	defer pm.recordsMu.RUnlock()
	targets := make([]literalTarget, 0, len(pm.records))
	for id, record := range pm.records {
		if record.Phase != lifecycle.PhaseRunning || record.Backend == nil || record.Backend.Exited() {
			continue
		}
		raw, err := record.Backend.Dispense("lifecycle")
		if err != nil {
			continue
		}
		if client, ok := raw.(*lc.Client); ok {
			targets = append(targets, literalTarget{id: id, client: client})
		}
	}
	return targets
}

// fetchLiterals asks one plugin; a failure adds nothing and logs the error class only.
func (pm *pluginManager) fetchLiterals(ctx context.Context, t literalTarget) []string {
	callCtx, cancel := context.WithTimeout(ctx, sensitiveLiteralsTimeout)
	defer cancel()
	resp, err := t.client.GetSensitiveLiterals(callCtx)
	if err != nil {
		if pm.logger != nil {
			pm.logger.Debugw(ctx, "plugin sensitive literals unavailable", "pluginID", t.id, "errorClass", telemetryutil.ErrorClass(err))
		}
		return nil
	}
	values := make([]string, 0, len(resp.GetLiterals()))
	for _, lit := range resp.GetLiterals() {
		if v := lit.GetValue(); v != "" {
			values = append(values, v)
		}
	}
	return values
}

// SensitiveLiterals asks every running plugin for the literals it has seen this session (context names, server
// addresses, namespaces) and returns them sorted and without duplicates, for the report scrubber. The plugins are
// asked in parallel. A plugin that does not serve the call, fails, or misses the timeout adds nothing. The values
// must go to the scrubber only: never log, store or show them.
func (pm *pluginManager) SensitiveLiterals(ctx context.Context) []string {
	targets := pm.literalTargets()
	answers := make([][]string, len(targets))
	var wg sync.WaitGroup
	for i, t := range targets {
		wg.Add(1)
		go func() {
			defer wg.Done()
			answers[i] = pm.fetchLiterals(ctx, t)
		}()
	}
	wg.Wait()
	out := slices.Concat(answers...)
	slices.Sort(out)
	return slices.Compact(out)
}
