package viewdata

import (
	"github.com/omniviewdev/omniview/backend/pkg/derived"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// HostRecord is a record as the host hands it out: one resource, as a source session, a get or a query gave it, with the route it was read through. These host envelopes add
// acquisition membership, never a second resource identity. Source cursors remain native cursors, not host query continuations. Visuals are the resource's non-default visual
// bindings when it is emitted. The plugin's derived facts stay off the envelope (up to 512 KiB of release membership a window never reads): windows get visuals, backend consumers
// describe the record through the derived store with PluginFacts.
type HostRecord struct {
	Key        string                 `json:"key"`
	AddressKey string                 `json:"addressKey"`
	TargetID   string                 `json:"targetId"`
	Record     resourcev2.Record      `json:"record"`
	Route      resourcev2.AccessRoute `json:"route"`
	Visuals    *derived.Visuals       `json:"visuals,omitempty"`
	facts      *resourcev2.DerivedFacts
}

// NewHostRecord is the record of the key and address key, as the target read it. The facts are the derived facts the plugin returned with it, kept off the envelope: PluginFacts
// returns them.
func NewHostRecord(key, addressKey, targetID string, record resourcev2.Record, route resourcev2.AccessRoute, facts *resourcev2.DerivedFacts) HostRecord {
	return HostRecord{Key: key, AddressKey: addressKey, TargetID: targetID, Record: record, Route: route, Visuals: nil, facts: facts}
}

// PluginFacts is the derived facts the plugin returned with the record, not
// checked against the type's declaration; nil when it returned none.
func (r *HostRecord) PluginFacts() *resourcev2.DerivedFacts { return r.facts }
