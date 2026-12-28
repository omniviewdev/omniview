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
	"github.com/omniviewdev/plugin-sdk/pkg/ident"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// Judger judges one finding now.
type Judger interface {
	Judge(ctx context.Context, plugin, connection, findingID string) (checks.Judgement, error)
	// Project says what the checks would say of the finding's object after the changes. It records nothing.
	Project(ctx context.Context, plugin, connection, findingID string, changes []sdkaction.Change) (checks.Projection, error)
}

// Actions is what a fix asks of the actions hub.
type Actions interface {
	ListTypeActions(ctx context.Context, plugin string, route resourcev2.AccessRoute, typ string) ([]sdkaction.Descriptor, error)
	Preview(ctx context.Context, plugin string, request resourcev2.ActionRequest) (sdkaction.Preview, actions.ActionObservation, error)
	RunFix(ctx context.Context, plugin string, request resourcev2.ActionRequest, run actions.FixRun, observer func(actions.ActionSnapshot)) (string, error)
	RunFixes(ctx context.Context, plugin string, build actions.FixPass, beside actions.FixesBeside) (actions.FixesOutcome, error)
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
	// ReasonNotLent says the fix is of a check of another plugin, and the type is not lent to it for changes.
	ReasonNotLent Reason = "not-lent"
	// ReasonNotOpened says the connection's plugin does not name the action for other plugins' fixes.
	ReasonNotOpened Reason = "not-opened"
	// ReasonNoPreview says what the fix would do cannot be previewed for the object.
	ReasonNoPreview Reason = "no-preview"
	// ReasonParams says the params of the fix cannot be made, or do not fit the action.
	ReasonParams Reason = "params"
	// ReasonWithheld says the params would be made of what the host keeps from being shown.
	ReasonWithheld Reason = "withheld"
	// ReasonRunning says a run of the finding is under way.
	ReasonRunning Reason = "running"
	// ReasonUnavailable says the actions of the type could not be read now.
	ReasonUnavailable Reason = "unavailable"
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
	// RollbackUnavailable says the check names an action that would undo the fix, and it cannot run. The reason is the
	// host's own words.
	RollbackUnavailable Rollback = "unavailable"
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
	// Bulk says that the action runs on several objects, so that the check may be fixed for all of its findings at once.
	Bulk bool
	// Detail says in words why a withheld fix is withheld.
	Detail string
}

// Answer is what a finding offers. There are no offers for a finding whose check was not asked: State and Unproven say
// why.
type Answer struct {
	State    checks.JudgeState
	Unproven checks.JudgeReason
	Offers   []Offer
}

// Previewed is one offer with the dry run of its action, which is empty unless the offer can be applied, and what the
// checks would say after what the dry run lists.
type Previewed struct {
	Offer      Offer
	Preview    sdkaction.Preview
	Projection checks.Projection
}

// Applied is what came of an apply: the activity record of the run, or what the finding offers now when the apply was
// refused because of it.
type Applied struct {
	Record string
	Fresh  *Answer
}

// Coordinator offers the fixes of findings, applies them and verifies what became of them. It calls nothing while it
// holds its lock.
type Coordinator struct {
	judge     Judger
	actions   Actions
	clock     checks.Clock
	published func()
	names     func(plugin string) string

	woken  chan struct{}
	done   chan struct{}
	cancel context.CancelFunc

	mu     sync.Mutex
	ledger ledger
	// changed says a run changed since the worker last told of it, and closed that nothing runs any more.
	changed, closed bool
}

// Options are what a coordinator needs beside what it judges with and runs through.
type Options struct {
	Clock checks.Clock
	// Published is told that the state of a run changed. It may be nil.
	Published func()
	// PluginName is what a person calls a plugin: its id where it is nil or answers nothing.
	PluginName func(plugin string) string
}

// New returns a coordinator that judges with judge and runs through hub. Close stops it.
func New(judge Judger, hub Actions, options Options) *Coordinator {
	ctx, cancel := context.WithCancel(context.Background())
	c := &Coordinator{
		judge: judge, actions: hub, clock: options.Clock, published: options.Published, names: options.PluginName,
		woken: make(chan struct{}, 1), done: make(chan struct{}), cancel: cancel, mu: sync.Mutex{}, ledger: nil, changed: false, closed: false,
	}
	go c.work(ctx)
	return c
}

const maxIDBytes, maxNameBytes, maxSuggesterBytes = 128, 256, 128

// admit is the one place that says who may ask for fixes: a window of the host, and nobody else. It also bounds what
// names the finding.
func admit(ctx context.Context, f Finding, fixID string) error {
	principal, ok := invocation.PrincipalOf(ctx)
	if !ok || principal.Kind() != invocation.KindWindow {
		return apperror.Forbidden("Access denied", "Only a window may ask for fixes.")
	}
	if f.Plugin == "" || f.Connection == "" || f.ID == "" || len(f.Plugin) > maxNameBytes ||
		len(f.Connection) > ident.MaxConnectionIDBytes || len(f.ID) > maxIDBytes || len(fixID) > maxIDBytes {
		return resourcev2.NewError("INVALID_REQUEST", "Invalid finding or fix.")
	}
	return nil
}
