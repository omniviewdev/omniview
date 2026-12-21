package logsv2

import (
	"reflect"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The tail of a headless read is bounded by the limits table of agentout. Each row names the
// number the controller had before the table (headlessDefaultTail, headlessMaxTail).
func TestTheTailOfAHeadlessReadIsTheNumbersItWasBeforeTheTable(t *testing.T) {
	for _, row := range []struct {
		site   string
		asked  int64
		before int64
	}{
		{"no tail (headlessDefaultTail)", 0, 200},
		{"the most (headlessMaxTail)", 5000, 5000},
	} {
		t.Run(row.site, func(t *testing.T) {
			h := newHost(t)
			request := aHeadlessRequest()
			request.TailLines = row.asked

			_, err := h.readsLines(request)

			require.NoError(t, err)
			assert.Equal(t, row.before, h.createdWith().Options.TailBudget)
		})
	}

	for _, asked := range []int64{5001, -1} {
		t.Run("refused "+strconv.FormatInt(asked, 10), func(t *testing.T) {
			h := newHost(t)
			h.startPlugin()
			request := aHeadlessRequest()
			request.TailLines = asked

			_, err := h.reads(request)

			assert.Equal(t, "INVALID_REQUEST", resourcev2.ErrorCode(err))
			assert.EqualError(t, err, resourcev2.NewError("INVALID_REQUEST", "Tail must be between 1 and 5000 lines.").Error())
		})
	}
}

// The signature of ReadResourceLogs has no integer parameter, and the request has one integer
// field, the tail that is asked. This pins those two shapes and nothing more: the boundary test
// above shows what the tail is bounded by.
func TestReadResourceLogsHasNoIntegerParameterAndTheRequestHasOneIntegerField(t *testing.T) {
	method, ok := reflect.TypeOf((*Controller)(nil)).Elem().MethodByName("ReadResourceLogs")
	require.True(t, ok)
	for i := range method.Type.NumIn() {
		assert.False(t, isNumber(method.Type.In(i)), "parameter %d", i)
	}
	var numbers []string
	for field := range reflect.TypeFor[HeadlessRequest]().Fields() {
		if isNumber(field.Type) {
			numbers = append(numbers, field.Name)
		}
	}
	assert.Equal(t, []string{"TailLines"}, numbers)
}

// isNumber is true of the signed and unsigned integer kinds, which the reflect package numbers in one run.
func isNumber(typ reflect.Type) bool {
	return typ.Kind() >= reflect.Int && typ.Kind() <= reflect.Uint64
}
