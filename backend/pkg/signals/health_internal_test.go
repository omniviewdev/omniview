package signals

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/signals/hubtest"
)

// A job whose time ran out before its provider was asked, as when the computer slept, says nothing of the source.
func TestAJobThatNeverAskedSaysNothingOfItsSource(t *testing.T) {
	fake := hubtest.NewFake()
	h := newHub(t, hubtest.Providers{hubtest.Alpha: fake}, hubtest.Policy(nil))
	source := key(hubtest.Alpha, "c1")
	ctx, cancel := context.WithDeadline(t.Context(), time.Unix(0, 0))
	defer cancel()
	late := &job{
		key: source, provider: fake, ctx: ctx, cancel: cancel, deadline: time.Unix(0, 0),
		pairs: []*demand{{key: pairKey{partition: partition{owner: source, provider: source}}}},
	}

	h.run(late)

	require.Empty(t, fake.Calls())
	assert.Empty(t, h.health)
}
