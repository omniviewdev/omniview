package viewdata

import (
	"encoding/json"
	"slices"
	"time"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// EventViewData is the one topic a window hears the events of its views on. The events of every view the window holds come in it, as a batch, in the order the views made them; the
// runtime tells the views apart by their ids. The topic is a constant of the host's API: there is no topic for a view, so no view is named by an event and none needs a rule of its own
// at the audit gateway.
//
// A native window is told through its own, with the batch as its data, and nothing else hears it. A page of a browser cannot be addressed: what is emitted for a page reaches every page
// and every audit session. So a page is sent the topic with no data (a batch with no events) and nothing else: it says that events are held, and the page asks for its own by pulling,
// which is its owner's call, answered with its owner's events (delivery.go).
const EventViewData = "viewdata/batch"

// Batch carries each view's events in order. A page receives only an empty notice. Its private pull reply also carries the next cursor per view.
type Batch struct {
	Events  []Event           `json:"events,omitempty"`
	Cursors map[string]string `json:"cursors,omitempty"`
}

// The kinds of event that the delivery tells apart. A view makes others (snapshot, snapshotEnd, status): the delivery treats them all alike.
const (
	// KindChanges is the kind of a view's event that carries a batch of changes. Only a flow of these is what puts a window over its budget: a snapshot is paced, and is never a
	// degradation.
	KindChanges = "changes"
	// KindReset is the kind of the event that tells a window to build a view again, or that the view was closed.
	KindReset = "reset"
)

// Event is what a window is told of one view. The resource fields are the events of a view of a source session; an arm that is not a source session fills the payload that is its own
// (Graph, Read, Schema, Counts, Problems), and every arm may carry its DataState. An event holds one view's, in the order of its Sequence; the window tells the views apart by ViewID.
type Event struct {
	ViewID         string               `json:"viewId"`
	ViewGeneration string               `json:"viewGeneration"`
	Sequence       string               `json:"sequence"`
	Kind           string               `json:"kind"`
	Records        []ViewRecord         `json:"records,omitempty"`
	Upserts        []ViewRecord         `json:"upserts,omitempty"`
	Removes        []HostRecordRemoval  `json:"removes,omitempty"`
	Status         *HostSourceStatus    `json:"status,omitempty"`
	Reset          *HostSourceViewReset `json:"reset,omitempty"`

	// Route and TargetID are what every record of the view shares: the route it reads through and the label of its target. The event that ends a snapshot tells them, once, and no record
	// carries them. The runtime hands a page each record with both.
	Route    *resourcev2.AccessRoute `json:"route,omitempty"`
	TargetID string                  `json:"targetId,omitempty"`

	// Aligned with Records or Upserts. These native receipts are never part of the resource.
	MemberRevisions []string `json:"memberRevisions,omitempty"`

	// ViewSyncFailed marks a host delivery failure, not a provider status.
	ViewSyncFailed bool `json:"viewSyncFailed,omitempty"`

	// Graph, Read, Schema, Counts, Problems and Organization are the payloads of the graph, read, schema, counts, problems and organization arms.
	Graph  *GraphPayload  `json:"graph,omitempty"`
	Read   *ReadPayload   `json:"read,omitempty"`
	Schema *SchemaPayload `json:"schema,omitempty"`
	Counts *CountsPayload `json:"counts,omitempty"`
	// Problems is the answer of a problems binding.
	Problems *ProblemsPayload `json:"problems,omitempty"`
	// Organization is the answer of an organization binding.
	Organization *OrganizationPayload `json:"organization,omitempty"`
	// Union says how the connections of a union binding stand.
	Union *UnionPayload `json:"union,omitempty"`
	// State is the one state of the binding that the event is of (DataState).
	State *DataState `json:"state,omitempty"`
}

// GraphPayload is what the graph arm tells a window. An event of kind [KindAnswer] carries the answer of the read in full, and an event of kind [KindDelta] one delta of the watch of a feed;
// the JSON of each is the hub's own, as the hub's reads write it, and never a second shape, but for the cursors: the cursor of the next page of an answer and the cursor that a watch goes on
// from are the hub's, sealed for the holder that read them, and stay with the upstream. A page is told neither, and no answer is compared by them.
type GraphPayload struct {
	// Read is the verb of the binding that the payload answers.
	Read string `json:"read"`
	// Answer is the whole answer of the hub: for a feed, its first page. It is told again only when it differs from the last that the reader was told.
	Answer json.RawMessage `json:"answer,omitempty"`
	// Delta is one delta of the watch of a feed, in the order the watch told them. A delta can repeat a change that the first page holds: a change is in the page when its instant is not
	// after the page's settled instant.
	Delta json.RawMessage `json:"delta,omitempty"`
}

// ReadPayload is what the read arm tells a window: the answer of the action's last run that differs from the one before, whole.
type ReadPayload struct {
	// Value is the output of the action, as the tagged resource value that every action output is.
	Value resourcev2.Value `json:"value"`
}

// HasRows reports rows, their receipts, or an arm's payload. A status without rows can still carry data.
func (e *Event) HasRows() bool {
	return len(e.Records) != 0 || len(e.Upserts) != 0 || len(e.Removes) != 0 || len(e.MemberRevisions) != 0 || e.Graph != nil || e.Read != nil || e.Schema != nil || e.Counts != nil || e.Problems != nil || e.Union != nil
}

// HostRecordRemoval names a row that a view no longer holds.
type HostRecordRemoval struct {
	Key        string `json:"key"`
	AddressKey string `json:"addressKey"`
}

// HostSourceViewReset says why a view is to be built again, or that it was closed. The reason "revoked" says that what a lent view told is no longer lent: its reader forgets it, and the event's
// state says why.
type HostSourceViewReset struct {
	Reason  string `json:"reason"`
	Message string `json:"message"`
	// A rebound source renews these values from Opened alongside Event.Route and Event.TargetID. The private cursor stays with the opener.
	Provider  string `json:"provider,omitempty"`
	Authority string `json:"authority,omitempty"`
	Mode      string `json:"mode,omitempty"`
}

// RefusedScope names the values of a dimension of a list's scope that its reader may not list: the first of them, and how many more there are.
type RefusedScope struct {
	Dimension string   `json:"dimension"`
	Values    []string `json:"values"`
	More      int      `json:"more,omitempty"`
}

// HostSourceStatus is what a source session says of itself and, on the events of a view, what the view tells its window. It is the one status type: State is a
// [SessionState] word, and [StateOfSession] maps the status onto the [DataState] of a reader.
type HostSourceStatus struct {
	State      string                             `json:"state"`
	Mode       string                             `json:"mode"`
	Continuity string                             `json:"continuity,omitempty"`
	Coverage   *resourcev2.SourceCoverage         `json:"coverage,omitempty"`
	Count      resourcev2.Count                   `json:"count"`
	Error      *resourcev2.ResourceOperationError `json:"error,omitempty"`
	// Degraded says that the rows of a view that follows its source are not kept current now. The window is over its budget for bytes, and the host holds events back and tells them in
	// larger batches further apart (budget.go); or the server behind the source has stopped answering the checks of its connection, and the source has not said so. It is set on the status
	// that a view tells its own window and on no other. The status of a session, which every window hears of (HostSourceStateEvent, HostSourceStates), never has it: what the budget of one
	// window says is not for another.
	Degraded bool `json:"degraded,omitempty"`
	// Unanswered is set beside Degraded when the server behind a source that holds its rows has stopped answering: when something of it answered last. It is for the state of the
	// binding (StateOfSession) and is not sent.
	Unanswered time.Time `json:"-"`
	// HeldEnumeration is the enumeration of the answer that the session holds, as the source last said it while it knew. Like Unanswered it is for the state of the
	// binding (DataState.HeldCoverage) and is not sent.
	HeldEnumeration string `json:"-"`
	// Refused names what the source refused of a list of several values of its scope: the list goes on without them, and its coverage is partial. Only the status a view is told carries it.
	Refused *RefusedScope `json:"refused,omitempty"`
	// Answers is the mark of the last refresh of the view's reader that this status answers (Service.Refresh): it is set on a verdict (following, finished, failed) that a view tells
	// after the host has taken the refresh, and on no earlier one. A reader that waits for the answer of its refresh waits for a status that carries its mark or a later one.
	// Like Degraded, only the status a view is told carries it; the status of a session never does.
	Answers uint64 `json:"answers,omitempty"`
}

// CopyCoverage gives the caller its own mutable envelope and slice of the coverage, without copying the immutable strings: the coordinator stores immutable source coverage.
func (s HostSourceStatus) CopyCoverage() HostSourceStatus {
	if s.Coverage != nil {
		coverage := *s.Coverage
		coverage.Limitations = slices.Clone(coverage.Limitations)
		s.Coverage = &coverage
	}
	return s
}
