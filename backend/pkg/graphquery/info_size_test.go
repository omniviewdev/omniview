package graphquery

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// What a window learns of how much the history holds of a connection is what the history says of the environments the connection reads, against the caps it keeps for them.

func infoOfConnection() InfoRequest {
	return InfoRequest{PluginID: "kubernetes", Route: resourcev2.AccessRoute{Connection: "c1"}}
}

// usageIn is what the history says of one environment.
func usageIn(t *testing.T, f *fixture, environment graphhistory.Environment) graphhistory.EnvironmentUsage {
	t.Helper()
	info, err := f.ref.Info(f.ctx)
	require.NoError(t, err)
	for _, usage := range info.Environments {
		if usage.Environment == environment {
			return usage
		}
	}
	t.Fatalf("the history does not list the environment %q", environment)
	return graphhistory.EnvironmentUsage{}
}

func TestInfoTellsHowMuchTheHistoryHoldsOfTheEnvironmentsAConnectionReadsAndNoOtherOnes(t *testing.T) {
	f := newFixture(t, false)
	require.NoError(t, f.ref.SetCap(f.ctx, graphhistory.CapRequest{Environment: f.env, Bytes: 1 << 30}))
	require.NoError(t, f.ref.SetCap(f.ctx, graphhistory.CapRequest{Environment: f.other, Bytes: 1 << 20}))
	own, other := usageIn(t, f, f.env), usageIn(t, f, f.other)
	require.NotZero(t, own.UsedBytes)
	require.NotZero(t, other.UsedBytes)

	info, err := f.hub.Info(f.ctx, f.principal, infoOfConnection(), WithSize())

	require.NoError(t, err)
	assert.Equal(t, Size{UsedBytes: own.UsedBytes, CapBytes: 1 << 30, OverCap: false}, info.Size, "the environment of the connection, with its cap, and not the other that the history holds")
}

func TestInfoSaysWhenWhatIsLeftOfAnEnvironmentIsLiveStateThatItsCapCannotReach(t *testing.T) {
	f := newFixture(t, false)

	require.NoError(t, f.ref.SetCap(f.ctx, graphhistory.CapRequest{Environment: f.env, Bytes: 1}))
	info, err := f.hub.Info(f.ctx, f.principal, infoOfConnection(), WithSize())

	require.NoError(t, err)
	assert.Equal(t, usageIn(t, f, f.env).UsedBytes, info.Size.UsedBytes)
	assert.Equal(t, int64(1), info.Size.CapBytes)
	assert.True(t, info.Size.OverCap, "the live state of the connection is more than its cap, and no cap deletes it")
}

func TestInfoSaysNoCapForAConnectionWhoseEnvironmentHasNone(t *testing.T) {
	f := newFixture(t, false)

	info, err := f.hub.Info(f.ctx, f.principal, infoOfConnection(), WithSize())

	require.NoError(t, err)
	assert.Equal(t, Size{UsedBytes: usageIn(t, f, f.env).UsedBytes, CapBytes: 0, OverCap: false}, info.Size)
}

func TestInfoTellsNoSizeToACallThatDoesNotAskForIt(t *testing.T) {
	f := newFixture(t, true)
	require.NoError(t, f.ref.SetCap(f.ctx, graphhistory.CapRequest{Environment: f.env, Bytes: 1 << 30}))

	info, err := f.hub.Info(f.ctx, f.principal, infoOfConnection())

	require.NoError(t, err)
	assert.Equal(t, Size{UsedBytes: 0, CapBytes: 0, OverCap: false}, info.Size, "a size counts what is recorded of populations that the caller may not read, so it is told only when the host asks for it")
}

func TestInfoOfNoConnectionTellsNoSize(t *testing.T) {
	f := newFixture(t, false)

	info, err := f.hub.Info(f.ctx, f.principal, InfoRequest{PluginID: "", Route: resourcev2.AccessRoute{Connection: ""}}, WithSize())

	require.NoError(t, err)
	assert.Equal(t, Size{UsedBytes: 0, CapBytes: 0, OverCap: false}, info.Size)
}
