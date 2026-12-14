package actions

import (
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// Every site that tells an agent from the host and a window, or runs a step only for a window, answers for all six kinds:
// a kind with no rule is refused there, never let through as the host is. An automation has no constructor until action
// phase P11, so its row walks the kind alone; the other five also walk an admitted call through the sites.
func TestEveryCallerKindHasOneRuleInThePipeline(t *testing.T) {
	window := invocation.ForWindow(func(string) application.Window { return nil }, "", nil)
	allow := invocation.NewBoundary(invocation.AuthorizeFunc(func(invocation.Principal, string, invocation.Target) error { return nil }))
	for _, tc := range []struct {
		kind  invocation.Kind
		scope *invocation.Scope
		local bool // the host's own call or a window's: what an agent is refused does not apply
		ruled bool // the pipeline has a rule for it: a window's steps are refused to a kind outside these, not skipped
	}{
		{invocation.KindHost, invocation.NewScope(invocation.KindHost), true, true},
		{invocation.KindWindow, window, true, true},
		{invocation.KindAgent, invocation.ForAgent("session-1"), false, true},
		{invocation.KindPluginUI, invocation.ForPluginUI("plugin-a", window.Principal()), false, false},
		{invocation.KindPlugin, invocation.ForPlugin("plugin-a"), false, false},
		{invocation.KindAutomation, nil, false, false},
	} {
		t.Run(string(tc.kind), func(t *testing.T) {
			require.Equal(t, tc.local, localKind(tc.kind))
			require.Equal(t, tc.ruled, ruledKind(tc.kind))
			if tc.scope == nil {
				return
			}
			ctx, err := allow.Admit(tc.scope.Context(t.Context()), "resource.Action", invocation.Target{})
			require.NoError(t, err)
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
