package fix

import (
	"context"
	"sync"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// Judger judges one finding now.
type Judger interface {
	Judge(ctx context.Context, plugin, connection, findingID string) (checks.Judgement, error)
}

// Actions is what a fix asks of the actions hub.
type Actions interface {
	ListTypeActions(ctx context.Context, plugin string, route resourcev2.AccessRoute, typ string) ([]sdkaction.Descriptor, error)
	Preview(ctx context.Context, plugin string, request resourcev2.ActionRequest) (sdkaction.Preview, actions.ActionObservation, error)
	RunFix(ctx context.Context, plugin string, request resourcev2.ActionRequest, run actions.FixRun, observer func(actions.ActionSnapshot)) (string, error)
}

// Finding names one finding of a connection of a plugin.
type Finding struct {
	Plugin     string
	Connection string
	ID         string
}

// Kind says what a fix is.
type Kind string

const (
	// KindAction is a fix that runs an action.
	KindAction Kind = "action"
	// KindManual is a fix that a person carries out.
	KindManual Kind = "manual"
)

// Reason says why an action fix is not offered.
type Reason string

const (
	// ReasonNotFiring says the check does not fire on the subject any more.
	ReasonNotFiring Reason = "not-firing"
	// ReasonUnproven says nothing can be said of the finding now.
	ReasonUnproven Reason = "unproven"
	// ReasonActionMissing says the type has no action with the id of the fix.
	ReasonActionMissing Reason = "action-missing"
	// ReasonUnsupported says the fix is of a kind that does not run.
	ReasonUnsupported Reason = "unsupported"
	// ReasonNoPreview says what the fix would do cannot be previewed for the object.
	ReasonNoPreview Reason = "no-preview"
	// ReasonParams says the params of the fix cannot be made, or do not fit the action.
	ReasonParams Reason = "params"
	// ReasonWithheld says the params would be made of what the host keeps from being shown.
	ReasonWithheld Reason = "withheld"
	// ReasonRunning says a run of the finding is under way.
	ReasonRunning Reason = "running"
	// ReasonUnpinned says the plugin does not hold a write to the previewed object.
	ReasonUnpinned Reason = "unpinned"
)

// Rollback says whether a fix can be undone.
type Rollback string

const (
	// RollbackBound says the params that undo the fix are bound beside those of the fix.
	RollbackBound Rollback = "bound"
	// RollbackNone says the check says the fix cannot be undone.
	RollbackNone Rollback = "none"
)

// Offer is one fix of a finding, as it is now. Hash is set for an action fix that can be applied, and Reason for one
// that cannot.
type Offer struct {
	ID             string
	Title          string
	Kind           Kind
	Effect         sdkaction.Effect
	Verify         time.Duration
	Rollback       Rollback
	RollbackReason string
	Hash           string
	Reason         Reason
}

// Answer is what a finding offers. There are no offers for a finding whose check was not asked: State and Unproven say
// why.
type Answer struct {
	State    checks.JudgeState
	Unproven checks.JudgeReason
	Offers   []Offer
}

// Previewed is one offer with the dry run of its action, which is empty unless the offer can be applied.
type Previewed struct {
	Offer   Offer
	Preview sdkaction.Preview
}

// Applied is what came of an apply: the activity record of the run, or what the finding offers now when the apply was
// refused because of it.
type Applied struct {
	Record string
	Fresh  *Answer
}

// Coordinator offers the fixes of findings and applies them.
type Coordinator struct {
	judge   Judger
	actions Actions
	ledger  ledger
}

// New returns a coordinator that judges with judge and runs through hub.
func New(judge Judger, hub Actions) *Coordinator {
	return &Coordinator{judge: judge, actions: hub, ledger: ledger{mu: sync.Mutex{}, runs: nil}}
}

// approvedListing is the listing that holds only the action a run was approved with.
func approvedListing(approved *call) []sdkaction.Descriptor {
	return []sdkaction.Descriptor{approved.descriptor}
}

const maxIDBytes, maxNameBytes = 128, 256

// admit is the one place that says who may ask for fixes: a window of the host, and nobody else. It also bounds what
// names the finding.
func admit(ctx context.Context, f Finding, fixID string) error {
	principal, ok := invocation.PrincipalOf(ctx)
	if !ok || principal.Kind() != invocation.KindWindow {
		return apperror.Forbidden("Access denied", "Only a window may ask for fixes.")
	}
	if f.Plugin == "" || f.Connection == "" || f.ID == "" || len(f.Plugin) > maxNameBytes || len(f.Connection) > maxNameBytes ||
		len(f.ID) > maxIDBytes || len(fixID) > maxIDBytes {
		return resourcev2.NewError("INVALID_REQUEST", "Invalid finding or fix.")
	}
	return nil
}
