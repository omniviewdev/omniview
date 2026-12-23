package actions

import (
	"context"
	"errors"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// runFixRig is a fix rig whose action is discovered and whose person's questions are kept.
type runFixRig struct {
	*fixRig
	window context.Context
	asked  []access.Confirmation
}

func newRunFixRig(t *testing.T) *runFixRig {
	t.Helper()
	r := &runFixRig{fixRig: newFixRig(t), window: previewWindow(t), asked: nil}
	r.hub.SetBroker(NewBroker(brokerTestApprover(func(_ context.Context, question access.Confirmation) (bool, error) {
		r.asked = append(r.asked, question)
		return true, nil
	})))
	r.discover(r.window, t)
	return r
}

func (r *runFixRig) fix() FixRun {
	return FixRun{Origin: fixtureOrigin(), Context: fixReason(), Fence: nil, Notes: nil}
}

func TestRunFixRefusesWhatIsNotAFiniteFixBeforeAnyPluginCall(t *testing.T) {
	for name, change := range map[string]func(*runFixRig, *resourcev2.ActionRequest, *FixRun){
		"no origin":     func(_ *runFixRig, _ *resourcev2.ActionRequest, run *FixRun) { run.Origin = access.Origin{} },
		"no descriptor": func(_ *runFixRig, request *resourcev2.ActionRequest, _ *FixRun) { request.ExpectedDescriptor = nil },
		"a stream": func(_ *runFixRig, request *resourcev2.ActionRequest, _ *FixRun) {
			request.ExpectedDescriptor.Streaming = true
		},
		"a read effect": func(_ *runFixRig, request *resourcev2.ActionRequest, _ *FixRun) {
			request.ExpectedDescriptor.Effect = sdkaction.EffectRead
		},
		"an open-ui link": func(_ *runFixRig, request *resourcev2.ActionRequest, _ *FixRun) {
			request.ExpectedDescriptor.Effect = "open-ui"
		},
	} {
		r := newRunFixRig(t)
		request, run := r.request, r.fix()
		descriptor := *request.ExpectedDescriptor
		request.ExpectedDescriptor = &descriptor
		change(r, &request, &run)
		var acquired int
		r.hub.host = acquireCountingHost{Host: r.hub.host, acquired: &acquired}

		id, err := r.hub.RunFix(r.window, pipelineGuardPlugin, request, run, nil)

		requirePipelineCode(t, classifyRunError(err, false), "INVALID_REQUEST")
		require.Empty(t, id, name)
		require.Zero(t, acquired+r.plugin.calls+r.plugin.writes+len(r.asked), name)
		require.Empty(t, r.service.Snapshot().Records, name)
	}
}

func TestRunFixRecordsARefusalOfItsFenceAndWritesNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRunFixRig(t)
		run := r.fix()
		fenced := 0
		run.Fence = func(context.Context) error {
			fenced++
			require.Len(t, r.asked, 1, "the fence runs after the approval")
			require.Equal(t, 1, r.plugin.calls, "and before the second preview")
			require.True(t, r.hub.consentMu.TryLock(), "under no hub lock")
			r.hub.consentMu.Unlock()
			return resourcev2.NewError("CONFLICT", "It changed while you were asked.")
		}

		id, err := r.hub.RunFix(r.window, pipelineGuardPlugin, r.request, run, nil)
		synctest.Wait()

		requirePipelineCode(t, classifyRunError(err, false), "CONFLICT")
		require.Equal(t, 1, fenced)
		require.Zero(t, r.plugin.writes)
		records := r.service.Snapshot().Records
		require.Len(t, records, 1)
		require.Equal(t, records[0].ID, id)
		require.Equal(t, string(sdkaction.OutcomeDenied), records[0].Task.State)
	})
}

func TestRunFixAsksWithItsNotesAndTellsTheObserverHowItEnded(t *testing.T) {
	for name, test := range map[string]struct {
		fail error
		want sdkaction.EventType
	}{
		"done":            {fail: nil, want: sdkaction.EventComplete},
		"an unknown end":  {fail: MarkOutcomeUnknown(errors.New("lost")), want: sdkaction.EventUnknown},
		"a known refusal": {fail: resourcev2.NewError("CONFLICT", "Not ready."), want: sdkaction.EventError},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newRunFixRig(t)
				r.plugin.fail = test.fail
				run := r.fix()
				run.Context.Notes = []string{"a caller's own note is not taken"}
				run.Notes = func(changes []sdkaction.Change) []string {
					require.Len(t, changes, 1)
					changes[0].After = "overwritten"
					return []string{"No rollback: it cannot be undone."}
				}
				var seen []ActionSnapshot

				id, err := r.hub.RunFix(r.window, pipelineGuardPlugin, r.request, run, func(s ActionSnapshot) { seen = append(seen, s) })
				require.NoError(t, err)
				synctest.Wait()

				require.Len(t, r.asked, 1)
				require.Equal(t, []string{"No rollback: it cannot be undone."}, r.asked[0].Context.Notes)
				require.Equal(t, fixtureOrigin(), *r.asked[0].Origin)
				require.Equal(t, 1, r.plugin.writes, "what Notes does with its copy changes nothing")
				require.NotEmpty(t, seen)
				require.True(t, seen[len(seen)-1].Terminal)
				require.Equal(t, test.want, seen[len(seen)-1].Event.Type)
				records := r.service.Snapshot().Records
				require.Len(t, records, 1)
				require.Equal(t, records[0].ID, id)
			})
		})
	}
}

func TestRunFixRefusesNotesOverTheirBoundsBeforeAsking(t *testing.T) {
	for name, notes := range map[string][]string{
		"five notes": {"a", "b", "c", "d", "e"},
		"a long one": {strings.Repeat("n", 257)},
		"no text":    {"\xff"},
	} {
		r := newRunFixRig(t)
		run := r.fix()
		run.Notes = func([]sdkaction.Change) []string { return notes }

		id, err := r.hub.RunFix(r.window, pipelineGuardPlugin, r.request, run, nil)

		requirePipelineCode(t, classifyRunError(err, false), "INVALID_REQUEST")
		require.Empty(t, id, name)
		require.Zero(t, r.plugin.writes+len(r.asked), name)
		require.Empty(t, r.service.Snapshot().Records, name)
	}
}
