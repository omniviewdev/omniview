package toolcatalog

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// A consumer that projects only what was read of the source and of the families tells a generation that changed resource
// entries alone by its Reads and HostRead, which it shares with the generation before.
func TestAResourceOnlyGenerationKeepsReadsAndHostRead(t *testing.T) {
	source := newFakeSource()
	source.connect(fixturePlugin, []string{"c1"}, resourceType("widgets"))
	family := &fakeFamily{tools: []HostTool{hostFixture("omniview/graph.find.v1")}}
	b := newBuilder(t, source, family)
	b.Build(t.Context())
	b.Wait()
	built := b.Snapshot()

	release := held(t, b)
	// held builds once more before it takes the hold.
	base := built.Reads + 1
	filled := b.Snapshot()
	require.NotEmpty(t, resourceEntries(filled))
	require.Greater(t, filled.Generation, built.Generation+1)
	require.Equal(t, base, filled.Reads)

	release()
	b.Wait()
	dropped := b.Snapshot()
	require.Empty(t, resourceEntries(dropped))
	require.Greater(t, dropped.Generation, filled.Generation)
	require.Equal(t, filled.Reads, dropped.Reads)
	require.Equal(t, filled.HostRead, dropped.HostRead)

	family.set()
	changed := b.Snapshot()
	require.Greater(t, changed.HostRead, dropped.HostRead)
	b.Wait()
}
