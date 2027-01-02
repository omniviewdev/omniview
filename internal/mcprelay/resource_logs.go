package mcprelay

import (
	"context"

	"github.com/omniviewdev/omniview/backend/pkg/derived"
	hostmetric "github.com/omniviewdev/omniview/backend/pkg/plugin/metric"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
	sdkmetric "github.com/omniviewdev/plugin-sdk/pkg/v1/metric"
)

// ResourceLogsReader reads finite logs of resources with the original invocation principal. [SignalLogs] implements it.
type ResourceLogsReader interface {
	// LogSignals are the logs signals of the connection that its own plugin serves, in the order of its catalog.
	LogSignals(ctx context.Context, pluginID string, route resourcev2.AccessRoute) ([]signals.Descriptor, error)
	ReadResourceLogs(ctx context.Context, pluginID string, request ResourceLogsRequest) (*ResourceLogs, error)
}

// ResourceMetricsReader answers finite reference-bound metric queries with the
// original invocation principal. The host metric controller implements it.
type ResourceMetricsReader interface {
	ReadResourceMetrics(context.Context, string, sdkmetric.QueryRequest) (*sdkmetric.QueryResponse, error)
	GetProvidersForResource(string) []hostmetric.MetricProviderSummary
}

// ResourceReaders are the optional host read lanes advertised beside the catalog.
type ResourceReaders struct {
	Logs    ResourceLogsReader
	Metrics ResourceMetricsReader
	Facts   ResourceFactsReader
}

// ResourceFactsReader describes what the host derived of the records a read
// returns, from the derived store alone: it never calls a plugin.
type ResourceFactsReader interface {
	Describe([]derived.DescribeInput) []*derived.EntityFacts
}
