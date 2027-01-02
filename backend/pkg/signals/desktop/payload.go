package desktop

import (
	"bytes"
	"encoding/json"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

// The payloads that a window is sent for a session, one JSON object each (testdata/payloads.json). seq numbers every payload of the session in the order it is sent, from 1,
// and the window acknowledges the highest that it has taken in.
//
//	{"seq":1,"type":"rows","frames":[<frame>],"dropped":{"<n>":6}}
//	{"seq":2,"type":"answer","frames":[<frame>],"noData":[{"frame":0,"subject":0,"signal":0}]}
//	{"seq":3,"type":"event","event":{"kind":"…",…}}
//
// A frame is the window JSON of the SDK's pkg/signals. The frames of rows are those of a live session. The table entries that are new to the session come in frames of their
// own, with no row, ahead of the frames whose rows name them, and what was cut from the rows of a payload is said by one frame with no row. A frame of lines past what one
// payload holds is sent as several. A frame of events is sent without the rows that a later one has replaced. All of these keep the number of the frame that they were made
// from. dropped is left out when nothing was: it counts the lines of logs that were dropped by the number of their source, and the events by the number of their subject. An
// answer holds the whole of a poll, with the members of a QueryAnswer.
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
	Kind     string         `json:"kind"`
	Source   *SessionSource `json:"source,omitempty"`
	SourceID string         `json:"sourceId,omitempty"`
	Summary  *summaryJSON   `json:"summary,omitempty"`
	Retired  *retiredJSON   `json:"retired,omitempty"`
	Cause    string         `json:"cause,omitempty"`
}

// SessionSource is one source of a live session, as a report and a page of sources say it.
type SessionSource struct {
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
		source := sessionSource(s)
		out.Source = &source
	case signals.SessionCaughtUp:
		out.SourceID = event.SourceID
	case signals.SessionSummary:
		out.Summary = summaryOf(&event.Summary)
	case signals.SessionRetired:
		out.Retired = &retiredJSON{
			Subjects: append([]uint32{}, event.Retired.Subjects...), Sources: append([]uint32{}, event.Retired.Sources...),
		}
	case signals.SessionReady, signals.SessionEnded:
	}
	return out
}

func summaryOf(s *signals.Summary) *summaryJSON {
	return &summaryJSON{
		Total: s.Total, Selected: s.Selected, Waiting: s.Waiting, Pending: s.Pending, Failed: s.Failed, Dropped: s.Dropped,
		Streaming: s.Streaming, FailureClass: s.FailureClass, Limit: s.Limit, Ceiling: s.Ceiling,
		Revision: s.Revision, CatalogStopped: s.CatalogStopped,
	}
}

// sessionSource is a source as a window is told it.
func sessionSource(s *signals.SourceInfo) SessionSource {
	labels := make([][]string, 0, len(s.Labels))
	for _, label := range s.Labels {
		labels = append(labels, []string{label.Key, label.Value})
	}
	return SessionSource{
		ID: s.ID, Kind: s.Kind, Label: s.Label, Labels: labels, Default: s.Default, State: string(s.State),
		WaitingReason: string(s.WaitingReason), FailureCode: s.FailureCode, FailureMessage: s.FailureMessage,
		EndedMessage: s.EndedMessage, Selected: s.Selected, Pinned: s.Pinned,
	}
}

// retiredSize is what a retirement costs on the wire, or more.
func retiredSize(r *signals.Retirement) int {
	const fixed, numberBytes = 80, 11
	return fixed + numberBytes*(len(r.Subjects)+len(r.Sources))
}

// appendFrame writes the window JSON of a frame. Every frame that the queue writes is written here, and none while the queue is held.
func (q *Queue) appendFrame(out []byte, frame *signals.Frame) ([]byte, error) {
	if q.encodingFrame != nil {
		q.encodingFrame()
	}
	return frame.AppendJSON(out)
}

// frameJSON is the window JSON of a frame, in storage of its own size.
func (q *Queue) frameJSON(frame *signals.Frame) ([]byte, error) {
	var own []byte
	err := q.scratchFrame(frame, func(written []byte) { own = bytes.Clone(written) })
	return own, err
}

// frameLen is the bytes of the window JSON of a frame.
func (q *Queue) frameLen(frame *signals.Frame) (int, error) {
	n := 0
	err := q.scratchFrame(frame, func(written []byte) { n = len(written) })
	return n, err
}

// scratchFrame writes a frame into a buffer that is used again, and gives use what was written.
func (q *Queue) scratchFrame(frame *signals.Frame, use func(written []byte)) error {
	const keep = 2 << 20
	buffer, _ := scratch.Get().(*[]byte)
	out, err := q.appendFrame((*buffer)[:0], frame)
	if err == nil {
		use(out)
	}
	if cap(out) <= keep {
		*buffer = out
		scratch.Put(buffer)
	}
	return err
}

var scratch = sync.Pool{New: func() any { return new([]byte) }} //nolint:gochecknoglobals // buffers that hold nothing between uses

// textLen is the bytes of a text as a string of the window JSON: quoted, with the escapes of the frame's encoder, and with U+FFFD for each byte that is no UTF-8.
func textLen[S ~string | ~[]byte](text S) int {
	const quotes, short, long, replaced = 2, 2, 6, 3
	n := quotes
	for i := 0; i < len(text); {
		b := text[i]
		if b >= utf8.RuneSelf {
			r, size := utf8.DecodeRuneInString(string(text[i:min(len(text), i+utf8.UTFMax)]))
			if r == utf8.RuneError && size == 1 {
				n += replaced
			} else {
				n += size
			}
			i += size
			continue
		}
		switch {
		case b == '"' || b == '\\' || b == '\b' || b == '\t' || b == '\n' || b == '\f' || b == '\r':
			n += short
		case b < ' ':
			n += long
		default:
			n++
		}
		i++
	}
	return n
}

// answerBody is the members of an answer's payload, written when the answer is given.
func (q *Queue) answerBody(frames []signals.Frame, noData []NoData) ([]byte, error) {
	out := []byte(`"frames":[`)
	var err error
	for i := range frames {
		if i > 0 {
			out = append(out, ',')
		}
		if out, err = q.appendFrame(out, &frames[i]); err != nil {
			return nil, err
		}
	}
	if noData == nil {
		noData = []NoData{}
	}
	encoded, err := json.Marshal(noData)
	if err != nil {
		return nil, err
	}
	return append(append(out, `],"noData":`...), encoded...), nil
}

// encodePayload writes the payload of an item with its number: what was written when it was given stands in it as it is, and around that what is known only now. The second
// result says that rows could not be written.
func (q *Queue) encodePayload(seq uint64, it *item) (string, bool) {
	var out strings.Builder
	out.Grow(it.charge())
	out.WriteString(`{"seq":`)
	out.WriteString(strconv.FormatUint(seq, decimal))
	broken := false
	switch {
	case it.kind == itemReport && it.body == nil:
		var retired signals.SessionEvent
		retired.Kind, retired.Retired = signals.SessionRetired, it.retired
		broken = writeMember(&out, `,"type":"event","event":`, reportOf(&retired)) != nil
	case it.kind == itemReport, it.kind == itemEnd:
		out.WriteString(`,"type":"event","event":`)
		out.Write(it.body)
	case it.kind == itemAnswer:
		out.WriteString(`,"type":"answer",`)
		out.Write(it.body)
	case it.kind == itemStatus:
		out.WriteString(`,"type":"rows","frames":[`)
		out.Write(it.body)
		out.WriteByte(']')
	default:
		broken = q.writeRows(&out, it)
	}
	out.WriteByte('}')
	return out.String(), broken
}

// writeRows writes the members of a payload of rows: what was cut, its frames as they wait, and what was dropped. A frame that cannot be written has its rows counted with
// what was dropped, and is reported.
func (q *Queue) writeRows(out *strings.Builder, it *item) bool {
	out.WriteString(`,"type":"rows","frames":[`)
	frames, broken := 0, false
	write := func(written []byte) {
		if frames > 0 {
			out.WriteByte(',')
		}
		frames++
		out.Write(written)
	}
	if it.cut != nil {
		frame := it.cut.frame
		frame.Meta.Truncated = signals.Cut(it.cut.causes...)
		broken = q.scratchFrame(&frame, write) != nil
	}
	for i := range it.parts {
		p := &it.parts[i]
		if p.events == nil {
			write(p.json)
			continue
		}
		frame := p.events.toSend()
		if q.scratchFrame(&frame, write) != nil {
			broken = true
			if it.dropped == nil {
				it.dropped = make(map[uint32]int)
			}
			p.count(it.dropped)
		}
	}
	out.WriteByte(']')
	if len(it.dropped) > 0 {
		broken = writeMember(out, `,"dropped":`, it.dropped) != nil || broken
	}
	return broken
}

// writeMember writes a member of a payload with its name.
func writeMember(out *strings.Builder, name string, value any) error {
	encoded, err := json.Marshal(value)
	out.WriteString(name)
	out.Write(encoded)
	return err
}
