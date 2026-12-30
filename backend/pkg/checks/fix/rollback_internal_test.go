package fix

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
)

type judgedAs struct {
	Judger
	judgement checks.Judgement
}

func (j judgedAs) Judge(context.Context, string, string, string) (checks.Judgement, error) {
	return j.judgement, nil
}

// No fix is offered for an object with no incarnation, so no caller reaches this: two objects that have none are not
// told apart, and nothing is written over either.
func TestAFixThatWasBoundToNoIncarnationIsNotUndone(t *testing.T) {
	c := &Coordinator{judge: judgedAs{judgement: checks.Judgement{State: checks.JudgeClear}}}

	_, err := c.same(t.Context(), Finding{}, bound{}, "")

	require.Error(t, err)
}
