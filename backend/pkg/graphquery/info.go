package graphquery

import (
	"context"
	"errors"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

// Info says whether the history can be read, and why not when it cannot. A history that is turned off says so without being asked anything, so that its files
// are left alone. A request that names a connection also asks whether recording is on for it; one that names none asks about the history as a whole. An
// unavailable history is an answer and never an error, so a window can ask before it shows anything. What it says of a connection is what that connection
// observes: the start of the history is told only to a connection that reaches something of it, and a connection that reaches nothing is told nothing of the
// environment it shares. The size and the settings are those of the whole history.
func (h *Hub) Info(ctx context.Context, principal invocation.Principal, request InfoRequest) (Info, error) {
	target := Target{PluginID: request.PluginID, Route: request.Route, Reference: nil}
	if err := ValidateTarget(target, TargetOptional); err != nil {
		return Info{}, err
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
		Available: true, Reason: "", Version: info.Version, Usage: usageOf(info.Usage), HistoryStart: "", Settings: settingsOf(info.Settings),
		Promptness: string(info.Promptness), NeighbourhoodDepth: h.depth(),
	}
	if target.Route.Connection != "" {
		c := h.begin(OperationInfo, principal, target)
		if c.reachOf(ctx) == nil {
			result.HistoryStart = historyStartOf(info.Horizons, c.reach.Environment)
		} else {
			// A connection that reaches nothing is told nothing of when the history it shares began, in whichever field: with one environment the usage says it
			// too. The sizes stay.
			result.Usage.HistoryStart = ""
		}
	}
	return result, nil
}

func unavailableInfo(reason Reason) Info {
	return Info{
		Available: false, Reason: reason, Version: "", Usage: Usage{FileBytes: 0, LogBytes: 0, UsedBytes: 0, FreeBytes: 0, HistoryStart: ""},
		HistoryStart: "", Settings: []Setting{}, Promptness: "", NeighbourhoodDepth: 0,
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

func historyStartOf(horizons []graphhistory.Horizon, environment graphhistory.Environment) Instant {
	for _, horizon := range horizons {
		if horizon.Environment == environment {
			return Instant(horizon.HistoryStart)
		}
	}
	return ""
}

// Holds asks whether the history holds a resource of a type of an environment, one that exists or one that was removed, as of an instant. It is the host's own
// question, about an environment it named itself, and no caller's: it reaches no connection and shows nothing. A page with no match and a cursor is a read that
// the bound on its work ended: it cannot rule the type out, so it counts as holding it.
func (h *Hub) Holds(ctx context.Context, environment graphhistory.Environment, resourceType string, at graphhistory.Instant) (bool, error) {
	result, err := h.reader.Find(ctx, graphhistory.FindQuery{
		Environment: environment, Type: resourceType, Scope: "", Prefix: "", Name: "", Labels: nil, Key: graphhistory.Key{Kind: "", Value: "", Relationship: ""},
		At: at, Limit: 1, Cursor: "", Allow: []graphhistory.Population{{Environment: environment, Type: resourceType, Scope: ""}}, IncludeRemoved: true,
	})
	if errors.Is(err, graphhistory.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return len(result.Matches) > 0 || result.Next != "", nil
}
