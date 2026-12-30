package quit

import (
	"context"
	"sync/atomic"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/internal/consent"
)

// countedQuestions counts the questions that are open, for a quit that would end them unanswered.
type countedQuestions struct {
	consent.Presenter
	open atomic.Int32
}

// CountQuestions has the questions asked of presenter counted. A build with no window to ask in has none, and none open.
func CountQuestions(presenter consent.Presenter) (consent.Presenter, func() int) {
	if presenter == nil {
		return nil, func() int { return 0 }
	}
	counted := &countedQuestions{Presenter: presenter, open: atomic.Int32{}}
	return counted, counted.count
}

func (c *countedQuestions) Approve(ctx context.Context, question access.Confirmation) (bool, error) {
	c.open.Add(1)
	defer c.open.Add(-1)
	//nolint:wrapcheck // The presenter's own error, which its callers read.
	return c.Presenter.Approve(ctx, question)
}

func (c *countedQuestions) count() int { return int(c.open.Load()) }
