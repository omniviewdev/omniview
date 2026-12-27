package signals

import (
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
)

// A read that is ended at the moment that it stops waiting for a lender has given up its hold already.
func TestAReadThatIsEndedGivesUpALendersDescriptionOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := &Hub{readers: map[*reader]bool{}, catalogs: map[access.Key]*description{}}
		key := lentKey("gamma")
		d := &description{key: key, refs: 1, done: make(chan struct{})}
		h.catalogs[key] = d
		r := newReader(t.Context(), invocationHost(), 0)
		r.catalogs[key], r.lent = d, map[access.Key]bool{key: true}

		require.NoError(t, h.boundLenders(r))

		require.Equal(t, 1, d.refs, "another read holds it")
	})
}
