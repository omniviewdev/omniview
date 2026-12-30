package resource

import (
	"context"
	"errors"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

// hostWindowRealm is a realm that saw the host create one window, and every call that is made in it is made as that window: the principal of the call is the one the
// realm issued for the window, and the realm says that it is a window of the host.
type hostWindowRealm struct {
	invocation.AuthenticatedWindows
	window application.Window
}

func newHostWindowRealm() hostWindowRealm {
	var create func(application.Window)
	realm := invocation.NewWindowRealm(nil, invocation.WithNativeWindowCreation(func(fn func(application.Window)) { create = fn }))
	window := &estatePerfWindow{Window: nil, id: 1, closing: nil}
	create(window)
	return hostWindowRealm{AuthenticatedWindows: invocation.NewAuthenticatedWindows(realm), window: window}
}

func (r hostWindowRealm) Context(ctx context.Context) context.Context {
	ctx = invocation.WithNativeWindowID(context.WithValue(ctx, application.WindowKey, r.window), r.window.ID())
	return r.AuthenticatedWindows.Context(ctx)
}

// historyWindowPolicy uses the same realm for admission, transport authentication and host ownership.
func historyWindowPolicy(admission *GraphHistoryAdmission, options ...access.Option) *access.Policy {
	windows, _ := admission.realm.(access.Windows)
	return access.New(admission.ingest, append(options, access.WithWindows(windows), access.WithHostWindows(hostWindowsOf(admission.realm)))...)
}

// adminOver is the admin service over a history that it keeps and that it asks the hub about.
func adminOver[H interface {
	graphquery.Reader
	graphHistoryStore
}](admission *GraphHistoryAdmission, history H, activity GraphHistoryActivity) *GraphHistoryAdminService {
	// What these tests are about is what a person chooses in a window of the host: a realm of a window is the realm of a host that created that window, and a realm of any
	// other kind stays as it is.
	if scope, ok := admission.realm.(*invocation.Scope); ok && scope.Principal().Kind() == invocation.KindWindow {
		admission.realm = newHostWindowRealm()
	}
	return NewGraphHistoryAdminService(admission, NewGraphHub(history, admission, historyWindowPolicy(admission), nil), graphquery.NewPresence(history), history, activity)
}

// codeOfOrEmpty is the class of an error a window would be shown, and empty for no error.
func codeOfOrEmpty(err error) string {
	var app *apperror.AppError
	if errors.As(err, &app) {
		return app.Code
	}
	return ""
}
