package actions

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
)

// A page runs in the code of its window and can call what the finding sheet calls, so a fix that the person said no to
// is held back as a page's question is: nobody is asked and nothing is recorded.
func TestARefusedFixIsNotAskedAgainAMomentLater(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRunFixRig(t)
		asked := 0
		r.hub.SetBroker(NewBroker(brokerTestApprover(func(context.Context, access.Confirmation) (bool, error) {
			asked++
			return false, nil
		})))
		run := func() (string, error) {
			id, err := r.hub.RunFix(r.window, pipelineGuardPlugin, r.request, r.fix(), nil)
			synctest.Wait()
			return id, err
		}

		_, err := run()
		requirePipelineCode(t, classifyRunError(err, false), "DECLINED")
		require.Equal(t, 1, asked)

		id, err := run()

		var held *apperror.AppError
		require.ErrorAs(t, err, &held)
		require.Equal(t, actionDeclinedCode, held.Code)
		require.Equal(t, 30, held.RetryAfterSeconds)
		require.Empty(t, id)
		require.Equal(t, 1, asked, "nobody is asked")
		require.Len(t, r.service.Snapshot().Records, 1, "and nothing is recorded")
		require.Zero(t, r.plugin.writes)

		time.Sleep(pageDeclineMemory + time.Second)
		_, err = run()

		requirePipelineCode(t, classifyRunError(err, false), "DECLINED")
		require.Equal(t, 2, asked)
	})
}
