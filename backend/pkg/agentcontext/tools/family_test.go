package tools

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/agentcontext"
	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// gateOf is a gate of the principal that would be shown the page.
type gateOf struct{ principal invocation.Principal }

func (g gateOf) Principal() invocation.Principal      { return g.principal }
func (gateOf) Sharing() agentcontext.Sharing          { return agentcontext.SharingOff }
func (gateOf) PluginOn(string) bool                   { return true }
func (gateOf) PluginContent(string) bool              { return true }
func (gateOf) Sees(string, string) bool               { return true }
func (gateOf) ReadsResources(string, string) bool     { return true }
func (gateOf) ReadsTelemetry(string, string) bool     { return true }
func (gateOf) Withholds(resourcev2.ResourceType) bool { return false }
func (gateOf) Budget() agentout.Budget {
	return agentout.Budget{ResponseBytes: agentout.MinPersonBytes}
}

type nothing struct{}

func (nothing) PluginName(string) (string, bool)     { return "", false }
func (nothing) Name(string, string) (string, bool)   { return "", false }
func (nothing) Owners(string) []string               { return nil }
func (nothing) Workspaces() []agentcontext.Workspace { return nil }
func (nothing) Follow(func()) func()                 { return func() {} }
func (nothing) Facts(context.Context, agentcontext.SignalRequest) agentcontext.SignalFacts {
	return agentcontext.SignalFacts{}
}
func (nothing) Findings(string, string, string, string, string, func(string) bool) agentcontext.Findings {
	return agentcontext.Findings{}
}
func (nothing) HeldType(string, string, string) (resourcev2.ResourceType, bool) {
	var none resourcev2.ResourceType
	return none, false
}

func TestOnlyAnAgentsCallIsAnswered(t *testing.T) {
	view := agentcontext.NewView(agentcontext.NewStore(), nothing{}, nothing{}, nothing{}, nothing{}, nothing{}, time.Now)
	t.Cleanup(view.Close)
	tool := New(view).Tools()[0]

	for name, ctx := range map[string]context.Context{
		"no gate":  t.Context(),
		"a window": agentcontext.WithGate(t.Context(), gateOf{principal: invocation.NewScope(invocation.KindWindow).Principal()}),
	} {
		reply, err := tool.Handler(ctx, json.RawMessage(`{}`))
		require.NoError(t, err, name)
		require.True(t, reply.IsError, name)
		require.Empty(t, reply.StructuredContent, name)
	}

	agent := invocation.ForAgent("session")
	reply, err := tool.Handler(agentcontext.WithGate(t.Context(), gateOf{principal: agent.Principal()}), json.RawMessage(`{}`))
	require.NoError(t, err)
	require.False(t, reply.IsError)
	require.JSONEq(t, `{"sharing":"off","note":"Context sharing is off."}`, string(reply.StructuredContent))
}

// A model reads the words of a health member by what the description says of them.
func TestTheDescriptionSaysWhatTheWordsOfHealthMean(t *testing.T) {
	view := agentcontext.NewView(agentcontext.NewStore(), nothing{}, nothing{}, nothing{}, nothing{}, nothing{}, time.Now)
	t.Cleanup(view.Close)
	description := New(view).Tools()[0].Description
	for _, word := range []string{
		"health", "checked", "why", "open", "checks", "couldNotJudge", "no-check", "not-yet", "gone", "could-not-judge",
		"off", "turned-off", "incomplete means only part of the type was listed",
	} {
		assert.Contains(t, description, word)
	}
}
