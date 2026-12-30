package host

import (
	"context"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/opener"
	"github.com/omniviewdev/omniview/backend/pkg/plugin"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	"github.com/omniviewdev/omniview/backend/pkg/signals"
	"github.com/omniviewdev/omniview/backend/pkg/signalshost"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
)

// openCredentialService makes what the page reaches of the credentials, and the connections that a consumer may borrow through them.
func openCredentialService(
	app *application.App,
	pluginManager *plugin.Manager,
	approver plugin.GrantApprover,
	sourceQuestions signals.ConfigApprover,
	urlOpener *opener.Opener,
) (*plugin.CredentialService, func(context.Context, string, string, bool) ([]sdktypes.Connection, error), func(changed func()) (stop func()), func(context.Context, string, string, string) context.Context) {
	credentialService := plugin.NewCredentialService(
		*pluginManager, resource.NewAppEmitter(app), approver,
		// The address of a sign-in is opened as every address of the page is: by the host's opener, with its checks.
		func(address string) bool {
			result, openErr := urlOpener.OpenExternalURL(address)
			return openErr == nil && result.Opened
		})
	// A question about a data source names the credential that its slot holds.
	if asked, isSignals := sourceQuestions.(*signalshost.SignalsApprover); isSignals {
		asked.SetBound(signalshost.BoundCredential(credentialService, plugin.NewDatasourceSignIns(*pluginManager).Lends))
	}
	// What a plugin may borrow follows which plugins run, so the relay lists its tools by the connections the manager answers and is told when a plugin's phase changes: its tool list follows changes and no clock.
	var borrowedConnections func(context.Context, string, string, bool) ([]sdktypes.Connection, error)
	var borrowedChanged func(changed func()) (stop func())
	var watchBorrowedRoute func(context.Context, string, string, string) context.Context
	if borrower, ok := (*pluginManager).(interface {
		BorrowedConnections(context.Context, string, string, bool) ([]sdktypes.Connection, error)
		OnPluginPhaseChange(changed func()) (stop func())
		WatchBorrowedRoute(context.Context, string, string, string) context.Context
	}); ok {
		borrowedConnections = borrower.BorrowedConnections
		borrowedChanged = borrower.OnPluginPhaseChange
		watchBorrowedRoute = borrower.WatchBorrowedRoute
	}

	return credentialService, borrowedConnections, borrowedChanged, watchBorrowedRoute
}
