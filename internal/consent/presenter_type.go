package consent

import (
	"context"

	"github.com/omniviewdev/omniview/backend/pkg/access"
)

// Presenter is the host's confirmation window.
type Presenter interface {
	access.Approver
	// ApproveEnd asks before an end cuts off running operations. The window follows changes. One that shows nothing in time, or freezes, is no
	// answer: the system's own dialog asks instead, and an error says that neither could.
	ApproveEnd(ctx context.Context, question access.Confirmation, changes <-chan access.EndChange) (bool, error)
	// Front brings the window of the question that is asked now to the front, and says whether there is one. It answers nothing.
	Front() bool
}

// FrontOf is what brings the open question of presenter to the front, and nil in a build that has no window to ask in.
func FrontOf(presenter Presenter) func() bool {
	if presenter == nil {
		return nil
	}
	return presenter.Front
}
