package mcprelay

import (
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	sdkmetric "github.com/omniviewdev/plugin-sdk/pkg/v1/metric"
)

// limitSite is one place where the relay applies a limit of the table in agentout/limits.go.
// before is the number the site had when the limit was its own constant or literal, and
// effective is what the site does now, measured from outside the code that holds the number.
type limitSite struct {
	site      string
	before    int
	effective func(t *testing.T) int
}

// refusal is what a call over a limit answers: the class of the error and its exact text.
type refusal struct {
	code    string
	message string
}

func refusalOf(err error) refusal {
	return refusal{code: resourcev2.ErrorCode(err), message: err.Error()}
}

// acceptedUpTo asks at before and at before+1: it answers before when the first is taken and the
// second is refused with exactly the refusal. Any other outcome is reported as -1, which equals
// no limit.
func acceptedUpTo(t *testing.T, before int, want refusal, accept func(n int) error) int {
	t.Helper()
	if err := accept(before); err != nil {
		t.Logf("%d is refused: %v", before, err)
		return -1
	}
	err := accept(before + 1)
	if err == nil {
		t.Logf("%d is accepted", before+1)
		return -1
	}
	if got := resourcev2.ErrorCode(err); got != want.code {
		t.Logf("%d is refused with class %q, want %q", before+1, got, want.code)
		return -1
	}
	if err.Error() != want.message {
		t.Logf("%d is refused with %q, want %q", before+1, err.Error(), want.message)
		return -1
	}
	return before
}

// listWith lists the records of a route's list tool and gives up the continuation the call opens,
// which the process keeps for five minutes and holds in at most 128 places.
func listWith(t *testing.T, service resource.Service, list ToolInfo, arguments map[string]any) (ResourceCollection, error) {
	t.Helper()
	value, err := laneCall(t, service, list, arguments)
	if err != nil {
		return ResourceCollection{}, err
	}
	collection, ok := value.(ResourceCollection)
	require.True(t, ok)
	if collection.Continuation != nil {
		token := *collection.Continuation
		t.Cleanup(func() {
			resourceCursors.Lock()
			defer resourceCursors.Unlock()
			if state, held := resourceCursors.entries[token]; held {
				delete(resourceCursors.entries, token)
				resourceCursors.bytes -= state.size
			}
		})
	}
	return collection, nil
}

func eventsRefusal() refusal {
	return refusalOf(resourcev2.NewError(codeInvalidRequest, "Event limit must be between 1 and 256."))
}

func listRefusal() refusal { return refusalOf(errors.New("resource limit exceeds 500")) }

func metricsRefusal() refusal {
	return refusalOf(resourcev2.NewError(codeInvalidRequest, "The time range has too many points for this step."))
}

func TestEveryLimitTheRelayAppliesIsTheNumberItWasBeforeTheTable(t *testing.T) {
	ctrl, source := generatedController(t)
	source.gets = true
	service := newLaneService(t, ctrl)
	metrics := &fakeMetricReader{response: &sdkmetric.QueryResponse{Success: true, Results: []sdkmetric.MetricResult{}}}
	v1, v2 := &fakeLogsV1{handlers: fixtureItemsV1(), result: aLogsResult()}, &fakeLogsV2{plugins: fixtureItemsV2(), result: aLogsResult()}
	tools := laneTools(t, service, ResourceReaders{Logs: v1, LogsV2: v2, Metrics: metrics})
	events := findGenerated(t, tools, "route-a", opGetResourceEvents)
	logsTool := findGenerated(t, tools, "route-a", "logs.CreateSession")
	metricTool := findGenerated(t, tools, "route-a", opMetricQuery)
	list := findGenerated(t, generatedTools(t, ctrl), "route-a", "resource.Enumerate")

	eventsWith := func(arguments map[string]any) error {
		arguments["reference"] = laneReference(events, "opaque/items")
		_, err := laneCall(t, service, events, arguments)
		return err
	}
	metricWindow := func(seconds int) error {
		start := time.Date(2026, 10, 30, 12, 0, 0, 0, time.UTC)
		_, err := laneCall(t, service, metricTool, map[string]any{
			"reference": laneReference(metricTool, "opaque/items"), "metricIDs": []string{"cpu"}, "shape": "timeseries", "stepSeconds": 1,
			"startTime": start.Format(time.RFC3339), "endTime": start.Add(time.Duration(seconds) * time.Second).Format(time.RFC3339),
		})
		return err
	}
	schemaMaximum := func(tool ToolInfo, argument string) func(*testing.T) int {
		return func(t *testing.T) int {
			maximum := schemaAt(t, tool.InputSchema, "properties", argument, "maximum")
			number, ok := maximum.(int)
			require.True(t, ok, "%T", maximum)
			return number
		}
	}

	sites := []limitSite{
		{"events, no limit (eventLimitDefault)", 50, func(t *testing.T) int {
			service.eventLimit = 0
			require.NoError(t, eventsWith(map[string]any{}))
			return int(service.eventLimit) - 1 // one more than is given is asked of the plugin
		}},
		{"events, the most (eventLimitMax), at the call", 256, func(t *testing.T) int {
			return acceptedUpTo(t, 256, eventsRefusal(), func(n int) error { return eventsWith(map[string]any{"limit": n}) })
		}},
		{"events, the most (eventLimitMax), in the schema", 256, schemaMaximum(events, "limit")},
		{"list, no limit (the literal 200 of collectResources)", 200, func(t *testing.T) int {
			collection, err := listWith(t, ctrl, list, map[string]any{})
			require.NoError(t, err)
			return len(collection.Records)
		}},
		{"list, the most (resourceCollectionLimit), at the call", 500, func(t *testing.T) int {
			return acceptedUpTo(t, 500, listRefusal(), func(n int) error {
				_, err := listWith(t, ctrl, list, map[string]any{"limit": n})
				return err
			})
		}},
		{"list, the most (resourceCollectionLimit), in the schema", 500, schemaMaximum(list, "limit")},
		{"logs, the most (resourceLogTailMax), in the schema", 5000, schemaMaximum(logsTool, "tailLines")},
		{"metrics, the most points (metricMaxPoints)", 10000, func(t *testing.T) int {
			return acceptedUpTo(t, 10000, metricsRefusal(), metricWindow)
		}},
	}
	for _, site := range sites {
		assert.Equal(t, site.before, site.effective(t), site.site)
	}
}

// The refusals say what they said before the table.
func TestTheRefusalsOfTheLimitsKeepTheirSentences(t *testing.T) {
	ctrl, source := generatedController(t)
	source.gets = true
	service := newLaneService(t, ctrl)
	tools := laneTools(t, service, ResourceReaders{})
	events := findGenerated(t, tools, "route-a", opGetResourceEvents)
	list := findGenerated(t, generatedTools(t, ctrl), "route-a", "resource.Enumerate")

	_, err := laneCall(t, service, events, map[string]any{"reference": laneReference(events, "opaque/items"), "limit": 257})
	require.Equal(t, codeInvalidRequest, resourcev2.ErrorCode(err))
	require.EqualError(t, err, eventsRefusal().message)

	_, err = listWith(t, ctrl, list, map[string]any{"limit": 501})
	require.EqualError(t, err, listRefusal().message)
}

// The signature of collectResources has no integer parameter, and the integer fields of the
// arguments of a call are the three that the limits bound. This pins those two shapes and nothing
// more: whether a read takes a limit from somewhere else is shown by the boundary tests above.
func TestCollectResourcesTakesNoIntegerParameterAndTheCallArgumentsHaveThreeIntegerFields(t *testing.T) {
	typ := reflect.TypeOf(collectResources)
	for i := range typ.NumIn() {
		assert.False(t, isNumberKind(typ.In(i)), "collectResources takes a number as parameter %d", i)
	}
	var numbers []string
	for field := range reflect.TypeFor[resourceArguments]().Fields() {
		if isNumberKind(field.Type) {
			numbers = append(numbers, field.Name)
		}
	}
	assert.ElementsMatch(t, []string{"Limit", "TailLines", "StepSeconds"}, numbers)
}

// isNumberKind is true of the signed and unsigned integer kinds, which the reflect package numbers in one run.
func isNumberKind(typ reflect.Type) bool {
	return typ.Kind() >= reflect.Int && typ.Kind() <= reflect.Uint64
}
