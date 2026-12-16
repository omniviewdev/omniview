package graphquery

import (
	"context"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

// Info says whether the history can be read and, for a named connection, whether recording is on.
// A caller refused the primary connection learns nothing of its switches, regardless of other targets.
// Without a named connection, the global switch and build status need no reach. Only an authenticated
// host window may learn more without a reach or see global usage and environment sizes. Other
// callers learn the start only for the environments they read.
// An unavailable history is an answer, not an error. A history that is off is never opened.
func (h *Hub) Info(ctx context.Context, principal invocation.Principal, request InfoRequest, opts ...Option) (Info, error) {
	if err := h.admits(ctx, principal, OperationInfo); err != nil {
		return Info{}, err
	}
	target := Target{PluginID: request.PluginID, Route: request.Route, Reference: nil, page: nil}
	if err := ValidateTarget(target, TargetOptional); err != nil {
		return Info{}, err
	}
	own := h.ownWindow(ctx, principal)
	chosen := optionsOf(opts)
	chosen.size = own && chosen.size
	c := h.begin(OperationInfo, principal, target, chosen)
	named := target.Route.Connection != "" || len(c.extra) != 0
	if named {
		if err := c.infoReach(ctx); err != nil {
			return Info{}, err
		}
	}
	if !h.gate.Active() {
		return unavailableInfo(ReasonOff), nil
	}
	info, err := h.reader.Info(ctx)
	// A browser may start before its first connection. Only the absence of a provider
	// is public here; even a failure of the actual store stays behind the reach check.
	if err == nil && !info.Available && info.Reason == graphhistory.ReasonNotInBuild {
		return unavailableInfo(ReasonNotInBuild), nil
	}
	if !named && !own {
		if reachErr := c.infoReach(ctx); reachErr != nil {
			return Info{}, reachErr
		}
	}
	if err != nil {
		return Info{}, h.Words(ctx, OperationInfo, err)
	}
	if !info.Available {
		return unavailableInfo(Reason(info.Reason)), nil
	}
	if target.Route.Connection != "" && !h.gate.Enabled(target.PluginID, target.Route.Connection) {
		return unavailableInfo(ReasonOff), nil
	}
	var usage Usage
	if own {
		usage = usageOf(info.Usage)
	}
	result := Info{
		Available: true, Reason: "", Version: info.Version, Usage: usage, Size: Size{UsedBytes: 0, CapBytes: 0, OverCap: false}, HistoryStart: "",
		Settings: settingsOf(info.Settings), Promptness: string(info.Promptness), NeighbourhoodDepth: h.depth(), Skipped: []Skipped{},
	}
	if named {
		if len(c.reach.Allow()) > 0 {
			result.HistoryStart = historyStartOf(info.Horizons, c.reach.Allow())
			if chosen.size {
				result.Size = sizeOf(info.Environments, c.reach.Allow())
			}
		} else {
			// A connection that reaches nothing is told nothing of when the history it shares began, in whichever field: with one environment the usage says it
			// too. The sizes stay.
			result.Usage.HistoryStart = ""
		}
		result.Skipped = c.skipped()
	}
	return result, nil
}

func (c *call) infoReach(ctx context.Context) error {
	reach, err := c.readsOf(ctx)
	if err != nil {
		return err
	}
	if c.primaryNotPermitted(reach) || (len(reach.Allow()) == 0 && (c.target.Route.Connection == "" || firstReason(reach, true) == access.NotPermitted)) {
		return c.refusal(ctx, access.NotPermitted)
	}
	c.reach = reach
	return nil
}

func unavailableInfo(reason Reason) Info {
	return Info{
		Available: false, Reason: reason, Version: "", Usage: Usage{FileBytes: 0, LogBytes: 0, UsedBytes: 0, FreeBytes: 0, HistoryStart: ""},
		Size: Size{UsedBytes: 0, CapBytes: 0, OverCap: false}, HistoryStart: "", Settings: []Setting{}, Promptness: "", NeighbourhoodDepth: 0, Skipped: []Skipped{},
	}
}

func usageOf(usage graphhistory.Usage) Usage {
	return Usage{FileBytes: usage.FileBytes, LogBytes: usage.LogBytes, UsedBytes: usage.UsedBytes, FreeBytes: usage.FreeBytes, HistoryStart: Instant(usage.HistoryStart)}
}

func settingsOf(settings []graphhistory.Setting) []Setting {
	listed := make([]Setting, len(settings))
	for i, setting := range settings {
		listed[i] = Setting{Name: setting.Name, Value: setting.Value}
	}
	return listed
}

// sizeOf adds up what the history says it holds of the environments that allow holds a population of, against the caps it keeps for them. An environment that the history
// does not list holds nothing, and has no cap that the host gave: it adds nothing. The cap is that of the connection's environments together, so that one with no cap
// leaves it unsaid.
func sizeOf(environments []graphhistory.EnvironmentUsage, allow []graphhistory.Population) Size {
	size := Size{UsedBytes: 0, CapBytes: 0, OverCap: false}
	capped := true
	for _, usage := range environments {
		if !slices.ContainsFunc(allow, func(population graphhistory.Population) bool { return population.Environment == usage.Environment }) {
			continue
		}
		size.UsedBytes += usage.UsedBytes
		size.CapBytes += usage.CapBytes
		size.OverCap = size.OverCap || usage.OverCap
		capped = capped && usage.CapBytes > 0
	}
	if !capped {
		size.CapBytes = 0
	}
	return size
}

// historyStartOf is the instant the history answers from for every environment that the reach holds, which is the latest of their starts: the environments that hold nothing yet
// have none. It is empty when none has one.
func historyStartOf(horizons []graphhistory.Horizon, allow []graphhistory.Population) Instant {
	var start graphhistory.Instant
	for _, horizon := range horizons {
		if slices.ContainsFunc(allow, func(population graphhistory.Population) bool { return population.Environment == horizon.Environment }) {
			start = latest(start, horizon.HistoryStart)
		}
	}
	return Instant(start)
}
