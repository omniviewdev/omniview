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
	// One byte past the 2 MiB of text that the host compares a catalog by, in a member that no tool copies.
	object.revision, object.typeDescription = "two", strings.Repeat("x", 2<<20+1)
	object.catalogMu.Unlock()
	h.relay.resync()
	h.relay.Catalog().Wait()
	reads := func() int {
		object.catalogMu.Lock()
		defer object.catalogMu.Unlock()
		return int(object.catalogCalls.Load())
	}

	done := write("delete", map[string]any{})
	// The question and the reply are waited for, however long the catalog takes to read on the machine.
	var shown shownConsent
	select {
	case shown = <-h.presenter.shown:
	case reply := <-done:
		t.Fatalf("the call ended with no question: %v %v", reply.result, reply.err)
	}
	require.Equal(t, stageExact, shown.request.Stage)
	before := reads()
	_, err := h.relay.connections.StartConnection(invocation.HostContext(t.Context()), "alpha", "route-b")
	require.NoError(t, err)
	h.relay.resync()
	h.relay.Catalog().Wait()
	require.Greater(t, reads(), before+1, "the fill read the catalogs again")
	require.NoError(t, shown.ctx.Err(), "the question stands")

	shown.decide <- true
	reply := <-done
	said, failed := toolText(t, reply.result, reply.err)
	require.False(t, failed, said)
	require.Len(t, object.written(), 1)
}
