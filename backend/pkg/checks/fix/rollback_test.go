package fix_test

import (
	"context"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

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
		assert.False(t, runs[1].Started.IsZero() || runs[1].Ended.IsZero(), "a run that ended says when it started and ended")
		runs[1].Started, runs[1].Ended = time.Time{}, time.Time{}
		assert.Equal(t, fix.Run{FixID: "resume", Title: "Resume the widget", Record: "record-2", State: fix.StateRolledBack, OfRun: "record-1"}, runs[1])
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

// A run whose object is gone has nothing to write back to.
func TestARunOfAnObjectThatIsGoneIsNotOfferedARollback(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		v := running(t)
		v.set(func(r *rig) { r.judged.State = checks.JudgeGone })

		v.end(sdkaction.EventComplete)

		require.Equal(t, fix.StateGone, v.state(t))
		assert.False(t, v.history(t)[0].CanRollBack)
		_, err := v.rollback(t)
		require.Error(t, err)
	})
}

// The object can go after its finding cleared, which decides no run again: what is told of the run is asked then.
func TestAClearedRunWhoseObjectWentIsNotOfferedARollback(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		v := running(t)
		v.set(clearedOnAChangedObject)
		v.end(sdkaction.EventComplete)
		require.Equal(t, fix.StateCleared, v.state(t))
		require.True(t, v.history(t)[0].CanRollBack)
		was, other := v.judged.Reference.Incarnation, "uid-2"

		v.set(func(r *rig) { r.judged.State = checks.JudgeGone })
		assert.False(t, v.history(t)[0].CanRollBack, "gone")

		v.set(func(r *rig) { r.judged.State, r.judged.Reference.Incarnation = checks.JudgeClear, &other })
		assert.False(t, v.history(t)[0].CanRollBack, "replaced")

		v.set(func(r *rig) { r.judged.Reference.Incarnation = was })
		assert.True(t, v.history(t)[0].CanRollBack, "there again")
	})
}

// A run says what its fix was called, which whoever reads it later may have no offer to learn from.
func TestARunIsNamedByTheTitleOfItsFix(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		v := fixed(t)
		_, err := v.rollback(t)
		require.NoError(t, err)

		runs := v.history(t)

		require.Len(t, runs, 2)
		assert.Equal(t, "Resume the widget", runs[0].Title)
		assert.Equal(t, "Resume the widget", runs[1].Title)
	})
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

// The check can no longer decide on the object it read in full: the object is there to be written.
func TestARollbackNeedsNoDecisionOfTheCheck(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		v := running(t)
		v.set(clearedOnAChangedObject)
		v.end(sdkaction.EventComplete)
		v.set(func(r *rig) {
			r.record = "record-2"
			r.judged.State, r.judged.Reason, r.judged.Fixes = checks.JudgeUnproven, checks.JudgeUndecided, nil
		})

		_, err := v.rollback(t)

		require.NoError(t, err)
		require.Len(t, v.requests, 2)
		require.NoError(t, v.runs1().Fence(t.Context()))
		v.end(sdkaction.EventComplete)
		assert.Equal(t, fix.StateRolledBack, v.history(t)[1].State)
	})
}

func TestARefusedRollbackSaysWhichOfTheTwoItIs(t *testing.T) {
	const another, unread = "not the one that the fix wrote", "cannot be read now"
	other := "uid-2"
	unproven := func(reason checks.JudgeReason) func(r *rig) {
		return func(r *rig) {
			r.judged = checks.Judgement{State: checks.JudgeUnproven, Reason: reason}
		}
	}
	for name, tc := range map[string]struct {
		spoil func(r *rig)
		says  string
	}{
		"gone":               {func(r *rig) { r.judged.State = checks.JudgeGone }, another},
		"replaced":           {func(r *rig) { r.judged.Reference.Incarnation = &other }, another},
		"checks off":         {unproven(checks.JudgeOff), unread},
		"check removed":      {unproven(checks.JudgeWithdrawn), unread},
		"connection stopped": {unproven(checks.JudgeStopped), unread},
		"no finding":         {unproven(checks.JudgeNoFinding), unread},
		// The check did not judge the subject at all: there is nothing to compare.
		"undecided of nothing": {unproven(checks.JudgeUndecided), unread},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				v := fixed(t)
				v.set(tc.spoil)

				_, err := v.rollback(t)

				require.ErrorContains(t, err, tc.says)
				assert.Len(t, v.requests, 1)
			})
		})
	}
}

func TestARollbackForgottenWhileAskedIsRefused(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		v := fixed(t)
		_, err := v.rollback(t)
		require.NoError(t, err)

		v.c.Removed(finding.Plugin, finding.Connection)

		require.Error(t, v.runs1().Fence(t.Context()))
	})
}

func TestARecordIsRolledBackOnItsOwnConnectionAlone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		v := fixed(t)

		_, plugin := v.c.Rollback(window(t), "other-plugin", finding.Connection, "record-1")
		_, connection := v.c.Rollback(window(t), finding.Plugin, "two", "record-1")

		require.Error(t, plugin)
		require.Error(t, connection)
		assert.Len(t, v.requests, 1)
		v.c.Close()
		_, err := v.rollback(t)
		require.Error(t, err, "after close")
		assert.Len(t, v.requests, 1)
	})
}

func TestARollbackRunsNoActionThatDoesNotChangeOneObject(t *testing.T) {
	for name, spoil := range map[string]func(d *sdkaction.Descriptor){
		"a read":            func(d *sdkaction.Descriptor) { d.Effect = sdkaction.EffectRead },
		"a stream":          func(d *sdkaction.Descriptor) { d.Streaming = true },
		"a lent connection": func(d *sdkaction.Descriptor) { d.ConnectionOwner = "other-plugin" },
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				v := fixed(t)
				v.set(func(r *rig) {
					r.listed = append([]sdkaction.Descriptor(nil), r.listed...)
					spoil(&r.listed[0])
				})

				_, err := v.rollback(t)

				require.Error(t, err)
				assert.Len(t, v.requests, 1)
			})
		})
	}
}

func TestAFixIsNotOfferedToBeUndoneBeforeItEnds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		v := running(t)
		assert.False(t, v.history(t)[0].CanRollBack, "running")

		v.end(sdkaction.EventComplete)

		assert.False(t, v.history(t)[0].CanRollBack, "verifying")
		deadline()
		assert.True(t, v.history(t)[0].CanRollBack)
	})
}

func TestANoteCountsThePathsItDoesNotName(t *testing.T) {
	var fixes, undoes []sdkaction.Change
	for _, path := range []string{"/a", "/b", "/c", "/d", "/e"} {
		fixes = append(fixes, sdkaction.Change{Path: path, Op: sdkaction.ChangeReplace, After: "1"})
		undoes = append(undoes, sdkaction.Change{Path: path, Op: sdkaction.ChangeReplace, Before: "2"})
	}

	notes := asked(t, fixes, undoes)

	require.Len(t, notes, 1)
	assert.Contains(t, notes[0].Text, "/c and 2 more")
	assert.NotContains(t, notes[0].Text, "/d")
}

// An undo action that cannot be run as a fix is offered no rollback: the question of the fix says why.
func TestAFixWhoseUndoCannotRunSaysWhy(t *testing.T) {
	for name, tc := range map[string]struct {
		spoil func(r *rig)
		says  string
	}{
		"no dry run": {func(r *rig) { r.listed[1].Preview = "" }, "has no dry run"},
		"not listed": {func(r *rig) { r.listed = r.listed[:1] }, "is not listed"},
		"a read":     {func(r *rig) { r.listed[1].Effect = sdkaction.EffectRead }, "cannot run on this object"},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			other := r.listed[0]
			other.ID = "widget.undo"
			r.listed = append(r.listed, other)
			r.judged.Declared[0].Rollback.Action.ID = "widget.undo"
			tc.spoil(r)
			c := r.coordinator()
			_, err := apply(t, c, offer(t, c).Hash)
			require.NoError(t, err)

			notes := r.runs[0].Notes(t.Context(), sdkaction.Preview{Revision: "r1"})

			require.Len(t, notes, 1)
			assert.Equal(t, access.NoteFromHost, notes[0].Source)
			assert.Contains(t, notes[0].Text, tc.says)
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
		require.Empty(t, v.rig.runs[0].Notes(t.Context(), sdkaction.Preview{Revision: "r1", Changes: []sdkaction.Change{
			{Path: "spec.paused", Before: "true", After: "false"}, {Path: "spec.note", Before: `""`, After: `"` + canary + `"`},
		}}))
		v.end(sdkaction.EventComplete)
		deadline()
		v.set(func(r *rig) { r.record = "record-2" })
		_, err := v.rollback(t)
		require.NoError(t, err)
		notes := v.runs1().Notes

		assert.Empty(t, compared(notes(context.Background(), sdkaction.Preview{Revision: "r1", Changes: []sdkaction.Change{{Path: "spec.paused", Before: "false", After: "true"}}})))
		got := notes(context.Background(), sdkaction.Preview{Revision: "r1", Changes: []sdkaction.Change{
			{Path: "spec.paused", Before: "false", After: "true"}, {Path: "spec.note", Before: `"edited"`, After: `""`},
		}})

		require.Len(t, got, 1)
		assert.Equal(t, access.NoteFromHost, got[0].Source)
		assert.Contains(t, got[0].Text, "spec.note")
		assert.NotContains(t, got[0].Text, "spec.paused")
		assert.NotContains(t, got[0].Text, canary)
		assert.NotContains(t, got[0].Text, "edited")
	})
}

// compared is the notes without the one of what a rollback shows no change back at, which has tests of its own.
func compared(notes []access.Note) []access.Note {
	return slices.DeleteFunc(notes, func(note access.Note) bool {
		return strings.Contains(note.Text, " not shown as put back by this rollback")
	})
}

// asked is the notes of the question of a rollback after a fix whose preview said it would write wrote.
func asked(t *testing.T, wrote, reads []sdkaction.Change) []access.Note {
	t.Helper()
	var notes []access.Note
	synctest.Test(t, func(t *testing.T) {
		v := running(t)
		v.runs[0].Notes(t.Context(), sdkaction.Preview{Revision: "r1", Changes: wrote})
		v.end(sdkaction.EventComplete)
		deadline()
		v.set(func(r *rig) { r.record = "record-2" })
		_, err := v.rollback(t)
		require.NoError(t, err)
		notes = compared(v.runs1().Notes(t.Context(), sdkaction.Preview{Revision: "r1", Changes: reads}))
	})
	return notes
}

func wrote(op sdkaction.ChangeOp, path, after string) []sdkaction.Change {
	return []sdkaction.Change{{Path: path, Op: op, After: after}}
}

func read(op sdkaction.ChangeOp, path, before string) []sdkaction.Change {
	return []sdkaction.Change{{Path: path, Op: op, Before: before}}
}

// A preview leaves a value out when it is too long or may not be shown: nothing is equal to what is not there.
func TestAValueThatCannotBeComparedIsSaidSo(t *testing.T) {
	const replace, add, remove = sdkaction.ChangeReplace, sdkaction.ChangeAdd, sdkaction.ChangeRemove
	const unsure, moved = "cannot be told", "changed since the fix"
	for name, tc := range map[string]struct {
		wrote, read []sdkaction.Change
		says        string
	}{
		"left out on both sides":        {wrote(replace, "/spec/a", ""), read(replace, "/spec/a", ""), unsure},
		"left out by the fix":           {wrote(add, "/spec/a", ""), read(replace, "/spec/a", `1`), unsure},
		"left out by the undo":          {wrote(replace, "/spec/a", `1`), read(remove, "/spec/a", ""), unsure},
		"redacted":                      {wrote(replace, "/spec/a", `"[REDACTED]"`), read(replace, "/spec/a", `"[REDACTED]"`), unsure},
		"withheld inside a value":       {wrote(replace, "/spec/a", `{"k":"[withheld]"}`), read(replace, "/spec/a", `{"k":"v"}`), unsure},
		"a path under":                  {wrote(replace, "/spec/a", `{"b":1}`), read(replace, "/spec/a/b", `2`), unsure},
		"a path above":                  {wrote(replace, "/spec/a/b", `1`), read(remove, "/spec", `{}`), unsure},
		"the whole object":              {wrote(replace, "/spec/a", `1`), read(remove, "", `{}`), unsure},
		"a name that only starts alike": {wrote(replace, "/spec/a", `1`), read(replace, "/spec/ab", `2`), "not as before the fix"},
		"removed and still gone":        {wrote(remove, "/spec/a", ""), read(add, "/spec/a", ""), ""},
		"removed and back":              {wrote(remove, "/spec/a", ""), read(replace, "/spec/a", `1`), moved},
		"added and taken away":          {wrote(add, "/spec/a", `1`), read(add, "/spec/a", ""), moved},
		"the same":                      {wrote(replace, "/spec/a", `1`), read(replace, "/spec/a", `1`), ""},
	} {
		t.Run(name, func(t *testing.T) {
			notes := asked(t, tc.wrote, tc.read)

			if tc.says == "" {
				require.Empty(t, notes)
				return
			}
			require.Len(t, notes, 1)
			assert.Contains(t, notes[0].Text, tc.says)
			assert.Contains(t, notes[0].Text, tc.read[0].Path)
		})
	}
}

// The write of a rollback that ran is not less done because the connection stopped meanwhile.
func TestARollbackThatCompletedIsNotOfferedAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		v := fixed(t)
		_, err := v.rollback(t)
		require.NoError(t, err)
		require.NoError(t, v.runs1().Fence(t.Context()))

		v.c.Retired(finding.Plugin, finding.Connection)
		v.end(sdkaction.EventComplete)

		runs := v.history(t)
		assert.Equal(t, fix.StateRolledBack, runs[1].State)
		assert.False(t, runs[0].CanRollBack)
	})
}

func TestAFixThatCannotBeUndoneSaysSo(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		v := running(t, func(r *rig) {
			r.judged.Declared[0].Rollback = &check.Rollback{None: true, Reason: "A deleted widget stays deleted.\u202e"}
			r.judged.Fixes[0].Rollback = nil
		})

		notes := v.rig.runs[0].Notes(t.Context(), sdkaction.Preview{Revision: "r1"})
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
		judges := v.judges.Load()
		for name, scope := range map[string]*invocation.Scope{
			"an agent": invocation.ForAgent("session-1"), "a plugin": invocation.ForPlugin("fixture-plugin"),
			"the host": invocation.NewScope(invocation.KindHost),
		} {
			_, err := v.c.Rollback(scope.Context(t.Context()), finding.Plugin, finding.Connection, "record-1")
			require.Error(t, err, name)
		}
		assert.Equal(t, judges, v.judges.Load())
		assert.Len(t, v.requests, 1)
	})
}

// The params of a rollback are made from the host's watched copy, and the preview of the fix reads the object as it is.
// A fix whose preview changes nothing there found nothing to mend: undoing it would put there what never was.
func TestAFixThatChangedNothingOffersNoRollback(t *testing.T) {
	for name, changes := range map[string][]sdkaction.Change{
		"no change":      nil,
		"the same value": {{Path: "/paused", Op: sdkaction.ChangeReplace, Before: "false", After: "false"}},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				v := running(t)
				v.runs[0].Notes(t.Context(), sdkaction.Preview{Revision: "r1", Changes: changes})
				v.end(sdkaction.EventComplete)
				deadline()
				v.set(func(r *rig) { r.record = "record-2" })

				assert.False(t, v.history(t)[0].CanRollBack)
				_, err := v.rollback(t)
				require.Error(t, err)
			})
		})
	}
}

func TestTheQuestionSaysWhereARollbackPutsBackWhatWasNotThere(t *testing.T) {
	const replace, add, remove = sdkaction.ChangeReplace, sdkaction.ChangeAdd, sdkaction.ChangeRemove
	change := func(op sdkaction.ChangeOp, before, after string) []sdkaction.Change {
		return []sdkaction.Change{{Path: "/spec/a", Op: op, Before: before, After: after}}
	}
	const notAs, unsure = "1 field not as before the fix: ", "1 field of which it cannot be told whether a change was made since the fix: "
	for name, tc := range map[string]struct {
		fix, undo []sdkaction.Change
		says      string
	}{
		"what was there":     {change(replace, "1", "2"), change(replace, "2", "1"), ""},
		"something else":     {change(replace, "1", "2"), change(replace, "2", "3"), notAs + "/spec/a"},
		"nothing was there":  {change(add, "", "2"), change(replace, "2", "1"), notAs + "/spec/a"},
		"taken away again":   {change(add, "", "2"), change(remove, "2", ""), ""},
		"back after removal": {change(remove, "1", ""), change(add, "", "1"), ""},
		"not known what was": {change(replace, "", "2"), change(replace, "2", "3"), unsure + "/spec/a"},
		// The fix found it right already, so what the watched copy held is not what was there.
		"the fix did not write": {change(replace, "1", "2"), []sdkaction.Change{{Path: "/spec/b", Op: replace, Before: "5", After: "4"}}, notAs + "/spec/b"},
	} {
		t.Run(name, func(t *testing.T) {
			notes := asked(t, tc.fix, tc.undo)

			if tc.says == "" {
				require.Empty(t, notes)
				return
			}
			require.Len(t, notes, 1)
			assert.Equal(t, access.NoteFromHost, notes[0].Source)
			assert.Equal(t, tc.says, notes[0].Text)
		})
	}
}

// A run that ends before its write was handed to the plugin changed nothing, so there is nothing of it to undo.
func TestARunThatSentNothingOffersNoRollback(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		v := running(t)
		v.end(sdkaction.EventError)

		assert.False(t, v.history(t)[0].CanRollBack)
		_, err := v.rollback(t)
		require.Error(t, err)
	})
}

// A run that the plugin refused, or that was stopped before it wrote, wrote nothing: a rollback of it would put there
// what never was, or an old value over a later one.
func TestARunThatFailedOffersNoRollback(t *testing.T) {
	for name, kind := range map[string]sdkaction.EventType{"refused": sdkaction.EventError, "cancelled": sdkaction.EventCancelled} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				v := running(t)
				v.end(kind)

				assert.False(t, v.history(t)[0].CanRollBack)
				_, err := v.rollback(t)
				require.Error(t, err)
			})
		})
	}
}

// Nobody knows whether a write with no answer was made: it may still land, and it can be undone.
func TestARunWithNoAnswerSaysSoAndOffersItsRollback(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		v := running(t)
		v.end(sdkaction.EventUnknown)
		deadline()

		run := v.history(t)[0]
		assert.True(t, run.Unanswered)
		assert.True(t, run.CanRollBack)
	})
}

// A preview that left changes out for its size shows none of them, and nobody knows that the fix changed nothing.
func TestAFixWhosePreviewWasShortenedKeepsItsRollback(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		v := running(t)
		v.runs[0].Shortened()
		v.runs[0].Notes(t.Context(), sdkaction.Preview{Revision: "r1"})
		v.end(sdkaction.EventComplete)
		deadline()
		v.set(func(r *rig) { r.record = "record-2" })

		require.True(t, v.history(t)[0].CanRollBack)
		_, err := v.rollback(t)
		require.NoError(t, err)
		notes := v.runs1().Notes(t.Context(), sdkaction.Preview{Revision: "r1"})

		require.Len(t, notes, 1)
		assert.Equal(t, access.NoteFromHost, notes[0].Source)
		assert.Equal(t, "Preview of the fix: Some changes were omitted.", notes[0].Text)
	})
}

// A write with no answer may not have landed yet, or ever: the run is not told as one that left the check firing, the
// rollback does not say that the fix wrote, and the next apply says that the first write may still arrive.
func TestAWriteWithNoAnswerIsNeverToldAsNotCleared(t *testing.T) {
	const arrives = "An earlier write for this finding got no answer and may still arrive."
	synctest.Test(t, func(t *testing.T) {
		v := running(t)
		v.runs[0].Notes(t.Context(), sdkaction.Preview{Revision: "r1", Changes: []sdkaction.Change{{Path: "/paused", Op: sdkaction.ChangeReplace, Before: "true", After: "false"}}})
		v.end(sdkaction.EventUnknown)
		deadline()
		assert.Equal(t, fix.StateUnproven, v.state(t))

		v.set(func(r *rig) { r.record = "record-2" })
		_, err := v.rollback(t)
		require.NoError(t, err)
		// The object still reads as before the fix.
		notes := compared(v.runs1().Notes(t.Context(), sdkaction.Preview{Revision: "r1", Changes: []sdkaction.Change{{Path: "/paused", Op: sdkaction.ChangeReplace, Before: "true", After: "true"}}}))
		require.Len(t, notes, 1)
		assert.Contains(t, notes[0].Text, "cannot be told", "what differs may be a write that never landed")
		assert.NotContains(t, notes[0].Text, "changed since the fix")
		v.end(sdkaction.EventError)

		v.set(func(r *rig) { r.record = "record-3" })
		answer, err := v.c.Offers(window(t), finding)
		require.NoError(t, err)
		_, err = v.c.ApplyFix(window(t), finding, "resume", answer.Offers[0].Hash)
		require.NoError(t, err)
		said := v.runs[len(v.runs)-1].Notes(t.Context(), sdkaction.Preview{Revision: "r1"})

		require.Len(t, said, 1)
		assert.Equal(t, access.Note{Text: arrives, Source: access.NoteFromHost}, said[0])
	})
}

// What the fix wrote and the preview of its rollback shows no change back at stays as the fix left it: the question names
// it, and the run does not end as one that rolled the fix back.
func TestARollbackThatCoversLessThanTheFixSaysWhatStays(t *testing.T) {
	change := func(path, before, after string) sdkaction.Change {
		return sdkaction.Change{Path: path, Op: sdkaction.ChangeReplace, Before: before, After: after}
	}
	wrote := []sdkaction.Change{change("/spec/a", "1", "2"), change("/spec/b", "3", "4"), change("/spec/same", "5", "5")}
	for name, tc := range map[string]struct {
		undo   []sdkaction.Change
		stayed []string
	}{
		"all of it":                {[]sdkaction.Change{change("/spec/a", "2", "1"), change("/spec/b", "4", "3")}, nil},
		"by the group above":       {[]sdkaction.Change{change("/spec", `{"a":2,"b":4}`, `{"a":1,"b":3}`)}, nil},
		"a part":                   {[]sdkaction.Change{change("/spec/a", "2", "1")}, []string{"/spec/b"}},
		"nothing":                  {nil, []string{"/spec/a", "/spec/b"}},
		"one that changes none":    {[]sdkaction.Change{change("/spec/a", "2", "1"), change("/spec/b", "4", "4")}, []string{"/spec/b"}},
		"beneath what was wrote":   {[]sdkaction.Change{change("/spec/a", "2", "1"), change("/spec/b/of", "4", "3")}, []string{"/spec/b"}},
		"another value":            {[]sdkaction.Change{change("/spec/a", "2", "9"), change("/spec/b", "4", "3")}, []string{"/spec/a"}},
		"a group that keeps one":   {[]sdkaction.Change{change("/spec", `{"a":2,"b":4}`, `{"b":4,"a":1}`)}, []string{"/spec/b"}},
		"a value that is not told": {[]sdkaction.Change{change("/spec/a", "", ""), change("/spec/b", "4", "3")}, []string{"/spec/a"}},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				v := running(t)
				v.runs[0].Notes(t.Context(), sdkaction.Preview{Revision: "r1", Changes: wrote})
				v.end(sdkaction.EventComplete)
				deadline()
				v.set(func(r *rig) { r.record = "record-2" })
				_, err := v.rollback(t)
				require.NoError(t, err)

				notes := v.runs1().Notes(t.Context(), sdkaction.Preview{Revision: "r2", Changes: tc.undo})
				require.NoError(t, v.runs1().Fence(t.Context()))
				v.end(sdkaction.EventComplete)

				rolled := v.history(t)[1]
				assert.Equal(t, tc.stayed, rolled.Stayed)
				var said []string
				for _, note := range notes {
					if _, rest, found := strings.Cut(note.Text, " not shown as put back by this rollback: "); found {
						said = strings.Split(rest, ", ")
					}
				}
				assert.Equal(t, tc.stayed, said, "%v", notes)
				if tc.stayed == nil {
					assert.Equal(t, fix.StateRolledBack, rolled.State)
				} else {
					assert.Equal(t, fix.StateUnproven, rolled.State)
				}
			})
		})
	}
}

// A check whose rollback gives its action params that do not pass the action's schema offers a fix that cannot be undone,
// and says so.
func TestAnOfferPromisesNoRollbackWhoseParamsTheActionDoesNotTake(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		v := running(t, func(r *rig) { r.judged.Fixes[0].Rollback = json.RawMessage(`{"paused":"yes"}`) })
		notes := v.runs[0].Notes(t.Context(), sdkaction.Preview{Revision: "r1"})
		v.end(sdkaction.EventComplete)
		deadline()

		assert.False(t, v.history(t)[0].CanRollBack)
		v.set(func(r *rig) { r.judged.State, r.judged.Version = checks.JudgeFires, 5 })
		answer, err := v.c.Offers(window(t), finding)
		require.NoError(t, err)
		assert.Equal(t, fix.RollbackUnavailable, answer.Offers[0].Rollback)
		assert.Equal(t, "This fix cannot be undone here: the action that would undo it does not take what the check gives it.", answer.Offers[0].RollbackReason)
		require.Empty(t, v.runs[0].Context.Notes)
		require.Len(t, notes, 1)
		assert.Equal(t, "This fix cannot be undone here: the action that would undo it does not take what the check gives it.", notes[0].Text)
	})
}

// The note of a write with no answer stays while the object has the revision that the write was held to, whatever became
// of the finding and of newer writes, and ends once the object has another.
func TestTheNoteOfAnUnansweredWriteStaysWhileTheRevisionDoes(t *testing.T) {
	for name, tc := range map[string]struct {
		ended        sdkaction.EventType
		revision     string
		clears, says bool
	}{
		"a newer run cleared at the same revision": {sdkaction.EventComplete, "r1", true, true},
		"the object has another revision":          {sdkaction.EventError, "r2", false, false},
		"a newer write was refused at it":          {sdkaction.EventError, "r1", false, true},
		"the newer write was refused":              {sdkaction.EventError, "r1", false, true},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				v := running(t)
				v.runs[0].Notes(t.Context(), sdkaction.Preview{Revision: "r1"})
				v.end(sdkaction.EventUnknown)
				deadline()
				apply := func(record string) actions.FixRun {
					v.set(func(r *rig) { r.record = record })
					answer, err := v.c.Offers(window(t), finding)
					require.NoError(t, err)
					_, err = v.c.ApplyFix(window(t), finding, "resume", answer.Offers[0].Hash)
					require.NoError(t, err)
					return v.runs[len(v.runs)-1]
				}

				second := apply("record-2")
				second.Notes(t.Context(), sdkaction.Preview{Revision: tc.revision})
				require.NoError(t, second.Fence(t.Context()))
				if tc.clears {
					v.set(clearedOnAChangedObject)
				}
				newer := ended(tc.ended)
				v.observer(newer)
				deadline()
				v.set(func(r *rig) { r.judged.State, r.judged.Version = checks.JudgeFires, 5 })

				notes := apply("record-3").Notes(t.Context(), sdkaction.Preview{Revision: tc.revision})

				assert.Equal(t, tc.says, slices.ContainsFunc(notes, func(n access.Note) bool {
					return n.Text == "An earlier write for this finding got no answer and may still arrive."
				}), "%v", notes)
			})
		})
	}
}

// A preview of the fix that was shortened does not say all that the fix wrote, so no rollback is known to have put all of
// it back.
func TestARollbackOfAFixWhosePreviewWasShortenedIsNotProven(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		v := running(t)
		v.runs[0].Shortened()
		v.runs[0].Notes(t.Context(), sdkaction.Preview{Revision: "r1", Changes: []sdkaction.Change{{Path: "/spec/a", Op: sdkaction.ChangeReplace, Before: "1", After: "2"}}})
		v.end(sdkaction.EventComplete)
		deadline()
		v.set(func(r *rig) { r.record = "record-2" })
		_, err := v.rollback(t)
		require.NoError(t, err)

		v.runs1().Notes(t.Context(), sdkaction.Preview{Revision: "r2", Changes: []sdkaction.Change{{Path: "/spec/a", Op: sdkaction.ChangeReplace, Before: "2", After: "1"}}})
		require.NoError(t, v.runs1().Fence(t.Context()))
		v.end(sdkaction.EventComplete)

		assert.Equal(t, fix.StateUnproven, v.history(t)[1].State)
		assert.Empty(t, v.history(t)[1].Stayed)
	})
}

// A note that names fields says first how many there are, names only those whose paths fit it whole and counts the
// others: no path is cut.
func TestANoteOfARollbackNamesAPathWholeOrCountsIt(t *testing.T) {
	long := func(field string) string { return "/spec/" + strings.Repeat("abc-", 40) + field }
	change := func(path string) sdkaction.Change {
		return sdkaction.Change{Path: path, Op: sdkaction.ChangeReplace, Before: "1", After: "2"}
	}
	other := []sdkaction.Change{change("/spec/other")}
	for name, tc := range map[string]struct {
		wrote []string
		says  string
	}{
		"one that fits": {[]string{long("a")}, "1 field not shown as put back by this rollback: " + long("a")},
		"one of five fits": {
			[]string{long("a"), long("b"), long("c"), long("d"), long("e")},
			"5 fields not shown as put back by this rollback: " + long("a") + " and 4 more",
		},
		"a short one fits where a long one does not": {
			[]string{"/spec/" + strings.Repeat("x-", 150), "/spec/z"},
			"2 fields not shown as put back by this rollback: /spec/z and 1 more",
		},
		"none fits": {[]string{"/spec/" + strings.Repeat("x-", 150)}, "1 field not shown as put back by this rollback."},
	} {
		t.Run(name, func(t *testing.T) {
			var wrote []sdkaction.Change
			for _, path := range tc.wrote {
				wrote = append(wrote, change(path))
			}

			var said []string
			synctest.Test(t, func(t *testing.T) {
				v := running(t)
				v.runs[0].Notes(t.Context(), sdkaction.Preview{Revision: "r1", Changes: wrote})
				v.end(sdkaction.EventComplete)
				deadline()
				v.set(func(r *rig) { r.record = "record-2" })
				_, err := v.rollback(t)
				require.NoError(t, err)
				for _, note := range v.runs1().Notes(t.Context(), sdkaction.Preview{Revision: "r1", Changes: other}) {
					if strings.Contains(note.Text, "not shown as put back") {
						said = append(said, note.Text)
					}
				}
			})

			require.Equal(t, []string{tc.says}, said)
		})
	}
}

// What the question is told of a finding is never cut without saying so.
func TestWhatIsCutOfAFindingIsCounted(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		long := "/var/lib/" + strings.Repeat("abc-", 600)
		v := running(t, func(r *rig) { r.judged.Result.Message = long })

		told := v.runs[0].Context.Message

		require.LessOrEqual(t, len(told), actions.MaxFindingBytes)
		kept, count, found := strings.Cut(told, "… ")
		require.True(t, found, told)
		assert.Equal(t, strconv.Itoa(len(long)-len(kept))+" more characters", count)
	})
}
