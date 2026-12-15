package actions_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/internal/mcprelay"
)

// Use the installed authorizer, not a policy double: an authenticated relay
// session can discover a plugin but has no tool binding for an action preview.
func TestPreviewRequiresABoundAgentCall(t *testing.T) {
	authority := mcprelay.NewAuthority()
	cfg := mcprelay.DefaultConfig("fixture")
	cfg.Enabled = true
	cfg.PluginEnabled["fixture-plugin"] = true
	authority.UpdatePolicy(cfg)
	t.Cleanup(authority.Retire)
	ctx := authority.Authenticate(t.Context())
	boundary := invocation.NewBoundary(authority)
	target := invocation.Target{Provider: "fixture-plugin"}
	_, err := boundary.Admit(ctx, "resource.ListConnections", target)
	require.NoError(t, err)
	target.Connection, target.ResourceType, target.Object, target.Action = "fixture-route", "fixture-type", "one", "adjust"
	_, err = boundary.Admit(ctx, "resource.ActionPreview", target)
	var app *apperror.AppError
	require.ErrorAs(t, err, &app)
	require.Equal(t, "FORBIDDEN", app.Code)
}
