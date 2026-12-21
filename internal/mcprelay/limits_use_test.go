package mcprelay

import (
	"reflect"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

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

// acceptedUpTo is the greatest n at or below ceiling that accept takes, found by asking at
// before and at before+1: it is before when the first is taken and the second is refused. Any
// other outcome is reported as -1, which equals no limit.
func acceptedUpTo(t *testing.T, before int, accept func(n int) error) int {
	t.Helper()
	if err := accept(before); err != nil {
		t.Logf("%d is refused: %v", before, err)
		return -1
	}
	if err := accept(before + 1); err == nil {
		t.Logf("%d is accepted", before+1)
		return -1
	}
	return before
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
			return int(service.eventLimit)
		}},
		{"events, the most (eventLimitMax), at the call", 256, func(t *testing.T) int {
			return acceptedUpTo(t, 256, func(n int) error { return eventsWith(map[string]any{"limit": n}) })
		}},
		{"events, the most (eventLimitMax), in the schema", 256, schemaMaximum(events, "limit")},
		{"list, no limit (the literal 200 of collectResources)", 200, func(t *testing.T) int {
			value, err := laneCall(t, ctrl, list, map[string]any{})
			require.NoError(t, err)
			collection, ok := value.(ResourceCollection)
			require.True(t, ok)
			return len(collection.Records)
		}},
		{"list, the most (resourceCollectionLimit), at the call", 500, func(t *testing.T) int {
			return acceptedUpTo(t, 500, func(n int) error {
				_, err := laneCall(t, ctrl, list, map[string]any{"limit": n})
				return err
			})
		}},
		{"list, the most (resourceCollectionLimit), in the schema", 500, schemaMaximum(list, "limit")},
		{"logs, the most (resourceLogTailMax), in the schema", 5000, schemaMaximum(logsTool, "tailLines")},
		{"metrics, the most points (metricMaxPoints)", 10000, func(t *testing.T) int {
			return acceptedUpTo(t, 10000, metricWindow)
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
	require.ErrorContains(t, err, "Event limit must be between 1 and 256.")

	_, err = laneCall(t, ctrl, list, map[string]any{"limit": 501})
	require.EqualError(t, err, "resource limit exceeds 500")
}

// A limit is a constant of the table, so nothing a caller passes moves it. The relay's resource
// read takes no number besides the arguments of the call, and the numbers of the arguments are
// the ones the limits bound.
func TestNoLimitIsAParameterOfTheRelaysResourceReads(t *testing.T) {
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
