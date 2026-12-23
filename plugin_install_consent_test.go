package main

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

type askingWindow struct {
	application.Window
	close func(*application.WindowEvent)
}

func (*askingWindow) ID() uint { return 7 }

func (w *askingWindow) OnWindowEvent(_ events.WindowEventType, callback func(*application.WindowEvent)) func() {
	w.close = callback
	return func() {}
}

type approverFunc func(context.Context, access.Confirmation) (bool, error)

func (f approverFunc) Approve(ctx context.Context, question access.Confirmation) (bool, error) {
	return f(ctx, question)
}

// The question whether a package may be installed belongs to the window that asked, and goes when that window closes.
func TestThePluginInstallQuestionGoesWithItsWindow(t *testing.T) {
	window := &askingWindow{}
	windows := invocation.NewAuthenticatedWindows(invocation.NewWindowRealm(nil))
	ctx := invocation.WithNativeWindowID(context.WithValue(t.Context(), application.WindowKey, application.Window(window)), 7)
	asked := make(chan access.Confirmation, 1)
	broker := actions.NewBroker(approverFunc(func(ctx context.Context, question access.Confirmation) (bool, error) {
		asked <- question
		<-ctx.Done()
		return true, nil // an approval that comes after the window has gone allows nothing
	}))
	ask := pluginInstallApproval(windows, broker)
	answered := make(chan string, 1)
	go func() {
		var question access.Confirmation
		if approved, reason := ask(ctx, question); !approved {
			answered <- reason
		} else {
			answered <- "approved"
		}
	}()
	question := <-asked
	require.Equal(t, string(invocation.KindWindow), question.Kind)
	require.NotEmpty(t, question.SessionID)

	window.close(nil)

	require.Equal(t, "cancelled", <-answered)
}

func TestThePluginInstallQuestionIsNotAskedForNoWindow(t *testing.T) {
	windows := invocation.NewAuthenticatedWindows(invocation.NewWindowRealm(nil))
	broker := actions.NewBroker(approverFunc(func(context.Context, access.Confirmation) (bool, error) {
		t.Fatal("asked")
		return true, nil
	}))

	var question access.Confirmation
	approved, reason := pluginInstallApproval(windows, broker)(t.Context(), question)

	require.False(t, approved)
	require.Equal(t, "unavailable", reason)
}
