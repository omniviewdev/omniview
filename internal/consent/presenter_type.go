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
	// Front brings the window of a question to the front, by the id of its [access.Confirmation], when it is the one that is asked now, and else says whether another
	// one is. It answers nothing.
	Front(question string) (shown, another bool)
}

// FrontOf is what brings a question of presenter to the front, and nil in a build that has no window to ask in.
func FrontOf(presenter Presenter) func(question string) (shown, another bool) {
	if presenter == nil {
		return nil
	}
	return presenter.Front
}
