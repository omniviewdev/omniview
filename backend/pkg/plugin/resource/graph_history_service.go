package resource

import (
	"context"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// graphHistoryReach is what a call may reach: the environment recorded for its connection, the populations it may
// read, and how to name a resource of the history in the caller's own terms.
type graphHistoryReach struct {
	// Environment is the environment recorded for the connection the call names. It is empty for a call that names none.
	Environment graphhistory.Environment
	// Allow is what the caller may read now. It is never empty: a caller that may read nothing has no reach.
	Allow []graphhistory.Population
	// Locate names a resource of the history as the caller's connections name it, with the current authority of
	// the connection, and reports false when the caller has no connection to its environment now.
	Locate func(graphhistory.Ref) (graphHistoryLocation, bool)
}

// graphHistoryLocation is a recorded resource named in the host's terms.
type graphHistoryLocation struct {
	PluginID  string
	Route     resourcev2.AccessRoute
	Reference resourcev2.ResourceReference
}

// graphHistoryReachFunc computes the reach of a call: the ingest's, which knows the environments of the connections it
// records. A test replaces it.
type graphHistoryReachFunc func(context.Context, GraphHistoryTarget) (graphHistoryReach, error)

// GraphHistorySettings is what the host reads of the graph history settings. The host's settings provider holds them;
// a test answers from memory.
type GraphHistorySettings interface {
	// Active says whether the history is on as a whole: the person's first switch. Off, nothing is recorded, nothing is read and the
	// history files are left alone, whatever else is set.
	Active() bool
	// Enabled says whether recording is on for a connection of a plugin.
	Enabled(pluginID, connection string) bool
	// NeighbourhoodDepth is how many steps around a resource a graph view shows to begin with.
	NeighbourhoodDepth() int
	// RetentionDays is how many days of history are kept.
	RetentionDays() int
	// MaxSizeBytes is the most the history may use, in bytes.
	MaxSizeBytes() int64
	// Promptness is how soon the history commits what the host reports: the person's choice between a history that follows its
	// resources as they change and a smaller one.
	Promptness() graphhistory.Promptness
}

// GraphHistoryService reads the history of the resources of the host's connections: the versions of one resource, the
// resources around it as of an instant, the resources of a type whose names begin with a prefix, what changed in a window,
// and since when each population was observed. It is the only way a window reaches the history, and it records nothing:
// the ingest of the host does. What a person does to the history, clearing it, removing older details or compacting it, is
// [GraphHistoryAdminService]'s.
//
// A connection reads from the history only what that connection is itself observing now. A population, a type and a scope, is
// in the reach of a call only while one of the connection's own sources holds a listing of exactly that population that the
// history took, that was whole when it was taken and has stayed whole, and follows it: not starting, not interrupted, not stopped,
// not refused by the plugin, not listed in part, not waiting for the history to be listed again, and planned from the catalog as
// it is. The history is shared by every connection to the same environment, and sharing changes nothing for what a connection
// does not observe: a connection whose credential cannot read a type or a scope reads nothing of it. Inside the populations it
// observes it reads everything the history holds, whichever connection recorded it and however long ago: reach is by population,
// not by time. The reach is computed for every call from what the sources observe at that moment and is cached nowhere. A call
// about a kind of the connection's plan that it does not observe now is answered UNAVAILABLE, which a page may ask again; any
// other call that reaches nothing is answered as a call about a type that was never recorded.
//
// Every call is admitted as a resource read is: the target is admitted by the host's boundary and checked against the route's
// current catalog, the history is asked for the populations the caller may read now, and the resource a call is about is refused
// before the history is asked when it lies outside them. Every resource that comes back is admitted again before it is shown, and
// refused when it lies outside those populations. A result says how far to trust it: the populations that were not observed,
// whether it reaches before the history starts, and which bound cut it.
type GraphHistoryService struct {
	*GraphHistoryAdmission
	actionWindows invocation.AuthenticatedWindows
	reach         graphHistoryReachFunc
}

// GraphHistoryOption sets what the host knows of the service beyond its admission.
type GraphHistoryOption func(*GraphHistoryService)

// WithAuthenticatedActionHistory requires transport-authenticated windows for action history.
// Without this option ActionRuns is unavailable, and the other history calls retain their own realm.
func WithAuthenticatedActionHistory(windows invocation.AuthenticatedWindows) GraphHistoryOption {
	return func(s *GraphHistoryService) {
		s.actionWindows = windows
	}
}

// NewGraphHistoryService returns the service that reads the history, over the admission it shares with the service that maintains
// it ([NewGraphHistoryAdminService]). The ingest of the admission may be nil.
func NewGraphHistoryService(admission *GraphHistoryAdmission, options ...GraphHistoryOption) *GraphHistoryService {
	service := &GraphHistoryService{
		GraphHistoryAdmission: admission, actionWindows: invocation.AuthenticatedWindows{WindowRealm: nil},
		reach: func(ctx context.Context, target GraphHistoryTarget) (graphHistoryReach, error) {
			return admission.ingest.reach(ctx, admission.boundary, target)
		},
	}
	for _, option := range options {
		option(service)
	}
	return service
}

// reachOf computes the reach of a call, and checks the allow list it returns. A call about a resource is about one the caller may
// read: a resource of a type or a scope outside the list is answered as one that was never recorded, before the history is asked
// anything, so that what the history says of the neighbours or the versions of a resource it was not allowed to read is never
// passed on.
func (s *GraphHistoryService) reachOf(ctx context.Context, call *graphHistoryCall) error {
	reach, err := s.reach(ctx, call.target)
	if err != nil {
		return err
	}
	if len(reach.Allow) > graphhistory.MaxAllow {
		return resourcev2.NewError("RESOURCE_LIMIT", "The caller can reach more populations than one read covers.")
	}
	if err = graphhistory.ValidateAllow(reach.Allow); err != nil {
		return s.backendError(ctx, call.operation, err)
	}
	if reference := call.target.Reference; reference != nil && !graphHistoryAllowed(reach.Allow, subject(reach, *reference)) {
		return s.backendError(ctx, call.operation, graphhistory.ErrNotFound)
	}
	call.reach = reach
	return nil
}

// subject names the resource a call is about in the history's terms: the environment of the connection, the type, the
// scope key and the ID of the address. The authority and the provider belong to the connection, not to the resource,
// and the history never sees them.
func subject(reach graphHistoryReach, reference resourcev2.ResourceReference) graphhistory.Ref {
	return graphhistory.Ref{
		Environment: reach.Environment,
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

// resourceOf names a resource the history returned in the caller's terms, and admits it again, once for a call. The
// history was asked for what the caller may read, and it is not trusted to have kept to it: a resource that cannot be
// named for the caller, or that the boundary refuses, fails the whole call and is never shown. The key of its address
// is the host's own, the one a live record of the resource carries.
func (s *GraphHistoryService) resourceOf(ctx context.Context, call *graphHistoryCall, ref graphhistory.Ref) (GraphHistoryResource, error) {
	if !graphHistoryAllowed(call.reach.Allow, ref) {
		return GraphHistoryResource{}, resourcev2.NewError("INTERNAL", "Graph history returned a resource the caller may not read.")
	}
	if known, ok := call.located[ref]; ok {
		return known, nil
	}
	var location graphHistoryLocation
	located := false
	if call.reach.Locate != nil {
		location, located = call.reach.Locate(ref)
	}
	if !located {
		return GraphHistoryResource{}, resourcev2.NewError("RESET_REQUIRED", "The connection changed while the history was read.")
	}
	if _, err := s.admitReference(ctx, call.operation, location.PluginID, location.Route, location.Reference); err != nil {
		return GraphHistoryResource{}, err
	}
	addressKey, err := resourcev2.AddressKey(location.Reference.Address)
	if err != nil {
		return GraphHistoryResource{}, err
	}
	resource := GraphHistoryResource{PluginID: location.PluginID, Route: location.Route, Reference: location.Reference, AddressKey: addressKey}
	call.located[ref] = resource
	return resource, nil
}
