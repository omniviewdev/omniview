package actions

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

// The two files of testdata/command are what the two ends of a command's question send: window.json the window's
// request, which its own test holds it to, and consent.json the arguments of the question, which the consent page's test
// reads with its decoder.
func windowFile(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile("testdata/command/" + name)
	require.NoError(t, err)
	return strings.TrimSpace(string(data))
}

// commandOfTheWindow asks the question of window.json through the binding the window calls, and answers what the
// person would be asked.
func commandOfTheWindow(t *testing.T, contract CommandContract) access.Confirmation {
	t.Helper()
	hub := newDiagnosticHub(t, nil)
	windows := invocation.NewAuthenticatedWindows(invocation.NewWindowRealm(nil))
	ctx, _ := commandWindow(t, windows, 1)
	asked := make(chan access.Confirmation, 1)
	hub.SetBroker(NewBroker(pipelineConsentApprover(func(_ context.Context, prompt access.Confirmation) (bool, error) {
		asked <- prompt
		return true, nil
	})))
	resolver := commandResolverFunc(func(CommandRequest) (CommandContract, bool) { return contract, true })
	controller := &wailsLaneController{Hub: hub, bulk: nil, retry: nil, delete: nil, apply: nil, withdrawDelete: nil, command: func(ctx context.Context, plugin string, input CommandRequest) (bool, error) {
		return hub.ConfirmExtensionCommand(ctx, windows, resolver, plugin, input)
	}}
	service := NewService(controller, windows, resolver, NewHostCatalog())

	result, err := service.Run(ctx, "cogs", laneCommand, windowFile(t, "window.json"))
	require.NoError(t, err)
	require.NotNil(t, result.Value)
	require.True(t, result.Value.Bool)
	return receiveConsentTest(t, asked)
}

func TestTheWindowsCommandOfAResourceIsAsked(t *testing.T) {
	contract := testCommandContract(t.Context(), t.Context())
	contract.Label = "Purge cog"
	prompt := commandOfTheWindow(t, contract)
	assert.JSONEq(t, windowFile(t, "consent.json"), prompt.ArgumentsJSON)
	var sent struct {
		Target struct {
			Resource map[string]string `json:"resource"`
		} `json:"target"`
	}
	require.NoError(t, json.Unmarshal([]byte(prompt.ArgumentsJSON), &sent))
	assert.Equal(t, map[string]string{"plugin": "owner", "key": "key-first"}, sent.Target.Resource)
}

// The question of a command of a resource is about that resource: its header names it, with its type, its scope and its
// connection, a destructive one asks for its name, and two resources of one name in two scopes read apart.
func TestTheQuestionNamesTheResourceInItsHeader(t *testing.T) {
	asked := func(scope, kind string) *access.Subject {
		contract := testCommandContract(t.Context(), t.Context())
		contract.Destructive = true
		contract.TargetLabel, contract.TargetPlugin, contract.TargetType, contract.TargetScope = "Wheel", "owner", "v1/widgets", []string{scope, "account=a1"}
		contract.TargetKind = kind
		hub := newDiagnosticHub(t, nil)
		hub.host = namingHost{diagnosticHost: diagnosticHost{}, name: "West cluster"}
		windows := invocation.NewAuthenticatedWindows(invocation.NewWindowRealm(nil))
		ctx, _ := commandWindow(t, windows, 1)
		shown := make(chan access.Confirmation, 1)
		hub.SetBroker(NewBroker(pipelineConsentApprover(func(_ context.Context, prompt access.Confirmation) (bool, error) {
			shown <- prompt
			return true, nil
		})))
		resolver := commandResolverFunc(func(CommandRequest) (CommandContract, bool) { return contract, true })
		approved, err := hub.ConfirmExtensionCommand(ctx, windows, resolver, "peer", testCommandRequest())
		require.NoError(t, err)
		require.True(t, approved)
		prompt := receiveConsentTest(t, shown)
		assert.Equal(t, "peer/purge", prompt.Target.Action, "the offer stays in the details")
		return prompt.Subject
	}
	north, south := asked("region=north", "Widget"), asked("region=south", "Widget")
	assert.Equal(t, &access.Subject{Name: "Wheel", Kind: "Widget", Meta: "West cluster", Scope: []access.SubjectScope{{Dimension: "region", Value: "north"}, {Dimension: "account", Value: "a1"}}}, north)
	assert.NotEqual(t, north, south)
	assert.Equal(t, "v1/widgets", asked("region=north", "").Kind, "a type that has no name is said by its ID")
}

// A scope that the host could not carry is said to be unknown rather than left out, and the id of the connection stands
// beside a name that does not say which one it is.
func TestTheQuestionOfACommandSaysWhatItDoesNotKnow(t *testing.T) {
	hub := newDiagnosticHub(t, nil)
	hub.host = namingHost{diagnosticHost: diagnosticHost{}, name: "West cluster", shared: true}
	contract := testCommandContract(t.Context(), t.Context())
	contract.TargetPlugin, contract.TargetType, contract.TargetScope = "owner", "v1/widgets", nil
	subject, needsID := hub.resourceQuestionSubject("west", contract)
	assert.True(t, subject.ScopeUnknown)
	assert.Equal(t, "West cluster", subject.Meta)
	assert.True(t, needsID)

	contract.TargetScope = []string{}
	subject, _ = hub.resourceQuestionSubject("west", contract)
	assert.False(t, subject.ScopeUnknown, "a type with no dimension has no scope to say")
}

// The host marks a question whose connection's name is not enough, and never writes the id into the name.
func TestAQuestionIsMarkedWhereItsConnectionNeedsItsID(t *testing.T) {
	hub := newDiagnosticHub(t, nil)
	for _, shared := range []bool{false, true} {
		hub.host = namingHost{diagnosticHost: diagnosticHost{}, name: "West cluster", shared: shared}
		question := access.Confirmation{PluginID: "owner", ConnectionID: "west", Stage: "exact", Subject: &access.Subject{Name: "w", Meta: "west"}}
		require.NoError(t, hub.cleanSubject(&question))
		assert.Equal(t, "West cluster", question.Subject.Meta)
		assert.Equal(t, shared, question.ShowConnectionID)
	}
}
