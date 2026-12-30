package actions

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// arm makes the batch's one descriptor declare the provider arm, for the catalog and for every member's pin.
func (f bulkTestFixture) arm(answer func(context.Context, resourcev2.ActionAccessRequest) ([]resourcev2.ActionAccess, error)) {
	d := &f.catalog.list[0]
	d.Availability = &sdkaction.Availability{Reason: "Declared reason.", Provider: &sdkaction.ProviderAccess{Operations: []string{"widgets:Restart"}}}
	for i := range f.input.Requests {
		f.input.Requests[i].ExpectedDescriptor = new(d.Clone())
	}
	f.provider.access = answer
}

func denyTargets(denied map[string]bool, asked *atomic.Int32) func(context.Context, resourcev2.ActionAccessRequest) ([]resourcev2.ActionAccess, error) {
	return func(_ context.Context, request resourcev2.ActionAccessRequest) ([]resourcev2.ActionAccess, error) {
		asked.Add(1)
		state, reason := resourcev2.AccessAllowed, ""
		if denied[request.Reference.Address.ID] {
			state, reason = resourcev2.AccessDenied, "The plugin's own sentence."
		}
		return []resourcev2.ActionAccess{{Action: request.Actions[0], State: state, Reason: reason}}, nil
	}
}

// A batch asks the provider for each armed child before its question. One denial refuses the whole batch: nobody is asked,
// nothing is recorded, nothing is dispatched. The error counts the targets denied and carries no plugin text as prose.
func TestBulkRefusesTheWholeBatchBeforeTheQuestionWhenAChildIsDenied(t *testing.T) {
	for _, stream := range []bool{false, true} {
		name := "unary"
		if stream {
			name = "stream"
		}
		t.Run(name, func(t *testing.T) {
			f := newBulkTestFixture(t, 5, stream, nil)
			var asked, questions, dispatched atomic.Int32
			f.arm(denyTargets(map[string]bool{"deployment-1": true, "deployment-3": true}, &asked))
			f.hub.SetBroker(NewBroker(pipelineConsentApprover(func(context.Context, access.Confirmation) (bool, error) {
				questions.Add(1)
				return true, nil
			})))
			f.provider.unary = func(context.Context, resourcev2.ActionRequest) (resourcev2.Value, error) {
				dispatched.Add(1)
				return resourcev2.Value{Kind: "null"}, nil
			}
			f.provider.stream = func(context.Context, resourcev2.ActionRequest, chan<- actionStreamEvent) error {
				dispatched.Add(1)
				return nil
			}
			_, err := f.hub.RunBulk(f.ctx, pipelineGuardPlugin, f.input)
			var app *apperror.AppError
			require.ErrorAs(t, err, &app)
			require.Equal(t, "FORBIDDEN", app.Code)
			require.Equal(t, &apperror.ProviderAccessDenial{Denied: 2, Targets: 5}, app.ProviderAccess)
			require.NotContains(t, err.Error(), "own sentence", "the plugin's text is not in a batch refusal")
			require.EqualValues(t, 5, asked.Load(), "one question for each armed child")
			require.Zero(t, questions.Load(), "nobody is asked to confirm what the provider denies")
			require.Zero(t, dispatched.Load())
			require.Empty(t, f.activity.Snapshot().Records)
		})
	}
}

// unknown, a failed call and no denial run on, as for a single run: the provider's own check at write time decides.
func TestBulkRunsOnWhenTheProviderIsUnknownOrFails(t *testing.T) {
	for name, answer := range map[string]func(context.Context, resourcev2.ActionAccessRequest) ([]resourcev2.ActionAccess, error){
		"unknown": func(_ context.Context, request resourcev2.ActionAccessRequest) ([]resourcev2.ActionAccess, error) {
			return []resourcev2.ActionAccess{{Action: request.Actions[0], State: resourcev2.AccessUnknown}}, nil
		},
		"failed": func(context.Context, resourcev2.ActionAccessRequest) ([]resourcev2.ActionAccess, error) {
			return nil, resourcev2.NewError("PROVIDER_ERROR", "down")
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newBulkTestFixture(t, 3, false, nil)
			f.arm(answer)
			f.approve()
			f.provider.unary = func(context.Context, resourcev2.ActionRequest) (resourcev2.Value, error) {
				return resourcev2.Value{Kind: "null"}, nil
			}
			parent, err := f.hub.RunBulk(f.ctx, pipelineGuardPlugin, f.input)
			require.NoError(t, err)
			require.Equal(t, string(sdkaction.OutcomeSucceeded), f.terminal(t, parent).Task.State)
		})
	}
}

// acquireIgnoringDeadlines is a host whose acquisition under a deadline never returns until released, as a catalog read that does not
// honour its context.
type acquireIgnoringDeadlines struct {
	Host
	release chan struct{}
}

func (h acquireIgnoringDeadlines) Acquire(ctx context.Context, plugin string, route resourcev2.AccessRoute) (Source, func(), error) {
	// The pass's bound is the only short one: the other acquisitions of a batch wait at most the startup timeout.
	if deadline, bounded := ctx.Deadline(); bounded && time.Until(deadline) < actionStartupTimeout/2 {
		<-h.release
	}
	return h.Host.Acquire(ctx, plugin, route)
}

// The batch's one bound covers the catalog's acquisition too: a read that ignores its context cannot hold the batch past it, and the
// children are unknown.
func TestBulkAccessBoundCoversAcquisition(t *testing.T) {
	f := newBulkTestFixture(t, 2, false, nil)
	f.hub.bulkAccessDeadline = 20 * time.Millisecond
	release := make(chan struct{})
	f.hub.host = acquireIgnoringDeadlines{Host: f.hub.host, release: release}
	var asked atomic.Int32
	f.arm(denyTargets(map[string]bool{"deployment-0": true}, &asked))
	f.approve()
	f.provider.unary = func(context.Context, resourcev2.ActionRequest) (resourcev2.Value, error) {
		return resourcev2.Value{Kind: "null"}, nil
	}
	parent, err := f.hub.RunBulk(f.ctx, pipelineGuardPlugin, f.input)
	close(release)
	require.NoError(t, err, "a pass that cannot begin in time is unknown for every child")
	f.terminal(t, parent)
	require.Zero(t, asked.Load())
}

// A profile that changes while the first child is answered ends the pass: the later children are not put to the provider, and the
// denial of the first, which was about a source that no longer holds, refuses nothing in its own right.
func TestBulkAccessPassStopsWhenTheSourceChanges(t *testing.T) {
	f := newBulkTestFixture(t, 5, false, nil)
	var asked atomic.Int32
	f.arm(func(_ context.Context, request resourcev2.ActionAccessRequest) ([]resourcev2.ActionAccess, error) {
		if asked.Add(1) == 1 {
			f.catalog.catalog.Stamp.Changes++
		}
		return []resourcev2.ActionAccess{{Action: request.Actions[0], State: resourcev2.AccessDenied, Reason: "Old profile."}}, nil
	})
	f.approve()
	_, err := f.hub.RunBulk(f.ctx, pipelineGuardPlugin, f.input)
	var app *apperror.AppError
	if errors.As(err, &app) {
		require.Nil(t, app.ProviderAccess, "no plugin denial is attributed")
	}
	require.EqualValues(t, 1, asked.Load(), "the children after the change are unknown, and not asked")
}

// A batch of an action that does not declare the arm makes no access call.
func TestBulkWithoutTheArmMakesNoAccessCall(t *testing.T) {
	f := newBulkTestFixture(t, 3, false, nil)
	var asked atomic.Int32
	f.provider.access = denyTargets(nil, &asked)
	f.approve()
	f.provider.unary = func(context.Context, resourcev2.ActionRequest) (resourcev2.Value, error) {
		return resourcev2.Value{Kind: "null"}, nil
	}
	parent, err := f.hub.RunBulk(f.ctx, pipelineGuardPlugin, f.input)
	require.NoError(t, err)
	f.terminal(t, parent)
	require.Zero(t, asked.Load())
}

// The pass over the children has one deadline for the whole batch, and ends when the window's call does.
func TestBulkAccessPassHasOneDeadlineAndEndsWithTheCaller(t *testing.T) {
	t.Run("deadline", func(t *testing.T) {
		f := newBulkTestFixture(t, 20, false, nil)
		f.hub.bulkAccessDeadline = 20 * time.Millisecond
		var asked atomic.Int32
		gate := make(chan struct{})
		f.arm(func(context.Context, resourcev2.ActionAccessRequest) ([]resourcev2.ActionAccess, error) {
			asked.Add(1)
			<-gate
			return nil, nil
		})
		t.Cleanup(func() {
			close(gate)
			f.hub.providerCalls.Wait()
		})
		f.approve()
		f.provider.unary = func(context.Context, resourcev2.ActionRequest) (resourcev2.Value, error) {
			return resourcev2.Value{Kind: "null"}, nil
		}
		parent, err := f.hub.RunBulk(f.ctx, pipelineGuardPlugin, f.input)
		require.NoError(t, err, "an unanswered pass is unknown for the rest, and the batch runs on")
		f.terminal(t, parent)
		require.Less(t, int(asked.Load()), 20, "the children after the deadline are not put to the provider one by one")
	})
	t.Run("caller ends", func(t *testing.T) {
		f := newBulkTestFixture(t, 3, false, nil)
		entered, gate := make(chan struct{}, 8), make(chan struct{})
		f.arm(func(context.Context, resourcev2.ActionAccessRequest) ([]resourcev2.ActionAccess, error) {
			entered <- struct{}{}
			<-gate
			return nil, nil
		})
		var questions atomic.Int32
		f.hub.SetBroker(NewBroker(pipelineConsentApprover(func(context.Context, access.Confirmation) (bool, error) {
			questions.Add(1)
			return true, nil
		})))
		ctx, cancel := context.WithCancel(f.ctx)
		done := make(chan error, 1)
		go func() {
			_, err := f.hub.RunBulk(ctx, pipelineGuardPlugin, f.input)
			done <- err
		}()
		<-entered
		cancel()
		require.Error(t, <-done)
		close(gate)
		f.hub.providerCalls.Wait()
		require.Zero(t, questions.Load())
	})
}
