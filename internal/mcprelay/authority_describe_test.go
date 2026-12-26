package mcprelay

import (
	"context"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

type admission struct {
	operation string
	target    invocation.Target
}

// catalogAdmissions are the reads that the live catalog of connection c1 of "plugin" is built with, its start apart.
func catalogAdmissions() []admission {
	listing := invocation.Target{Provider: "plugin", Connection: "c1", ResourceType: "widgets", Scope: map[string]string{"resource-scope": "null", "authority": ""}}
	return []admission{
		{"resource.Catalog", invocation.Target{Provider: "plugin", Connection: "c1"}},
		{"resource.ResolveTarget", invocation.Target{Provider: "plugin", Connection: "c1", ResourceType: "widgets"}},
		{"resource.GetActions", listing},
		{"resource.Features", invocation.Target{Provider: "plugin"}},
	}
}

func startOfC1() admission {
	return admission{"resource.StartConnection", invocation.Target{Provider: "plugin", Connection: "c1"}}
}

func TestADescriptionIsAdmittedForTheReadsOfOneLiveCatalog(t *testing.T) {
	a, _, _, ctx := authorityFixture(t)
	boundary := invocation.NewBoundary(a)
	events := auditedBy(a)
	held := len(a.calls)

	bound, call, err := a.BindDescribe(ctx, "plugin", "c1", false)
	require.NoError(t, err)
	require.NotZero(t, call.Budget().ResponseBytes)
	for _, admitted := range catalogAdmissions() {
		_, err = boundary.Admit(bound, admitted.operation, admitted.target)
		require.NoError(t, err, admitted.operation)
	}

	c1 := invocation.Target{Provider: "plugin", Connection: "c1"}
	scoped := catalogAdmissions()[2].target
	scoped.Scope = map[string]string{"resource-scope": "null", "authority": "other"}
	for _, refused := range []admission{
		startOfC1(),
		{"resource.Get", c1},
		{"resource.Enumerate", c1},
		{"resource.Mutate", c1},
		{"resource.Action", c1},
		{"resource.ListConnections", invocation.Target{Provider: "plugin"}},
		{"resource.GetConnection", c1},
		{"resource.Catalog", invocation.Target{Provider: "plugin", Connection: "c2"}},
		{"resource.Catalog", invocation.Target{Provider: "other", Connection: "c1"}},
		{"resource.Features", invocation.Target{Provider: "other"}},
		{"resource.ResolveTarget", c1},
		{"resource.ResolveTarget", invocation.Target{Provider: "plugin", Connection: "c2", ResourceType: "widgets"}},
		{"resource.GetActions", scoped},
	} {
		_, err = boundary.Admit(bound, refused.operation, refused.target)
		require.Error(t, err, "%s %v", refused.operation, refused.target)
	}

	require.NoError(t, a.EndRead(bound, nil))
	require.Len(t, a.calls, held, "the admission is released")
	recorded := events()
	require.Equal(t, []string{auditAdmitted, auditSucceeded}, outcomesOf(recorded))
	for _, event := range recorded {
		require.Equal(t, "plugin", event.PluginID)
		require.Equal(t, "c1", event.ConnectionID)
		require.Equal(t, describeToolName, event.Tool)
		require.Equal(t, "tools.describe", event.Operation)
	}

	started, _, err := a.BindDescribe(ctx, "plugin", "c1", true)
	require.NoError(t, err)
	_, err = boundary.Admit(started, startOfC1().operation, startOfC1().target)
	require.NoError(t, err, "a connection that the agent named is started")
	_, err = boundary.Admit(started, "resource.StartConnection", invocation.Target{Provider: "plugin", Connection: "c2"})
	require.Error(t, err)
	require.NoError(t, a.EndRead(started, nil))

	read, _, err := a.BindRead(ctx, ResourcesRead, "x", "plugin", nil)
	require.NoError(t, err)
	_, err = boundary.Admit(read, "resource.Catalog", c1)
	require.Error(t, err, "a read of a provider is admitted for nothing")
}

func TestADescriptionIsRefusedForWhatAnAgentMayNotBeToldOf(t *testing.T) {
	a, cfg, _, ctx := authorityFixture(t)
	cfg.ids = listedAs(map[string][]string{"plugin": {"c1", "c2"}, "other": {"c1"}})
	require.NoError(t, cfg.SetConnectionAccess(Scope{PluginID: "plugin", ConnectionID: "c2"}, actions.AccessBlocked))
	cfg.PluginEnabled["other"] = false
	a.UpdatePolicy(cfg)
	events := auditedBy(a)

	for _, refused := range [][2]string{{"plugin", "c2"}, {"other", "c1"}, {"plugin", ""}, {"", "c1"}} {
		_, _, err := a.BindDescribe(ctx, refused[0], refused[1], true)
		require.ErrorIs(t, err, errAuthority, "%v", refused)
		require.Equal(t, []string{auditRefused}, outcomesOf(events()), "%v", refused)
	}
	_, _, err := a.BindDescribe(context.Background(), "plugin", "c1", false)
	require.ErrorIs(t, err, errAuthority, "no session")
}

func TestADescriptionEndsWithWhatItWasAdmittedUnder(t *testing.T) {
	for name, end := range map[string]func(a *Authority, cfg Config, session *authoritySession){
		"policy": func(a *Authority, cfg Config, _ *authoritySession) {
			cfg.Global.Preset = actions.PresetNone
			a.UpdatePolicy(cfg)
		},
		"credential": func(a *Authority, cfg Config, _ *authoritySession) {
			cfg.Token = "another-secret"
			a.UpdatePolicy(cfg)
		},
		"relay off": func(a *Authority, cfg Config, _ *authoritySession) {
			cfg.Enabled = false
			a.UpdatePolicy(cfg)
		},
		"retired":     func(a *Authority, _ Config, _ *authoritySession) { a.Retire() },
		"session end": func(_ *Authority, _ Config, session *authoritySession) { session.cancel() },
	} {
		t.Run(name, func(t *testing.T) {
			a, cfg, _, ctx := authorityFixture(t)
			boundary := invocation.NewBoundary(a)
			session, ok := ctx.Value(authoritySessionKey{}).(*authoritySession)
			require.True(t, ok)
			// The request of a session ends with the session, as Authority.Session makes it.
			request, cancel := context.WithCancel(ctx)
			defer cancel()
			defer context.AfterFunc(session.ctx, cancel)()
			bound, _, err := a.BindDescribe(request, "plugin", "c1", true)
			require.NoError(t, err)

			end(a, cfg, session)

			<-bound.Done()
			for _, admitted := range append(catalogAdmissions(), startOfC1()) {
				_, err = boundary.Admit(bound, admitted.operation, admitted.target)
				require.Error(t, err, admitted.operation)
			}
			require.ErrorIs(t, a.EndRead(bound, nil), errResultRetired)
		})
	}
}

// Descriptions that run while the policy changes are each cancelled or served whole. Run with -race.
func TestDescriptionsBesidePolicyChanges(t *testing.T) {
	a, cfg, _, ctx := authorityFixture(t)
	a.SetAudit(func(AuditEvent) {})
	boundary := invocation.NewBoundary(a)
	held := len(a.calls)
	var group sync.WaitGroup
	for range 4 {
		group.Add(1)
		go func() {
			defer group.Done()
			for range 50 {
				bound, _, err := a.BindDescribe(ctx, "plugin", "c1", false)
				if err != nil {
					continue
				}
				_, _ = boundary.Admit(bound, "resource.Catalog", invocation.Target{Provider: "plugin", Connection: "c1"})
				_ = a.EndRead(bound, nil)
			}
		}()
	}
	for i := range 50 {
		next := cfg.clone()
		next.Port = cfg.Port
		next.GraphReads = i%2 == 0
		a.UpdatePolicy(next)
	}
	group.Wait()
	require.Len(t, a.calls, held)
}
