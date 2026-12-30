package viewdata

import (
	"github.com/omniviewdev/omniview/backend/pkg/derived"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// HostRecord is a record as the host holds it: one resource, as a source session, a get or a query gave it, with the route it was read through. These host envelopes add
// acquisition membership, never a second resource identity. Source cursors remain native cursors, not host query continuations. Visuals are the resource's non-default visual
// bindings when it is emitted. The plugin's derived facts stay off the envelope (up to 512 KiB of release membership a window never reads): windows get visuals, and the facts that a
// reader's projection names when a view tells it the record ([ViewRecord]); backend consumers describe the record through the derived store with PluginFacts.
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

// ViewRecord is one resource as a view tells its window. It is a [HostRecord] without what every record of one view repeats, and with what the reader asked of the record.
//
// The route and the label of the target are the view's. A view tells them once: in the answer to its open ([Opened]) and in the event that ends each of its snapshots ([Event]), and the
// runtime hands a page the record with both, as a page has always read it. A record that carried them repeated about 80 bytes of every row of a list. A record that a get or a page of an
// enumeration returns is a [ReadRecord] and keeps them: the caller of those named no view.
//
// The body is the one that the reader's projection takes ([Projection]): a reader that names fields is told those fields and no others, and the record says that its coverage is partial.
// DisplayName is what the plugin called the object, and is empty when it gave no name or the reader's projection does not take it ([Projection.TakesDisplayName]). Facts are the derived
// facts of the object that the projection names and its type declares, and no others: a reader that names none is told none, and a fact that the type does not declare is never told.
type ViewRecord struct {
	Key         string                   `json:"key"`
	AddressKey  string                   `json:"addressKey"`
	Record      PlainRecord              `json:"record"`
	Visuals     *derived.Visuals         `json:"visuals,omitempty"`
	DisplayName string                   `json:"displayName,omitempty"`
	Facts       map[string]derived.Value `json:"facts,omitempty"`
	// ProjectedFrom is the acquisition coverage kind before a field cut. Its reason and limited paths remain in Record.Coverage.
	ProjectedFrom string `json:"projectedFrom,omitempty"`
	// Covered are the RFC 6901 pointers of the values the record was told without, because they may be secret and its
	// reader draws them covered ([Projection.Conceal]).
	Covered []string `json:"covered,omitempty"`
}

// ReadRecord is a record that a window read once, with a get or a page of an enumeration. It names no view, so it carries the route and the label of the target itself.
type ReadRecord struct {
	ViewRecord

	TargetID string                 `json:"targetId"`
	Route    resourcev2.AccessRoute `json:"route"`
}

// NewReadRecord is the record as the window that read it is told it.
func NewReadRecord(record HostRecord) (ReadRecord, error) {
	plain, err := NewPlainRecord(record.Record)
	if err != nil {
		return ReadRecord{}, err
	}
	return ReadRecord{
		ViewRecord: ViewRecord{Key: record.Key, AddressKey: record.AddressKey, Record: plain, Visuals: record.Visuals, DisplayName: "", Facts: nil, ProjectedFrom: ""},
		TargetID:   record.TargetID, Route: record.Route,
	}, nil
}
