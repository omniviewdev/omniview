package mcprelay

import (
	"context"

	"github.com/omniviewdev/omniview/backend/pkg/derived"
	hostlogs "github.com/omniviewdev/omniview/backend/pkg/plugin/logs"
	logsv2 "github.com/omniviewdev/omniview/backend/pkg/plugin/logsv2"
	hostmetric "github.com/omniviewdev/omniview/backend/pkg/plugin/metric"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource/graph"
	sdklogs "github.com/omniviewdev/plugin-sdk/pkg/v1/logs"
	sdkmetric "github.com/omniviewdev/plugin-sdk/pkg/v1/metric"
	sdklogsv2 "github.com/omniviewdev/plugin-sdk/pkg/v2/logs"
)

// ResourceLogsReader consumes finite resource logs with the original invocation
// principal. The existing host logs controller implements this interface.
type ResourceLogsReader interface {
	ReadResourceLogs(context.Context, string, sdklogs.CreateSessionOptions) (*hostlogs.HeadlessResult, error)
}

// ResourceLogsV2Reader consumes finite resource logs through log contract v2 with the original invocation
// principal, and answers in the output shape of ResourceLogsReader. The host's v2 logs controller implements it.
// A plugin that it holds (HasPlugin) is read through it only: the logs tool of such a plugin is bound to this
// reader, and never to a ResourceLogsReader.
type ResourceLogsV2Reader interface {
	HasPlugin(pluginID string) bool
	GetSupportedResources(pluginID string) []sdklogsv2.ResourceInfo
	ReadResourceLogs(context.Context, string, logsv2.HeadlessRequest) (*hostlogs.HeadlessResult, error)
}

// ResourceMetricsReader answers finite reference-bound metric queries with the
// original invocation principal. The host metric controller implements it.
type ResourceMetricsReader interface {
	ReadResourceMetrics(context.Context, string, sdkmetric.QueryRequest) (*sdkmetric.QueryResponse, error)
	GetProvidersForResource(string) []hostmetric.MetricProviderSummary
}

// ResourceGraphReader reads bounded demanded relationships with the original
// invocation principal. The host graph service implements it.
type ResourceGraphReader interface {
	GetRelated(context.Context, graph.RelatedRequest) (graph.RelatedResult, error)
}

// ResourceReaders are the optional host read lanes advertised beside the catalog.
type ResourceReaders struct {
	Logs    ResourceLogsReader
	LogsV2  ResourceLogsV2Reader
	Metrics ResourceMetricsReader
	Graph   ResourceGraphReader
	Facts   ResourceFactsReader
}

// ResourceFactsReader describes what the host derived of the records a read
// returns, from the derived store alone: it never calls a plugin.
type ResourceFactsReader interface {
	Describe([]derived.DescribeInput) []*derived.EntityFacts
}
