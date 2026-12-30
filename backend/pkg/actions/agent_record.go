package actions

import (
	"context"
	"maps"
	"reflect"
	"strings"
	"sync/atomic"
	"unicode"
	"unicode/utf8"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	hostactivity "github.com/omniviewdev/omniview/backend/pkg/activity"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	sdkactivity "github.com/omniviewdev/plugin-sdk/pkg/activity"
	"github.com/omniviewdev/plugin-sdk/pkg/ident"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// AgentRecorder persists admitted relay operations before consent or dispatch.
type AgentRecorder struct {
	service          *hostactivity.Service
	history          RunHistory
	traceStageFilter TraceStageFilter
}

func NewAgentRecorder(service *hostactivity.Service, history RunHistory) *AgentRecorder {
	return &AgentRecorder{service: service, history: history, traceStageFilter: nil}
}

// SetTraceStageFilter configures stage tracing before the recorder serves requests.
func (r *AgentRecorder) SetTraceStageFilter(filter TraceStageFilter) { r.traceStageFilter = filter }

type agentRecordingKey struct{}

func agentRunFromContext(ctx context.Context) *AgentRun {
	run, _ := ctx.Value(agentRecordingKey{}).(*AgentRun)
	return run
}

func agentRecording(ctx context.Context) Recording {
	if run := agentRunFromContext(ctx); run != nil {
		return run
	}
	return nil
}

// Begin takes host-bound confirmation metadata, not tool inputs. Reads are
// quiet. A known non-read group can reuse its row at the exact dispatch gate.
func (r *AgentRecorder) Begin(ctx context.Context, req access.Confirmation) (_ context.Context, _ *AgentRun, retErr error) {
	origin := originOf(ctx)
	if origin != nil {
		if err := validateOrigin(origin, sdkaction.Effect(req.Effect)); err != nil {
			return ctx, nil, err
		}
	}
	if req.Effect == string(sdkaction.EffectRead) {
		return ctx, nil, nil
	}
	if run := agentRunFromContext(ctx); run != nil {
		return ctx, run, nil
	}
	if r == nil || r.service == nil {
		return ctx, nil, missingRecorder()
	}
	_, span, diagnostic := r.traceStageFilter.beginRecordStage(ctx)
	defer func() { endActionStage(span, retErr) }()
	owner := nativeActionOwnerPrefix + req.PluginID
	if req.PluginID == "" {
		owner = nativeActionOwnerPrefix + "agent"
	}
	source := sdkactivity.Source{PluginID: req.PluginID, ConnectionID: req.ConnectionID, Resource: nil}
	title := agentOperationTitle(req.MCPName)
	if said, _ := ctx.Value(recordedTitleKey{}).(string); validActionRecordTitle(said) {
		title = said
	}
	lent, _ := ctx.Value(recordedOwnerKey{}).(recordedOwner)
	if lent.owner != "" {
		// The connection of a borrowing run is the owner's, and a source has a plugin and a connection id and no owner: the id would
		// name a connection of the plugin that borrowed it, which may not exist or may be another. The row names the owner and the
		// person's name for the owner's connection in its title, and the audit of the call has the owner and the connection id.
		source.ConnectionID = ""
		title = agentOperationTitleVia(title, lent)
	}
	started, err := r.service.BeginAgentTask(owner, source, title, req.SessionID, origin)
	if err != nil {
		return ctx, nil, notBegun(err)
	}
	if lent.owner != "" {
		r.service.LendOwnedTask(owner, started.ID, lent.owner, lent.connectionID)
	}
	if object, _ := ctx.Value(recordedObjectKey{}).(string); object != "" {
		r.service.NameRunObject(started.ID, object)
	}
	var label string
	if r.history != nil {
		// BeginAgentTask validated the host-issued session as a canonical UUIDv4.
		label = strings.Clone(req.SessionID[:8])
	}
	run := &AgentRun{
		ownedRecording:   newOwnedRecording(r.service, owner, started),
		history:          r.history,
		sessionLabel:     label,
		origin:           origin,
		consent:          nil,
		traceStageFilter: r.traceStageFilter,
		finished:         false,
		finishErr:        nil,
	}
	if origin != nil {
		run.consent = &agentFixConsent{
			call: req.InvocationID, session: req.SessionID, target: nil, incarnation: "",
		}
	}
	run.diagnostic = diagnostic
	return context.WithValue(ctx, agentRecordingKey{}, run), run, nil
}

// agentOperationTitle is the title of an operation that says nothing of what it does. Only the name the agent called identifies the tool: a
// plugin's local ID can itself look like a host tool name.
func agentOperationTitle(mcpName string) string {
	if !ident.ValidMCPName(mcpName) {
		return "Agent activity"
	}
	return mcpName
}

type recordedTitleKey struct{}

// WithRecordedTitle says what the operation that Begin records does, in the words of the row of a window's run. The relay makes it, of text it
// cleaned.
func WithRecordedTitle(ctx context.Context, title string) context.Context {
	return context.WithValue(ctx, recordedTitleKey{}, title)
}

type recordedObjectKey struct{}

// WithRecordedObject names the object of the run that Begin records, which its record cannot say. The relay makes it, of
// text it cleaned.
func WithRecordedObject(ctx context.Context, object string) context.Context {
	return context.WithValue(ctx, recordedObjectKey{}, object)
}

type recordedOwnerKey struct{}

type recordedOwner struct{ owner, connectionID, connection string }

// WithRecordedOwner says that the operation that Begin records ran on a connection of owner, the plugin that lends it, which the person
// calls connection. The relay sets them from what the host holds: the owner from its own catalog, the name from the host's list of the
// owner's connections. None is part of the question put to the person.
func WithRecordedOwner(ctx context.Context, owner, connectionID, connection string) context.Context {
	return context.WithValue(ctx, recordedOwnerKey{}, recordedOwner{owner: owner, connectionID: connectionID, connection: connection})
}

// maxRecordedName is the most of a person's connection name that a title says.
const maxRecordedName = 128

// agentOperationTitleVia says in a title which connection of which plugin the operation ran on: "<title> via <owner>/<connection>".
// The owner is a plugin id of the host's own manifests; one that is not plain is left out rather than shown, and then so is the
// connection. The connection is the person's name for it, held as plain text: a name with a control character or past the bound is
// left out.
func agentOperationTitleVia(title string, lent recordedOwner) string {
	if lent.owner == "" || len(lent.owner) > 128 || agentOperationTitle(lent.owner) == "Agent activity" {
		return title
	}
	title += " via " + lent.owner
	if name := lent.connection; name != "" && len(name) <= maxRecordedName && utf8.ValidString(name) &&
		strings.IndexFunc(name, unicode.IsControl) < 0 {
		title += "/" + name
	}
	return title
}

// AgentRun is one native operation row, whether the hub or relay sees the
// terminal outcome first. It never retains a provider presentation or result,
// and so has no phases or items either (ActivityPresentation.Run): the page of an agent's run shows its state only.
type AgentRun struct {
	ownedRecording
	history          RunHistory
	sessionLabel     string
	origin           *access.Origin
	consent          *agentFixConsent
	traceStageFilter TraceStageFilter
	finished         bool
	finishErr        error
	// ended is what [AgentRun.Ended] answers.
	ended atomic.Bool
	// why is what the activity says of a run that ends without having been done (Explain).
	why string
}

// An Activity row proves only that the relay admitted an attempt. Only the
// person's approval of the exact stage can arm that row for a fix. The relay's
// authority separately fences the arguments, policy and provider generation.
type agentFixConsent struct {
	call, session string
	target        *invocation.Target
	incarnation   string
}

func (r *AgentRun) approveFix(origin *access.Origin, req *access.Confirmation) {
	r.mu.Lock()
	defer r.mu.Unlock()
	c := r.consent
	if c == nil || origin == nil || *origin != *r.origin || c.call == "" || req.InvocationID != c.call || req.SessionID != c.session ||
		req.PluginID != req.Target.Provider || r.owner != nativeActionOwnerPrefix+req.PluginID || r.outcome != "" {
		return
	}
	target := req.Target
	target.Scope = maps.Clone(req.Target.Scope)
	c.target, c.incarnation = &target, req.Incarnation
}

func (r *AgentRun) consumeApproval(session string, target invocation.Target, incarnation *string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	c := r.consent
	if c == nil || c.target == nil || r.outcome != "" || session != c.session || !reflect.DeepEqual(target, *c.target) {
		return false
	}
	if incarnation == nil && c.incarnation != "" || incarnation != nil && c.incarnation != *incarnation {
		return false
	}
	r.consent = nil
	return true
}

// BindEvidence attaches the first exact, admitted resource action to this run.
// Starting a group or admitting a non-resource tool does not bind evidence.
func (r *AgentRun) BindEvidence(ctx context.Context, plugin string, input resourcev2.ActionRequest) {
	r.mu.Lock()
	history := r.history
	if history == nil {
		r.mu.Unlock()
		return
	}
	r.history = nil
	started := r.committed
	r.mu.Unlock()

	ctx, span := r.traceStageFilter.start(ctx, actionRecordSpan)
	if span != nil {
		span.SetAttributes(attribute.String("phase", "evidence"))
	}
	defer endActionStage(span, nil)
	var evidence RunStart
	evidence.PluginID, evidence.ActorKind, evidence.SessionLabel, evidence.Request = plugin, runActorAgent, r.sessionLabel, input
	evidence.Origin = r.origin
	evidence.Dispatched = r.dispatched.Load
	observer := bindRun(ctx, history, started, evidence)
	if span != nil {
		span.SetAttributes(attribute.Bool("graph_bound", observer != nil))
	}
	if observer == nil {
		return
	}

	r.mu.Lock()
	// Relay retirement can observe the terminal outcome while binding is in flight.
	if r.outcome == "" {
		r.observer = observer
		r.mu.Unlock()
		return
	}
	finish := finishedRun{observer: observer, outcome: r.outcome}
	r.reserveRunFinish(finish)
	if !r.finished {
		r.observer = observer
		r.mu.Unlock()
		return
	}
	r.mu.Unlock()
	finish.publish()
}

func (r *AgentRun) Observe(snapshot ActionSnapshot) {
	if snapshot.Terminal {
		r.notePartial(&snapshot.Event)
		if failure := snapshot.Event.Error; failure != nil {
			switch {
			// An end that nobody observed has no class: its row says that the outcome is unknown, and not that the host failed.
			case failure.Code == observationLostCode:
				r.Explain(failure.Title)
			// What was sent and failed is said as a person's row says it.
			case r.dispatched.Load() && snapshotOutcome(snapshot) == sdkaction.OutcomeFailed:
				r.Say(apperror.WriteSentence("", failure.Code))
			default:
				r.Failed(failure.Code)
			}
		}
		_ = r.Finish(snapshotOutcome(snapshot))
	}
}

// Outcome returns the first observed terminal outcome, even when its activity
// commit failed. Before a terminal observation the result is not available.
func (r *AgentRun) Outcome() (sdkaction.Outcome, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.outcome, r.outcome != ""
}

// Ended says, without waiting for the record to be saved, that the write of the run is over: it has an outcome, and not one of which
// nobody knows the end. It is asked by who holds a lock that Finish must not wait for.
func (r *AgentRun) Ended() bool { return r.ended.Load() }

// Finish records the first terminal outcome. A later relay observation cannot
// replace a precise hub outcome. Return the same storage error to the relay
// even if the first observation came through Observe or history is cleared.
func (r *AgentRun) Finish(outcome sdkaction.Outcome) error {
	r.mu.Lock()
	if r.outcome == "" {
		r.outcome = outcome
		r.history = nil
		// Before the record says it: whoever reads there that the write ended finds it ended here too.
		r.ended.Store(outcome != sdkaction.OutcomeUnknown)
	}
	var finish finishedRun
	var span trace.Span
	if !r.finished {
		r.reserveRunFinish(finishedRun{observer: r.observer, outcome: r.outcome})
		// Another finish may have committed the same first outcome while we
		// dropped mu to reserve it. In that case reuse its storage result.
		if !r.finished {
			span = r.diagnostic.terminalSpan()
			var said *resourcev2.ActivityPresentation
			if r.why != "" {
				presentation := r.committed.Presentation
				presentation.Details = r.why
				said = &presentation
			}
			_, r.finishErr = r.finish(r.outcome, said)
			r.finished = true
			finish = r.takeFinishedRun()
		}
	}
	err := r.finishErr
	r.mu.Unlock()
	finish.publish()
	endActionStage(span, err)
	return err
}

// Began says that the write of the run began, and lets a person stop it: stop is called once at their yes.
func (r *AgentRun) Began(stop func()) error {
	return r.service.AgentWriteBegan(r.owner, r.id, func() error { stop(); return nil })
}

// NameObject names the object of the run, once that is known.
func (r *AgentRun) NameObject(object string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.service.NameRunObject(r.id, object)
}

// Retitle says what the run does, once that is known.
func (r *AgentRun) Retitle(title string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !validActionRecordTitle(title) || title == r.committed.Presentation.Title {
		return nil
	}
	record, err := r.service.RetitleAgentTask(r.owner, r.id, title)
	if err == nil {
		r.committed = record
	}
	return err
}

// Failed keeps the class of the error that the run ends with, which its activity then says in the host's words, unless more is known.
func (r *AgentRun) Failed(code string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.why == "" {
		r.why = apperror.ClassTitle(code)
	}
}

// Say is [AgentRun.Failed] in these words of the host's.
func (r *AgentRun) Say(why string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.why == "" {
		r.why = why
	}
}

// Explain keeps why the run ends without having been done, which its activity then says.
func (r *AgentRun) Explain(why string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.why = why
}
