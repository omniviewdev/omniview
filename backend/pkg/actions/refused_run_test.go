package actions

import (
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/require"

	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	sdkactivity "github.com/omniviewdev/plugin-sdk/pkg/activity"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// A run's record says "refused" only where the provider answered that it did not make the write and nothing of the run had been reported before: a form may then offer to send it again. Everything else,
// a lost connection above all, says nothing of the write, and a second send could make it twice.
func TestARunIsSaidToBeRefusedOnlyByTheProvidersOwnAnswerBeforeAnyWork(t *testing.T) {
	answer := func(code string) error { return resourcev2.NewError(code, "exceeded quota") }
	for name, tc := range map[string]struct {
		streaming bool
		reply     error
		stream    func(chan<- actionStreamEvent) error
		refused   bool
	}{
		"a quota said as an invalid request": {reply: answer("INVALID_REQUEST"), refused: true},
		"a missing right":                    {reply: answer(actionForbiddenCode), refused: true},
		"a conflict":                         {reply: answer(applyConflictCode), refused: true},
		"a lost connection":                  {reply: answer("CONNECTION_ERROR")},
		"no answer in time":                  {reply: answer("TIMEOUT")},
		"a provider's failure":               {reply: answer("PROVIDER_ERROR")},
		"an error marked unknown":            {reply: MarkOutcomeUnknown(answer("INVALID_REQUEST"))},
		"a stream that never opened":         {streaming: true, stream: func(chan<- actionStreamEvent) error { return answer("INVALID_REQUEST") }, refused: true},
		"a refusal after work was reported": {streaming: true, stream: func(out chan<- actionStreamEvent) error {
			out <- actionStreamEvent{Type: sdkaction.EventReady}
			out <- actionStreamEvent{Type: sdkaction.EventProgress, Activity: &resourcev2.ActivityPresentation{Title: "Run action", Message: "One done"}}
			return answer("INVALID_REQUEST")
		}},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				fixture := newRegistryFixture(t, 1, 1)
				requireActionConsent(fixture, tc.streaming, sdkaction.EffectWrite)
				hub, provider, ctx := newPipelineGuardHub(t, fixture, nil)
				activities := usePipelineGuardRecorder(t, hub)
				hub.SetBroker(NewBroker(&countedApprover{approved: true}))
				provider.replyErr, provider.stream = tc.reply, tc.stream

				_, _ = hub.StartResourceAction(ctx, sdkactivity.StartResourceActionRequest{
					PluginID: pipelineGuardPlugin, Request: pipelineGuardRequest(fixture), Presentation: resourcev2.ActivityPresentation{Title: "Run action"},
				})
				synctest.Wait()

				records := activities.Snapshot().Records
				require.Len(t, records, 1)
				require.NotEqual(t, "succeeded", records[0].Task.State)
				require.Equal(t, tc.refused, records[0].Refused, records[0].Task.State)
			})
		})
	}
}
