package resource

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	sdkgraph "github.com/omniviewdev/plugin-sdk/pkg/v1/hostgraph"
)

// The host graph that the backend of a plugin reads: the SDK's [sdkgraph.Service], served by the host for one process generation of one plugin. The plugin reads the graph as itself, at any time, and
// the host decides what it may read: the principal is the host's own ([invocation.ForPlugin], one for each generation, so that its holder is stable for the process and new for the next), the plugin
// names no principal and no other plugin (an empty plugin is its own and any other is refused), and every call is admitted by the host's boundary, runs in the pool of calls that the guests of the host
// share, and reads through the hub, which holds every answer to the reach of the plugin's rule: its own connections, recorded populations, no key link, no stub, no anchor, no count of a whole
// population, no live source followed, and runs without who made them or with what. A handle that an answer gives opens for this generation of this plugin and for nobody else (the hub binds it to the holder
// of the principal), so that it stops opening when the process ends.

// The classes of a call that the audit and the words of the SDK name besides those the package already has.
const (
	hostGraphCancelledCode   = "CANCELLED"
	hostGraphGrantDeniedCode = "GRANT_DENIED"
	hostGraphDeniedCode      = "PERMISSION_DENIED"
	hostGraphNotFoundCode    = "NOT_FOUND"
)

// The words of what a call came to, as the audit of the host records it.
const (
	hostGraphSucceeded = "succeeded"
	hostGraphRefused   = "refused"
	hostGraphFailed    = "failed"
	hostGraphCancelled = "cancelled"

	// Keep bursts useful without allowing a refused-call loop to fill the log.
	hostGraphAuditBurst = 16
)

// HostGraphEvent is what the host records of a call of the backend of a plugin: who made it (the plugin and the generation of its process), what it was (the operation, as the hub names it) and on which
// connections of the plugin, and how it came out. It holds no parameter, resource name or part of an answer.
// Suppressed counts the calls omitted since the last row; at retirement it can stand alone.
type HostGraphEvent struct {
	At          time.Time
	PluginID    string
	Generation  string
	Operation   string
	Connections []string
	Outcome     string
	Suppressed  uint64
}

// HostGraphServer serves the graph of the host to the backends of plugins. It is not a Wails service: nothing a window can call is on it. The plugin manager asks it for the service of each
// process generation that it starts ([HostGraphServer.Process]).
type HostGraphServer struct {
	admission *GraphHistoryAdmission
	hub       *graphquery.Hub
	reads     *GraphReadPool
	audit     func(HostGraphEvent)
}

// NewHostGraphServer returns the server over the admission that the services of the graph history share, so that a plugin's calls draw on the same pool of slots, and the hub that reads the graph.
// The optional audit function receives individual calls and counts of suppressed rows, without a lock held.
func NewHostGraphServer(admission *GraphHistoryAdmission, hub *graphquery.Hub, audit func(HostGraphEvent)) *HostGraphServer {
	return &HostGraphServer{admission: admission, hub: hub, reads: NewGraphReadPool(admission), audit: audit}
}

// HostGraphProcess is the host graph of one generation of the process of one plugin. Its principal is issued once and is the same for every call and every watch of the generation, so that the cursors, the
// handles and the watches that it hands out are held by this generation and by no other.
type HostGraphProcess struct {
	server     *HostGraphServer
	plugin     string
	generation string
	scope      *invocation.Scope
	principal  invocation.Principal
	retiring   sync.Once
	life       context.Context //nolint:containedctx // Shared cancellation for this process generation.
	cancel     context.CancelFunc
	auditMu    sync.Mutex
	window     time.Time
	emitted    int
	pending    int
	suppressed uint64
}

var _ sdkgraph.Service = (*HostGraphProcess)(nil)

// Process issues the service of one generation of the process of a plugin. The plugin manager serves it to the process and retires it when the process ends.
func (s *HostGraphServer) Process(plugin, generation string) *HostGraphProcess {
	scope := invocation.ForPlugin(plugin)
	life, cancel := context.WithCancel(context.Background())
	return &HostGraphProcess{
		server: s, plugin: plugin, generation: generation, scope: scope, principal: scope.Principal(), life: life, cancel: cancel,
		retiring: sync.Once{}, auditMu: sync.Mutex{}, window: time.Time{}, emitted: 0, pending: 0, suppressed: 0,
	}
}

// Retire ends this generation: every watch it holds is let go of and every stream of it ends with the end of the file, no call of it is admitted afterwards, and what its handles and its cursors name
// opens for nobody. It is safe to call more than once.
func (p *HostGraphProcess) Retire() {
	p.retiring.Do(func() {
		p.cancel()
		p.server.reads.Retire(p.principal.Holder())
		var summary HostGraphEvent
		p.record(summary, nil, nil)
	})
}

func (p *HostGraphProcess) isRetired() bool { return p.life.Err() != nil }

// require refuses a call that is not this generation's: what the host decides of what a plugin may read, it decides from the principal that the admission made of the call.
func (p *HostGraphProcess) require(ctx context.Context) error {
	request, admitted := invocation.FromContext(ctx)
	if !admitted || request.Principal() != p.principal || !request.OwnedBy(ctx) {
		return resourcev2.NewError(forbiddenCode, "The graph is read for the plugin that made the call.")
	}
	return nil
}

// Account for a call before retirement can flush the last audit row. Neither
// retirement nor the next caller ever waits on a log write under this lock.
func (p *HostGraphProcess) begin() bool {
	p.auditMu.Lock()
	defer p.auditMu.Unlock()
	if p.isRetired() {
		return false
	}
	p.pending++
	return true
}

// A call finishing after cancellation is still audited. When the burst was
// spent, the last such call flushes the final count on retirement's behalf.
func (p *HostGraphProcess) admitEvent(event *HostGraphEvent) bool {
	p.auditMu.Lock()
	defer p.auditMu.Unlock()
	now := p.server.admission.clock.Now()
	if event.Operation != "" {
		p.pending--
		if p.isRetired() {
			event.Outcome = hostGraphCancelled
		}
		if now.Sub(p.window) >= time.Second {
			p.window, p.emitted = now, 0
		}
		if p.emitted < hostGraphAuditBurst {
			p.emitted++
		} else {
			p.suppressed++
			var summary HostGraphEvent
			*event = summary
		}
	}
	if event.Operation == "" && (p.pending > 0 || p.suppressed == 0 || !p.isRetired()) {
		return false
	}
	event.At, event.Suppressed, p.suppressed = now, p.suppressed, 0
	return true
}

func (p *HostGraphProcess) record(event HostGraphEvent, targets []sdkgraph.Target, connections []sdkgraph.WatchConnection) {
	if !p.admitEvent(&event) || p.server.audit == nil {
		return
	}
	if event.Operation != "" {
		p.auditConnections(&event, targets, connections)
	}
	event.PluginID, event.Generation = apperror.CleanDisplayText(p.plugin), apperror.CleanDisplayText(p.generation)
	for i, name := range event.Connections {
		event.Connections[i], _ = apperror.PublicText(name, graphquery.MaxText)
	}
	p.server.audit(event)
}

// An over-quota call still named its connections. Only admitted calls can
// add the target of a handle; never resolve one just to write a log line.
func (p *HostGraphProcess) auditConnections(event *HostGraphEvent, targets []sdkgraph.Target, named []sdkgraph.WatchConnection) {
	for i := range targets {
		target := &targets[i]
		if target.Connection == "" || target.Handle != "" || target.PluginID != "" && target.PluginID != p.plugin {
			continue
		}
		if !slices.Contains(event.Connections, target.Connection) {
			event.Connections = append(event.Connections, target.Connection)
		}
	}
	for i := range named[:min(len(named), access.MaxConnections)] {
		if named[i].PluginID == "" || named[i].PluginID == p.plugin {
			event.Connections = append(event.Connections, named[i].Connection)
		}
	}
}

// outcomeOf is how a call that failed with err is told to the audit.
func outcomeOf(err error) string {
	if err == nil {
		return hostGraphSucceeded
	}
	if errors.Is(err, context.Canceled) {
		return hostGraphCancelled
	}
	switch graphErrorCode(err) {
	case forbiddenCode, unauthorizedCode, hostGraphDeniedCode, hostGraphGrantDeniedCode:
		return hostGraphRefused
	case hostGraphCancelledCode:
		return hostGraphCancelled
	}
	return hostGraphFailed
}

// The codes that the SDK says a call can end with. Another code of the host is told in the nearest of them: the class of the connection that cannot be read.
func sdkCodeOf(code string) string {
	switch code {
	case forbiddenCode, hostGraphNotFoundCode, scopeCodeInvalidRequest, scopeCodeResourceLimit, scopeCodeResetRequired, sourceReadUnavailableCode, graphTimeoutCode,
		hostGraphCancelledCode, graphInternalCode:
		return code
	case graphConnectionCode, scopeCodeConnectionNotStarted, "CERTIFICATE_ERROR":
		return sourceReadUnavailableCode
	}
	return graphInternalCode
}

// hostGraphError is the error of a call as the plugin is told it: the class of what failed and the host's sentence of the class, as a window is told it, and never the text of an error that the host
// did not classify. A call that ended with its context, or because the process is retired, is told as the SDK tells it.
func hostGraphError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, sdkgraph.ErrUnavailable) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	var app *apperror.AppError
	var classified *resourcev2.ResourceOperationError
	if !errors.As(err, &app) && !errors.As(err, &classified) {
		return resourcev2.NewError(graphInternalCode, apperror.ResourceSentence(graphInternalCode))
	}
	// Window error classification folds a stopped route into INTERNAL. Keep
	// the original catalog code, but never forward its provider-authored text.
	if errors.As(err, &classified) && classified.Code == scopeCodeConnectionNotStarted {
		code := sdkCodeOf(classified.Code)
		return resourcev2.NewError(code, apperror.ResourceSentence(code))
	}
	words := apperror.ForResource(err, "")
	code := sdkCodeOf(words.Code)
	if code != words.Code {
		return resourcev2.NewError(code, apperror.ResourceSentence(code))
	}
	return resourcev2.NewError(code, words.Detail)
}

func forbiddenPlugin() error {
	return resourcev2.NewError(forbiddenCode, "A plugin reads the graph of its own connections only.")
}

// noTarget names no connection: the target of a call that is about none, and of the admission that opens a handle.
func noTarget() invocation.Target {
	return invocation.Target{Provider: "", Connection: "", ResourceType: "", Object: "", Action: "", Scope: nil}
}

// named is a target of the SDK that names a connection, or none, and no resource.
func named(plugin, connection string) sdkgraph.Target {
	return sdkgraph.Target{PluginID: plugin, Connection: connection, Reference: nil, Handle: ""}
}

// connectionTarget names a connection of the plugin in the hub's terms, or none. The plugin is the plugin of the process: another is refused before anything is asked of the host, whatever it names,
// so that what the plugin learns of another plugin's connections is nothing.
func (p *HostGraphProcess) connectionTarget(plugin, connection string) (graphquery.Target, error) {
	if plugin != "" && plugin != p.plugin {
		return graphquery.Target{}, forbiddenPlugin()
	}
	if connection == "" {
		return graphquery.Target{PluginID: "", Route: resourcev2.AccessRoute{Connection: ""}, Reference: nil}, nil
	}
	return graphquery.Target{PluginID: p.plugin, Route: resourcev2.AccessRoute{Connection: connection}, Reference: nil}, nil
}

// resolve names the target of a request in the hub's terms. A handle is opened for this generation of this plugin and for no other caller: it opens under the admission of a call that names no
// connection, and what it names is then admitted as every target is, so that it grants nothing.
func (p *HostGraphProcess) resolve(ctx context.Context, operation string, target sdkgraph.Target) (graphquery.Target, error) {
	if target.PluginID != "" && target.PluginID != p.plugin {
		return graphquery.Target{}, forbiddenPlugin()
	}
	if target.Handle != "" {
		admitted, err := p.server.admission.boundary.Admit(p.scope.Context(ctx), operation, noTarget())
		if err != nil {
			return graphquery.Target{}, err
		}
		return p.server.hub.OpenHandle(admitted, p.principal, graphquery.Handle(target.Handle))
	}
	held, err := p.connectionTarget(target.PluginID, target.Connection)
	held.Reference = target.Reference
	return held, err
}

// hostGraphRun is the part of a call that reads: the hub is asked under the principal of the generation, for the targets that the request named, in the order it named them.
type hostGraphRun func(ctx context.Context, principal invocation.Principal, targets []graphquery.Target) error

// Charge even a refusal before doing any work for the request. A watch takes
// this place only for registration; its subsequent reads borrow their own.
func (p *HostGraphProcess) charged(
	ctx context.Context, operation string, targets []sdkgraph.Target, connections []sdkgraph.WatchConnection, run func(context.Context, *HostGraphEvent) error,
) error {
	if !p.begin() {
		return sdkgraph.ErrUnavailable
	}
	s := p.server.admission
	ctx, cancel := context.WithTimeout(ctx, s.readTimeout)
	defer cancel()
	stop := context.AfterFunc(p.life, cancel)
	defer stop()
	var event HostGraphEvent
	event.Operation = operation
	release, err := s.takeSlot(ctx, p.principal, s.readTimeout)
	if err == nil {
		defer release()
		if err = ctx.Err(); err == nil && !p.isRetired() {
			err = run(ctx, &event)
		}
	}
	event.Outcome = outcomeOf(err)
	p.record(event, targets, connections)
	if p.isRetired() {
		return sdkgraph.ErrUnavailable
	}
	if err == nil {
		err = ctx.Err()
	}
	return hostGraphError(err)
}

func (p *HostGraphProcess) call(
	ctx context.Context, operation string, kind graphquery.TargetKind, names []sdkgraph.Target, run hostGraphRun, connections ...sdkgraph.WatchConnection,
) error {
	return p.charged(ctx, operation, names, connections, func(ctx context.Context, event *HostGraphEvent) error {
		targets, err := p.resolveTargets(ctx, event, kind, names)
		if err != nil {
			return err
		}
		return p.serve(ctx, operation, targets, run)
	})
}

func (p *HostGraphProcess) resolveTargets(ctx context.Context, event *HostGraphEvent, kind graphquery.TargetKind, names []sdkgraph.Target) ([]graphquery.Target, error) {
	targets := make([]graphquery.Target, len(names))
	for i := range names {
		resolved, err := p.resolve(ctx, event.Operation, names[i])
		if err != nil {
			return nil, err
		}
		targets[i] = resolved
		if connection := resolved.Route.Connection; names[i].Handle != "" && !slices.Contains(event.Connections, connection) {
			event.Connections = append(event.Connections, connection)
		}
	}
	if len(targets) > 1 {
		return targets, graphquery.ValidateEnds(targets[0], targets[1])
	}
	return targets, graphquery.ValidateTarget(targets[0], kind)
}

func (p *HostGraphProcess) serve(ctx context.Context, operation string, targets []graphquery.Target, run hostGraphRun) error {
	admission := p.server.admission
	return admission.serveWith(ctx, p.scope, operation, targets[0], targets[1:], admission.readTimeout, false, p.requireTargets(targets),
		func(ctx context.Context, _ *graphHistoryCall) error { return run(ctx, p.principal, targets) })
}

// Check both ends before asking the plugin for either one's catalog.
func (p *HostGraphProcess) requireTargets(targets []graphquery.Target) callerRule {
	return func(ctx context.Context) error {
		if err := p.require(ctx); err != nil {
			return err
		}
		for i := range targets {
			ref := targets[i].Reference
			if ref == nil {
				continue
			}
			if err := p.recorded(targets[i].Route.Connection, ref.Address.Type); err != nil {
				return err
			}
		}
		return nil
	}
}

// A recorded sibling must not make an unrecorded type refresh a cold route.
// This is only a negative check. The hub decides connectivity and admission
// against its own current reach even when a source exists here.
func (p *HostGraphProcess) recorded(connection string, types ...string) error {
	s := p.server.admission
	if !s.settings.Active() || !s.settings.Enabled(p.plugin, connection) {
		return graphquery.NotRecorded(connection)
	}
	if s.ingest == nil || len(types) == 0 {
		return nil
	}
	held := s.ingest.connection(p.plugin, connection)
	if held == nil {
		return nil
	}
	for _, typ := range types {
		if typ == "" || s.ingest.observesType(held, typ) {
			return nil
		}
	}
	return graphquery.NotRecorded(connection)
}

// A deadline or retirement can invalidate even a fully translated answer.
func hostGraphResult[T any](out *T, err error) (T, error) {
	if err != nil {
		var zero T
		return zero, err
	}
	return *out, nil
}

// translate runs the translation of an answer and fails the call when the history wrote an answer that no reader takes.
func translate[S, T any](source *S, convert func(*hostGraphAnswer, *S) T) (T, error) {
	var held hostGraphAnswer
	out := convert(&held, source)
	return out, held.resultError()
}

// Info says whether the history can be read, and for a connection of the plugin whether recording is on for it.
func (p *HostGraphProcess) Info(ctx context.Context, request sdkgraph.InfoRequest) (sdkgraph.Info, error) {
	var out sdkgraph.Info
	err := p.call(ctx, graphquery.OperationInfo, graphquery.TargetOptional, []sdkgraph.Target{named(request.PluginID, request.Connection)},
		func(ctx context.Context, principal invocation.Principal, targets []graphquery.Target) error {
			answer, err := p.server.hub.Info(ctx, principal, graphquery.InfoRequest{PluginID: targets[0].PluginID, Route: targets[0].Route})
			if err != nil {
				return err
			}
			out, err = translate(&answer, (*hostGraphAnswer).info)
			return err
		})
	return hostGraphResult(&out, err)
}

// Neighbourhood reads the resources around one resource. A plugin follows no link that keys make, is told no stub, and counts nothing that the host cannot prove it may read whole.
func (p *HostGraphProcess) Neighbourhood(ctx context.Context, request sdkgraph.NeighbourhoodRequest) (sdkgraph.Neighbourhood, error) {
	var out sdkgraph.Neighbourhood
	err := p.call(ctx, graphquery.OperationNeighbourhood, graphquery.TargetResource, []sdkgraph.Target{request.Target},
		func(ctx context.Context, principal invocation.Principal, targets []graphquery.Target) error {
			var hub graphquery.NeighbourhoodRequest
			hub.Target, hub.At, hub.Up, hub.Down, hub.Relationships = targets[0], instantOf(request.At), request.Up, request.Down, request.Relationships
			hub.Attributes, hub.Counts, hub.CountBy, hub.MaxNodes, hub.Links = request.Attributes, request.Counts, request.CountBy, request.MaxNodes, graphquery.LinksOff
			answer, err := p.server.hub.Neighbourhood(ctx, principal, hub)
			if err != nil {
				return err
			}
			out, err = translate(&answer, (*hostGraphAnswer).neighbourhood)
			return err
		})
	return hostGraphResult(&out, err)
}

// History reads the versions of one resource, newest first, or counts them.
func (p *HostGraphProcess) History(ctx context.Context, request sdkgraph.HistoryRequest) (sdkgraph.HistoryResult, error) {
	var out sdkgraph.HistoryResult
	err := p.call(ctx, graphquery.OperationHistory, graphquery.TargetResource, []sdkgraph.Target{request.Target},
		func(ctx context.Context, principal invocation.Principal, targets []graphquery.Target) error {
			var hub graphquery.HistoryRequest
			hub.Target, hub.From, hub.To, hub.Attributes, hub.Count, hub.Limit, hub.Cursor =
				targets[0], instantOf(request.From), instantOf(request.To), request.Attributes, request.Count, request.Limit, request.Cursor
			answer, err := p.server.hub.History(ctx, principal, hub)
			if err != nil {
				return err
			}
			out, err = translate(&answer, (*hostGraphAnswer).history)
			return err
		})
	return hostGraphResult(&out, err)
}

// Changes reads what changed in a window, around one resource or in the populations of some connections of the plugin. A plugin is told the runs that touched what it reads without who made them or with
// what.
func (p *HostGraphProcess) Changes(ctx context.Context, request sdkgraph.ChangesRequest) (sdkgraph.Changes, error) {
	var out sdkgraph.Changes
	kind, links := graphquery.TargetResource, graphquery.LinksOff
	if request.Target.Reference == nil && request.Target.Handle == "" {
		kind, links = graphquery.TargetOptional, ""
	}
	err := p.call(ctx, graphquery.OperationChanges, kind, []sdkgraph.Target{request.Target},
		func(ctx context.Context, principal invocation.Principal, targets []graphquery.Target) error {
			connections, err := p.watchConnections(request.Connections)
			if err != nil {
				return err
			}
			if kind == graphquery.TargetOptional {
				if err = p.admitConnections(ctx, graphquery.OperationChanges, connections); err != nil {
					return err
				}
				ctx = context.WithValue(ctx, pluginSelectionKey{}, &graphquery.WatchChanges{Connections: connections, Root: nil})
			}
			var hub graphquery.ChangesRequest
			hub.Target, hub.Up, hub.Down, hub.Relationships, hub.Connections = targets[0], request.Up, request.Down, request.Relationships, connections
			hub.From, hub.To, hub.Links, hub.Runs, hub.TrimRuns, hub.Limit, hub.Cursor =
				instantOf(request.From), instantOf(request.To), links, request.Runs, true, request.Limit, request.Cursor
			answer, err := p.server.hub.Changes(ctx, principal, hub)
			if err != nil {
				return err
			}
			out, err = translate(&answer, (*hostGraphAnswer).changes)
			return err
		}, request.Connections...)
	return hostGraphResult(&out, err)
}

// Find reads the resources that match a prefix, a name, labels or a key, or counts the resources of types.
func (p *HostGraphProcess) Find(ctx context.Context, request sdkgraph.FindRequest) (sdkgraph.Matches, error) {
	var out sdkgraph.Matches
	err := p.call(ctx, graphquery.OperationFind, graphquery.TargetConnection, []sdkgraph.Target{request.Target},
		func(ctx context.Context, principal invocation.Principal, targets []graphquery.Target) error {
			var hub graphquery.FindRequest
			hub.Target, hub.Type, hub.Scope, hub.Prefix, hub.At, hub.Limit, hub.Cursor = targets[0], request.Type, request.Scope, request.Prefix, instantOf(request.At), request.Limit, request.Cursor
			hub.IncludeRemoved, hub.Name, hub.Labels, hub.Identifier, hub.Attributes = request.IncludeRemoved, request.Name, request.Labels, request.Identifier, request.Attributes
			if key := request.Key; key != nil {
				hub.Key = &graphquery.FindKey{Kind: key.Kind, Value: key.Value, Relationship: key.Relationship}
			}
			types := []string{request.Type}
			if count := request.Count; count != nil {
				types = count.Types
				hub.Count = &graphquery.FindCount{Types: types}
			}
			if err := p.recorded(hub.Target.Route.Connection, types...); err != nil {
				return err
			}
			answer, err := p.server.hub.Find(ctx, principal, hub)
			if err != nil {
				return err
			}
			out, err = translate(&answer, (*hostGraphAnswer).matches)
			return err
		})
	return hostGraphResult(&out, err)
}

// Path reads the shortest chain of relationships between two resources of one connection of the plugin.
func (p *HostGraphProcess) Path(ctx context.Context, request sdkgraph.PathRequest) (sdkgraph.Path, error) {
	var out sdkgraph.Path
	err := p.call(ctx, graphquery.OperationPath, graphquery.TargetResource, []sdkgraph.Target{request.From, request.To},
		func(ctx context.Context, principal invocation.Principal, targets []graphquery.Target) error {
			var hub graphquery.PathRequest
			hub.From, hub.To, hub.Direction, hub.At, hub.Hops, hub.Relationships, hub.Links =
				targets[0], targets[1], graphquery.PathDirection(request.Direction), instantOf(request.At), request.Hops, request.Relationships, graphquery.LinksOff
			answer, err := p.server.hub.Path(ctx, principal, hub)
			if err != nil {
				return err
			}
			out, err = translate(&answer, (*hostGraphAnswer).path)
			return err
		})
	return hostGraphResult(&out, err)
}

// Diff reads the net difference around a resource between two instants.
func (p *HostGraphProcess) Diff(ctx context.Context, request sdkgraph.DiffRequest) (sdkgraph.Changes, error) {
	var out sdkgraph.Changes
	err := p.call(ctx, graphquery.OperationDiff, graphquery.TargetResource, []sdkgraph.Target{request.Target},
		func(ctx context.Context, principal invocation.Principal, targets []graphquery.Target) error {
			var hub graphquery.DiffRequest
			hub.Target, hub.Up, hub.Down, hub.Relationships, hub.From, hub.To = targets[0], request.Up, request.Down, request.Relationships, instantOf(request.From), instantOf(request.To)
			hub.Links, hub.Runs, hub.TrimRuns = graphquery.LinksOff, request.Runs, true
			answer, err := p.server.hub.Diff(ctx, principal, hub)
			if err != nil {
				return err
			}
			out, err = translate(&answer, (*hostGraphAnswer).changes)
			return err
		})
	return hostGraphResult(&out, err)
}

// Explain says whether two resources of one connection of the plugin are related, and how or why not.
func (p *HostGraphProcess) Explain(ctx context.Context, request sdkgraph.ExplainRequest) (sdkgraph.Explanation, error) {
	var out sdkgraph.Explanation
	names := []sdkgraph.Target{request.From, request.To}
	err := p.charged(ctx, graphquery.OperationExplain, names, nil, func(ctx context.Context, event *HostGraphEvent) error {
		ends, resolveErr := p.resolveTargets(ctx, event, graphquery.TargetResource, names)
		if resolveErr != nil {
			return resolveErr
		}
		if pending := p.unobservedEnds(ends); len(pending) != 0 {
			return p.explainUnobserved(ctx, ends, pending, &out)
		}
		return p.serve(ctx, graphquery.OperationExplain, ends, func(ctx context.Context, principal invocation.Principal, targets []graphquery.Target) error {
			var hub graphquery.ExplainRequest
			hub.From, hub.To, hub.At, hub.Hops, hub.Links = targets[0], targets[1], instantOf(request.At), request.Hops, graphquery.LinksOff
			answer, err := p.server.hub.Explain(ctx, principal, hub)
			if err != nil {
				return err
			}
			out, err = translate(&answer, (*hostGraphAnswer).explanation)
			return err
		})
	})
	return hostGraphResult(&out, err)
}

// Only a recorded connection can explain why it cannot answer. Leave an
// unrecorded connection to the usual UNAVAILABLE path.
func (p *HostGraphProcess) unobservedEnds(ends []graphquery.Target) []sdkgraph.Population {
	s := p.server.admission
	connection := ends[0].Route.Connection
	if s.ingest == nil || !s.settings.Active() || !s.settings.Enabled(p.plugin, connection) {
		return nil
	}
	held := s.ingest.connection(p.plugin, connection)
	if held == nil {
		return nil
	}
	var missing []sdkgraph.Population
	observing := false
	for i := range ends {
		typ := ends[i].Reference.Address.Type
		if s.ingest.observesType(held, typ) {
			observing = true
		} else if len(missing) == 0 || missing[0].Type != typ {
			missing = append(missing, sdkgraph.Population{Connection: connection, Type: typ, Scope: ""})
		}
	}
	if !observing && len(s.ingest.observedOf(held)) == 0 {
		return nil
	}
	return missing
}

// Admit both requested resources even for a negative answer. There is no
// path to look up and neither end should trigger a catalog callback.
func (p *HostGraphProcess) explainUnobserved(ctx context.Context, ends []graphquery.Target, missing []sdkgraph.Population, out *sdkgraph.Explanation) error {
	ctx = p.scope.Context(ctx)
	for i := range ends {
		end := &ends[i]
		admitted, err := p.server.admission.boundary.Admit(ctx, graphquery.OperationExplain, referenceTarget(end.PluginID, end.Route, *end.Reference))
		if err != nil {
			return err
		}
		if err = p.require(admitted); err != nil {
			return err
		}
		if err = resourcev2.ValidateAddress(end.Reference.Address); err != nil {
			return err
		}
	}
	out.Reason = sdkgraph.ExplainNotRecorded
	out.Coverage.Partial, out.Coverage.Unobserved, out.Coverage.UnobservedTotal = true, missing, len(missing)
	return nil
}

func unitsOf(units []sdkgraph.Unit) []graphquery.Unit {
	out := make([]graphquery.Unit, len(units))
	for i := range units {
		out[i] = graphquery.Unit{Type: units[i].Type, Scope: units[i].Scope}
	}
	return out
}

// Coverage reads since when, and when not, populations of a connection of the plugin were observed.
func (p *HostGraphProcess) Coverage(ctx context.Context, request sdkgraph.CoverageRequest) (sdkgraph.CoverageResult, error) {
	var out sdkgraph.CoverageResult
	err := p.call(ctx, graphquery.OperationCoverage, graphquery.TargetConnection, []sdkgraph.Target{request.Target},
		func(ctx context.Context, principal invocation.Principal, targets []graphquery.Target) error {
			var hub graphquery.CoverageRequest
			hub.Target, hub.Units, hub.Type, hub.From, hub.To = targets[0], unitsOf(request.Units), request.Type, instantOf(request.From), instantOf(request.To)
			answer, err := p.server.hub.Coverage(ctx, principal, hub)
			if err != nil {
				return err
			}
			out, err = translate(&answer, (*hostGraphAnswer).coverageResult)
			return err
		})
	return hostGraphResult(&out, err)
}

// Catalog reads what the populations of a connection of the plugin hold now. A plugin is told the key kinds of no catalog.
func (p *HostGraphProcess) Catalog(ctx context.Context, request sdkgraph.CatalogRequest) (sdkgraph.CatalogResult, error) {
	var out sdkgraph.CatalogResult
	err := p.call(ctx, graphquery.OperationCatalog, graphquery.TargetOptional, []sdkgraph.Target{request.Target},
		func(ctx context.Context, principal invocation.Principal, targets []graphquery.Target) error {
			answer, err := p.server.hub.Catalog(ctx, principal, graphquery.CatalogRequest{Target: targets[0]})
			if err != nil {
				return err
			}
			out, err = translate(&answer, (*hostGraphAnswer).catalog)
			return err
		})
	return hostGraphResult(&out, err)
}

// ActionRuns reads the completed attempts of actions that touched resources. A plugin is told the trimmed run: the action, its outcome and what it touched, and neither who made it nor with which
// parameters.
func (p *HostGraphProcess) ActionRuns(ctx context.Context, request sdkgraph.ActionRunsRequest) (sdkgraph.ActionRunsResult, error) {
	var out sdkgraph.ActionRunsResult
	kind := graphquery.TargetResource
	if request.Target.Reference == nil && request.Target.Handle == "" {
		kind = graphquery.TargetConnection
	}
	err := p.call(ctx, graphquery.OperationActionRuns, kind, []sdkgraph.Target{request.Target},
		func(ctx context.Context, principal invocation.Principal, targets []graphquery.Target) error {
			var hub graphquery.ActionRunsRequest
			hub.Target, hub.Units, hub.From, hub.To, hub.Limit, hub.Cursor, hub.TrimRuns =
				targets[0], unitsOf(request.Units), instantOf(request.From), instantOf(request.To), request.Limit, request.Cursor, true
			answer, err := p.server.hub.ActionRuns(ctx, principal, hub, graphquery.DetailTrimmed)
			if err != nil {
				return err
			}
			out, err = translate(&answer, (*hostGraphAnswer).actionRuns)
			return err
		})
	return hostGraphResult(&out, err)
}

// instantOf is the instant of a time in the hub's terms: the microsecond, and none for the zero time.
func instantOf(at time.Time) graphquery.Instant {
	return graphquery.Instant(graphhistory.InstantOf(at))
}

// admitConnections admits each connection that a read of populations or a watch names, as for a read of the history, so that a plugin that may not read one cannot ask about it.
func (p *HostGraphProcess) admitConnections(ctx context.Context, operation string, connections []graphquery.WatchConnection) error {
	for i := range connections {
		target := graphquery.Target{PluginID: connections[i].PluginID, Route: resourcev2.AccessRoute{Connection: connections[i].Connection}, Reference: nil}
		if _, err := p.server.admission.admitTarget(ctx, operation, target, nil); err != nil {
			return err
		}
	}
	return nil
}

// watchConnections names the connections of a read of populations or of a watch in the hub's terms. Each is of the plugin: another is refused, and so is a connection that is not named.
func (p *HostGraphProcess) watchConnections(connections []sdkgraph.WatchConnection) ([]graphquery.WatchConnection, error) {
	if len(connections) > access.MaxConnections {
		return nil, graphquery.Invalid("A call names at most " + strconv.Itoa(access.MaxConnections) + " connections.")
	}
	var out []graphquery.WatchConnection
	for i := range connections {
		connection := &connections[i]
		if connection.PluginID != "" && connection.PluginID != p.plugin {
			return nil, forbiddenPlugin()
		}
		out = append(out, graphquery.WatchConnection{PluginID: p.plugin, Connection: connection.Connection, Types: connection.Types, Scope: connection.Scope})
	}
	return out, nil
}
