package resource

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/actions"
	hostactivity "github.com/omniviewdev/omniview/backend/pkg/activity"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/internal/appstate"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// repairingProvider is the provider of the check rig with one action that it can dry run, and counts what it writes.
type repairingProvider struct {
	*ingestProvider
	changes  []sdkaction.Change
	blockers []string
	writes   atomic.Int64
	fails    []error
	// revision is that of the object, which a dry run is made of and a read of it says.
	revision string
}

func (p *repairingProvider) Features(ctx context.Context) (resourcev2.FeatureSet, error) {
	features, err := resourcev2.DetectFeatures(ctx, p.ingestProvider)
	features.Traits = append(features.Traits, resourcev2.FeaturePreparedActions, resourcev2.FeatureStreamingActions, resourcev2.FeatureActionPreview,
		resourcev2.FeatureSchemaResolver)
	return features, err
}

func (p *repairingProvider) PreviewActionPrepared(context.Context, resourcev2.ActionRequest, resourcev2.ResourceType) (sdkaction.Preview, error) {
	return sdkaction.Preview{Changes: p.changes, Blockers: p.blockers, Revision: p.revision}, nil
}

func (p *repairingProvider) ActionPrepared(context.Context, resourcev2.ActionRequest, resourcev2.ResourceType) (resourcev2.Value, error) {
	p.writes.Add(1)
	if len(p.fails) != 0 {
		err := p.fails[0]
		p.fails = p.fails[1:]
		return resourcev2.Value{}, err
	}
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

// RepairRig is a finding with a fix over the checks, the hub and its consent, for a test of the window service, which
// this package cannot import. The test composes the fixes over Host before Find.
type RepairRig struct {
	Host    *CheckHost
	Windows invocation.AuthenticatedWindows
	Window  context.Context
	History *hostactivity.Service
	// StateDir is where the activity file of the rig is written.
	StateDir string
	Asked    []access.Confirmation
	// OnAsk runs while a question is open, and Refused is that the person says no.
	OnAsk   func()
	Refused bool
	// Silent is that nobody answers the question.
	Silent bool

	rig      *checkRig
	provider *repairingProvider
	open     scriptedSourceOpen
	// object is what a read of the object answers.
	object map[string]resourcev2.Value
}

// NewRepairRig builds the rig whose action answers its dry run with the changes.
func NewRepairRig(t *testing.T, changes ...sdkaction.Change) *RepairRig {
	t.Helper()
	rig := newCheckRig(t)
	schemaOf(rig.provider, checkBodySchema)
	r := &RepairRig{Host: rig.host, rig: rig, provider: &repairingProvider{ingestProvider: rig.provider, changes: changes, revision: "r1"}}
	rig.provider.GetActionsFunc = advertiseTestActions(sdkaction.Descriptor{
		ID: "repair", Label: "Repair", Scope: sdkaction.ScopeInstance, Effect: sdkaction.EffectWrite, Preview: sdkaction.PreviewDryRun,
		ParamsSchema: &sdkaction.Schema{Properties: map[string]sdkaction.SchemaProperty{"mode": {Type: sdkaction.SchemaString}}},
	})
	r.object = checkBody("broken")
	rig.provider.GetFunc = func(_ context.Context, request resourcev2.GetRequest) (resourcev2.Record, error) {
		record := canonicalTestRecord(request.Reference.Address.Provider, request.Reference.Address.Authority, request.Reference.Address.Type, request.Reference.Address.ID)
		record.Reference, record.SourceRevision = request.Reference, new(r.provider.revision)
		record.Body = resourcev2.Value{Kind: "map", Map: r.object}
		return record, nil
	}
	registerMockPlugin(rig.ctrl, "p1", r.provider)
	rig.ctrl.SetChangeListConsent(true)
	state := appstate.NewTestService(t)
	r.StateDir = state.Root()
	r.History = installTestActionRecorder(t, rig.ctrl, state.RootDir(), nil)
	rig.ctrl.SetBroker(actions.NewBroker(deleteConsentApprover(func(ctx context.Context, confirmation access.Confirmation) (bool, error) {
		r.Asked = append(r.Asked, confirmation)
		if r.OnAsk != nil {
			r.OnAsk()
		}
		if r.Silent {
			<-ctx.Done()
			return false, ctx.Err()
		}
		return !r.Refused, nil
	})))
	windows, openWindow := newActionTestWindows(t.Context(), t, rig.ctrl.RetireSourceOwner)
	r.Windows, r.Window = windows, openWindow(1)
	return r
}

// Find connects and lists a broken object, and names the finding as a request of the window service does.
func (r *RepairRig) Find(t *testing.T) string {
	t.Helper()
	broken := bodyCheck("broken", `self.body.spec.mode == "broken"`, nil)
	broken.Fixes = []check.Fix{{
		ID: "repair", Action: &check.ActionRef{Plugin: "p1", ID: "repair"},
		Rollback: &check.Rollback{Action: &check.ActionRef{Plugin: "p1", ID: "repair"}, Params: map[string]string{"mode": `"broken"`}},
	}}
	loadChecks(t, r.rig, broken)
	r.rig.start(t, "p1", checkRigConnection)
	r.open = r.rig.listBody(t, checkBody("broken"))
	found := r.rig.found("broken")
	require.NotNil(t, found)
	return `"plugin":"p1","connection":"` + checkRigConnection + `","id":"` + found.ID + `"`
}

// Block has the dry run find the blocker.
func (r *RepairRig) Block(blocker string) { r.provider.blockers = []string{blocker} }

// Fail has the next writes answer with these errors, in turn.
func (r *RepairRig) Fail(errs ...error) { r.provider.fails = errs }

// Moves gives the object a new revision.
func (r *RepairRig) Moves(revision string) { r.provider.revision = revision }

// ReadsAs has a read of the object say another revision than the one that a dry run is made of.
func (r *RepairRig) ReadsAs(revision string) {
	r.rig.provider.GetFunc = func(_ context.Context, request resourcev2.GetRequest) (resourcev2.Record, error) {
		record := canonicalTestRecord(request.Reference.Address.Provider, request.Reference.Address.Authority, request.Reference.Address.Type, request.Reference.Address.ID)
		record.Reference, record.SourceRevision = request.Reference, &revision
		record.Body = resourcev2.Value{Kind: "map", Map: r.object}
		return record, nil
	}
}

// Holds is what a read of the object answers from now on.
func (r *RepairRig) Holds(body map[string]resourcev2.Value) { r.object = body }

// PageCovers is the JSON pointers that a page of the object covers, as the host answers one.
func (r *RepairRig) PageCovers(t *testing.T) []string {
	t.Helper()
	told, err := r.rig.ctrl.ConcealedValues(testInvocationContext(), "p1", resourcev2.AccessRoute{Connection: checkRigConnection}, "pods",
		resourcev2.Value{Kind: "map", Map: r.object})
	require.NoError(t, err)
	covered := make([]string, len(told.Covered))
	for i, steps := range told.Covered {
		covered[i] = "/" + strings.Join(steps, "/")
	}
	return covered
}

// Writes is how many times the action ran.
func (r *RepairRig) Writes() int64 { return r.provider.writes.Load() }

// Repair changes the object so that the check clears.
func (r *RepairRig) Repair() {
	ingestChanged(r.open, ingestObservation(r.open, "one", "uid-1", checkBody("fine"), nil))
	r.rig.judge()
	synctest.Wait()
}

// TurnChecksOff turns the checks off.
func (r *RepairRig) TurnChecksOff() {
	r.rig.background.Store(false)
	r.Host.SettingsChanged()
}
