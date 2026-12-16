package actions

import (
	"context"
	"maps"
	"reflect"
	"strings"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	hostactivity "github.com/omniviewdev/omniview/backend/pkg/activity"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	sdkactivity "github.com/omniviewdev/plugin-sdk/pkg/activity"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// AgentRecorder persists admitted relay operations before consent or dispatch.
type AgentRecorder struct {
	service          *hostactivity.Service
	history          *keyedRunHistory
	traceStageFilter TraceStageFilter
}

func NewAgentRecorder(service *hostactivity.Service, history RunHistory) *AgentRecorder {
	return &AgentRecorder{service: service, history: keyRunHistory(history), traceStageFilter: nil}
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
	started, err := r.service.BeginAgentTask(owner, source, agentOperationTitle(req.Target.Action, req.MCPName), req.SessionID, origin)
	if err != nil {
		return ctx, nil, err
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

// The registry's operation identifiers are useful provenance. Never project
// consent text or resource instance identifiers into the activity history.
func agentOperationTitle(action, mcpName string) string {
	if agentOperationName(action) {
		return action
	}
	if agentOperationName(mcpName) {
		return mcpName
	}
	return "Agent operation"
}

func agentOperationName(name string) bool {
	if name == "" || len(name) > 512 {
		return false
	}
	for i := range len(name) {
		switch c := name[i]; {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '-', c == '_', c == '.':
			continue
		default:
			return false
		}
	}
	return true
}

// AgentRun is one native operation row, whether the hub or relay sees the
// terminal outcome first. It never retains a provider presentation or result.
type AgentRun struct {
	ownedRecording
	history          *keyedRunHistory
	sessionLabel     string
	origin           *access.Origin
	consent          *agentFixConsent
	traceStageFilter TraceStageFilter
	finished         bool
	finishErr        error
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
	observer := history.bind(ctx, started, evidence)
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

// Finish records the first terminal outcome. A later relay observation cannot
// replace a precise hub outcome. Return the same storage error to the relay
// even if the first observation came through Observe or history is cleared.
func (r *AgentRun) Finish(outcome sdkaction.Outcome) error {
	r.mu.Lock()
	if r.outcome == "" {
		r.outcome = outcome
		r.history = nil
	}
	var finish finishedRun
	var span trace.Span
	if !r.finished {
		r.reserveRunFinish(finishedRun{observer: r.observer, outcome: r.outcome})
		// Another finish may have committed the same first outcome while we
		// dropped mu to reserve it. In that case reuse its storage result.
		if !r.finished {
			span = r.diagnostic.terminalSpan()
			_, r.finishErr = r.finish(r.outcome, nil)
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
