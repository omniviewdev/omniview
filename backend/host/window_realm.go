package host

import (
	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	logging "github.com/omniviewdev/plugin-sdk/log"
)

// openWindowRealm makes the identity of the windows: the realm their pages live in, ended with their page, and who a call comes from.
func openWindowRealm(
	browserSockets application.Middleware,
	app *application.App,
	log logging.Logger,
	resourceController resource.Controller,
) (*invocation.WindowRealm, invocation.AuthenticatedWindows) {
	windowLog := invocation.WithLogger(log.Named("window-realm"))
	var resourceUIRealm *invocation.WindowRealm
	if browserSockets == nil {
		resourceUIRealm = invocation.NewWindowRealm(resourceController.RetireSourceOwner,
			windowLog, invocation.WithNativeWindowCreation(app.Window.OnCreate))
	} else {
		// Server-mode registry windows never emit a native close event.
		resourceUIRealm = invocation.NewWindowRealm(resourceController.RetireSourceOwner, windowLog)
	}
	resourceUIRealm.OnPageEnd(func(_ invocation.WindowIdentity, scope *invocation.Scope) {
		resourceController.EndSourcePage(scope.Principal().Owner())
	})
	// Each window is told the events of its own source views through the window that the realm names for it when they are sent, and through no other.
	resourceController.SetViewWindows(resourceUIRealm)
	authenticatedWindows := invocation.NewAuthenticatedWindows(resourceUIRealm)

	return resourceUIRealm, authenticatedWindows
}
