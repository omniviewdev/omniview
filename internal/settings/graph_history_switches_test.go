package categories

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/plugin-sdk/settings"
)

// readCounter is a provider that counts how many times the settings were read.
type readCounter struct {
	settings.Provider
	reads int
}

func (c *readCounter) GetString(id string) (string, error) {
	c.reads++
	return c.Provider.GetString(id)
}

func (c *readCounter) GetBool(id string) (bool, error) {
	c.reads++
	return c.Provider.GetBool(id)
}

// The cost of asking about a connection is not the cost of reading the settings: a caller that asks about hundreds of them, as a read of the host environment does, reads the
// settings once.
func TestGraphHistorySwitchesReadTheSettingsOnceWhateverNumberOfConnectionsAreAskedAbout(t *testing.T) {
	provider := &readCounter{Provider: newGraphHistoryProvider()}
	require.NoError(t, provider.SetSetting(graphHistoryExcludedID, graphHistoryDevList))

	provider.reads = 0
	switches := ReadGraphHistorySwitches(provider)
	reading := provider.reads
	for i := range 500 {
		assert.True(t, switches.Enabled("kubernetes", fmt.Sprintf("cluster-%d", i)))
	}

	assert.Positive(t, reading)
	assert.LessOrEqual(t, reading, 3, "the first switch, the mode and the one list the mode uses")
	assert.Equal(t, reading, provider.reads, "and asking about a connection reads nothing")
	assert.False(t, switches.Enabled("kubernetes", "kind-dev"), "the connection that was left out is not recorded")
	assert.True(t, switches.Enabled("kubernetes", "kind-prod"))
	assert.False(t, switches.Enabled("kubernetes", ""), "and a connection that no plugin can have is not")

	require.NoError(t, provider.SetSetting(graphHistoryExcludedID, "[]"))
	assert.False(t, switches.Enabled("kubernetes", "kind-dev"), "the switches are as old as the reading: a change is seen by the next reading")
	assert.True(t, ReadGraphHistorySwitches(provider).Enabled("kubernetes", "kind-dev"))
}

func TestGraphHistorySwitchesFollowTheModeAndTheFirstSwitchAsTheReaderDoes(t *testing.T) {
	provider := newGraphHistoryProvider()
	reader := NewGraphHistoryReader(provider)
	require.NoError(t, provider.SetSetting(graphHistoryRecordID, string(GraphHistoryRecordChosen)))
	require.NoError(t, provider.SetSetting(graphHistoryConnectionsID, graphHistoryDevList))

	recording := reader.Recording()

	assert.True(t, recording("kubernetes", "kind-dev"), "chosen: only the connections of the list are recorded")
	assert.False(t, recording("kubernetes", "kind-prod"))
	assert.Equal(t, reader.Enabled("kubernetes", "kind-dev"), recording("kubernetes", "kind-dev"))

	require.NoError(t, provider.SetSetting(graphHistoryEnabledID, false))
	assert.False(t, ReadGraphHistorySwitches(provider).Enabled("kubernetes", "kind-dev"), "a history that is off records nothing")
}
