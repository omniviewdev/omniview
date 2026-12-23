package resource

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/resourcecatalog"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// An update through the public Mutate is held to the rule of the host's apply: it never removes, replaces or moves a stored
// write-only value.

const wantUnchecked = "The stored object could not be read whole with its revision, so this write cannot be checked."

// update is the public update of the fixture's object with the body that input holds.
func (f *applyFixture) update(input actions.ApplyRequest, revision *string) resourcev2.MutationRequest {
	return resourcev2.MutationRequest{
		Route: input.Route, Reference: input.Reference, Operation: "update",
		Input: input.Input.Map["object"], ExpectedRevision: revision,
	}
}

func TestAnUpdateThatWouldWriteOverAWriteOnlyValueIsRefused(t *testing.T) {
	// An agent's call is admitted by the relay's authority alone, so its update is tested there.
	for _, kind := range []invocation.Kind{invocation.KindWindow, invocation.KindHost} {
		t.Run(string(kind), func(t *testing.T) {
			f, _, input := writeOnlyApply(t, applyModes{}, nil)

			_, err := f.ctrl.Mutate(invocation.NewScope(kind).Context(t.Context()), "p1", f.update(input, new("r1")))

			require.ErrorContains(t, err, actions.ApplyWriteOnlyRefusal)
			assert.Equal(t, "INVALID_REQUEST", resourcev2.ErrorCode(err))
			assert.Empty(t, f.mutations)
			assert.Equal(t, 1, f.gets)
			requireNoSecret(t, f, err.Error())
		})
	}
}

func TestAnUpdateFromAWindowThroughTheServiceIsGuarded(t *testing.T) {
	f, _, input := writeOnlyApply(t, applyModes{}, nil)
	windows, open := newActionTestWindows(t.Context(), t, f.ctrl.RetireSourceOwner)
	wrapper := &ServiceWrapper{Ctrl: f.ctrl, Realm: windows.WindowRealm, MutationWindows: windows}

	_, err := wrapper.Mutate(open(1), "p1", encodeActionBaselineWails(t, f.update(input, new("r1"))))

	require.ErrorContains(t, err, actions.ApplyWriteOnlyRefusal)
	assert.Empty(t, f.mutations)
}

func TestAnUpdateOfATypeThatMarksNothingReadsNothingMore(t *testing.T) {
	for _, kind := range []invocation.Kind{invocation.KindWindow, invocation.KindHost} {
		t.Run(string(kind), func(t *testing.T) {
			f := newApplyFixture(t)
			input := f.request(t, "r1", nil)

			_, err := f.ctrl.Mutate(invocation.NewScope(kind).Context(t.Context()), "p1", f.update(input, new("r1")))

			require.NoError(t, err)
			assert.Len(t, f.mutations, 1)
			assert.Zero(t, f.gets)
		})
	}
}

func TestAnUpdateOfAnObjectThatHoldsNoWriteOnlyValueIsSentAtTheRevisionThatWasChecked(t *testing.T) {
	f, _, input := writeOnlyApply(t, applyModes{}, nil)
	for _, name := range []string{"creds", "box", "accounts"} {
		delete(f.stored.Body.Map, name)
	}

	_, err := f.ctrl.Mutate(applyWindow(t), "p1", f.update(input, nil))

	require.NoError(t, err)
	require.Len(t, f.mutations, 1)
	require.NotNil(t, f.mutations[0].ExpectedRevision)
	assert.Equal(t, "r1", *f.mutations[0].ExpectedRevision)
	assert.Equal(t, 1, f.gets)
}

// A value that appears after the check meets the plugin's own revision fence.
func TestAValueAddedAfterTheCheckConflicts(t *testing.T) {
	f, _, input := writeOnlyApply(t, applyModes{}, nil)
	stored := f.stored.Body.Map
	for _, name := range []string{"creds", "box", "accounts"} {
		delete(stored, name)
	}
	get := f.provider.GetFunc
	f.provider.GetFunc = func(ctx context.Context, request resourcev2.GetRequest) (resourcev2.Record, error) {
		record, err := get(ctx, request)
		f.stored.SourceRevision = new("r2")
		return record, err
	}

	_, err := f.ctrl.Mutate(applyWindow(t), "p1", f.update(input, nil))

	require.Equal(t, "CONFLICT", resourcev2.ErrorCode(err))
	require.Len(t, f.mutations, 1)
	assert.Equal(t, "r1", *f.mutations[0].ExpectedRevision)
}

func TestAnUpdateAtAnotherRevisionConflictsBeforeItIsSent(t *testing.T) {
	f, _, input := writeOnlyApply(t, applyModes{}, nil)

	_, err := f.ctrl.Mutate(applyWindow(t), "p1", f.update(input, new("older")))

	require.Equal(t, "CONFLICT", resourcev2.ErrorCode(err))
	assert.Empty(t, f.mutations)
}

func TestAnUpdateIsRefusedWhenTheStoredObjectCannotBeChecked(t *testing.T) {
	for name, spoil := range map[string]func(f *applyFixture){
		"part of it": func(f *applyFixture) {
			f.stored.Coverage = resourcev2.Coverage{Kind: "partial", Reason: "projection", Paths: []string{}}
		},
		"no revision": func(f *applyFixture) { f.stored.SourceRevision = nil },
	} {
		t.Run(name, func(t *testing.T) {
			f, _, input := writeOnlyApply(t, applyModes{}, nil)
			spoil(f)

			_, err := f.ctrl.Mutate(applyWindow(t), "p1", f.update(input, new("r1")))

			require.ErrorContains(t, err, wantUnchecked)
			assert.Empty(t, f.mutations)
		})
	}
}

func TestAPatchChangesAWriteOnlyValueOnlyByANewValueAtItsPlace(t *testing.T) {
	for name, tc := range map[string]struct {
		change resourcev2.FieldChange
		sent   bool
	}{
		"set":     {resourcev2.FieldChange{Path: resourcev2.FieldPath{"box", "code"}, Value: new(text(applySecretNew))}, true},
		"removed": {resourcev2.FieldChange{Path: resourcev2.FieldPath{"box", "code"}, Remove: true}, false},
	} {
		t.Run(name, func(t *testing.T) {
			f, _, input := writeOnlyApply(t, applyModes{patch: true}, nil)
			var sent int
			f.provider.MutateFunc = func(_ context.Context, request resourcev2.MutationRequest) (resourcev2.Record, error) {
				sent++
				record := f.stored
				record.Reference = request.Reference
				return record, nil
			}
			request := f.update(input, new("r1"))
			request.Input, request.Patch = resourcev2.Value{}, []resourcev2.FieldChange{tc.change}

			_, err := f.ctrl.Mutate(applyWindow(t), "p1", request)

			if tc.sent {
				require.NoError(t, err)
				assert.Equal(t, 1, sent)
				return
			}
			require.ErrorContains(t, err, actions.ApplyWriteOnlyRefusal)
			assert.Zero(t, sent)
		})
	}
}

func TestAnUpdateIsRefusedWhenItsSchemaCannotBeRead(t *testing.T) {
	const unread = "The schema could not be read, so this write cannot be checked. Try again."
	t.Run("never read", func(t *testing.T) {
		f, _, input := writeOnlyApply(t, applyModes{}, nil)
		f.provider.ResolveSchemaFunc = unreadableSchema

		_, err := f.ctrl.Mutate(applyWindow(t), "p1", f.update(input, new("r1")))

		require.ErrorContains(t, err, unread)
		assert.Empty(t, f.mutations)
	})
	t.Run("marked before", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f, _, input := writeOnlyApply(t, applyModes{}, nil)
			_, err := f.preview(t, input)
			require.NoError(t, err)
			time.Sleep(resourcecatalog.Freshness)
			f.provider.ResolveSchemaFunc = unreadableSchema

			_, err = f.ctrl.Mutate(applyWindow(t), "p1", f.update(input, new("r1")))

			require.ErrorContains(t, err, actions.ApplyWriteOnlyRefusal)
			assert.Empty(t, f.mutations)
		})
	})
}
