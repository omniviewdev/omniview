package actions

import (
	"context"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

type batchFixRig struct {
	*runFixRig
	ids   []string
	began map[string]string
	ended map[string]sdkaction.EventType
	// left is what each pass says it leaves besides its members.
	left []FixSkipped
}

func newBatchFixRig(t *testing.T, ids ...string) *batchFixRig {
	t.Helper()
	r := newRunFixRig(t, func(r *fixRig) { r.list[0].Bulk = true })
	return &batchFixRig{runFixRig: r, ids: ids, began: map[string]string{}, ended: map[string]sdkaction.EventType{}}
}

func (r *batchFixRig) member(id string) FixMember {
	request := r.request
	request.Reference.Address.ID = id
	run := r.fix()
	run.Origin.FindingID = "finding-" + id
	run.Context.SuggestedBy = &access.Suggester{ID: "acme", Name: "Acme"}
	return FixMember{
		Request: request, Run: run,
		Began: func(record string) { r.began[id] = record },
		Observer: func(snapshot ActionSnapshot) {
			r.ended[id] = snapshot.Event.Type
		},
	}
}

func (r *batchFixRig) pass(context.Context, bool) ([]FixMember, []FixSkipped, error) {
	members := make([]FixMember, len(r.ids))
	for i, id := range r.ids {
		members[i] = r.member(id)
	}
	return members, r.left, nil
}

func (r *batchFixRig) run() (FixesOutcome, error) {
	return r.hub.RunFixes(r.window, pipelineGuardPlugin, r.pass, FixesBeside{})
}

func plannedIDs(question access.Confirmation) []string {
	ids := make([]string, len(question.Planned.Targets))
	for i, target := range question.Planned.Targets {
		ids[i] = target.ID
	}
	return ids
}

func TestSeveralFixesAreAskedAboutOnceAndEachIsWritten(t *testing.T) {
	r := newBatchFixRig(t, "one", "two")
	written := map[string]string{}
	r.plugin.run = func(_ context.Context, request resourcev2.ActionRequest) {
		written[request.Reference.Address.ID] = *request.ExpectedRevision
	}

	outcome, err := r.run()

	require.NoError(t, err)
	require.Len(t, r.asked, 1)
	question := r.asked[0]
	assert.Equal(t, stageActionPlan, question.Stage)
	assert.Nil(t, question.Origin)
	require.NotNil(t, question.Context)
	assert.Equal(t, "Capacity", question.Context.CheckTitle)
	assert.Equal(t, &access.Suggester{ID: "acme", Name: "Acme"}, question.Context.SuggestedBy)
	assert.Equal(t, []string{"one", "two"}, plannedIDs(question))
	for _, target := range question.Planned.Targets {
		require.Len(t, target.Changes, 1)
		assert.Equal(t, "/limit", target.Changes[0].Path)
	}
	assert.Equal(t, map[string]string{"one": "r1", "two": "r1"}, written)
	assert.Equal(t, map[string]sdkaction.EventType{"one": sdkaction.EventComplete, "two": sdkaction.EventComplete}, r.ended)
	assert.NotEmpty(t, outcome.Record)
	// Each run is recorded with the finding that it mends.
	origins := map[string]string{}
	for _, row := range r.service.Snapshot().Records {
		if row.Origin != nil {
			origins[row.ID] = row.Origin.FindingID
		}
	}
	assert.Equal(t, map[string]string{r.began["one"]: "finding-one", r.began["two"]: "finding-two"}, origins)
	require.NoError(t, r.hub.ShutdownActions(context.Background()))
}

func TestAFixWhoseDryRunFailsIsLeftOutAndNamed(t *testing.T) {
	r := newBatchFixRig(t, "one", "two")
	answer := r.plugin.preview
	r.plugin.preview = func(ctx context.Context, request resourcev2.ActionRequest) (sdkaction.Preview, error) {
		if request.Reference.Address.ID == "two" {
			return sdkaction.Preview{}, resourcev2.NewError("CONFLICT", "It is paused.")
		}
		return answer(ctx, request)
	}

	_, err := r.run()

	require.NoError(t, err)
	require.Len(t, r.asked, 1)
	assert.Equal(t, []string{"one"}, plannedIDs(r.asked[0]))
	require.Len(t, r.asked[0].Planned.Left, 1)
	assert.Equal(t, "two", r.asked[0].Planned.Left[0].ID)
	// The consent window draws the reasons of a host's plan as the host's: a plugin's words are quoted as its own.
	assert.Equal(t, pipelineGuardPlugin+" says: “It is paused.”", r.asked[0].Planned.Left[0].Reason)
	assert.Equal(t, 1, r.plugin.writes)
	require.NoError(t, r.hub.ShutdownActions(context.Background()))
}

func TestWhatChangedWhileThePersonWasAskedIsAskedAgain(t *testing.T) {
	r := newBatchFixRig(t, "one", "two")
	passes := 0
	pass := func(ctx context.Context, approved bool) ([]FixMember, []FixSkipped, error) {
		if passes++; passes == 2 {
			r.ids = []string{"one"}
			changed := r.member("two").Request.Reference
			r.left = []FixSkipped{{Reference: changed, Reason: "It changed."}}
		}
		return r.pass(ctx, approved)
	}

	_, err := r.hub.RunFixes(r.window, pipelineGuardPlugin, pass, FixesBeside{})

	require.NoError(t, err)
	require.Len(t, r.asked, 2)
	assert.True(t, r.asked[1].Planned.Again)
	assert.Equal(t, []string{"one"}, plannedIDs(r.asked[1]))
	assert.Equal(t, 1, r.plugin.writes, "nothing was written on the first yes")
	require.NoError(t, r.hub.ShutdownActions(context.Background()))
}

func TestAMemberThatIsRefusedAtItsWriteStopsOnlyItself(t *testing.T) {
	r := newBatchFixRig(t, "one", "two")
	pass := func(ctx context.Context, approved bool) ([]FixMember, []FixSkipped, error) {
		members, left, err := r.pass(ctx, approved)
		members[0].Run.Final = func(context.Context) error { return resourcev2.NewError("CONFLICT", "Taken back.") }
		return members, left, err
	}

	_, err := r.hub.RunFixes(r.window, pipelineGuardPlugin, pass, FixesBeside{})

	require.NoError(t, err)
	assert.Equal(t, 1, r.plugin.writes)
	assert.Equal(t, sdkaction.EventError, r.ended["one"])
	assert.Equal(t, sdkaction.EventComplete, r.ended["two"])
	require.NoError(t, r.hub.ShutdownActions(context.Background()))
}

func TestMoreThanTheMostFixesAreNotAsked(t *testing.T) {
	ids := make([]string, MaxFixes+1)
	for i := range ids {
		ids[i] = "object-" + string(rune('a'+i%26)) + string(rune('a'+i/26))
	}
	r := newBatchFixRig(t, ids...)

	_, err := r.run()

	require.Error(t, err)
	assert.Empty(t, r.asked)
	assert.Zero(t, r.plugin.writes)
}

func TestAnActionThatDoesNotRunOnSeveralObjectsFixesNone(t *testing.T) {
	r := newBatchFixRig(t, "one", "two")
	r.runFixRig = newRunFixRig(t)

	_, err := r.run()

	require.Error(t, err)
	assert.Empty(t, r.asked)
}

// What destroys is asked about one object at a time, with what depends on it.
func TestAFixThatDestroysIsNotRunOverSeveral(t *testing.T) {
	r := newBatchFixRig(t, "one", "two")
	pass := func(ctx context.Context, approved bool) ([]FixMember, []FixSkipped, error) {
		members, left, err := r.pass(ctx, approved)
		for i := range members {
			descriptor := *members[i].Request.ExpectedDescriptor
			descriptor.Effect = sdkaction.EffectDestructive
			descriptor.Confirmation = &sdkaction.Confirmation{Title: "Drop?", Message: "It is gone.", Label: "Drop"}
			members[i].Request.ExpectedDescriptor = &descriptor
		}
		return members, left, err
	}

	_, err := r.hub.RunFixes(r.window, pipelineGuardPlugin, pass, FixesBeside{})

	require.ErrorContains(t, err, "one at a time")
	assert.Empty(t, r.asked)
}

// The sentence of a plugin that is cut for its length is still its own.
// A cluster's refusal reaches a plugin's dry run as a blocker: the question says what was said, for each object its own.
func TestABlockedDryRunLeavesItsFindingOutWithThePluginsWords(t *testing.T) {
	r := newBatchFixRig(t, "one", "two", "three")
	answer := r.plugin.preview
	r.plugin.preview = func(ctx context.Context, request resourcev2.ActionRequest) (sdkaction.Preview, error) {
		if id := request.Reference.Address.ID; id != "one" {
			return sdkaction.Preview{Blockers: []string{"Changes to " + id + " need a ticket.", "Ask first."}}, nil
		}
		return answer(ctx, request)
	}

	_, err := r.run()

	require.NoError(t, err)
	require.Len(t, r.asked, 1)
	assert.Equal(t, []string{"one"}, plannedIDs(r.asked[0]))
	require.Len(t, r.asked[0].Planned.Left, 2)
	assert.Equal(t, pipelineGuardPlugin+" says: “Changes to two need a ticket. Ask first.”", r.asked[0].Planned.Left[0].Reason)
	assert.Equal(t, pipelineGuardPlugin+" says: “Changes to three need a ticket. Ask first.”", r.asked[0].Planned.Left[1].Reason)
	require.NoError(t, r.hub.ShutdownActions(context.Background()))
}

func TestALongRefusalOfADryRunStandsAsThePluginsWords(t *testing.T) {
	r := newBatchFixRig(t, "one", "two")
	answer := r.plugin.preview
	r.plugin.preview = func(ctx context.Context, request resourcev2.ActionRequest) (sdkaction.Preview, error) {
		if request.Reference.Address.ID == "two" {
			return sdkaction.Preview{}, resourcev2.NewError("CONFLICT", strings.Repeat("It is paused. ", 60))
		}
		return answer(ctx, request)
	}

	_, err := r.run()

	require.NoError(t, err)
	require.Len(t, r.asked[0].Planned.Left, 1)
	assert.True(t, strings.HasPrefix(r.asked[0].Planned.Left[0].Reason, pipelineGuardPlugin+" says: “It is paused."), r.asked[0].Planned.Left[0].Reason)
	require.NoError(t, r.hub.ShutdownActions(context.Background()))
}

// A yes is to what was listed: whatever a single fix refuses after its yes asks again, also where the list reads the same.
func TestAFixThatReadsTheSameAndIsNotTheOneThatWasListedIsAskedAboutAgain(t *testing.T) {
	digest := func(last string) string { return "sha256:" + strings.Repeat("a", 63) + last }
	for name, one := range map[string]struct {
		member  func(*FixMember)
		preview func(*sdkaction.Preview, string)
	}{
		// The hash of the offer binds the object with its incarnation, the check, the descriptor and what undoes the fix.
		"another object or declaration": {member: func(m *FixMember) { m.Run.Origin.EvidenceHash = strings.Repeat("f", 64) }},
		"a hidden value":                {preview: func(p *sdkaction.Preview, last string) { p.Changes[0].After = `"` + digest(last) + `"` }},
		"a hidden warning":              {preview: func(p *sdkaction.Preview, last string) { p.Warnings = []string{"Rolls to " + digest(last)} }},
	} {
		t.Run(name, func(t *testing.T) {
			r := newBatchFixRig(t, "one", "two")
			passes := 0
			if one.preview != nil {
				answer := r.plugin.preview
				r.plugin.preview = func(ctx context.Context, request resourcev2.ActionRequest) (sdkaction.Preview, error) {
					preview, err := answer(ctx, request)
					last := "1"
					if passes > 1 {
						last = "2"
					}
					one.preview(&preview, last)
					return preview, err
				}
			}
			pass := func(ctx context.Context, approved bool) ([]FixMember, []FixSkipped, error) {
				passes++
				members, left, err := r.pass(ctx, approved)
				if passes > 1 && one.member != nil {
					one.member(&members[0])
				}
				return members, left, err
			}

			_, err := r.hub.RunFixes(r.window, pipelineGuardPlugin, pass, FixesBeside{})

			require.NoError(t, err)
			require.Len(t, r.asked, 2)
			assert.True(t, r.asked[1].Planned.Again)
			assert.Equal(t, 2, r.plugin.writes, "written on the second yes alone")
			require.NoError(t, r.hub.ShutdownActions(context.Background()))
		})
	}
}

// A page can call what the finding sheet calls, so a refused question of several is held back as that of one fix is,
// whichever findings the next press names.
func TestARefusedFixOfSeveralIsNotAskedAgainAMomentLater(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newBatchFixRig(t, "one", "two")
		asked := 0
		r.hub.SetBroker(NewBroker(brokerTestApprover(func(context.Context, access.Confirmation) (bool, error) {
			asked++
			return false, nil
		})))
		_, err := r.run()
		synctest.Wait()
		requirePipelineCode(t, classifyRunError(err, false), "DECLINED")
		records := len(r.service.Snapshot().Records)

		r.ids = []string{"two", "three"}
		outcome, err := r.run()

		var held *apperror.AppError
		require.ErrorAs(t, err, &held)
		require.Equal(t, actionDeclinedCode, held.Code)
		require.Equal(t, 30, held.RetryAfterSeconds)
		require.Empty(t, outcome.Record)
		require.Equal(t, 1, asked, "nobody is asked")
		require.Len(t, r.service.Snapshot().Records, records, "and nothing is recorded")
		require.Zero(t, r.plugin.writes)

		time.Sleep(pageDeclineMemory + time.Second)
		_, err = r.run()
		synctest.Wait()

		requirePipelineCode(t, classifyRunError(err, false), "DECLINED")
		require.Equal(t, 2, asked)
	})
}

func TestWhatIsMadeAgainAfterTheYesHasItsOwnTime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newBatchFixRig(t, "one", "two")
		r.hub.SetBroker(NewBroker(brokerTestApprover(func(context.Context, access.Confirmation) (bool, error) {
			time.Sleep(confirmationTimeout - time.Second)
			return true, nil
		})))
		passes := 0
		pass := func(ctx context.Context, approved bool) ([]FixMember, []FixSkipped, error) {
			if passes++; passes == 2 {
				time.Sleep(2 * time.Second)
				if err := ctx.Err(); err != nil {
					return nil, nil, err
				}
			}
			return r.pass(ctx, approved)
		}

		_, err := r.hub.RunFixes(r.window, pipelineGuardPlugin, pass, FixesBeside{})

		require.NoError(t, err)
		require.Equal(t, 2, r.plugin.writes)
		require.NoError(t, r.hub.ShutdownActions(context.Background()))
	})
}

func TestAPressOfSeveralThatItsPersonStoppedIsNotRecordedAsAFailure(t *testing.T) {
	r := newBatchFixRig(t, "one", "two", "three")
	press, stop := context.WithCancelCause(r.window)
	defer stop(nil)
	r.plugin.run = func(context.Context, resourcev2.ActionRequest) { stop(errPlanStopped) }

	outcome, err := r.hub.RunFixes(press, pipelineGuardPlugin, r.pass, FixesBeside{})

	require.NoError(t, err)
	assert.Equal(t, 1, r.plugin.writes)
	states := map[string]string{}
	for _, row := range r.service.Snapshot().Records {
		states[row.ID] = row.Task.State
	}
	assert.Equal(t, string(sdkaction.OutcomeCancelled), states[outcome.Record])
	require.NoError(t, r.hub.ShutdownActions(context.Background()))
}

func TestAnObjectThatTheProviderDeniesIsLeftOutAndTheOthersAreFixed(t *testing.T) {
	r := newRunFixRig(t, func(r *fixRig) {
		r.list[0].Bulk = true
		r.list[0].Availability = &sdkaction.Availability{Reason: "No.", Provider: &sdkaction.ProviderAccess{Operations: []string{"widgets:Patch"}}}
		r.provider.features.Traits = append(r.provider.features.Traits, resourcev2.FeatureActionAccess)
		r.plugin.denies = map[string]bool{"two": true}
	})
	r.request.ExpectedDescriptor = new(r.list[0].Clone())
	batch := &batchFixRig{runFixRig: r, ids: []string{"one", "two", "three"}, began: map[string]string{}, ended: map[string]sdkaction.EventType{}}

	_, err := batch.run()

	require.NoError(t, err)
	require.Len(t, r.asked, 1)
	assert.Equal(t, []string{"one", "three"}, plannedIDs(r.asked[0]))
	require.Len(t, r.asked[0].Planned.Left, 1)
	assert.Equal(t, "two", r.asked[0].Planned.Left[0].ID)
	assert.Equal(t, "The provider does not allow this action on it.", r.asked[0].Planned.Left[0].Reason)
	assert.Equal(t, 2, r.plugin.writes)
	require.NoError(t, r.hub.ShutdownActions(context.Background()))
}
