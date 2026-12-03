package keycustody

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// What deletes a key on the strength of a file in a state root asks this first, and the answer must be no for every custody that is not
// known to keep its keys under the root: the keystores that are to come, and a kind that nothing knows.
func TestOnlyTheDevelopmentFileCustodyKeepsItsKeysUnderItsStateRoot(t *testing.T) {
	assert.True(t, PrivateToStateRoot(KindDevelopmentFile))
	assert.True(t, PrivateToStateRoot((&DevelopmentFile{root: nil}).Kind()), "the kind of the custody that does")
	for _, kind := range []Kind{
		KindUnavailable, Unavailable{}.Kind(), "macos-keychain", "windows-credential-manager", "linux-secret-service",
		"a-custody-that-does-not-exist-yet", "development-file-2", "",
	} {
		assert.False(t, PrivateToStateRoot(kind), "%q is shared with other state roots until it is said not to be", kind)
	}
}
