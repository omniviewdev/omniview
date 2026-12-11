package mcprelay

import (
	"github.com/omniviewdev/omniview/backend/pkg/derived"
	hostlogs "github.com/omniviewdev/omniview/backend/pkg/plugin/logs"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource/graph"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	sdkmetric "github.com/omniviewdev/plugin-sdk/pkg/v1/metric"
)

// ResourceRecord is a host record with what the host derived of it: every
// host and plugin fact, and the identity rules resolve for it. A record the
// derived store holds (a window reads it) carries inherited and release
// identities too; any other record is resolved from its own facts.
type ResourceRecord struct {
	resource.HostRecord
	Derived *derived.EntityFacts `json:"derived,omitempty"`
}

// describeRecords pairs records with what the store derived of them, in one
// bounded store read. Plugin facts that do not match the type's declaration
// are not read.
func describeRecords(reader ResourceFactsReader, descriptor resourcev2.ResourceType, records []resource.HostRecord) []ResourceRecord {
	out := make([]ResourceRecord, len(records))
	for i := range records {
		out[i].HostRecord = records[i]
	}
	if reader == nil || len(records) == 0 {
		return out
	}
	inputs := make([]derived.DescribeInput, len(records))
	for i := range records {
		record := records[i].Record
		if facts := records[i].PluginFacts(); facts != nil && resourcev2.ValidateDerivedFacts(descriptor, *facts) == nil {
			record.Derived = facts
		}
		inputs[i] = derived.DescribeInput{AddressKey: records[i].HeldFactsKey(), Route: records[i].Route, Record: &record}
	}
	for i, facts := range reader.Describe(inputs) {
		out[i].Derived = facts
	}
	return out
}

// ResourceOperationResult adds host route provenance without rewriting native
// records, canonical scalar tags, source revisions or coverage claims.
type ResourceOperationResult struct {
	Operation  string                        `json:"operation"`
	Route      resourcev2.AccessRoute        `json:"route"`
	TypeTarget *resourcev2.TypeActionTarget  `json:"typeTarget,omitempty"`
	Reference  *resourcev2.ResourceReference `json:"reference,omitempty"`
	Action     string                        `json:"action,omitempty"`
	Record     *resourcev2.Record            `json:"record,omitempty"`
	Value      *resourcev2.Value             `json:"value,omitempty"`
}

type ResourceLogsResult struct {
	Route     resourcev2.AccessRoute       `json:"route"`
	Reference resourcev2.ResourceReference `json:"reference"`
	Logs      *hostlogs.HeadlessResult     `json:"logs"`
}
type ResourceScopeValuesResult struct {
	Route     resourcev2.AccessRoute `json:"route"`
	Dimension string                 `json:"dimension"`
	Values    []string               `json:"values"`
}

type ResourceEventsResult struct {
	Route     resourcev2.AccessRoute       `json:"route"`
	Reference resourcev2.ResourceReference `json:"reference"`
	Events    []resourcev2.ResourceEvent   `json:"events"`
}

type ResourceHealthResult struct {
	Route     resourcev2.AccessRoute       `json:"route"`
	Reference resourcev2.ResourceReference `json:"reference"`
	Health    *resourcev2.ResourceHealth   `json:"health"`
}

type ResourceRelatedResult struct {
	Route     resourcev2.AccessRoute       `json:"route"`
	Reference resourcev2.ResourceReference `json:"reference"`
	Edges     []graph.GraphEdge            `json:"edges"`
	Truncated bool                         `json:"truncated"`
}

type ResourceMetricsResult struct {
	Route     resourcev2.AccessRoute       `json:"route"`
	Reference resourcev2.ResourceReference `json:"reference"`
	Results   []sdkmetric.MetricResult     `json:"results"`
}
