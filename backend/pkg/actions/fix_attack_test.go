package actions

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

func batchRecord(t *testing.T, r *batchFixRig, id string) (string, string) {
	t.Helper()
	for _, row := range r.service.Snapshot().Records {
		if row.ID == id {
			return row.Task.State, row.Presentation.Message
		}
	}
	t.Fatal("no record of the run")
	return "", ""
}

func TestAWarningOfADryRunStandsAtItsOwnObject(t *testing.T) {
	r := newBatchFixRig(t, "one", "two")
	answer := r.plugin.preview
	r.plugin.preview = func(ctx context.Context, request resourcev2.ActionRequest) (sdkaction.Preview, error) {
		preview, err := answer(ctx, request)
		if request.Reference.Address.ID == "two" {
			preview.Warnings = []string{"Starts a rollout of web 1.3"}
		}
		return preview, err
	}

	_, err := r.run()

	require.NoError(t, err)
	planned := r.asked[0].Planned
	assert.Empty(t, planned.Warnings)
	assert.NotContains(t, planned.Targets[0].Notes, pipelineGuardPlugin+" says: “Starts a rollout of web 1.3”")
	assert.Contains(t, planned.Targets[1].Notes, pipelineGuardPlugin+" says: “Starts a rollout of web 1.3”")
}

// The objects of another system may read the same: the yes was to the one that the connection had then.
func TestAYesIsNotCarriedToAnotherSystemBehindTheConnection(t *testing.T) {
	r := newBatchFixRig(t, "one", "two")
	asked := 0
	r.hub.SetBroker(NewBroker(brokerTestApprover(func(context.Context, access.Confirmation) (bool, error) {
		if asked++; asked == 1 {
			r.catalog.Stamp.Epoch++
			return true, nil
		}
		return false, nil
	})))

	_, _ = r.run()

	assert.Equal(t, 2, asked)
	assert.Zero(t, r.plugin.writes)
}

func TestOneLostAnswerDoesNotStopTheRest(t *testing.T) {
	r := newBatchFixRig(t, "one", "two", "three")
	r.plugin.fail = &resourcev2.ResourceOperationError{Code: "ACTIVITY_OBSERVATION_LOST", Message: "No answer."}

	outcome, err := r.run()

	require.NoError(t, err)
	assert.Equal(t, 3, r.plugin.writes)
	_, message := batchRecord(t, r, outcome.Record)
	assert.Contains(t, message, "3 unknown")
}

func TestARunThatLeftAFindingOutSaysSoAndDoesNotEndGreen(t *testing.T) {
	r := newBatchFixRig(t, "one", "two", "three")
	answer := r.plugin.preview
	r.plugin.preview = func(ctx context.Context, request resourcev2.ActionRequest) (sdkaction.Preview, error) {
		if request.Reference.Address.ID == "two" {
			return sdkaction.Preview{Blockers: []string{"Denied."}}, nil
		}
		return answer(ctx, request)
	}

	outcome, err := r.run()

	require.NoError(t, err)
	state, message := batchRecord(t, r, outcome.Record)
	assert.Equal(t, string(sdkaction.OutcomeFailed), state)
	assert.Contains(t, message, "2 fixed, 1 left out.")
	assert.Contains(t, message, "Left out, two: "+pipelineGuardPlugin+" says: “Denied.”")
	assert.Equal(t, message, outcome.Message)
}

func TestWhereNothingCanBeFixedEachReasonIsSaid(t *testing.T) {
	r := newBatchFixRig(t, "one", "two")
	r.plugin.preview = func(_ context.Context, request resourcev2.ActionRequest) (sdkaction.Preview, error) {
		return sdkaction.Preview{Blockers: []string{"Held " + request.Reference.Address.ID + "."}}, nil
	}

	outcome, err := r.run()

	require.NoError(t, err)
	assert.Contains(t, outcome.Message, "Held one.")
	assert.Contains(t, outcome.Message, "Held two.")
}

// Two objects of one name in two places: the record says which one was left.
func TestTheRecordNamesAnObjectWithItsPlaceWhereSeveralPlacesAreFixed(t *testing.T) {
	r := newBatchFixRig(t, "one", "two")
	pass := func(ctx context.Context, approved bool) ([]FixMember, []FixSkipped, error) {
		members, skipped, err := r.pass(ctx, approved)
		reference := members[0].Request.Reference
		reference.Address.ID = "two"
		reference.Address.Scope = slices.Clone(reference.Address.Scope)
		reference.Address.Scope[0].Value = "elsewhere"
		return members, append(skipped, FixSkipped{Reference: reference, Reason: "Held."}), err
	}

	outcome, err := r.hub.RunFixes(r.window, pipelineGuardPlugin, pass, FixesBeside{})

	require.NoError(t, err)
	_, message := batchRecord(t, r, outcome.Record)
	assert.Contains(t, message, "Left out, two (elsewhere): Held.")
}

// leftBeside is a pass with n findings left out beside its members, each of a long name.
func leftBeside(r *batchFixRig, n int, reason string) FixPass {
	return func(ctx context.Context, approved bool) ([]FixMember, []FixSkipped, error) {
		members, skipped, err := r.pass(ctx, approved)
		for i := range n {
			reference := members[0].Request.Reference
			reference.Address.ID = strings.Repeat("n", 60) + strconv.Itoa(i)
			skipped = append(skipped, FixSkipped{Reference: reference, Reason: reason})
		}
		return members, skipped, err
	}
}

// The record takes 4096 bytes and drops a longer message whole.
func TestARecordOfManyLeftOutStillSaysTheCounts(t *testing.T) {
	r := newBatchFixRig(t, "one")

	outcome, err := r.hub.RunFixes(r.window, pipelineGuardPlugin, leftBeside(r, 63, strings.Repeat("Held by a policy. ", 20)), FixesBeside{})

	require.NoError(t, err)
	_, message := batchRecord(t, r, outcome.Record)
	assert.True(t, strings.HasPrefix(message, "1 fixed, 63 left out."), message)
	assert.Contains(t, message, "and 58 more")
}

func TestWhatWasPutAwayDoesNotTurnARunRed(t *testing.T) {
	r := newBatchFixRig(t, "one")

	outcome, err := r.hub.RunFixes(r.window, pipelineGuardPlugin, leftBeside(r, 1, SnoozedFix), FixesBeside{Record: []string{"1 finding is snoozed and is not fixed."}})

	require.NoError(t, err)
	state, message := batchRecord(t, r, outcome.Record)
	assert.Equal(t, string(sdkaction.OutcomeSucceeded), state)
	assert.Equal(t, "1 fixed. 1 finding is snoozed and is not fixed.", message)
}
