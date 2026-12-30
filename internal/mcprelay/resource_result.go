package mcprelay

import (
	"github.com/omniviewdev/omniview/backend/pkg/derived"
	hostlogs "github.com/omniviewdev/omniview/backend/pkg/plugin/logs"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	sdkmetric "github.com/omniviewdev/plugin-sdk/pkg/v1/metric"
)

// ResourceRecord is a host record with what the host derived of it: every
// host and plugin fact, and the identity rules resolve for it. A record the
// derived store holds (a window reads it) carries inherited and release
// identities too; any other record is resolved from its own facts.
type ResourceRecord struct {
	viewdata.HostRecord
	Derived *derived.EntityFacts `json:"derived,omitempty"`
	// LeftOut says, of a record of a list that is named alone, why its values are not here.
	LeftOut string `json:"leftOut,omitempty"`
}

// describeRecords makes the records that leave for an agent: it pairs them with what the store derived of them, in one
// bounded store read. Plugin facts that do not match the type's declaration are not read. A record of a type whose values
// agents may not read leaves with no value: its names only, and nothing derived of it.
func describeRecords(reader ResourceFactsReader, descriptor resourcev2.ResourceType, records []viewdata.HostRecord) []ResourceRecord {
	out := make([]ResourceRecord, len(records))
	for i := range records {
		out[i].HostRecord = records[i]
	}
	if withholdsValues(&descriptor) {
		for i := range records {
			held := &records[i]
			out[i].HostRecord = viewdata.NewHostRecord(held.Key, held.AddressKey, held.TargetID, withheldRecord(held.Record), held.Route, nil)
		}
		return out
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
		inputs[i] = derived.DescribeInput{AddressKey: records[i].AddressKey, Record: &record}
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
	// Withheld says that the values of the answer are not shown, and why.
	Withheld string `json:"withheld,omitempty"`
}

// The results of a read that has a list say, in the member Cut, when the reply left some of the list out (see reply.go).
type ResourceLogsResult struct {
	Route     resourcev2.AccessRoute       `json:"route"`
	Reference resourcev2.ResourceReference `json:"reference"`
	Logs      *hostlogs.HeadlessResult     `json:"logs"`
	Cut       *cutNotice                   `json:"cut,omitempty"`
}
type ResourceScopeValuesResult struct {
	Route     resourcev2.AccessRoute `json:"route"`
	Dimension string                 `json:"dimension"`
	Values    []string               `json:"values"`
	Cut       *cutNotice             `json:"cut,omitempty"`
}

type ResourceEventsResult struct {
	Route     resourcev2.AccessRoute       `json:"route"`
	Reference resourcev2.ResourceReference `json:"reference"`
	Events    []resourcev2.ResourceEvent   `json:"events"`
	// More says that the source has events that are not here.
	More string     `json:"more,omitempty"`
	Cut  *cutNotice `json:"cut,omitempty"`
}

type ResourceHealthResult struct {
	Route     resourcev2.AccessRoute       `json:"route"`
	Reference resourcev2.ResourceReference `json:"reference"`
	Health    *resourcev2.ResourceHealth   `json:"health"`
}

type ResourceMetricsResult struct {
	Route     resourcev2.AccessRoute       `json:"route"`
	Reference resourcev2.ResourceReference `json:"reference"`
	Results   []sdkmetric.MetricResult     `json:"results"`
	Cut       *cutNotice                   `json:"cut,omitempty"`
}
