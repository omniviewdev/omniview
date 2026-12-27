package mcprelay

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/activity"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
)

const (
	groupActionName = "alpha_resource_action"
	agentTestInput  = "private-test-argument"
	changeToolName  = "kubernetes_delete_resource"
)

func groupChangeDescriptor() sdkaction.Descriptor {
	return sdkaction.Descriptor{
		ID: "clean", Label: "Clean", Scope: sdkaction.ScopeType, Effect: sdkaction.EffectDestructive,
		ParamsSchema: closedFixtureSchema(map[string]sdkaction.SchemaProperty{"label": {Type: sdkaction.SchemaString}}, "label"),
		Confirmation: &sdkaction.Confirmation{Title: "Clean resources", Message: "Review the resource type.", Label: "Clean"},
	}
}

func groupChangeCall() *mcp.CallToolParams {
	return groupChangeCallFor(nil)
}

func groupChangeCallFor(reference *resourcev2.ResourceReference) *mcp.CallToolParams {
	args := map[string]any{"input": map[string]any{
		"kind": "map", "value": map[string]any{"label": map[string]any{"kind": "string", "value": agentTestInput}},
	}}
	if reference != nil {
		args["reference"] = *reference
	}
	return &mcp.CallToolParams{Name: groupActionName, Arguments: map[string]any{
		"connection_id": "route-a", "operation": "action", "resource_type": "opaque/items", "action": "clean", "arguments": args,
	}}
}

func captureRelayAudit(relay *Relay) <-chan AuditEvent {
	events := make(chan AuditEvent, 32)
	relay.authority.SetAudit(func(event AuditEvent) { events <- event })
	return events
}

func auditOutcomes(t *testing.T, events <-chan AuditEvent, invocationID, sessionID string) []string {
	t.Helper()
	var outcomes []string
	for len(events) > 0 {
		event := <-events
		if event.InvocationID != invocationID {
			continue
		}
		require.Equal(t, sessionID, event.SessionID)
		wire, err := json.Marshal(event)
		require.NoError(t, err)
		require.NotContains(t, string(wire), agentTestInput)
		outcomes = append(outcomes, event.Outcome)
	}
	return outcomes
}

func requireAgentActivity(t *testing.T, h *harness, outcome sdkaction.Outcome) activity.Record {
	t.Helper()
	records := h.activity.Snapshot().Records
	require.Len(t, records, 1, "an agent change has exactly one operation")
	record := records[0]
	require.NotNil(t, record.Task)
	require.Equal(t, string(outcome), record.Task.State)
	require.NotEmpty(t, record.FinishedAt)
	require.Nil(t, record.Data)
	wire, err := json.Marshal(record)
	require.NoError(t, err)
	require.NotContains(t, string(wire), agentTestInput)
	return record
}

type relayRunHistoryProbe struct {
	bound     chan actions.RunStart
	finished  chan relayRunTerminal
	reference *resourcev2.ResourceReference
}

type relayRunTerminal struct {
	outcome   sdkaction.Outcome
	reference *resourcev2.ResourceReference
}

func newRelayRunHistoryProbe() *relayRunHistoryProbe {
	return &relayRunHistoryProbe{bound: make(chan actions.RunStart, 4), finished: make(chan relayRunTerminal, 4), reference: nil}
}

func (h *relayRunHistoryProbe) BindActionRun(_ context.Context, start actions.RunStart) actions.RunObserver {
	h.bound <- start
	return h
}

func (*relayRunHistoryProbe) Affected(*sdkaction.AffectedFrame) {}

func (h *relayRunHistoryProbe) BindResultReference(reference resourcev2.ResourceReference) {
	h.reference = &reference
}

func (h *relayRunHistoryProbe) Finish(outcome sdkaction.Outcome) {
	h.finished <- relayRunTerminal{outcome: outcome, reference: h.reference}
}

func TestGroupedActionConsentRecordsOneOperationAndAuditsDenial(t *testing.T) {
	for _, tc := range []struct {
		name, stage string
		outcome     sdkaction.Outcome
		nativeErr   error
		calls       int
	}{
		{name: "deny before startup", stage: "group", outcome: sdkaction.OutcomeDenied},
		{name: "deny exact action", stage: "exact", outcome: sdkaction.OutcomeDenied},
		{name: "approve both gates", outcome: sdkaction.OutcomeSucceeded, calls: 1},
		{name: "native acknowledged cancellation", outcome: sdkaction.OutcomeCancelled, calls: 1,
			nativeErr: resourcev2.WriteRefused(&resourcev2.ResourceOperationError{Code: "CANCELLED", Err: context.Canceled})},
		{name: "native proven timeout", outcome: sdkaction.OutcomeFailed, calls: 1,
			nativeErr: resourcev2.WriteRefused(&resourcev2.ResourceOperationError{Code: "TIMEOUT"})},
	} {
		t.Run(tc.name, func(t *testing.T) {
			descriptor := groupChangeDescriptor()
			history := newRelayRunHistoryProbe()
			h, provider, _ := newNativeRelayHarness(t, &generatedNativeSource{actions: true, actionDescriptors: []sdkaction.Descriptor{descriptor}}, history)
			provider.catalogMu.Lock()
			provider.actionErr = tc.nativeErr
			provider.catalogMu.Unlock()
			require.NoError(t, h.service.SetToolOverride(h.settingsCtx, Scope{}, groupActionName, ToolOverride{Enabled: new(true)}))
			session := h.connect(t, nil)
			events := captureRelayAudit(h.relay)
			done := asyncRelayTool(t.Context(), session, groupChangeCall())
			group := h.presenter.next(t)
			require.Empty(t, h.activity.Snapshot().Records, "effect is unknown until exact resolution")
			require.Empty(t, history.bound)
			require.Zero(t, provider.starts.Load())
			group.decide <- tc.stage != "group"
			if tc.stage != "group" {
				exact := h.presenter.next(t)
				requireExactConsent(t, group, exact, descriptor)
				require.Len(t, h.activity.Snapshot().Records, 1, "record the admitted change before the exact prompt")
				start := receiveRelay(t, history.bound)
				require.Equal(t, h.activity.Snapshot().Records[0].ID, start.RunID)
				require.Equal(t, "agent", start.ActorKind)
				require.Equal(t, exact.request.SessionID[:8], start.SessionLabel)
				require.Equal(t, exact.request.DescriptorDigest, start.DescriptorDigest)
				require.Equal(t, descriptor.ID, start.Request.Action)
				require.Empty(t, start.Request.Reference, "a type action never invents an instance")
				require.NotNil(t, start.Request.TypeTarget)
				require.Equal(t, "opaque/items", start.Request.TypeTarget.Type)
				require.Empty(t, start.Request.Input)
				require.Zero(t, provider.completedActions(), "the group decision cannot dispatch the exact action")
				exact.decide <- tc.stage != "exact"
			}
			reply := receiveRelay(t, done)
			require.NoError(t, reply.err)
			require.Equal(t, tc.outcome != sdkaction.OutcomeSucceeded, reply.result.IsError)
			require.Equal(t, tc.calls, provider.completedActions())
			record := requireAgentActivity(t, h, tc.outcome)
			want := descriptor.Label + " Items"
			if tc.stage == "group" {
				want = "alpha resource action"
			}
			require.Equal(t, want, record.Presentation.Title)
			if tc.stage != "group" {
				require.Equal(t, tc.outcome, receiveRelay(t, history.finished).outcome)
			}
			require.Empty(t, history.bound)
			require.Empty(t, history.finished, "an unresolved group has no history; a resolved action ends once")
			require.Equal(t, "alpha", record.Source.PluginID)
			require.Equal(t, "route-a", record.Source.ConnectionID)
			require.NotNil(t, record.Actor)
			require.Equal(t, "agent", record.Actor.Kind)
			require.Empty(t, record.Actor.SessionLabel, "a snapshot that no window of the host asked for shows no session label")
			outcomes := auditOutcomes(t, events, group.request.InvocationID, group.request.SessionID)
			require.NotEmpty(t, outcomes)
			require.Equal(t, string(tc.outcome), outcomes[len(outcomes)-1])
			if tc.outcome == sdkaction.OutcomeDenied {
				require.Contains(t, outcomes, "consent-denied")
			}
			if tc.outcome != sdkaction.OutcomeSucceeded {
				require.NotContains(t, outcomes, "succeeded")
			}
		})
	}
}

func groupInstanceActionCall(t *testing.T, h *harness, incarnation *string) (*mcp.CallToolParams, resourcev2.ResourceReference) {
	t.Helper()
	host := invocation.HostContext(t.Context())
	route := resourcev2.AccessRoute{Connection: "route-a"}
	_, err := h.relay.connections.StartConnection(host, "alpha", route.Connection)
	require.NoError(t, err)
	catalog, err := BuildResourceCatalog(host, h.relay.connections, []ResourceRoute{{PluginID: "alpha", PluginName: "Alpha", Route: route}})
	require.NoError(t, err)
	target := findGenerated(t, catalog, route.Connection, opResourceAction).Resource.Target
	reference := resourcev2.ResourceReference{Address: resourcev2.ResourceAddress{
		Provider: target.Provider, Authority: target.Authority, Type: target.Type, ID: "item", Scope: []resourcev2.ScopeEntry{},
	}, Incarnation: incarnation}
	return groupChangeCallFor(&reference), reference
}

func TestGroupedInstanceActionKeepsIncarnationForConsentDispatchAndHistory(t *testing.T) {
	const currentUID = "current-uid"
	for _, tc := range []struct {
		name, uid string
		outcome   sdkaction.Outcome
	}{
		{name: "observed instance", uid: currentUID, outcome: sdkaction.OutcomeSucceeded},
		{name: "replaced instance", uid: "previous-uid", outcome: sdkaction.OutcomeFailed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			descriptor := groupChangeDescriptor()
			descriptor.Scope = sdkaction.ScopeInstance
			history := newRelayRunHistoryProbe()
			sent := make(chan resourcev2.ResourceReference, 2)
			h, provider, _ := newNativeRelayHarness(t, &generatedNativeSource{
				actions: true, actionDescriptors: []sdkaction.Descriptor{descriptor},
				validateAction: func(request resourcev2.ActionRequest) error {
					sent <- request.Reference
					if request.Reference.Incarnation == nil || *request.Reference.Incarnation != currentUID {
						return resourcev2.NewError("CONFLICT", "Resource incarnation changed.")
					}
					return nil
				},
			}, history)
			require.NoError(t, h.service.SetToolOverride(h.settingsCtx, Scope{}, groupActionName, ToolOverride{Enabled: new(true), Confirm: new(false)}))
			call, reference := groupInstanceActionCall(t, h, &tc.uid)
			done := asyncRelayTool(t.Context(), h.connect(t, nil), call)
			exact := h.presenter.nextForCall(t.Context(), t, done)
			require.Equal(t, "exact", exact.request.Stage)
			require.Empty(t, exact.request.Incarnation, "the type cannot be read, so the host does not know it")
			var approved struct {
				Reference resourcev2.ResourceReference `json:"reference"`
			}
			require.NoError(t, json.Unmarshal([]byte(exact.request.ArgumentsJSON), &approved))
			require.Equal(t, reference, approved.Reference)
			start := receiveRelay(t, history.bound)
			require.Equal(t, reference, start.Request.Reference)
			require.Empty(t, sent, "native dispatch waits for exact consent")
			exact.decide <- true

			reply := receiveRelay(t, done)
			require.NoError(t, reply.err)
			require.Equal(t, tc.outcome != sdkaction.OutcomeSucceeded, reply.result.IsError)
			require.Equal(t, reference, receiveRelay(t, sent))
			require.Equal(t, 1, provider.completedActions(), "never retry with the replacement UID")
			require.Empty(t, sent)
			finished := receiveRelay(t, history.finished)
			require.Equal(t, tc.outcome, finished.outcome)
			require.Nil(t, finished.reference, "an admitted instance must not be rebound")
			require.Equal(t, start.RunID, requireAgentActivity(t, h, tc.outcome).ID)
		})
	}
}

// armedProvider is the plugin's provider with the access trait: it states it and answers each question with answer, and
// counts the questions.
type armedProvider struct {
	*lazyCatalogProvider
	asked  atomic.Int32
	answer func(resourcev2.ActionAccessRequest) resourcev2.ActionAccess
}

// Features is what the plugin's own SDK would state: every trait of the provider it wraps, and the access trait.
func (p *armedProvider) Features(ctx context.Context) (resourcev2.FeatureSet, error) {
	features, err := resourcev2.DetectFeatures(ctx, p.lazyCatalogProvider)
	features.Traits = append(features.Traits, resourcev2.FeatureActionAccess)
	return features, err
}

func (p *armedProvider) ActionAccess(_ context.Context, request resourcev2.ActionAccessRequest) ([]resourcev2.ActionAccess, error) {
	p.asked.Add(1)
	answer := p.answer(request)
	answer.Action = request.Actions[0]
	return []resourcev2.ActionAccess{answer}, nil
}

// An armed action is put to the provider before the person is asked for the exact consent and before the run is recorded:
// a plugin's denial neither asks the person nor leaves a record, and the agent is told the host's own sentence, never the
// plugin's.
func TestArmedActionIsAskedOfTheProviderBeforeExactConsentAndRecord(t *testing.T) {
	const plugin = "The plugin's private sentence."
	for _, tc := range []struct {
		name   string
		answer resourcev2.ActionAccess
		denied bool
	}{
		{"denied", resourcev2.ActionAccess{State: resourcev2.AccessDenied, Reason: plugin}, true},
		{"unknown runs on", resourcev2.ActionAccess{State: resourcev2.AccessUnknown}, false},
		{"allowed still asks the person", resourcev2.ActionAccess{State: resourcev2.AccessAllowed}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			descriptor := groupChangeDescriptor()
			descriptor.Scope = sdkaction.ScopeInstance
			descriptor.Availability = &sdkaction.Availability{Reason: "Declared.", Provider: &sdkaction.ProviderAccess{Operations: []string{"items:clean"}}}
			var armed *armedProvider
			h, provider, _ := newNativeRelayHarnessWith(t, &generatedNativeSource{actions: true, actionDescriptors: []sdkaction.Descriptor{descriptor}}, nil,
				func(p *lazyCatalogProvider) any {
					armed = &armedProvider{lazyCatalogProvider: p, answer: func(resourcev2.ActionAccessRequest) resourcev2.ActionAccess { return tc.answer }}
					return armed
				})
			require.NoError(t, h.service.SetToolOverride(h.settingsCtx, Scope{}, groupActionName, ToolOverride{Enabled: new(true), Confirm: new(false)}))
			incarnation := "uid"
			call, _ := groupInstanceActionCall(t, h, &incarnation)
			done := asyncRelayTool(t.Context(), h.connect(t, nil), call)
			if tc.denied {
				reply := receiveRelay(t, done)
				require.NoError(t, reply.err)
				require.True(t, reply.result.IsError)
				text, err := json.Marshal(reply.result.Content)
				require.NoError(t, err)
				require.NotContains(t, string(text), plugin, "the plugin's reason is not sent to an agent")
				require.Empty(t, h.presenter.shown, "the person is never asked to confirm what the provider denies")
				require.Empty(t, h.activity.Snapshot().Records, "and no record of the attempt is left")
				require.Zero(t, provider.completedActions())
				require.EqualValues(t, 1, armed.asked.Load(), "asked before consent; the hub's own recheck is never reached")
				return
			}
			exact := h.presenter.nextForCall(t.Context(), t, done)
			require.EqualValues(t, 1, armed.asked.Load(), "asked before the exact question, and once more by the hub when it runs")
			exact.decide <- true
			reply := receiveRelay(t, done)
			require.NoError(t, reply.err)
			require.False(t, reply.result.IsError)
			require.EqualValues(t, 2, armed.asked.Load())
		})
	}
}

// The hub's refusal of an action that a plugin cannot run reaches the agent as the host says it.
func TestTheRefusalOfAPluginThatCannotRunActionsIsPassedOn(t *testing.T) {
	result, err := toolResponse(t.Context(), ToolInfo{}, nil, nil, fmt.Errorf("dispatch: %w", actions.ErrCannotRunActions))

	text, failed := toolText(t, result, err)

	require.True(t, failed)
	require.Equal(t, actions.CannotRunActions, text)
}

// An action of a plugin that did not state prepared dispatch is not offered, so nobody is asked about it and no run of it
// reaches history. The call is kept as one failed operation, as any call that ended before its effect was known.
func TestGroupedActionOfAPluginThatCannotRunActionsIsAskedOfNobody(t *testing.T) {
	history := newRelayRunHistoryProbe()
	h, provider, _ := newNativeRelayHarness(t, &generatedNativeSource{actions: true, unprepared: true, actionDescriptors: []sdkaction.Descriptor{groupChangeDescriptor()}}, history)
	require.NoError(t, h.service.SetToolOverride(h.settingsCtx, Scope{}, groupActionName, ToolOverride{Enabled: new(true), Confirm: new(false)}))

	text, failed := requireUnasked(t, h, asyncRelayTool(t.Context(), h.connect(t, nil), groupChangeCall()))

	require.True(t, failed)
	require.Equal(t, "resource operation is not advertised for this connection and type", text)
	requireAgentActivity(t, h, sdkaction.OutcomeFailed)
	require.Empty(t, history.bound)
	require.Zero(t, provider.completedActions())
}

func TestGroupedReadActionStaysQuietThroughExactConsent(t *testing.T) {
	descriptor := groupChangeDescriptor()
	descriptor.Scope, descriptor.Effect = sdkaction.ScopeInstance, sdkaction.EffectRead
	history := newRelayRunHistoryProbe()
	h, provider, _ := newNativeRelayHarness(t, &generatedNativeSource{actions: true, actionDescriptors: []sdkaction.Descriptor{descriptor}}, history)
	require.NoError(t, h.service.SetToolOverride(h.settingsCtx, Scope{}, groupActionName, ToolOverride{Enabled: new(true), Confirm: new(false)}))
	call, _ := groupInstanceActionCall(t, h, nil)
	session := h.connect(t, nil)
	done := asyncRelayTool(t.Context(), session, call)
	exact := h.presenter.nextForCall(t.Context(), t, done)
	require.Equal(t, "exact", exact.request.Stage)
	require.Equal(t, string(sdkaction.EffectRead), exact.request.Effect)
	require.Empty(t, exact.request.Incarnation)
	require.Empty(t, h.activity.Snapshot().Records)
	require.Empty(t, history.bound)
	exact.decide <- true

	reply := receiveRelay(t, done)
	require.NoError(t, reply.err)
	require.False(t, reply.result.IsError)
	require.Equal(t, 1, provider.completedActions())
	require.Empty(t, h.activity.Snapshot().Records)
	require.Empty(t, history.bound)
	require.Empty(t, history.finished)
}

// An agent's question about a type that shares its name with another type of the connection says which one by its id.
func TestAgentConsentSaysTheIDOfATypeWhoseNameAnotherTypeShares(t *testing.T) {
	descriptor := groupChangeDescriptor()
	history := newRelayRunHistoryProbe()
	h, _, _ := newNativeRelayHarness(t, &generatedNativeSource{actions: true, typeCount: 2, actionDescriptors: []sdkaction.Descriptor{descriptor}}, history)
	require.NoError(t, h.service.SetToolOverride(h.settingsCtx, Scope{}, groupActionName, ToolOverride{Enabled: new(true), Confirm: new(false)}))
	done := asyncRelayTool(t.Context(), h.connect(t, nil), groupChangeCall())
	exact := h.presenter.nextForCall(t.Context(), t, done)
	require.Equal(t, "exact", exact.request.Stage)
	encoded, err := json.Marshal(exact.request.TypeTarget)
	require.NoError(t, err)
	require.JSONEq(t, `{"name":"Items","id":"opaque/items"}`, string(encoded))
	exact.decide <- false
	receiveRelay(t, done)
}

func requireExactConsent(t *testing.T, group, exact shownConsent, descriptor sdkaction.Descriptor) {
	t.Helper()
	digest, err := sdkaction.DescriptorDigest(descriptor)
	require.NoError(t, err)
	require.NotEqual(t, group.request.ID, exact.request.ID)
	require.Equal(t, group.request.SessionID, exact.request.SessionID)
	require.Equal(t, "group", group.request.Stage)
	require.False(t, group.request.ProviderDeclared)
	require.Equal(t, "exact", exact.request.Stage)
	require.True(t, exact.request.ProviderDeclared)
	require.Equal(t, descriptor.Confirmation.Title, exact.request.Title)
	require.Equal(t, descriptor.Confirmation.Message, exact.request.Message)
	require.Equal(t, descriptor.Confirmation.Label, exact.request.Label)
	require.Equal(t, string(descriptor.Effect), exact.request.Effect)
	require.Equal(t, digest, exact.request.DescriptorDigest)
	require.NotEmpty(t, exact.request.Generation)
	require.Equal(t, "opaque/items", exact.request.Target.ResourceType)
	require.Equal(t, &access.TypeTarget{Name: "Items", IDDimension: ""}, exact.request.TypeTarget, "a person reads the name of the type, not its id")
	require.Equal(t, descriptor.ID, exact.request.Target.Action)
	require.JSONEq(t, `{"input":{"kind":"map","value":{"label":{"kind":"string","value":"private-test-argument"}}}}`, exact.request.ArgumentsJSON)
}

// A destructive action whose declaration asks no question of its own is put to the person in the host's words, under the
// tool's title, never in the words of the description that the agent reads. The hub refuses such a declaration from a
// plugin, so this holds the relay's own fallback.
func TestAgentConsentForADestructiveActionWithNoQuestionIsTheHosts(t *testing.T) {
	tool := ToolInfo{
		MCPName: groupActionName, Title: "Items: Clean", Description: "Cleans every widget.",
		Resource: &ResourceBinding{Operation: opResourceAction, ActionDescriptor: &sdkaction.Descriptor{ID: "clean", Effect: sdkaction.EffectDestructive}},
	}
	req := access.Confirmation{Effect: string(sdkaction.EffectDestructive)}
	setConsentText(&req, tool)
	require.Equal(t, "Items: Clean", req.Title)
	require.Equal(t, "Can delete data or disrupt workloads.", req.Message)
	require.Equal(t, "Run", req.Label)

	tool.Resource.ActionDescriptor.Confirmation = &sdkaction.Confirmation{Title: "Install {params.chart}?", Message: "", Label: "Install"}
	setConsentText(&req, tool)
	require.Equal(t, "Install", req.Title, "a question without the parameters never shows their names raw")
}

// The object that an agent names stands in a tool's own question as one line of it: it cannot end the lines that the window keeps in the open.
func TestAnAgentsObjectIsOneLineOfAToolsQuestion(t *testing.T) {
	tool := ToolInfo{MCPName: "remove", Title: "Remove", confirmation: &sdkaction.Confirmation{Title: "Remove {name}?", Message: "Removes {name}.\nIt cannot be undone.", Label: "Remove"}}
	req := access.Confirmation{Target: invocation.Target{Object: "a\n\n\u2028b"}}
	setConsentText(&req, tool)
	require.Equal(t, "Remove a b?", req.Title)
	require.Equal(t, "Removes a b.\nIt cannot be undone.", req.Message)
}

func TestExactConsentCannotOutliveProviderGeneration(t *testing.T) {
	descriptor := groupChangeDescriptor()
	h, provider, stop := newNativeRelayHarness(t, &generatedNativeSource{actions: true, actionDescriptors: []sdkaction.Descriptor{descriptor}}, nil)
	require.NoError(t, h.service.SetToolOverride(h.settingsCtx, Scope{}, groupActionName, ToolOverride{Enabled: new(true), Confirm: new(false)}))
	session := h.connect(t, nil)
	done := asyncRelayTool(t.Context(), session, groupChangeCall())
	exact := h.presenter.next(t)
	require.Equal(t, descriptor.ID, exact.request.Target.Action, "a waived group gate still needs exact consent")
	require.NotEmpty(t, exact.request.Generation)
	stop()
	receiveRelay(t, exact.ctx.Done())
	exact.decide <- true
	reply := receiveRelay(t, done)
	require.NoError(t, reply.err)
	said, _ := toolText(t, reply.result, reply.err)
	require.Equal(t, errConsentPluginEnded.message(), said)
	require.Zero(t, provider.completedActions())
	require.Equal(t, "Its plugin ended", requireAgentActivity(t, h, sdkaction.OutcomeCancelled).Presentation.Details)
}

func TestExactConsentCannotAuthorizeChangedCatalog(t *testing.T) {
	descriptor := groupChangeDescriptor()
	h, provider, _ := newNativeRelayHarness(t, &generatedNativeSource{actions: true, actionDescriptors: []sdkaction.Descriptor{descriptor}}, nil)
	require.NoError(t, h.service.SetToolOverride(h.settingsCtx, Scope{}, groupActionName, ToolOverride{Enabled: new(true), Confirm: new(false)}))
	session := h.connect(t, nil)
	done := asyncRelayTool(t.Context(), session, groupChangeCall())
	exact := h.presenter.next(t)
	require.Equal(t, "Clean resources", exact.request.Title)
	provider.catalogMu.Lock()
	provider.revision = "changed"
	provider.actionDescriptors[0].Effect = sdkaction.EffectWrite
	provider.catalogMu.Unlock()
	exact.decide <- true
	reply := receiveRelay(t, done)
	require.NoError(t, reply.err)
	require.True(t, reply.result.IsError)
	require.Zero(t, provider.completedActions(), "catalog changes must fail before dispatch")
	requireAgentActivity(t, h, sdkaction.OutcomeCancelled)
}

func changeToolCall(connection, input string) *mcp.CallToolParams {
	return &mcp.CallToolParams{Name: changeToolName, Arguments: map[string]any{"connection_id": connection, "name": input}}
}

func TestAgentResultRetiredAfterDispatchIsNotAnAuditedSuccess(t *testing.T) {
	h := newHarness(t)
	require.NoError(t, h.service.SetToolOverride(h.settingsCtx, Scope{}, changeToolName, ToolOverride{Enabled: new(true)}))
	session := h.connect(t, nil)
	entered, release := make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	h.hub.mu.Lock()
	h.hub.callHook = func(context.Context) error {
		close(entered)
		<-release // Return apparent success after retirement, ignoring cancellation.
		return nil
	}
	h.hub.mu.Unlock()
	events := captureRelayAudit(h.relay)
	done := asyncRelayTool(t.Context(), session, changeToolCall("prod", agentTestInput))
	shown := h.presenter.next(t)
	shown.decide <- true
	receiveRelay(t, entered)
	require.NoError(t, h.service.SetConnectionAccess(h.settingsCtx, "kubernetes", "", "prod", actions.AccessBlocked))
	unblock()
	reply := receiveRelay(t, done)
	text, failed := toolText(t, reply.result, reply.err)
	require.True(t, failed)
	require.NotContains(t, text, "done delete_resource")
	record := requireAgentActivity(t, h, sdkaction.OutcomeUnknown)
	require.Equal(t, "observation-lost", record.Task.UnknownReason)
	outcomes := auditOutcomes(t, events, shown.request.InvocationID, shown.request.SessionID)
	require.Contains(t, outcomes, "result-retired")
	require.Contains(t, outcomes, "unknown")
	require.NotContains(t, outcomes, "succeeded")
}

// An action that was dispatched and answered a timeout is of unknown outcome, in the record and in the audit, whether or not the error says so itself: an error that does not
// is classified by its code (the surviving path), one that does is unknown before the code is read.
func TestActionTimeoutRecordsUnknownInActivityAndAudit(t *testing.T) {
	for name, failure := range map[string]error{
		"an error that carries only the code TIMEOUT": resourcev2.NewError("TIMEOUT", "tool timed out"),
		"an error that says the observation was lost": unobservedMutationError{resourcev2.NewError("TIMEOUT", "tool timed out")},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			require.NoError(t, h.service.SetToolOverride(h.settingsCtx, Scope{}, changeToolName, ToolOverride{Enabled: new(true)}))
			h.hub.mu.Lock()
			h.hub.callErr = failure
			h.hub.mu.Unlock()
			session := h.connect(t, nil)
			events := captureRelayAudit(h.relay)
			done := asyncRelayTool(t.Context(), session, changeToolCall("prod", agentTestInput))
			shown := h.presenter.next(t)
			shown.decide <- true

			reply := receiveRelay(t, done)
			require.NoError(t, reply.err)
			require.True(t, reply.result.IsError)
			require.Equal(t, 1, h.hub.callCount(), "the action was dispatched")
			record := requireAgentActivity(t, h, sdkaction.OutcomeUnknown)
			require.Equal(t, "observation-lost", record.Task.UnknownReason)
			outcomes := auditOutcomes(t, events, shown.request.InvocationID, shown.request.SessionID)
			require.Contains(t, outcomes, "unknown")
			require.NotContains(t, outcomes, "failed")
		})
	}
}

type unobservedMutationError struct{ error }

func (e unobservedMutationError) Unwrap() error            { return e.error }
func (unobservedMutationError) ActionOutcomeUnknown() bool { return true }

type mutationReplyService struct {
	*laneService
	err      error
	requests chan resourcev2.MutationRequest
}

func (s *mutationReplyService) Mutate(_ context.Context, _ string, req resourcev2.MutationRequest) (resourcev2.Record, error) {
	s.requests <- req
	return resourcev2.Record{}, s.err
}

func TestGroupedDeleteBindsValidatedReplyIncarnation(t *testing.T) {
	const group = "alpha_resource_write"
	uid := "native-deleted-incarnation"
	history := newRelayRunHistoryProbe()
	h, _, _ := newNativeRelayHarness(t, &generatedNativeSource{mutationIncarnation: &uid}, history)
	require.NoError(t, h.service.SetToolOverride(h.settingsCtx, Scope{}, group, ToolOverride{Enabled: new(true), Confirm: new(false)}))
	route := resourcev2.AccessRoute{Connection: "route-a"}
	host := invocation.HostContext(t.Context())
	_, err := h.relay.connections.StartConnection(host, "alpha", route.Connection)
	require.NoError(t, err)
	tools, err := BuildResourceCatalog(host, h.relay.connections, []ResourceRoute{{PluginID: "alpha", PluginName: "Alpha", Route: route}})
	require.NoError(t, err)
	mutation := findGenerated(t, tools, route.Connection, opResourceMutate)
	session := h.connect(t, nil)
	done := asyncRelayTool(t.Context(), session, &mcp.CallToolParams{Name: group, Arguments: map[string]any{
		"connection_id": route.Connection, "operation": "delete", "resource_type": mutation.Resource.Type,
		"arguments": map[string]any{
			"reference": laneReference(mutation, mutation.Resource.Type),
			"input":     resourcev2.Value{Kind: "null"},
		},
	}})
	shown := h.presenter.nextForCall(t.Context(), t, done)
	start := receiveRelay(t, history.bound)
	require.Nil(t, start.Request.Reference.Incarnation)
	require.Equal(t, actions.DeleteActionID, start.Request.Action)
	shown.decide <- true

	reply := receiveRelay(t, done)
	require.NoError(t, reply.err)
	require.False(t, reply.result.IsError)
	finished := receiveRelay(t, history.finished)
	require.Equal(t, sdkaction.OutcomeSucceeded, finished.outcome)
	require.NotNil(t, finished.reference)
	require.Equal(t, start.Request.Reference.Address, finished.reference.Address)
	require.Equal(t, &uid, finished.reference.Incarnation)
	require.Equal(t, start.RunID, requireAgentActivity(t, h, sdkaction.OutcomeSucceeded).ID)
}

func TestMutationUsesNativeDispatchAndReplyEvidence(t *testing.T) {
	reset := resourcev2.NewError("RESET_REQUIRED", agentTestInput)
	beforeReset := apperror.ForResource(reset, "test")
	beforeReset.NotDispatched = true
	beforeTimeout := apperror.ForResource(resourcev2.NewError("TIMEOUT", agentTestInput), "test")
	beforeTimeout.NotDispatched = true
	beforeDenial := apperror.ForResource(resourcev2.NewError("FORBIDDEN", agentTestInput), "test")
	beforeDenial.NotDispatched = true
	for _, tc := range []struct {
		name    string
		err     error
		deny    bool
		outcome sdkaction.Outcome
		// text, when set, is exactly what the agent reads.
		text string
	}{
		{name: "exact denial on the existing group record", deny: true, outcome: sdkaction.OutcomeDenied},
		{name: "reset before dispatch", err: beforeReset, outcome: sdkaction.OutcomeFailed},
		{name: "timeout before dispatch", err: beforeTimeout, outcome: sdkaction.OutcomeFailed},
		{name: "denial before dispatch", err: beforeDenial, outcome: sdkaction.OutcomeDenied},
		{
			// The write may have happened: the agent is told to look before it asks again.
			name: "reset after dispatch without a reply", err: unobservedMutationError{reset}, outcome: sdkaction.OutcomeUnknown,
			text: mayBeDone,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t)
			history := newRelayRunHistoryProbe()
			h.relay.recorder = actions.NewAgentRecorder(h.activity, history)
			controller, _ := generatedController(t)
			service := &mutationReplyService{laneService: newLaneService(t, controller), err: tc.err, requests: make(chan resourcev2.MutationRequest, 1)}
			h.relay.Catalog().Wait() // The fill reads the connections of a relay that listens.
			h.relay.connections = &laneHTTPConnections{
				fakeConnections: &fakeConnections{
					Service: service, connections: map[string][]sdktypes.Connection{"fixture": {{ID: "route-a", Name: "Fixture"}}},
				},
				observer: service,
			}
			h.relay.resync()
			const group = "fixture_resource_write"
			require.NoError(t, h.service.SetToolOverride(h.settingsCtx, Scope{}, group, ToolOverride{Enabled: new(true), Confirm: new(false)}))
			mutation := findGenerated(t, laneTools(t, service, ResourceReaders{}), "route-a", opResourceMutate)
			reference := laneReference(mutation, mutation.Resource.Type)
			reference["incarnation"] = "uid-item"
			session := h.connect(t, nil)
			events := captureRelayAudit(h.relay)
			done := asyncRelayTool(t.Context(), session, &mcp.CallToolParams{Name: group, Arguments: map[string]any{
				"connection_id": "route-a", "operation": "delete", "resource_type": mutation.Resource.Type,
				"arguments": map[string]any{
					"reference": reference,
					"input":     resourcev2.Value{Kind: "null"},
				},
			}})
			shown := h.presenter.nextForCall(t.Context(), t, done)
			require.Equal(t, "delete", shown.request.Target.Action)
			require.Equal(t, string(sdkaction.EffectDestructive), shown.request.Effect)
			start := receiveRelay(t, history.bound)
			require.Equal(t, actions.DeleteActionID, start.Request.Action)
			require.Equal(t, "item", start.Request.Reference.Address.ID)
			require.NotNil(t, start.Request.Reference.Incarnation)
			require.Equal(t, "uid-item", *start.Request.Reference.Incarnation)
			require.Len(t, start.DescriptorDigest, 64)
			require.Empty(t, service.requests)
			shown.decide <- !tc.deny

			reply := receiveRelay(t, done)
			text, failed := toolText(t, reply.result, reply.err)
			require.True(t, failed)
			require.NotContains(t, text, agentTestInput)
			if tc.text != "" {
				require.Equal(t, tc.text, text)
			}
			if !tc.deny {
				received := receiveRelay(t, service.requests)
				require.Equal(t, start.Request.Reference, received.Reference)
			}
			require.Empty(t, service.requests, "do not dispatch a denied request or replay a lost one")
			record := requireAgentActivity(t, h, tc.outcome)
			require.Equal(t, record.ID, start.RunID)
			require.Equal(t, tc.outcome, receiveRelay(t, history.finished).outcome)
			require.Empty(t, history.bound)
			require.Empty(t, history.finished)
			outcomes := auditOutcomes(t, events, shown.request.InvocationID, shown.request.SessionID)
			require.NotEmpty(t, outcomes)
			require.Equal(t, string(tc.outcome), outcomes[len(outcomes)-1])
		})
	}
}

func TestConsentDecisionsCannotCrossMCPSessions(t *testing.T) {
	h := newHarness(t)
	require.NoError(t, h.service.SetToolOverride(h.settingsCtx, Scope{}, changeToolName, ToolOverride{Enabled: new(true)}))
	firstSession, nextSession := h.connect(t, nil), h.connect(t, nil)
	firstCtx, cancelFirst := context.WithCancel(t.Context())
	defer cancelFirst()
	first := asyncRelayTool(firstCtx, firstSession, changeToolCall("prod", "first"))
	firstPrompt := h.presenter.next(t)
	cancelFirst()
	require.Error(t, receiveRelay(t, first).err)
	receiveRelay(t, firstPrompt.ctx.Done())

	next := asyncRelayTool(t.Context(), nextSession, changeToolCall("test", "next"))
	nextPrompt := h.presenter.next(t)
	require.NotEqual(t, firstPrompt.request.SessionID, nextPrompt.request.SessionID)
	require.NotEqual(t, firstPrompt.request.InvocationID, nextPrompt.request.InvocationID)
	require.NotEqual(t, firstPrompt.request.ID, nextPrompt.request.ID)
	require.Equal(t, firstPrompt.request.CredentialID, nextPrompt.request.CredentialID)
	firstPrompt.decide <- true
	nextPrompt.decide <- false
	reply := receiveRelay(t, next)
	require.NoError(t, reply.err)
	require.True(t, reply.result.IsError)
	require.Zero(t, h.hub.callCount(), "neither a retired reply nor a denied prompt can dispatch")
}

func TestUnavailableAgentRecorderRejectsChangeBeforeConsent(t *testing.T) {
	h := newHarness(t)
	h.relay.recorder = nil
	require.NoError(t, h.service.SetToolOverride(h.settingsCtx, Scope{}, changeToolName, ToolOverride{Enabled: new(true)}))
	session := h.connect(t, nil)
	text, failed := callText(t, session, changeToolName, map[string]any{"connection_id": "prod", "name": agentTestInput})
	require.True(t, failed)
	require.Equal(t, "could not record the agent operation", text)
	require.Empty(t, h.presenter.shown)
	require.Zero(t, h.hub.callCount())
}

// "Ask me" that is saved while a change waits for the plugin's answer about access ends it, as nothing of it was sent and
// nobody said yes to it. One whose write began goes on.
func TestAskMeSavedBeforeAndAfterAWriteBegins(t *testing.T) {
	for _, tc := range []struct {
		name           string
		whileItIsAsked bool
	}{
		{name: "while the access is checked", whileItIsAsked: true},
		{name: "while the action runs", whileItIsAsked: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			descriptor := groupChangeDescriptor()
			descriptor.Scope = sdkaction.ScopeInstance
			// A change that runs without a question where the person waived it.
			descriptor.Effect, descriptor.Confirmation = sdkaction.EffectWrite, nil
			descriptor.Availability = &sdkaction.Availability{Reason: "Declared.", Provider: &sdkaction.ProviderAccess{Operations: []string{"items:clean"}}}
			var save func()
			var armed *armedProvider
			h, provider, _ := newNativeRelayHarnessWith(t, &generatedNativeSource{actions: true, actionDescriptors: []sdkaction.Descriptor{descriptor}}, nil,
				func(p *lazyCatalogProvider) any {
					armed = &armedProvider{lazyCatalogProvider: p, answer: func(resourcev2.ActionAccessRequest) resourcev2.ActionAccess {
						if tc.whileItIsAsked {
							save()
						}
						return resourcev2.ActionAccess{State: resourcev2.AccessAllowed}
					}}
					return armed
				})
			require.NoError(t, h.service.SetToolOverride(h.settingsCtx, Scope{}, groupActionName, ToolOverride{Enabled: new(true), Confirm: new(false)}))
			save = func() {
				assert.NoError(t, h.service.SetToolOverride(h.settingsCtx, Scope{}, groupActionName, ToolOverride{Enabled: new(true), Confirm: new(true)}))
			}
			var runs atomic.Int32
			provider.actionHook = func(context.Context, resourcev2.ActionRequest) error {
				runs.Add(1)
				if !tc.whileItIsAsked {
					save()
				}
				return nil
			}
			incarnation := "uid"
			call, _ := groupInstanceActionCall(t, h, &incarnation)
			reply := receiveRelay(t, asyncRelayTool(t.Context(), h.connect(t, nil), call))
			text, failed := toolText(t, reply.result, reply.err)
			require.Equal(t, tc.whileItIsAsked, failed, text)
			require.Empty(t, h.presenter.shown)
			if tc.whileItIsAsked {
				require.Equal(t, toolAuthorizationExpired, text)
				require.Zero(t, runs.Load(), "nothing was sent")
				return
			}
			require.EqualValues(t, 1, runs.Load())
			requireAgentActivity(t, h, sdkaction.OutcomeSucceeded)
		})
	}
}
