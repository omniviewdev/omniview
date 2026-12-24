package actions

import (
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// Every site that tells an agent from the host and a window, or runs a step only for a window, answers for all six kinds:
// a kind with no rule is refused there, never let through as the host is. Each kind also walks an admitted call through the
// sites.
func TestEveryCallerKindHasOneRuleInThePipeline(t *testing.T) {
	window := invocation.ForWindow(func(string) application.Window { return nil }, "", nil)
	allow := invocation.NewBoundary(invocation.AuthorizeFunc(func(invocation.Principal, string, invocation.Target) error { return nil }))
	for _, tc := range []struct {
		kind    invocation.Kind
		scope   *invocation.Scope
		local   bool // the host's own call or a window's: what an agent is refused does not apply
		ruled   bool // the pipeline has a rule for it: a window's steps are refused to a kind outside these, not skipped
		tracked bool // it may start an action that the host tracks as an activity
		asked   bool // the hub itself puts a question before it runs an action of this kind: the person's, or the approver of a grant
	}{
		{invocation.KindHost, invocation.NewScope(invocation.KindHost), true, true, true, false},
		{invocation.KindWindow, window, true, true, true, true},
		{invocation.KindAgent, invocation.ForAgent("session-1"), false, true, false, false},
		{invocation.KindPluginUI, invocation.ForPluginUI("plugin-a", window.Principal()), false, false, false, false},
		{invocation.KindPlugin, invocation.ForPlugin("plugin-a"), false, false, false, false},
		{invocation.KindAutomation, invocation.ForAutomation(invocation.NewGrantHandle("grant-0001", "plugin-a", "connection-a")), false, true, true, true},
	} {
		t.Run(string(tc.kind), func(t *testing.T) {
			require.Equal(t, tc.local, localKind(tc.kind))
			require.Equal(t, tc.ruled, ruledKind(tc.kind))
			require.Equal(t, tc.tracked, trackedKind(tc.kind))
			require.Equal(t, tc.asked, askedKind(tc.kind))
			ctx, err := allow.Admit(tc.scope.Context(t.Context()), "resource.Action", invocation.Target{})
			require.NoError(t, err)
			require.Equal(t, tc.asked, askedInvocation(ctx))
			ruling := requireRuledCaller(ctx)
			scoped := requireNativeActionScope(ctx)
			if tc.ruled {
				require.NoError(t, ruling)
			} else {
				require.Equal(t, "FORBIDDEN", resourcev2.ErrorCode(ruling))
			}
			if tc.local {
				require.NoError(t, scoped)
			} else {
				require.Equal(t, "UNSUPPORTED", resourcev2.ErrorCode(scoped))
			}
		})
	}
}
