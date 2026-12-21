package resource

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
	"github.com/omniviewdev/plugin-sdk/pkg/severity"
)

func TestGraphCheckPolicyFollowsOnlyChangedRecordingSwitches(t *testing.T) {
	settings := new(hostSettings)
	settings.set(true, "first/shared", "second/shared")
	ingest := new(GraphIngest)
	ingest.settings = settings
	policy := newGraphCheckPolicy(ingest)
	first := ingestConnectionKey{pluginID: "first", connection: "shared"}
	second := ingestConnectionKey{pluginID: "second", connection: "shared"}
	a, b := graphCheckConnection(first, "provider"), graphCheckConnection(second, "provider")
	policy.track(a, first)
	policy.track(b, second)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var changed []string
	stop, err := policy.Watch(ctx, func(id string) { changed = append(changed, id) })
	require.NoError(t, err)
	t.Cleanup(stop)
	enabled := func(c checks.Connection, id string, maturity check.Maturity) bool {
		t.Helper()
		set, checkErr := policy.Check(t.Context(), c.ID, checks.CheckInfo{ID: id, Maturity: maturity})
		require.NoError(t, checkErr)
		return set.Enabled
	}
	snapshots, asked := settings.reads()
	assert.True(t, enabled(a, "first/problem", check.MaturityStable))
	assert.False(t, enabled(a, "first/problem", check.MaturityIncubating))
	assert.False(t, enabled(a, "first/problem", check.MaturitySandbox))
	assert.False(t, enabled(a, "second/problem", check.MaturityStable), "a provider match is not pack ownership")
	assert.False(t, enabled(b, "first/problem", check.MaturityStable))
	assert.True(t, enabled(b, "second/problem", check.MaturityStable))
	wrongProvider := checks.Connection{ID: a.ID, Provider: "another"}
	assert.False(t, policy.enabled(wrongProvider))
	_, known := policy.key(wrongProvider)
	assert.False(t, known)
	afterSnapshots, afterAsked := settings.reads()
	assert.Equal(t, snapshots, afterSnapshots)
	assert.Equal(t, asked, afterAsked, "reading badges or selecting packs must not re-read settings")

	settings.set(true, "second/shared")
	policy.settingsChanged()
	policy.settingsChanged()
	assert.Equal(t, []string{a.ID}, changed, "unchanged switches do not reconcile checks")
	assert.False(t, policy.enabled(a), "revocation precedes asynchronous engine work")
	assert.True(t, policy.enabled(b))
	settings.set(false, "second/shared")
	policy.settingsChanged()
	assert.Equal(t, []string{a.ID, b.ID}, changed)
	assert.False(t, enabled(b, "second/problem", check.MaturityStable))
	policy.forget(a)
	cancel()
	settings.set(true, "first/shared", "second/shared")
	policy.settingsChanged()
	assert.Equal(t, []string{a.ID, b.ID}, changed, "a cancelled engine is no longer notified")
	assert.False(t, enabled(a, "first/problem", check.MaturityStable), "a switch cannot resurrect a forgotten route")
	assert.True(t, policy.enabled(b))
}

func TestGraphCheckPolicyWithdrawsDemandAndWithholdsEvidence(t *testing.T) {
	settings := new(hostSettings)
	settings.set(true, "first/shared", "second/shared")
	ingest := new(GraphIngest)
	ingest.settings = settings
	policy := newGraphCheckPolicy(ingest)
	feed := newGraphCheckFeed()
	engine := checks.New(t.Context(), checks.Ports{
		Inputs: feed, Settings: policy, Clock: checks.SystemClock(), Sink: policy, Redactor: policy,
	}, checks.Options{})
	t.Cleanup(func() { assert.NoError(t, engine.Close()) })
	pack := check.Pack{Schema: check.PackSchema, Checks: []check.Check{{
		ID: "first/state", Version: "1.0.0", Title: "Item needs attention", Category: check.CategoryReliability,
		Severity: severity.Warning, Maturity: check.MaturityStable, Target: check.Target{Provider: "provider", Type: feedTestType},
		When: `self.facts.state == "failed"`, Evidence: map[string]string{"state": "self.facts.state"}, Message: "Reported {evidence.state}",
	}}}
	require.Empty(t, engine.LoadPacks("first", []check.Pack{pack}))
	observe := func(plugin string) checks.Connection {
		t.Helper()
		key := ingestConnectionKey{pluginID: plugin, connection: "shared"}
		c := graphCheckConnection(key, "provider")
		policy.track(c, key)
		require.NoError(t, engine.Observe(c))
		return c
	}
	a, b := observe("first"), observe("second")
	require.True(t, feed.wants(a, feedTestType))
	assert.False(t, feed.wants(b, feedTestType), "no observation of another plugin's subjects")
	rows := []checks.Subject{feedTestSubject(a, "member", 1)}
	feed.snapshot(a, feedTestType, rows)
	engine.Flush()
	found := engine.Findings(checks.Query{Connection: a.ID})
	require.Equal(t, 1, found.Len())
	finding := found.At(0)
	assert.Equal(t, checks.StateOpen, finding.State)
	assert.Equal(t, severity.Warning, finding.Severity)
	require.Len(t, finding.Evidence, 1)
	assert.Empty(t, finding.Evidence[0].Value)
	assert.Equal(t, check.ReasonForbidden, finding.Evidence[0].Reason)
	assert.NotContains(t, finding.Message, "failed")

	settings.set(true, "second/shared")
	policy.settingsChanged()
	engine.Flush()
	assert.False(t, feed.wants(a, feedTestType))
	assert.Zero(t, engine.Findings(checks.Query{Connection: a.ID}).Len(), "withdraw rather than suppress")
	settings.set(true, "first/shared")
	policy.settingsChanged()
	engine.Flush()
	assert.True(t, feed.wants(a, feedTestType))
	assert.Zero(t, engine.Findings(checks.Query{Connection: a.ID}).Len(), "re-enabling needs a fresh listing")
	feed.snapshot(a, feedTestType, rows)
	assert.Equal(t, 1, engine.Findings(checks.Query{Connection: a.ID}).Len())
}
