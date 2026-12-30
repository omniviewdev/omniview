package resource

import (
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// What a window is told of a refresh of a view that stands failed, in the order it is told. The verdict of the read before is told once more before the host reads again, so a
// reader cannot take the first verdict after its request for the answer: only one that carries the mark of the request is (viewdata.HostSourceStatus.Answers). The fake host of
// the runtime's store.test.ts follows this order.
func TestARefreshIsAnsweredByTheFirstVerdictThatCarriesItsMark(t *testing.T) {
	for code, told := range map[string][]string{
		// A read that fails is told as one that began.
		"PROVIDER_ERROR": {"reset", "snapshotEnd failed", "status opening", "status snapshotting", "status failed marked"},
		// A refusal takes back what was queued, the word that the host reads included: the window is never told that it did.
		"FORBIDDEN": {"reset", "snapshotEnd failed", "reset", "reset", "snapshotEnd failed marked"},
	} {
		t.Run(code, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rig := newLoadingRig(t)
				_, ctx := rig.window(t)
				view := rig.open(ctx, t, viewdata.Projection{})
				deliver := func() {
					time.Sleep(2 * viewdata.BatchInterval)
					synctest.Wait()
				}
				fail := func() {
					open := rig.upstream(t)
					sourceSend(open.stream, resourcev2.SourceFrame{Failed: &resourcev2.SourceFailure{Code: code, Message: "no"}})
					deliver()
				}
				fail()
				before := len(rig.eventsOf(t, view))

				mark, err := rig.ctrl.ViewArm().RefreshMarked(ctx, view.ViewID)
				require.NoError(t, err)
				require.EqualValues(t, 1, mark)
				deliver()
				fail()

				var got []string
				for _, event := range rig.eventsOf(t, view)[before:] {
					words := []string{event.Kind}
					if event.Status != nil {
						words = append(words, event.Status.State)
						if event.Status.Answers >= mark {
							words = append(words, "marked")
						}
					}
					got = append(got, strings.Join(words, " "))
				}
				require.Equal(t, told, got)
			})
		})
	}
}
