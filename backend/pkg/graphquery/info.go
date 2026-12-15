package graphquery

import (
	"context"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

// Info says whether the history can be read, and why not when it cannot. A history that is turned off says so without being asked anything, so that its files
// are left alone. A request that names a connection also asks whether recording is on for it; one that names none asks about the history as a whole. An
// unavailable history is an answer and never an error, so a window can ask before it shows anything. What it says of a connection is what that connection
// observes: the start of the history and the size of what it holds are told only to a connection that reaches something of it, and a connection that reaches nothing is told
// nothing of the environment it shares. The usage and the settings are those of the whole history; the size is that of the environments the connection reads, as the history
// measures each against the cap it keeps for it, and only to a call that asks for it ([WithSize]): a size counts what is recorded of every population of an environment, those
// the caller may not read included.
//
// What the history says of itself is told only to a caller that may read it: a kind of caller that reads no graph, and a caller that may not read the connection the
// request names, are refused before the history is asked anything, and learn nothing of whether it is on, how large it is or what it is set to.
func (h *Hub) Info(ctx context.Context, principal invocation.Principal, request InfoRequest, opts ...Option) (Info, error) {
	if err := h.admits(ctx, principal); err != nil {
		return Info{}, err
	}
	target := Target{PluginID: request.PluginID, Route: request.Route, Reference: nil}
	if err := ValidateTarget(target, TargetOptional); err != nil {
		return Info{}, err
	}
	c := h.begin(OperationInfo, principal, target, opts)
	named := len(c.targets()) > 0
	if named {
		reach, err := c.readsOf(ctx)
		if err != nil {
			return Info{}, err
		}
		if len(reach.Allow()) == 0 && firstReason(reach) == access.NotPermitted {
			return Info{}, c.refusal(ctx, access.NotPermitted)
		}
		c.reach = reach
	}
	if !h.gate.Active() {
		return unavailableInfo(ReasonOff), nil
	}
	info, err := h.reader.Info(ctx)
	if err != nil {
		return Info{}, h.Words(ctx, OperationInfo, err)
	}
	if !info.Available {
		return unavailableInfo(Reason(info.Reason)), nil
	}
	if target.Route.Connection != "" && !h.gate.Enabled(target.PluginID, target.Route.Connection) {
		return unavailableInfo(ReasonOff), nil
	}
	result := Info{
		Available: true, Reason: "", Version: info.Version, Usage: usageOf(info.Usage), Size: Size{UsedBytes: 0, CapBytes: 0, OverCap: false}, HistoryStart: "",
		Settings: settingsOf(info.Settings), Promptness: string(info.Promptness), NeighbourhoodDepth: h.depth(), Skipped: []Skipped{},
	}
	if named {
		if len(c.reach.Allow()) > 0 {
			result.HistoryStart = historyStartOf(info.Horizons, c.reach.Allow())
			if c.size {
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
