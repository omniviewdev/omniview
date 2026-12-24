package logsv2

import (
	"maps"

	sdklogs "github.com/omniviewdev/plugin-sdk/pkg/v2/logs"
)

// The events the window listens on for a session, and what each one carries (doc.go has the contract these types implement).
const (
	linesTopicPrefix = "core/logs2/lines/"
	eventTopicPrefix = "core/logs2/event/"
)

func topicLines(sessionID string) string { return linesTopicPrefix + sessionID }
func topicEvent(sessionID string) string { return eventTopicPrefix + sessionID }

// Names the window is given for more than one kind of value: a source's state and a session's status can both be ended, and a value this host does not know is unknown whatever its kind.
const (
	nameEnded   = "ended"
	nameUnknown = "unknown"
)

// The types of event on the event topic of a session.
const (
	eventSourceState = "source_state"
	eventCaughtUp    = "caught_up"
	eventSummary     = "summary"
	eventReady       = "ready"
	eventEnded       = nameEnded
)

// entryJSON is a row of the table of sources of a session: what the lines of an n belong to.
type entryJSON struct {
	N      uint32            `json:"n"`
	Origin uint32            `json:"origin"`
	ID     string            `json:"id"`
	Label  string            `json:"label"`
	Labels map[string]string `json:"labels"`
	Replay bool              `json:"replay"`
}

func entryJSONOf(e *sdklogs.SourceEntry) entryJSON {
	labels := maps.Clone(e.Labels)
	if labels == nil {
		labels = map[string]string{}
	}
	return entryJSON{N: e.N, Origin: e.Ref.Origin, ID: e.Ref.ID, Label: e.Label, Labels: labels, Replay: e.Replay}
}

// lineJSON is one line: its source by n, its time in epoch microseconds (zero for none), its text, and the numbers of its level and origin in the contract.
type lineJSON struct {
	N      uint32 `json:"n"`
	TS     int64  `json:"ts"`
	Text   string `json:"text"`
	Level  int    `json:"level"`
	Origin int    `json:"origin"`
	Replay bool   `json:"replay,omitempty"`
}

func lineJSONOf(l *sdklogs.LogLine) lineJSON {
	return lineJSON{N: l.N, TS: l.TimestampMicros, Text: string(l.Content), Level: int(l.Level), Origin: int(l.Origin), Replay: l.Replay}
}

// linesPayload is what the window is sent on the lines topic of a session. Seq numbers the payloads of the session in the order they are sent, from 1, and the window acknowledges it. A payload whose lines were
// dropped is sent without them, and carries the count of what was dropped, by n, in Dropped.
type linesPayload struct {
	Seq     uint64         `json:"seq"`
	Sources []entryJSON    `json:"sources"`
	Lines   []lineJSON     `json:"lines"`
	Dropped map[uint32]int `json:"dropped,omitempty"`
}

// SourceRef names a source: the origin it belongs to and its ID inside it.
type SourceRef struct {
	Origin uint32 `json:"origin"`
	ID     string `json:"id"`
}

// SourceInfo is a source as a session reports it.
type SourceInfo struct {
	Origin         uint32            `json:"origin"`
	ID             string            `json:"id"`
	Kind           string            `json:"kind"`
	Label          string            `json:"label"`
	Labels         map[string]string `json:"labels"`
	Default        bool              `json:"default"`
	State          string            `json:"state"`
	WaitingReason  string            `json:"waiting_reason,omitempty"`
	FailureCode    string            `json:"failure_code,omitempty"`
	FailureMessage string            `json:"failure_message,omitempty"`
	EndedMessage   string            `json:"ended_message,omitempty"`
	Selected       bool              `json:"selected"`
	Pinned         bool              `json:"pinned"`
}

func sourceInfoOf(info *sdklogs.SourceInfo) SourceInfo {
	labels := maps.Clone(info.Labels)
	if labels == nil {
		labels = map[string]string{}
	}
	return SourceInfo{
		Origin: info.Ref.Origin, ID: info.Ref.ID, Kind: info.Kind, Label: info.Label, Labels: labels, Default: info.Default,
		State: stateName(info.State), WaitingReason: waitingReasonName(info.WaitingReason),
		FailureCode: info.FailureCode, FailureMessage: info.FailureMessage, EndedMessage: info.EndedMessage,
		Selected: info.Selected, Pinned: info.Pinned,
	}
}

// Summary counts the sources of a session. A count the plugin does not know is absent, never zero.
type Summary struct {
	Total          *int   `json:"total,omitempty"`
	Selected       *int   `json:"selected,omitempty"`
	Streaming      int    `json:"streaming"`
	Waiting        *int   `json:"waiting,omitempty"`
	Pending        *int   `json:"pending,omitempty"`
	Failed         *int   `json:"failed,omitempty"`
	FailureClass   string `json:"failure_class,omitempty"`
	Limit          int32  `json:"limit"`
	Ceiling        int32  `json:"ceiling"`
	Revision       uint64 `json:"revision"`
	CatalogStopped bool   `json:"catalog_stopped,omitempty"`
}

func summaryOf(s *sdklogs.Summary) Summary {
	return Summary{
		Total: s.Total, Selected: s.Selected, Streaming: s.Streaming, Waiting: s.Waiting, Pending: s.Pending, Failed: s.Failed,
		FailureClass: s.FailureClass, Limit: s.Limit, Ceiling: s.Ceiling, Revision: s.Revision, CatalogStopped: s.CatalogStopped,
	}
}

// eventPayload is what the window is sent on the event topic of a session: Type says which member is set.
type eventPayload struct {
	Type    string      `json:"type"`
	Source  *SourceInfo `json:"source,omitempty"`
	Ref     *SourceRef  `json:"ref,omitempty"`
	Summary *Summary    `json:"summary,omitempty"`
	Cause   string      `json:"cause,omitempty"`
	Message string      `json:"message,omitempty"`
}

// eventPayloadOf is an event of the plugin as the window is sent it; ok is false for a type of event this host does not know.
func eventPayloadOf(ev *sdklogs.Event) (eventPayload, bool) {
	switch ev.Type {
	case sdklogs.EventSourceState:
		source := sourceInfoOf(&ev.Source)
		payload := newEventPayload(eventSourceState)
		payload.Source = &source
		return payload, true
	case sdklogs.EventSourceCaughtUp:
		payload := newEventPayload(eventCaughtUp)
		payload.Ref = &SourceRef{Origin: ev.Ref.Origin, ID: ev.Ref.ID}
		return payload, true
	case sdklogs.EventSummary:
		summary := summaryOf(&ev.Summary)
		payload := newEventPayload(eventSummary)
		payload.Summary = &summary
		return payload, true
	case sdklogs.EventSessionReady:
		return newEventPayload(eventReady), true
	case sdklogs.EventSessionEnded:
		return endedPayload(ev.Cause, ev.Message), true
	}
	return newEventPayload(""), false
}

// newEventPayload is an event of a type with nothing else set.
func newEventPayload(kind string) eventPayload {
	return eventPayload{Type: kind, Source: nil, Ref: nil, Summary: nil, Cause: "", Message: ""}
}

// endedPayload is the end of a session, with its cause.
func endedPayload(cause sdklogs.EndCause, message string) eventPayload {
	payload := newEventPayload(eventEnded)
	payload.Cause, payload.Message = causeName(cause), message
	return payload
}

// stateName is the name of a source's state. A state this host does not know is "unknown".
func stateName(s sdklogs.SourceState) string {
	switch s {
	case sdklogs.StateAvailable:
		return "available"
	case sdklogs.StateWaiting:
		return "waiting"
	case sdklogs.StatePending:
		return "pending"
	case sdklogs.StateConnecting:
		return "connecting"
	case sdklogs.StateStreaming:
		return "streaming"
	case sdklogs.StateReconnecting:
		return "reconnecting"
	case sdklogs.StateEnded:
		return nameEnded
	case sdklogs.StateFailed:
		return "failed"
	case sdklogs.StateRemoved:
		return "removed"
	}
	return nameUnknown
}

// waitingReasonName is why a waiting source has no slot: empty for a source that is not waiting, "unknown" for a reason this host does not know.
func waitingReasonName(w sdklogs.WaitingReason) string {
	switch w {
	case sdklogs.WaitingNone:
		return ""
	case sdklogs.WaitingLimit:
		return "limit"
	case sdklogs.WaitingBreaker:
		return "breaker"
	}
	return nameUnknown
}

// The causes a session ends with, as the window is told. The host ends a session with the second and the third when its plugin stops or its stream breaks, because the plugin cannot say it itself.
const (
	causeClosed         = "closed"
	causeCompleted      = "completed"
	causePluginStopped  = "plugin-stopped"
	causeConnectionLost = "connection-lost"
	causeFailed         = "failed"
	causeUnknown        = nameUnknown
)

// What the window is told when the host ends a session itself.
const (
	messagePluginStopped  = "The plugin stopped."
	messageConnectionLost = "The connection to the plugin was lost."
)

func causeName(c sdklogs.EndCause) string {
	switch c {
	case sdklogs.EndClosed:
		return causeClosed
	case sdklogs.EndCompleted:
		return causeCompleted
	case sdklogs.EndPluginStopped:
		return causePluginStopped
	case sdklogs.EndConnectionLost:
		return causeConnectionLost
	case sdklogs.EndFailed:
		return causeFailed
	}
	return causeUnknown
}
