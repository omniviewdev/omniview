package signals_test

import (
	"context"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	hub "github.com/omniviewdev/omniview/backend/pkg/signals"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

// closedWindow is a native window that keeps what is to run when it closes.
type closedWindow struct {
	application.Window
	close func(*application.WindowEvent)
}

func (*closedWindow) ID() uint { return 1 }
func (w *closedWindow) OnWindowEvent(_ events.WindowEventType, callback func(*application.WindowEvent)) func() {
	w.close = callback
	return func() {}
}

func TestAQuestionIsTakenDownWithTheWindowThatAsked(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := newBroker(t)
		window := &closedWindow{}
		scope, err := invocation.NewWindowRealm(nil).AdmitWindow(window)
		require.NoError(t, err)
		var down error
		b.person.during = func(ctx context.Context, _ hub.ConfigQuestion) {
			window.close(nil)
			synctest.Wait()
			down = ctx.Err()
		}

		_, _ = b.hub.Configure(t.Context(), scope.Principal(), call(signals.ConfigureRequest{Delete: &signals.DeleteDatasource{ID: "ds-1"}}))

		assert.ErrorIs(t, down, context.Canceled)
	})
}
