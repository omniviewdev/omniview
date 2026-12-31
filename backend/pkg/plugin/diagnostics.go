package plugin

import (
	"context"
	"errors"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/lifecycle"
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	"github.com/omniviewdev/omniview/internal/telemetry"
	lc "github.com/omniviewdev/plugin-sdk/pkg/v1/lifecycle"
	lifecyclepb "github.com/omniviewdev/plugin-sdk/proto/v1/lifecycle"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// State observers are installed only after successful activation. Failed startup
// records therefore never contribute an active plugin or a matching decrement.
func (pr *pluginRecords) recordPluginActivation(pluginID string) {
	telemetry.RecordPluginActive(telemetry.WithPlugin(pr.metricContext(), pluginID), 1)
}

// metricContext is the context of the host for metric records, which no lifecycle
// observer receives a caller context for.
func (pr *pluginRecords) metricContext() context.Context {
	if ctx := pr.hostContext(); ctx != nil {
		return ctx
	}
	return context.Background()
}

func pluginTransitionMeasurements(t lifecycle.Transition) (activeDelta int64, crashed bool) {
	if t.From == t.To {
		return 0, false
	}
	if t.From == lifecycle.PhaseRunning {
		activeDelta--
	}
	if t.To == lifecycle.PhaseRunning {
		activeDelta++
	}
	return activeDelta, t.From == lifecycle.PhaseRunning && t.To == lifecycle.PhaseRecovering
}

func (pr *pluginRecords) recordPluginTransition(pluginID string, t lifecycle.Transition) {
	delta, crashed := pluginTransitionMeasurements(t)
	ctx := telemetry.WithPlugin(pr.metricContext(), pluginID)
	if delta != 0 {
		telemetry.RecordPluginActive(ctx, delta)
	}
	if crashed {
		telemetry.RecordPluginCrash(ctx)
	}
}

// DiagnosticsTargets lists running backends for the diagnostics poller. It
// holds the inventory lock only while copying; calls happen in the poller.
// Generation is the backend value itself, so a replaced backend is a new
// generation and its cached capability probe is discarded.
//
//nolint:gocognit // One pass over the records; the nesting is the functions that each target gets.
func (pr *pluginRecords) DiagnosticsTargets() []telemetry.PluginDiagnosticsTarget {
	pr.recordsMu.RLock()
	defer pr.recordsMu.RUnlock()
	targets := make([]telemetry.PluginDiagnosticsTarget, 0, len(pr.records))
	for id, record := range pr.records {
		if record.Phase != lifecycle.PhaseRunning || record.Backend == nil {
			continue
		}
		backend := record.Backend
		lifecycleClient := func(ctx context.Context) (*lc.Client, error) {
			if backend.Exited() {
				return nil, errors.New("plugin backend is not running")
			}
			raw, err := backend.Dispense("lifecycle")
			if err != nil {
				// Builtin in-process backends serve no lifecycle RPC; a stopped
				// external backend ends its generation. Neither is retried.
				if pr.logger != nil {
					pr.logger.Debugw(ctx, "plugin lifecycle capability unavailable for diagnostics",
						"pluginID", id, "errorClass", telemetryutil.ErrorClass(err))
				}
				return nil, status.Error(codes.Unimplemented, "plugin serves no lifecycle capability")
			}
			client, ok := raw.(*lc.Client)
			if !ok {
				return nil, status.Error(codes.Unimplemented, "plugin lifecycle client lacks diagnostics")
			}
			return client, nil
		}
		targets = append(targets, telemetry.PluginDiagnosticsTarget{
			PluginID: id, Generation: backend,
			Fetch: func(ctx context.Context) (*lifecyclepb.GetDiagnosticsResponse, error) {
				client, err := lifecycleClient(ctx)
				if err != nil {
					return nil, err
				}
				// Schema 2 is asked for; a plugin of an older SDK answers with schema 1.
				return client.GetDiagnostics(ctx, telemetry.PluginDiagnosticsSchema)
			},
			Health: func(ctx context.Context) (*lifecyclepb.HealthCheckResponse, error) {
				client, err := lifecycleClient(ctx)
				if err != nil {
					return nil, err
				}
				return client.HealthCheck(ctx)
			},
		})
	}
	return targets
}
