package fix_test

import (
	"context"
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

// fixed is a coordinator with one fix that ran and did not clear its finding. The next run is record-2.
func fixed(t *testing.T, prepare ...func(*rig)) verified {
	t.Helper()
	v := running(t, prepare...)
	v.end(sdkaction.EventComplete)
	deadline()
	require.Equal(t, fix.StateNotCleared, v.state(t))
	v.set(func(r *rig) { r.record = "record-2" })
	return v
}

func (v verified) rollback(t *testing.T) (fix.Applied, error) {
	t.Helper()
	return v.c.Rollback(window(t), finding.Plugin, finding.Connection, "record-1")
}

func (v verified) history(t *testing.T) []fix.Run {
	t.Helper()
	runs, err := v.c.Runs(window(t), finding)
	require.NoError(t, err)
	return runs
}

func TestARollbackRunsWhatTheFixBoundToUndoIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		v := fixed(t)
		require.Len(t, v.requests, 1, "a deadline runs nothing")
		assert.True(t, v.history(t)[0].CanRollBack)
		// The finding is resolved and has no evidence: the params are those of the apply.
		v.set(func(r *rig) { r.judged.State, r.judged.Fixes, r.judged.Result = checks.JudgeClear, nil, check.Result{} })

		applied, err := v.rollback(t)

		require.NoError(t, err)
		assert.Equal(t, fix.Applied{Record: "record-2"}, applied)
		require.Len(t, v.requests, 2)
		request, run := v.requests[1], v.runs1()
		assert.Equal(t, "widget.patch", request.Action)
		assert.Equal(t, v.judged.Reference, request.Reference)
		assert.Nil(t, request.ExpectedRevision)
		require.NotNil(t, request.ExpectedDescriptor)
		input, err := resourcev2.NativeFromValue(request.Input)
		require.NoError(t, err)
		assert.Equal(t, map[string]any{"paused": true}, input)
		require.NoError(t, run.Origin.Validate())
		assert.Equal(t, access.Origin{
			Kind: "rollback", CheckID: "fixture-plugin/stopped", CheckVersion: "1.0.0", FindingID: "finding-1", FixID: "resume",
			EvidenceHash: v.runs[0].Origin.EvidenceHash, OfRun: "record-1",
		}, run.Origin)
		require.NoError(t, run.Fence(t.Context()))
		v.end(sdkaction.EventComplete)
		runs := v.history(t)
		require.Len(t, runs, 2)
		assert.Equal(t, fix.Run{FixID: "resume", Record: "record-2", State: fix.StateRolledBack, OfRun: "record-1"}, runs[1])
		// Neither is undone again.
		assert.False(t, runs[0].CanRollBack)
		_, err = v.rollback(t)
		require.Error(t, err)
		_, err = v.c.Rollback(window(t), finding.Plugin, finding.Connection, "record-2")
		require.Error(t, err)
		assert.Len(t, v.requests, 2)
	})
}

// runs1 is the run of the second request.
func (v verified) runs1() actions.FixRun {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.runs[1]
}

func TestARollbackIsOfferedForAnyEndedFixAndNoOtherRun(t *testing.T) {
	for name, end := range map[string]func(v verified){
		"cleared": func(v verified) {
			v.set(clearedOnAChangedObject)
			v.end(sdkaction.EventComplete)
		},
		"failed":   func(v verified) { v.end(sdkaction.EventError) },
		"unproven": func(v verified) { v.c.Retired(finding.Plugin, finding.Connection); v.end(sdkaction.EventComplete) },
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				v := running(t)
				_, err := v.rollback(t)
				require.Error(t, err, "the fix is running")

				end(v)

				require.True(t, v.history(t)[0].CanRollBack)
				v.set(func(r *rig) { r.record = "record-2" })
				_, err = v.rollback(t)
				require.NoError(t, err)
			})
		})
	}
}

func TestARollbackNeedsTheObjectThatTheFixWrote(t *testing.T) {
	other := "uid-2"
	for name, spoil := range map[string]func(r *rig){
		"another object": func(r *rig) { r.judged.Reference.Incarnation = &other },
		"gone":           func(r *rig) { r.judged.State = checks.JudgeGone },
		"unproven":       func(r *rig) { r.judged.State = checks.JudgeUnproven },
		"no action":      func(r *rig) { r.listed = nil },
		"no dry run":     func(r *rig) { r.listed[0].Preview = "" },
		"not its schema": func(r *rig) { r.listed[0].ParamsSchema = nil },
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				v := fixed(t)
				was := v.judged
				listed := v.listed
				v.set(func(r *rig) {
					r.listed = append([]sdkaction.Descriptor(nil), r.listed...)
					spoil(r)
				})

				_, err := v.rollback(t)

				require.Error(t, err)
				require.Len(t, v.requests, 1)
				// The refusal holds nothing.
				v.set(func(r *rig) { r.judged, r.listed = was, listed })
				_, err = v.rollback(t)
				require.NoError(t, err)
			})
		})
	}
}

func TestTheFenceOfARollbackRefusesAnotherObject(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		v := fixed(t)
		_, err := v.rollback(t)
		require.NoError(t, err)
		v.set(func(r *rig) {
			other := "uid-2"
			r.judged.Reference.Incarnation = &other
		})

		require.Error(t, v.runs1().Fence(t.Context()))
	})
}

func TestOneRunOfAFindingAtATimeAlsoWithARollback(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		v := fixed(t)
		answer, err := v.c.Offers(window(t), finding)
		require.NoError(t, err)
		_, err = v.rollback(t)
		require.NoError(t, err)

		_, second := v.rollback(t)
		_, applied := v.c.ApplyFix(window(t), finding, "resume", answer.Offers[0].Hash)

		require.Error(t, second)
		require.Error(t, applied)
		assert.Len(t, v.requests, 2)
		// A rollback that fails leaves the offer.
		require.NoError(t, v.runs1().Fence(t.Context()))
		v.end(sdkaction.EventError)
		assert.True(t, v.history(t)[0].CanRollBack)
	})
}

func TestTheQuestionSaysWhatChangedSinceTheFix(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		v := running(t)
		require.Empty(t, v.rig.runs[0].Notes(t.Context(), []sdkaction.Change{
			{Path: "spec.paused", Before: "true", After: "false"}, {Path: "spec.note", Before: `""`, After: `"` + canary + `"`},
		}))
		v.end(sdkaction.EventComplete)
		deadline()
		v.set(func(r *rig) { r.record = "record-2" })
		_, err := v.rollback(t)
		require.NoError(t, err)
		notes := v.runs1().Notes

		assert.Empty(t, notes(context.Background(), []sdkaction.Change{
			{Path: "spec.paused", Before: "false", After: "true"}, {Path: "spec.other", Before: "1", After: "2"},
		}))
		got := notes(context.Background(), []sdkaction.Change{
			{Path: "spec.paused", Before: "false", After: "true"}, {Path: "spec.note", Before: `"edited"`, After: `""`},
		})

		require.Len(t, got, 1)
		assert.Equal(t, access.NoteFromHost, got[0].Source)
		assert.Contains(t, got[0].Text, "spec.note")
		assert.NotContains(t, got[0].Text, "spec.paused")
		assert.NotContains(t, got[0].Text, canary)
		assert.NotContains(t, got[0].Text, "edited")
	})
}

func TestAFixThatCannotBeUndoneSaysSo(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		v := running(t, func(r *rig) {
			r.judged.Declared[0].Rollback = &check.Rollback{None: true, Reason: "A deleted widget stays deleted.\u202e"}
			r.judged.Fixes[0].Rollback = nil
		})

		notes := v.rig.runs[0].Notes(t.Context(), nil)
		v.end(sdkaction.EventError)

		require.Len(t, notes, 1)
		assert.Equal(t, access.NoteFromCheck, notes[0].Source)
		assert.Contains(t, notes[0].Text, "A deleted widget stays deleted.")
		assert.False(t, v.history(t)[0].CanRollBack)
		_, err := v.rollback(t)
		require.Error(t, err)
	})
}

func TestARollbackOfARemovedConnectionIsNotKept(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		v := fixed(t)

		v.c.Removed(finding.Plugin, finding.Connection)

		_, err := v.rollback(t)
		require.Error(t, err)
	})
}

func TestOnlyAWindowRollsBack(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		v := fixed(t)
		judges := v.judges
		for name, scope := range map[string]*invocation.Scope{
			"an agent": invocation.ForAgent("session-1"), "a plugin": invocation.ForPlugin("fixture-plugin"),
			"the host": invocation.NewScope(invocation.KindHost),
		} {
			_, err := v.c.Rollback(scope.Context(t.Context()), finding.Plugin, finding.Connection, "record-1")
			require.Error(t, err, name)
		}
		assert.Equal(t, judges, v.judges)
		assert.Len(t, v.requests, 1)
	})
}
