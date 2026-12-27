package actions

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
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

func (r *batchFixRig) pass(context.Context) ([]FixMember, []FixSkipped, error) {
	members := make([]FixMember, len(r.ids))
	for i, id := range r.ids {
		members[i] = r.member(id)
	}
	return members, r.left, nil
}

func (r *batchFixRig) run() (FixesOutcome, error) {
	return r.hub.RunFixes(r.window, pipelineGuardPlugin, r.pass)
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
	assert.NotEmpty(t, r.asked[0].Planned.Left[0].Reason)
	assert.Equal(t, 1, r.plugin.writes)
	require.NoError(t, r.hub.ShutdownActions(context.Background()))
}

func TestWhatChangedWhileThePersonWasAskedIsAskedAgain(t *testing.T) {
	r := newBatchFixRig(t, "one", "two")
	passes := 0
	pass := func(ctx context.Context) ([]FixMember, []FixSkipped, error) {
		if passes++; passes == 2 {
			r.ids = []string{"one"}
			changed := r.member("two").Request.Reference
			r.left = []FixSkipped{{Reference: changed, Reason: "It changed."}}
		}
		return r.pass(ctx)
	}

	_, err := r.hub.RunFixes(r.window, pipelineGuardPlugin, pass)

	require.NoError(t, err)
	require.Len(t, r.asked, 2)
	assert.True(t, r.asked[1].Planned.Again)
	assert.Equal(t, []string{"one"}, plannedIDs(r.asked[1]))
	assert.Equal(t, 1, r.plugin.writes, "nothing was written on the first yes")
	require.NoError(t, r.hub.ShutdownActions(context.Background()))
}

func TestAMemberThatIsRefusedAtItsWriteStopsOnlyItself(t *testing.T) {
	r := newBatchFixRig(t, "one", "two")
	pass := func(ctx context.Context) ([]FixMember, []FixSkipped, error) {
		members, left, err := r.pass(ctx)
		members[0].Run.Final = func(context.Context) error { return resourcev2.NewError("CONFLICT", "Taken back.") }
		return members, left, err
	}

	_, err := r.hub.RunFixes(r.window, pipelineGuardPlugin, pass)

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
	pass := func(ctx context.Context) ([]FixMember, []FixSkipped, error) {
		members, left, err := r.pass(ctx)
		for i := range members {
			descriptor := *members[i].Request.ExpectedDescriptor
			descriptor.Effect = sdkaction.EffectDestructive
			descriptor.Confirmation = &sdkaction.Confirmation{Title: "Drop?", Message: "It is gone.", Label: "Drop"}
			members[i].Request.ExpectedDescriptor = &descriptor
		}
		return members, left, err
	}

	_, err := r.hub.RunFixes(r.window, pipelineGuardPlugin, pass)

	require.ErrorContains(t, err, "one at a time")
	assert.Empty(t, r.asked)
}
