package derived

import (
	"hash/maphash"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// Two sets of the same facts are one to a hash, though they are two in memory.
func TestTheHashOfFactsIsOfWhatTheyHold(t *testing.T) {
	seed := maphash.MakeSeed()
	sum := func(phase string) uint64 {
		set, err := NewFactSet(&resourcev2.DerivedFacts{Facts: map[string]resourcev2.FactValue{"phase": resourcev2.StringFact(phase)}}, nil)
		require.NoError(t, err)
		var h maphash.Hash
		h.SetSeed(seed)
		set.Hash(&h)
		return h.Sum64()
	}
	assert.Equal(t, sum("Running"), sum("Running"))
	assert.NotEqual(t, sum("Running"), sum("Failed"))
}
