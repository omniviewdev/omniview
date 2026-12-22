package desktop

import (
	"encoding/json"
	"strconv"

	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

// The payloads that a window is sent for a session, one JSON object each (testdata/payloads.json). seq numbers every payload of the session in the order it is sent, from 1,
// and the window acknowledges the highest that it has taken in.
//
//	{"seq":1,"type":"rows","frames":[<frame>],"dropped":{"<n>":6}}
//	{"seq":2,"type":"answer","frames":[<frame>],"noData":[{"frame":0,"subject":0,"signal":0}]}
//	{"seq":3,"type":"event","event":{"kind":"…",…}}
//
// A frame is the window JSON of the SDK's pkg/signals. The frames of rows are those of a live session: each brings the table entries that are new to the session ahead of
// the rows that name them, and may have no row. dropped is left out when nothing was: it counts the lines of logs that were dropped by the number of their source, and the
// events by the number of their subject. An answer holds the whole of a poll, with the members of a QueryAnswer.
//
// An event is a report of the session or its end. kind says which member it has:
//
//	source     source:   {id, kind, label, labels, default, state, waitingReason, failureCode, failureMessage, endedMessage, selected, pinned}
//	caughtUp   sourceId
//	summary    summary:  {total, selected, waiting, pending, failed, dropped, streaming, failureClass, limit, ceiling, revision, catalogStopped}
//	ready
//	retired    retired:  {subjects, sources}
//	ended      cause
//
// labels are [key, value] pairs. A count of a summary that the plugin does not know is left out, and is never zero for it. After ended there is nothing.

// decimal is the base that a payload's number is written in.
const decimal = 10

type reportJSON struct {
	Kind     string       `json:"kind"`
	Source   *sourceJSON  `json:"source,omitempty"`
	SourceID string       `json:"sourceId,omitempty"`
	Summary  *summaryJSON `json:"summary,omitempty"`
	Retired  *retiredJSON `json:"retired,omitempty"`
	Cause    string       `json:"cause,omitempty"`
}

type sourceJSON struct {
	ID             string     `json:"id"`
	Kind           string     `json:"kind"`
	Label          string     `json:"label"`
	Labels         [][]string `json:"labels"`
	Default        bool       `json:"default"`
	State          string     `json:"state"`
	WaitingReason  string     `json:"waitingReason"`
	FailureCode    string     `json:"failureCode"`
	FailureMessage string     `json:"failureMessage"`
	EndedMessage   string     `json:"endedMessage"`
	Selected       bool       `json:"selected"`
	Pinned         bool       `json:"pinned"`
}

type summaryJSON struct {
	Total          *int   `json:"total,omitempty"`
	Selected       *int   `json:"selected,omitempty"`
	Waiting        *int   `json:"waiting,omitempty"`
	Pending        *int   `json:"pending,omitempty"`
	Failed         *int   `json:"failed,omitempty"`
	Dropped        *int   `json:"dropped,omitempty"`
	Streaming      int    `json:"streaming"`
	FailureClass   string `json:"failureClass"`
	Limit          int    `json:"limit"`
	Ceiling        int    `json:"ceiling"`
	Revision       uint64 `json:"revision"`
	CatalogStopped bool   `json:"catalogStopped"`
}

type retiredJSON struct {
	Subjects []uint32 `json:"subjects"`
	Sources  []uint32 `json:"sources"`
}

// bareReport is a report of the kind with no member set.
func bareReport(kind signals.SessionEventKind) reportJSON {
	return reportJSON{Kind: string(kind), Source: nil, SourceID: "", Summary: nil, Retired: nil, Cause: ""}
}

func reportOf(event *signals.SessionEvent) reportJSON {
	out := bareReport(event.Kind)
	switch event.Kind {
	case signals.SessionSource:
		s := &event.Source
		labels := make([][]string, 0, len(s.Labels))
		for _, label := range s.Labels {
			labels = append(labels, []string{label.Key, label.Value})
		}
		out.Source = &sourceJSON{
			ID: s.ID, Kind: s.Kind, Label: s.Label, Labels: labels, Default: s.Default, State: string(s.State),
			WaitingReason: string(s.WaitingReason), FailureCode: s.FailureCode, FailureMessage: s.FailureMessage,
			EndedMessage: s.EndedMessage, Selected: s.Selected, Pinned: s.Pinned,
		}
	case signals.SessionCaughtUp:
		out.SourceID = event.SourceID
	case signals.SessionSummary:
		s := &event.Summary
		out.Summary = &summaryJSON{
			Total: s.Total, Selected: s.Selected, Waiting: s.Waiting, Pending: s.Pending, Failed: s.Failed, Dropped: s.Dropped,
			Streaming: s.Streaming, FailureClass: s.FailureClass, Limit: s.Limit, Ceiling: s.Ceiling,
			Revision: s.Revision, CatalogStopped: s.CatalogStopped,
		}
	case signals.SessionRetired:
		out.Retired = &retiredJSON{
			Subjects: append([]uint32{}, event.Retired.Subjects...), Sources: append([]uint32{}, event.Retired.Sources...),
		}
	case signals.SessionReady, signals.SessionEnded:
	}
	return out
}

// reportSize is what a report costs against the bound on the bytes of those that wait.
func reportSize(event *signals.SessionEvent) int {
	const fixed, numberBytes = 64, 4
	s := &event.Source
	size := fixed + len(event.SourceID) + len(event.Summary.FailureClass) +
		len(s.ID) + len(s.Kind) + len(s.Label) + len(s.FailureCode) + len(s.FailureMessage) + len(s.EndedMessage) +
		numberBytes*(len(event.Retired.Subjects)+len(event.Retired.Sources))
	for _, label := range s.Labels {
		size += len(label.Key) + len(label.Value)
	}
	return size
}

// wire is the frames that an item of rows, of an answer or of a frame of no data is sent with.
func (it *item) wire() ([]signals.Frame, error) {
	switch {
	case it.emptied != nil:
		return it.emptied.frames()
	case it.merged != nil:
		frame, err := it.merged.frame()
		return []signals.Frame{frame}, err
	}
	return it.frames, nil
}

// encodePayload writes the payload of an item with its number. A frame is written once, into the payload itself.
func encodePayload(seq uint64, it *item) (string, error) {
	const around = 128
	out := make([]byte, 0, it.bytes+around)
	out = append(out, `{"seq":`...)
	out = strconv.AppendUint(out, seq, decimal)
	if it.kind == itemReport || it.kind == itemEnd {
		report := bareReport(signals.SessionEnded)
		report.Cause = it.cause
		if it.kind == itemReport {
			report = reportOf(&it.event)
		}
		return closePayload(append(out, `,"type":"event"`...), "event", report)
	}
	if it.kind == itemAnswer {
		out = append(out, `,"type":"answer","frames":[`...)
	} else {
		out = append(out, `,"type":"rows","frames":[`...)
	}
	frames, err := it.wire()
	if err != nil {
		return "", err
	}
	for i := range frames {
		if i > 0 {
			out = append(out, ',')
		}
		if out, err = frames[i].AppendJSON(out); err != nil {
			return "", err
		}
	}
	out = append(out, ']')
	switch {
	case it.kind == itemAnswer:
		return closePayload(out, "noData", append([]NoData{}, it.noData...))
	case len(it.dropped) > 0:
		return closePayload(out, "dropped", it.dropped)
	}
	return string(append(out, '}')), nil
}

// closePayload adds the last member of a payload and closes it.
func closePayload(out []byte, member string, value any) (string, error) {
	encoded, err := json.Marshal(value)
	if err != nil {
		return "", err
	}
	out = append(out, ',', '"')
	out = append(out, member...)
	out = append(out, '"', ':')
	out = append(out, encoded...)
	return string(append(out, '}')), nil
}
