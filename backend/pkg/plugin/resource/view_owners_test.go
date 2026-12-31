package resource

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// An arm can join while the owner of a window is retired, also from a hook: the hooks run without the lock. The arm that joins then is told of
// the next owner.
func TestAnArmJoinsWhileAnOwnerIsRetired(t *testing.T) {
	var owners viewOwners
	var first, second []string
	owners.join(viewOwnerHooks{retire: func(owner string) {
		first = append(first, owner)
		if len(first) == 1 {
			owners.join(viewOwnerHooks{retire: func(owner string) { second = append(second, owner) }})
		}
	}})
	owners.retire("one")
	owners.retire("two")
	require.Equal(t, []string{"one", "two"}, first)
	require.Equal(t, []string{"two"}, second)
}
