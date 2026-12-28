package plugin

import (
	"context"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

// InstallConsent asks in the host's consent window, for the window that asked, whether a package file the person picked may be installed. The
// question goes with that window: closing it takes the question away.
func InstallConsent(windows invocation.AuthenticatedWindows, broker *actions.Broker) InstallApproval {
	return func(ctx context.Context, question access.Confirmation) (bool, string) {
		_, scope, err := windows.AdmitCaller(ctx)
		if err != nil {
			return false, "unavailable"
		}
		principal := scope.Principal()
		asking, cancel := context.WithCancel(ctx)
		defer cancel()
		stop := context.AfterFunc(principal.WindowLifetime(), cancel)
		defer stop()
		question.Kind, question.SessionID = string(principal.Kind()), principal.Owner()
		return broker.Ask(asking, question)
	}
}
