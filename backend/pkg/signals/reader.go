package signals

import (
	"context"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

// ReadMode selects complete frames or a summary of each series.
type ReadMode string

const (
	ReadFrames  ReadMode = ""
	ReadSummary ReadMode = "summary"
)

// ReadRequest is a headless read. MaxBytes defaults to ReadBytes. For logs and events the
// provider's page limit is Window.Rows.Limit; MaxRows bounds how many of its newest rows the
// reader keeps. Both default to ReadRows. Only Cursor can continue a page, never Rows.Cursor.
type ReadRequest struct {
	QueryRequest
	MaxBytes int
	MaxRows  int
	Cursor   string
	Mode     ReadMode
}

// ReadAnswer keeps no-data frames and their pair indexes even in summary mode. NextCursor
// continues the provider's page, not any rows explicitly cut by this reader's limits.
type ReadAnswer struct {
	Answer
	Summaries  []Summary
	NextCursor string
	Truncated  signals.Truncation
}

// Summary describes one series, including its subject, source, labels and truncation. Rows
// includes explicit gaps. Last and LastAt are the last non-null value and its grid or source
// time, in microseconds. If Rows == Gaps there is no value, and every statistic and time is zero.
type Summary struct {
	Meta                 signals.Meta
	Signal, Unit         string
	Labels               []signals.Label
	Rows, Gaps           int
	Min, Max, Mean, Last float64
	LastAt               int64
	// First and FirstAt are the first non-null value and its time, as Last and LastAt are the last.
	First   float64
	FirstAt int64
}

// Size charges the SDK's metadata and text plus nine eight-byte numbers.
func (s *Summary) Size() int {
	const numbers = 9 * 8
	var frame signals.Frame
	frame.Meta = s.Meta
	size := frame.Size() + numbers + len(s.Signal) + len(s.Unit)
	for _, label := range s.Labels {
		size += len(label.Key) + len(label.Value)
	}
	return size
}

// Read uses the same reach, admission, dispatch, reuse and delivery checks as Query. It keeps
// the reservation and both connection fences until the answer and cursor are ready to return.
func (h *Hub) Read(ctx context.Context, caller invocation.Principal, request ReadRequest) (ReadAnswer, error) {
	ctx, end := startOp(ctx, "signals.read")
	result, err := h.read(ctx, caller, request)
	end(&err)
	return result, err
}

func (h *Hub) read(ctx context.Context, caller invocation.Principal, request ReadRequest) (ReadAnswer, error) {
	r, err := h.openQuery(ctx, caller, &request.QueryRequest)
	if err != nil {
		return ReadAnswer{}, err
	}
	defer h.release(r)
	q, err := request.query()
	if err != nil {
		return ReadAnswer{}, err
	}
	ids, err := identities(q.Subjects, r.routes)
	if err != nil {
		return ReadAnswer{}, err
	}
	var continuation page
	if q.Window.Rows != nil {
		continuation.bound = bindCursor(caller, request)
		if request.Cursor != "" {
			if err = h.cursors.open(&continuation, request.Cursor); err != nil {
				return ReadAnswer{}, err
			}
		}
	}
	if err = h.discover(r); err != nil {
		return ReadAnswer{}, err
	}
	if err = h.admitted(r, q.Current); err != nil {
		return ReadAnswer{}, err
	}
	plan := h.plan(r, q, ids)
	if q.Window.Rows != nil {
		if err = continuation.prepare(r, &plan, request); err != nil {
			return ReadAnswer{}, err
		}
	}
	if err = h.collect(r, plan); err != nil {
		return ReadAnswer{}, err
	}
	answer, err := h.project(r, q, request.Mode)
	if err != nil {
		return ReadAnswer{}, err
	}
	var out ReadAnswer
	if next := r.pairs[0].result.next; next != "" {
		out.NextCursor = h.cursors.seal(&continuation, next)
	}
	if err = out.limit(answer, request); err != nil {
		return ReadAnswer{}, err
	}
	if err = h.current(r); err != nil {
		return ReadAnswer{}, err
	}
	return out, nil
}

func (request ReadRequest) query() (QueryRequest, error) {
	if request.MaxBytes > ReadBytes || request.MaxRows > signals.MaxRows {
		return QueryRequest{}, NewError(ClassTooLarge)
	}
	q := request.QueryRequest
	if request.MaxBytes < 0 || request.MaxRows < 0 || (q.Window.Rows == nil && (request.MaxRows != 0 || request.Cursor != "")) {
		return QueryRequest{}, NewError(ClassInvalid)
	}
	if request.Mode != ReadFrames && (request.Mode != ReadSummary || q.Window.Range == nil) {
		return QueryRequest{}, NewError(ClassInvalid)
	}
	if rows := q.Window.Rows; rows != nil && rows.Limit == 0 {
		q.Window.Rows = new(*rows)
		q.Window.Rows.Limit = ReadRows
	}
	return q, validateQuery(q)
}

func (p *page) prepare(r *reader, plan *queryPlan, request ReadRequest) error {
	if plan.pairs[0].desc == nil {
		if p.next != "" {
			return NewError(ClassInvalid)
		}
		return nil
	}
	route := pageRoute(r, ownerOf(plan.subjects[0]), &plan.pairs[0])
	if p.next != "" && p.route != route {
		return NewError(ClassInvalid)
	}
	p.route = route
	w := &plan.window
	w.rows.Cursor = p.next
	w.keep = request.MaxRows
	if w.keep == 0 {
		w.keep = ReadRows
	}
	w.keep = min(w.keep, w.rows.Limit)
	return nil
}

// The byte budget includes the sealed continuation. Stop at the first item that will not fit;
// never manufacture a summary of a prefix. A read that cannot return one item is too large.
func (out *ReadAnswer) limit(answer Answer, request ReadRequest) error {
	left := request.MaxBytes
	if left == 0 {
		left = ReadBytes
	}
	left -= len(out.NextCursor)
	var causes []signals.Cause
	var cut bool
	if rows := request.Window.Rows; rows != nil {
		answer.Frames, cut = fitPage(answer.Frames, rows.Order, left)
	}
	for i := range answer.Frames {
		frame := &answer.Frames[i]
		causes = append(causes, frame.Meta.Truncated.Causes...)
		left = out.addItem(answer, i, left, request.Mode)
		if left < 0 {
			cut = true
			break
		}
	}
	if cut {
		if len(out.Frames)+len(out.Summaries) == 0 {
			return NewError(ClassTooLarge)
		}
		causes = append(causes, signals.CauseBytes)
		out.markBytes()
	}
	out.Truncated = signals.Cut(causes...)
	return nil
}

func (out *ReadAnswer) addItem(answer Answer, index, left int, mode ReadMode) int {
	frame := answer.Frames[index]
	if mode == ReadSummary && frame.Meta.Status == signals.StatusOK {
		s := summaryOf(&frame)
		left -= s.Size()
		if left >= 0 {
			out.Summaries = append(out.Summaries, s)
		}
		return left
	}
	size := frame.Size()
	if size > left {
		if prefix, ok := fitFrame(&frame, left); ok {
			out.Frames = append(out.Frames, prefix)
		}
		return -1
	}
	if frame.Meta.Status != signals.StatusOK {
		status := answer.NoData[len(out.NoData)]
		status.Frame = len(out.Frames)
		out.NoData = append(out.NoData, status)
	}
	out.Frames = append(out.Frames, frame)
	return left - size
}

func (out *ReadAnswer) markBytes() {
	mark := func(meta *signals.Meta) {
		meta.Truncated = signals.Cut(append(meta.Truncated.Causes, signals.CauseBytes)...)
	}
	for i := range out.Frames {
		mark(&out.Frames[i].Meta)
	}
	for i := range out.Summaries {
		mark(&out.Summaries[i].Meta)
	}
}

func summaryOf(frame *signals.Frame) Summary {
	field := &frame.Fields[valueField]
	var s Summary
	header := *frame
	header.Fields = nil
	s.Meta, s.Rows = cloneFrame(&header).Meta, frame.Rows
	s.Signal, s.Unit, s.Labels = field.Name, string(field.Unit), slices.Clone(field.Labels)
	for i, value := range field.Numbers {
		if field.IsNull(i) {
			s.Gaps++
			continue
		}
		n := i + 1 - s.Gaps
		if n == 1 {
			s.Min, s.Max, s.Mean = value, value, value
		} else {
			s.Min, s.Max = min(s.Min, value), max(s.Max, value)
			// Subtracting opposite extremes can overflow even though their mean is finite.
			if (value < 0) != (s.Mean < 0) {
				s.Mean += value/float64(n) - s.Mean/float64(n)
			} else {
				s.Mean += (value - s.Mean) / float64(n)
			}
		}
		s.Last, s.LastAt = value, frame.Fields[seriesTimeField].TimeAt(i)
		if n == 1 {
			s.First, s.FirstAt = s.Last, s.LastAt
		}
	}
	return s
}
