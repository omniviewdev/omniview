package resource

import (
	"errors"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

// adminOver is the admin service over a history that it keeps and that it asks the hub about.
func adminOver[H interface {
	graphquery.Reader
	graphHistoryStore
}](admission *GraphHistoryAdmission, history H, activity GraphHistoryActivity) *GraphHistoryAdminService {
	// What these tests are about is what a person chooses in a window of the host: a realm of a window is the host's own window, and a realm of any other kind stays as it is.
	if scope, ok := admission.realm.(*invocation.Scope); ok && scope.Principal().Kind() == invocation.KindWindow {
		admission.realm = invocation.ForHostWindow(nil)
	}
	return NewGraphHistoryAdminService(admission, NewGraphHub(history, admission), history, activity)
}

// codeOfOrEmpty is the class of an error a window would be shown, and empty for no error.
func codeOfOrEmpty(err error) string {
	var app *apperror.AppError
	if errors.As(err, &app) {
		return app.Code
	}
	return ""
}
