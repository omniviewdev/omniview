package logs

import (
	"context"
	"reflect"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	sdkresource "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	sdklogs "github.com/omniviewdev/plugin-sdk/pkg/v1/logs"
)

func headlessOptions(tail int64) sdklogs.CreateSessionOptions {
	return sdklogs.CreateSessionOptions{
		ResourceKey: "pod", ResourceID: "pod", Route: &sdkresource.AccessRoute{Connection: "route"},
		Reference: &sdkresource.ResourceReference{Address: sdkresource.ResourceAddress{Provider: "provider", Authority: "authority", Type: "pod", ID: "pod", Scope: []sdkresource.ScopeEntry{}}},
		Options:   sdklogs.LogSessionOptions{TailLines: tail},
	}
}

// The tail of a headless read is bounded by the limits table of agentout. Each row names the
// number the controller had before the table: the literals 200 and 5000.
func TestTheTailOfAHeadlessReadIsTheNumbersItWasBeforeTheTable(t *testing.T) {
	admit := func(ctx context.Context, _, _ string, _ sdkresource.AccessRoute, _ sdkresource.ResourceReference) (context.Context, error) {
		return ctx, nil
	}
	for _, row := range []struct {
		site   string
		asked  int64
		before int64
	}{
		{"no tail (the literal 200)", 0, 200},
		{"the most (the literal 5000)", 5000, 5000},
	} {
		t.Run(row.site, func(t *testing.T) {
			ctrl := &controller{clients: make(map[string]Provider)}
			provider := &headlessSourceProvider{controller: ctrl, closed: make(chan struct{})}
			ctrl.clients["plugin"] = provider
			ctrl.referenceAdmitter = admit

			_, err := ctrl.ReadResourceLogs(context.Background(), "plugin", headlessOptions(row.asked))

			require.NoError(t, err)
			assert.Equal(t, row.before, provider.tail)
		})
	}
	for _, asked := range []int64{5001, -1} {
		t.Run("refused "+strconv.FormatInt(asked, 10), func(t *testing.T) {
			ctrl := &controller{clients: make(map[string]Provider)}
			provider := &headlessSourceProvider{controller: ctrl, closed: make(chan struct{})}
			ctrl.clients["plugin"] = provider
			ctrl.referenceAdmitter = admit

			_, err := ctrl.ReadResourceLogs(context.Background(), "plugin", headlessOptions(asked))

			require.ErrorContains(t, err, "Tail must be between 1 and 5000 lines.")
			assert.Zero(t, provider.tail, "nothing reached the plugin")
		})
	}
}

// A limit is a constant of the table. The controller takes no number from its caller to say how
// much a read may be asked for.
func TestNoLimitOfAHeadlessReadIsAParameterOfTheController(t *testing.T) {
	method, ok := reflect.TypeOf((*Controller)(nil)).Elem().MethodByName("ReadResourceLogs")
	require.True(t, ok)
	for i := range method.Type.NumIn() {
		kind := method.Type.In(i).Kind()
		// The signed and unsigned integer kinds are one run in the reflect package.
		assert.False(t, kind >= reflect.Int && kind <= reflect.Uint64, "parameter %d is a number", i)
	}
}
