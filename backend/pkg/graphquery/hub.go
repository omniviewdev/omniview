package graphquery

import (
	"context"
	"errors"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// Reader is the part of the history that the hub reads through: the seam's reads, and none of its writes or its maintenance. The hub is the only reader of the
// seam, so that what a caller may read is decided in one place and every answer is held to it.
type Reader interface {
	Info(ctx context.Context) (graphhistory.Info, error)
	History(ctx context.Context, query graphhistory.HistoryQuery) (graphhistory.HistoryResult, error)
	ActionRuns(ctx context.Context, query graphhistory.ActionRunsQuery) (graphhistory.ActionRunsResult, error)
	Neighbourhood(ctx context.Context, query graphhistory.NeighbourhoodQuery) (graphhistory.NeighbourhoodResult, error)
	Find(ctx context.Context, query graphhistory.FindQuery) (graphhistory.FindResult, error)
	Changes(ctx context.Context, query graphhistory.ChangesQuery) (graphhistory.ChangesResult, error)
	Coverage(ctx context.Context, query graphhistory.CoverageQuery) (graphhistory.CoverageResult, error)
	Statement(ctx context.Context, query graphhistory.StatementQuery) (graphhistory.StatementResult, error)
	Catalog(ctx context.Context, query graphhistory.CatalogQuery) (graphhistory.CatalogResult, error)
}

// Location is a recorded resource named in the host's terms.
type Location struct {
	PluginID  string
	Route     resourcev2.AccessRoute
	Reference resourcev2.ResourceReference
}

// Reach is what a call may reach: the environment recorded for its connection, the populations it may read, and how to name what the history returns in the
// caller's own terms.
type Reach struct {
	// Environment is the environment recorded for the connection the call names. It is empty for a call that names none.
	Environment graphhistory.Environment
	// Allow is what the caller may read now. It is never empty: a caller that may read nothing has no reach.
	Allow []graphhistory.Population
	// Locate names a resource of the history as the caller's connections name it, with the current authority of the connection, and reports false when the
	// caller has no connection to its environment now. It is asked about a population too, which it names with an empty name: the hub never shows an
	// environment handle, so every one the history returns is located or the call fails.
	Locate func(graphhistory.Ref) (Location, bool)
}

// ReachFunc computes the reach of a call: what the caller may read, which the host decides from what the connections of the caller observe at that moment.
type ReachFunc func(ctx context.Context, principal invocation.Principal, target Target) (Reach, error)

// AdmitFunc admits one resource of an answer again, for an operation, before the answer shows it: the history was asked for what the caller may read and is not
// trusted to have kept to it.
type AdmitFunc func(ctx context.Context, operation string, location Location) error

// Gate says whether the history is open to a call, and what a person chose to clear.
type Gate interface {
	// Active says whether the history is on as a whole: the person's first switch.
	Active() bool
	// Enabled says whether recording is on for a connection of a plugin.
	Enabled(pluginID, connection string) bool
	// ClearedIn is the instant a person last chose to clear one of the environments, empty when none was chosen.
	ClearedIn(environments []graphhistory.Environment) graphhistory.Instant
	// ClearingIn says whether a clearing of the environment is waiting or being done.
	ClearingIn(environment graphhistory.Environment) bool
}

// Reporter is told what a window is not: that a read failed for a reason of the history, or that the history answered a statement with something that breaks the
// rules of the seam. The host logs the class of the error and never its text, which may name a path.
type Reporter interface {
	// Failed says that the history failed an operation.
	Failed(ctx context.Context, operation string, err error)
	// Broke says that the history answered an operation with what the seam does not allow, and which rule.
	Broke(ctx context.Context, operation string, err error)
}

// Config is what the hub stands on. The host builds it from the history, its ingest and its settings.
type Config struct {
	Reader Reader
	Reach  ReachFunc
	Admit  AdmitFunc
	Gate   Gate
	// Depth is how many steps around a resource a graph view shows to begin with: the person's setting.
	Depth  func() int
	Report Reporter
}

// Hub is the one reader of the recorded graph. A call names the principal it is made for, and the hub computes what that principal may read before it asks the
// history anything, holds every answer to it, names every resource of an answer in the caller's terms, and never shows an environment handle. It imports no
// window and no plugin, so a headless caller can use it as the host's windows do.
type Hub struct {
	reader Reader
	reach  ReachFunc
	admit  AdmitFunc
	gate   Gate
	depth  func() int
	report Reporter
}

// New returns the hub over what the host gives it.
func New(config Config) *Hub {
	return &Hub{reader: config.Reader, reach: config.Reach, admit: config.Admit, gate: config.Gate, depth: config.Depth, report: config.Report}
}

// call is the state of one read.
type call struct {
	hub       *Hub
	operation string
	principal invocation.Principal
	target    Target
	reach     Reach
	located   map[graphhistory.Ref]Resource
}

func (h *Hub) begin(operation string, principal invocation.Principal, target Target) *call {
	return &call{hub: h, operation: operation, principal: principal, target: target, reach: Reach{Environment: "", Allow: nil, Locate: nil}, located: nil}
}

// words turns what the history or the reach returned into the host's words.
func (c *call) words(ctx context.Context, err error) error { return c.hub.Words(ctx, c.operation, err) }

// Words turns what the history or the reach computation returned into the host's words. Only the error classes of the seam are told apart, and none of the
// text of an error reaches a window: a file error names a path.
func (h *Hub) Words(ctx context.Context, operation string, err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return err
	case errors.Is(err, graphhistory.ErrUnavailable), errors.Is(err, graphhistory.ErrClosed):
		return resourcev2.NewError("UNAVAILABLE", "Graph history is not available.")
	case errors.Is(err, graphhistory.ErrInvalid):
		return resourcev2.NewError("INVALID_REQUEST", "The graph history request is not valid.")
	case errors.Is(err, graphhistory.ErrNotFound):
		return resourcev2.NewError("NOT_FOUND", "No history was found for this request.")
	case errors.Is(err, graphhistory.ErrLimit):
		return resourcev2.NewError("RESOURCE_LIMIT", "The graph history request is over a limit.")
	}
	h.report.Failed(ctx, operation, err)
	return resourcev2.NewError("INTERNAL", "Graph history could not complete the request.")
}

// available says whether the history can serve the connection of a call: the history must be on, it must be open, and recording must be on for a connection the
// call names. Info says the same, so a window that asked first is never refused. A history that is off is not asked anything, so that its files are left alone.
func (h *Hub) available(ctx context.Context, target Target) error {
	if !h.gate.Active() {
		return graphhistory.Unavailable(graphhistory.ReasonOff)
	}
	info, err := h.reader.Info(ctx)
	if err != nil {
		return err
	}
	if !info.Available {
		return graphhistory.Unavailable(info.Reason)
	}
	if target.Route.Connection != "" && !h.gate.Enabled(target.PluginID, target.Route.Connection) {
		return graphhistory.Unavailable(graphhistory.ReasonOff)
	}
	return nil
}

// open starts a read that reaches the history: the history must be able to serve the connection, and the reach of the call is computed and checked before the
// history is asked anything.
func (h *Hub) open(ctx context.Context, operation string, principal invocation.Principal, target Target) (*call, error) {
	c := h.begin(operation, principal, target)
	if err := h.available(ctx, target); err != nil {
		return nil, c.words(ctx, err)
	}
	if err := c.reachOf(ctx); err != nil {
		return nil, err
	}
	return c, nil
}

// reachOf computes the reach of a call, and checks the allow list it returns. A call about a resource is about one the caller may read: a resource of a type or a
// scope outside the list is answered as one that was never recorded, before the history is asked anything, so that what the history says of the neighbours or the
// versions of a resource it was not allowed to read is never passed on.
func (c *call) reachOf(ctx context.Context) error {
	reach, err := c.hub.reach(ctx, c.principal, c.target)
	if err != nil {
		return err
	}
	if len(reach.Allow) > MaxAllow {
		return resourcev2.NewError("RESOURCE_LIMIT", "The caller can reach more populations than one read covers.")
	}
	if err = graphhistory.ValidateAllow(reach.Allow); err != nil {
		return c.words(ctx, err)
	}
	if reference := c.target.Reference; reference != nil && !allowed(reach.Allow, subject(reach.Environment, *reference)) {
		return c.words(ctx, graphhistory.ErrNotFound)
	}
	c.reach = reach
	return nil
}

// allowed reports whether a population of the list holds a resource: the environment, the type, and a scope that is the population's or one within it.
func allowed(allow []graphhistory.Population, ref graphhistory.Ref) bool {
	return slices.ContainsFunc(allow, func(population graphhistory.Population) bool { return population.Covers(ref) })
}

// subject names the resource a call is about in the history's terms: the environment of the connection, the type, the scope key and the ID of the address. The
// authority and the provider belong to the connection, not to the resource, and the history never sees them.
func subject(environment graphhistory.Environment, reference resourcev2.ResourceReference) graphhistory.Ref {
	return graphhistory.Ref{
		Environment: environment,
		Type:        reference.Address.Type,
		Scope:       graphhistory.ScopeKey(scopeEntries(reference.Address.Scope)),
		Name:        reference.Address.ID,
	}
}

func scopeEntries(scope []resourcev2.ScopeEntry) []graphhistory.ScopeEntry {
	entries := make([]graphhistory.ScopeEntry, len(scope))
	for i, entry := range scope {
		entries[i] = graphhistory.ScopeEntry{Dimension: entry.Dimension, Value: entry.Value}
	}
	return entries
}

// locate names a recorded resource or population in the caller's terms. What cannot be named for the caller fails the whole call: it is never shown.
func (c *call) locate(ref graphhistory.Ref) (Location, error) {
	if c.reach.Locate != nil {
		if location, found := c.reach.Locate(ref); found {
			return location, nil
		}
	}
	var none resourcev2.ResourceReference
	return Location{PluginID: "", Route: resourcev2.AccessRoute{Connection: ""}, Reference: none}, resourcev2.NewError("RESET_REQUIRED", "The connection changed while the history was read.")
}

// resourceOf names a resource the history returned in the caller's terms, and admits it again, once for a call. The history was asked for what the caller may
// read, and it is not trusted to have kept to it: a resource that cannot be named for the caller, or that the host refuses, fails the whole call and is never
// shown. The incarnation is the one the history recorded of the resource in the answer, empty when it holds none.
func (c *call) resourceOf(ctx context.Context, ref graphhistory.Ref, incarnation string) (Resource, error) {
	known, ok := c.located[ref]
	if !ok {
		var err error
		if known, err = c.nameOf(ctx, ref); err != nil {
			return Resource{}, err
		}
	}
	if incarnation != "" {
		known.Reference.Incarnation = &incarnation
	}
	return known, nil
}

// nameOf names a resource the history returned for the first time in a call, admits it, and keeps it for the rest of the call.
func (c *call) nameOf(ctx context.Context, ref graphhistory.Ref) (Resource, error) {
	if !allowed(c.reach.Allow, ref) {
		return Resource{}, resourcev2.NewError("INTERNAL", "Graph history returned a resource the caller may not read.")
	}
	location, err := c.locate(ref)
	if err != nil {
		return Resource{}, err
	}
	if err = c.hub.admit(ctx, c.operation, location); err != nil {
		return Resource{}, err
	}
	key, keyErr := resourcev2.AddressKey(location.Reference.Address)
	if keyErr != nil {
		return Resource{}, keyErr
	}
	named := Resource{PluginID: location.PluginID, Subject: resourcev2.Subject{Route: location.Route, Reference: location.Reference, Part: nil}, AddressKey: key}
	if c.located == nil {
		c.located = make(map[graphhistory.Ref]Resource)
	}
	c.located[ref] = named
	return named, nil
}

// connectionOf names the connection of the caller that observes a population of the history.
func (c *call) connectionOf(ref graphhistory.Ref) (string, error) {
	location, err := c.locate(ref)
	if err != nil {
		return "", err
	}
	return location.Route.Connection, nil
}

// settledOf is the instant a history says its answer is complete up to, when it is one: an instant that is not in the form of an instant is the history's fault
// and is no instant, so a window claims nothing of how complete the answer is.
func settledOf(settled graphhistory.Instant) Instant {
	if _, err := settled.Micros(); err != nil {
		return ""
	}
	return Instant(settled)
}
