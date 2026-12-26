package mcprelay

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

// A catalog past what the host compares for equality retires the proof of its actions at each public read, and the fill
// makes one for each connection that comes up. A yes to a question that is open over such a read holds.
func TestAYesHoldsOverAFillReadOfACatalogThatIsTooLargeToCompare(t *testing.T) {
	h, object, write := newPinnedHarness(t)
	object.set("one", "7", nil)
	object.catalogMu.Lock()
	object.revision, object.displayName = "two", strings.Repeat("x", 3<<20)
	object.catalogMu.Unlock()
	h.relay.resync()
	h.relay.Catalog().Wait()
	reads := func() int {
		object.catalogMu.Lock()
		defer object.catalogMu.Unlock()
		return object.catalogCalls
	}

	done := write("delete", map[string]any{})
	shown := exactQuestion(t, h, done)
	before := reads()
	_, err := h.relay.connections.StartConnection(invocation.HostContext(t.Context()), "alpha", "route-b")
	require.NoError(t, err)
	h.relay.resync()
	h.relay.Catalog().Wait()
	require.Greater(t, reads(), before+1, "the fill read the catalogs again")
	require.NoError(t, shown.ctx.Err(), "the question stands")

	shown.decide <- true
	reply := receiveRelay(t, done)
	said, failed := toolText(t, reply.result, reply.err)
	require.False(t, failed, said)
	require.Len(t, object.written(), 1)
}
