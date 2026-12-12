package actions

import (
	"context"

	hostactivity "github.com/omniviewdev/omniview/backend/pkg/activity"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	sdkactivity "github.com/omniviewdev/plugin-sdk/pkg/activity"
)

// AgentRecorder persists admitted relay operations before consent or dispatch.
type AgentRecorder struct {
	service *hostactivity.Service
}

func NewAgentRecorder(service *hostactivity.Service) *AgentRecorder {
	return &AgentRecorder{service: service}
}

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
func (r *AgentRecorder) Begin(ctx context.Context, req Confirmation) (context.Context, *AgentRun, error) {
	if req.Effect == string(sdkaction.EffectRead) {
		return ctx, nil, nil
	}
	if run := agentRunFromContext(ctx); run != nil {
		return ctx, run, nil
	}
	if r == nil || r.service == nil {
		return ctx, nil, missingRecorder()
	}
	owner := nativeActionOwnerPrefix + req.PluginID
	if req.PluginID == "" {
		owner = nativeActionOwnerPrefix + "agent"
	}
	source := sdkactivity.Source{PluginID: req.PluginID, ConnectionID: req.ConnectionID, Resource: nil}
	started, err := r.service.BeginAgentTask(owner, source, agentOperationTitle(req.Target.Action, req.MCPName), req.SessionID)
	if err != nil {
		return ctx, nil, err
	}
	run := &AgentRun{
		ownedRecording: newOwnedRecording(r.service, owner, started),
		outcome:        "",
		finishErr:      nil,
	}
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
	outcome   sdkaction.Outcome
	finishErr error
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
	defer r.mu.Unlock()
	if r.outcome == "" {
		r.outcome = outcome
		_, r.finishErr = r.finish(outcome, nil)
	}
	return r.finishErr
}
