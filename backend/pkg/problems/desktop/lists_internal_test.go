package desktop

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

// The lists of a window that is gone take none of the room of the others.
func TestAWindowThatIsGoneLeavesNoList(t *testing.T) {
	var held lists
	gone, stays := invocation.NewScope(invocation.KindWindow), invocation.NewScope(invocation.KindWindow)
	held.of(gone, &searchRequest{AsOf: 1})
	kept := held.of(stays, &searchRequest{AsOf: 1})

	held.drop(gone)

	assert.Len(t, held.held, 1)
	assert.Same(t, kept, held.of(stays, &searchRequest{AsOf: 1}))
}
