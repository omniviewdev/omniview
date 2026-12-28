package resource_test

import (
	"context"
	"encoding/json"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	checksdesktop "github.com/omniviewdev/omniview/backend/pkg/checks/desktop"
	"github.com/omniviewdev/omniview/backend/pkg/checks/fix"
	"github.com/omniviewdev/omniview/backend/pkg/checks/settings"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
)

// noSettings has nothing saved of any connection.
// noPress follows no press: these tests stop none and read no progress.
func noPress(ctx context.Context, _, _ string) (context.Context, func(), error) {
	return ctx, func() {}, nil
}

type noSettings struct{}

func (noSettings) For(string, string) settings.Document { return settings.Document{} }
func (noSettings) Damaged(string, string) bool          { return false }

// noPacks refused no check and has no document of one.
type noPacks struct{}

func (noPacks) CheckPackReport(string) plugin.CheckPackReport { return plugin.CheckPackReport{} }

type anyWindow struct{}

func (anyWindow) HostWindow(invocation.Principal) bool { return true }

func (anyWindow) AdmitCaller(context.Context) (invocation.WindowIdentity, *invocation.Scope, error) {
	var identity invocation.WindowIdentity
	return identity, invocation.NewScope(invocation.KindWindow), nil
}

// windowFixes composes the fixes over the host as main does.
func windowFixes(t *testing.T, host *resource.CheckHost) *fix.Coordinator {
	t.Helper()
	fixes := fix.New(host, host.Actions(), fix.Options{Clock: checks.SystemClock()})
	t.Cleanup(fixes.Close)
	host.SetFixes(fixes)
	return fixes
}

// A secret of an object is not in what a window reads back of the finding that quotes its place.
func TestASecretIsNotReadBackThroughTheService(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		host, pluginID, connection := resource.SecretInAFinding(t, "canary-secret")
		events := checksdesktop.NewEvents(func(string, string) {})
		service, err := checksdesktop.New(checksdesktop.Config{Engine: host.Engine(), Host: host, Settings: noSettings{}, Packs: noPacks{}, Windows: anyWindow{}, Events: events, Fixes: windowFixes(t, host), Press: noPress})
		require.NoError(t, err)
		t.Cleanup(func() { require.NoError(t, service.ServiceShutdown()) })

		of := `{"plugin":"` + pluginID + `","connection":"` + connection + `"}`
		listed, err := service.List(t.Context(), of)
		require.NoError(t, err)
		require.Len(t, listed.Findings, 1)
		detail, err := service.Get(t.Context(), of[:len(of)-1]+`,"id":"`+listed.Findings[0].ID+`"}`)
		require.NoError(t, err)

		require.Len(t, detail.Evidence, 1)
		assert.JSONEq(t, `"[withheld]"`, string(detail.Evidence[0].Value))
		answers, err := json.Marshal([]any{listed, detail.Finding, detail.Evidence, detail.Transitions})
		require.NoError(t, err)
		assert.NotContains(t, string(answers), "canary")
	})
}
