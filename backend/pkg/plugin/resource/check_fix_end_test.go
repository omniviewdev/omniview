package resource

import (
	"context"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/omniview/backend/pkg/checks/fix"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// repairingProvider is the provider of the check rig with one action that it can dry run, and counts what it writes.
type repairingProvider struct {
	*ingestProvider
	writes atomic.Int64
}

func (p *repairingProvider) Features(ctx context.Context) (resourcev2.FeatureSet, error) {
	features, err := resourcev2.DetectFeatures(ctx, p.ingestProvider)
	features.Traits = append(features.Traits, resourcev2.FeaturePreparedActions, resourcev2.FeatureStreamingActions, resourcev2.FeatureActionPreview)
	return features, err
}

func (p *repairingProvider) PreviewActionPrepared(context.Context, resourcev2.ActionRequest, resourcev2.ResourceType) (sdkaction.Preview, error) {
	return sdkaction.Preview{
		Changes:  []sdkaction.Change{{Path: "/spec/mode", Op: sdkaction.ChangeReplace, Before: `"broken"`, After: `"fine"`}},
		Revision: "r1",
	}, nil
}

func (p *repairingProvider) ActionPrepared(context.Context, resourcev2.ActionRequest, resourcev2.ResourceType) (resourcev2.Value, error) {
	p.writes.Add(1)
	return resourcev2.Value{Kind: "bool", Bool: true}, nil
}

func (p *repairingProvider) StreamActionPrepared(ctx context.Context, _ resourcev2.ActionRequest, _ resourcev2.ResourceType, events chan<- sdkaction.Event[resourcev2.Value, resourcev2.ResourceOperationError, resourcev2.ActivityPresentation]) error {
	p.writes.Add(1)
	result := resourcev2.Value{Kind: "bool", Bool: true}
	for _, event := range []sdkaction.Event[resourcev2.Value, resourcev2.ResourceOperationError, resourcev2.ActivityPresentation]{
		{Type: sdkaction.EventReady}, {Type: sdkaction.EventComplete, Data: &result},
	} {
		select {
		case events <- event:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}

// A window offers, previews and applies a fix through the coordinator, the checks, the hub and its consent as the host
// composes them, and the fix is verified when the check clears.
func TestAWindowAppliesAFixThroughTheRealHub(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		schemaOf(rig.provider, checkBodySchema)
		provider := &repairingProvider{ingestProvider: rig.provider}
		rig.provider.GetActionsFunc = advertiseTestActions(sdkaction.Descriptor{
			ID: "repair", Label: "Repair", Scope: sdkaction.ScopeInstance, Effect: sdkaction.EffectWrite,
			Preview: sdkaction.PreviewDryRun,
		})
		registerMockPlugin(rig.ctrl, "p1", provider)
		rig.ctrl.SetChangeListConsent(true)
		newTestActionRecorder(t, rig.ctrl)
		var asked []access.Confirmation
		rig.ctrl.SetBroker(actions.NewBroker(deleteConsentApprover(func(_ context.Context, confirmation access.Confirmation) (bool, error) {
			asked = append(asked, confirmation)
			return true, nil
		})))
		fixes := fix.New(rig.host, rig.host.Actions(), fix.Options{Clock: checks.SystemClock()})
		t.Cleanup(fixes.Close)
		rig.host.SetFixes(fixes)
		broken := bodyCheck("broken", `self.body.spec.mode == "broken"`, nil)
		broken.Fixes = []check.Fix{{ID: "repair", Action: &check.ActionRef{Plugin: "p1", ID: "repair"}}}
		loadChecks(t, rig, broken)
		rig.start(t, "p1", checkRigConnection)
		open := rig.listBody(t, checkBody("broken"))
		found := rig.found("broken")
		require.NotNil(t, found)
		of := fix.Finding{Plugin: "p1", Connection: checkRigConnection, ID: found.ID}
		window := invocation.NewScope(invocation.KindWindow).Context(t.Context())

		offers, err := fixes.Offers(window, of)
		require.NoError(t, err)
		require.Len(t, offers.Offers, 1)
		require.Empty(t, offers.Offers[0].Reason, "%s", offers.Unproven)
		previewed, err := fixes.PreviewFix(window, of, "repair")
		require.NoError(t, err)
		require.Len(t, previewed.Preview.Changes, 1)
		require.Zero(t, provider.writes.Load())

		applied, err := fixes.ApplyFix(window, of, "repair", offers.Offers[0].Hash)
		require.NoError(t, err)
		synctest.Wait()
		require.NotEmpty(t, applied.Record)
		require.Len(t, asked, 1, "a person is asked once")
		assert.EqualValues(t, 1, provider.writes.Load())

		ingestChanged(open, ingestObservation(open, "one", "uid-1", checkBody("fine"), nil))
		rig.judge()
		synctest.Wait()

		runs, err := fixes.Runs(window, of)
		require.NoError(t, err)
		require.Len(t, runs, 1)
		assert.Equal(t, fix.StateCleared, runs[0].State)
	})
}
