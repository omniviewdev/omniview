package signals

import (
	"cmp"
	"container/heap"
	"slices"

	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

// Admission has bounded the provider's page. Keep at most N references into it and copy only
// survivors into the shared result. An event's last occurrence wins; log sources need not be
// interleaved in time order. On ties keep the provider's first rows.
type pageRow struct {
	at         int64
	frame, row int
}

type newest []pageRow

func (q newest) Len() int           { return len(q) }
func (q newest) Less(i, j int) bool { return newer(q[i], q[j]) > 0 }
func (q newest) Swap(i, j int)      { q[i], q[j] = q[j], q[i] }

func (q *newest) Push(x any) {
	row, ok := x.(pageRow)
	if !ok {
		panic("signals: invalid page row")
	}
	*q = append(*q, row)
}

func (q *newest) Pop() any {
	last := len(*q) - 1
	row := (*q)[last]
	*q = (*q)[:last]
	return row
}

func newer(a, b pageRow) int {
	return cmp.Or(cmp.Compare(b.at, a.at), cmp.Compare(a.frame, b.frame), cmp.Compare(a.row, b.row))
}

func newestRows(frames []signals.Frame, limit int) newest {
	rows := make(newest, 0, limit)
	initialized := false
	for i := range frames {
		frame := &frames[i]
		for j := range frame.Rows {
			at := frame.Fields[eventTimeField].TimeAt(j)
			if frame.Meta.Kind == signals.KindEvents && !frame.Fields[eventLastField].IsNull(j) {
				at = frame.Fields[eventLastField].TimeAt(j)
			}
			item := pageRow{at, i, j}
			if len(rows) < limit {
				rows = append(rows, item)
				continue
			}
			if !initialized {
				heap.Init(&rows)
				initialized = true
			}
			if newer(item, rows[0]) < 0 {
				rows[0] = item
				heap.Fix(&rows, 0)
			}
		}
	}
	return rows
}

func splitPage(key pairKey, admitted Admitted, next string, failure Class) map[pairKey]*pairResult {
	frames := admitted.Frames
	if len(admitted.Refused) != 0 {
		result := noDataResult(key.window.kind, signals.StatusFailed, admitted.Refused[0].Message)
		return map[pairKey]*pairResult{key: result}
	}
	var causes []signals.Cause
	count := 0
	for i := range frames {
		count += frames[i].Rows
		causes = append(causes, frames[i].Meta.Truncated.Causes...)
	}
	if next != "" || count > key.window.keep {
		causes = append(causes, signals.CauseRows)
	}
	if failure != "" {
		causes = append(causes, signals.CauseBudget)
	}
	var result *pairResult
	if count == 0 {
		result = emptyPage(key, frames, failure)
	} else {
		rows := newestRows(frames, min(count, key.window.keep))
		result = copyPage(frames, rows, key.window.rows.Order)
	}
	result.next = next
	truncated := signals.Cut(causes...)
	for i := range result.frames {
		frame := &result.frames[i]
		frame.Meta.Truncated = truncated
		for n := range frame.Meta.Subjects {
			entry := &frame.Meta.Subjects[n]
			result.bytes += len(key.owner.Connection) - len(entry.Subject.Route.Connection)
			entry.Subject.Route.Connection = key.owner.Connection
		}
	}
	return map[pairKey]*pairResult{key: result}
}

func emptyPage(key pairKey, frames []signals.Frame, failure Class) *pairResult {
	if failure != "" {
		return failureResult(key.window.kind, failure)
	}
	if len(frames) == 0 {
		return failureResult(key.window.kind, ClassNotFound)
	}
	first := &frames[0]
	if first.Meta.Status != signals.StatusOK {
		return noDataResult(key.window.kind, first.Meta.Status, first.Meta.Message)
	}
	result := new(pairResult)
	result.add(cloneFrame(first))
	return result
}

// Preserve frame-local dictionaries and event IDs. Only the index heap is sorted, never the
// provider's columns. Each returned frame keeps its requested order, newest first for events.
func copyPage(frames []signals.Frame, rows newest, order signals.Order) *pairResult {
	slices.SortFunc(rows, func(a, b pageRow) int {
		if a.frame != b.frame {
			return cmp.Compare(a.frame, b.frame)
		}
		if frames[a.frame].Meta.Kind == signals.KindLogs && order == signals.OrderOldestFirst && a.at != b.at {
			return cmp.Compare(a.at, b.at)
		}
		return newer(a, b)
	})
	result := new(pairResult)
	for len(rows) != 0 {
		index := rows[0].frame
		n := 1
		for n < len(rows) && rows[n].frame == index {
			n++
		}
		result.add(copyRows(&frames[index], rows[:n]))
		rows = rows[n:]
	}
	return result
}

// A smaller byte budget must also keep the newest rows across frames, not the first frame's
// oldest line. Charge a frame's header exactly once, when its first surviving row joins.
func fitPage(frames []signals.Frame, order signals.Order, left int) ([]signals.Frame, bool) {
	count, size := 0, 0
	for i := range frames {
		count += frames[i].Rows
		size += frames[i].Size()
	}
	if size <= left || count == 0 {
		return frames, false
	}
	rows := newestRows(frames, count)
	slices.SortFunc(rows, newer)
	used := make([]int, len(frames))
	for i, item := range rows {
		frame := &frames[item.frame]
		n := used[item.frame]
		if n == 0 {
			left -= headerSize(frame)
		}
		left -= rowSize(frame, item.row, n)
		if left < 0 {
			rows = rows[:i]
			break
		}
		used[item.frame]++
	}
	return copyPage(frames, rows, order).frames, true
}

// The SDK's Size counts field text, tables and the grid or initial string offsets independently
// of row count. All other column bytes are charged one row at a time by rowSize.
func headerSize(frame *signals.Frame) int {
	const gridWidth = 16
	var header signals.Frame
	header.Meta = frame.Meta
	size := header.Size()
	for i := range frame.Fields {
		f := &frame.Fields[i]
		size += len(f.Name) + len(f.Display) + len(f.Unit)
		for _, label := range f.Labels {
			size += len(label.Key) + len(label.Value)
		}
		if f.OnGrid() {
			size += gridWidth
		}
		if f.Type == signals.TypeString {
			size += offsetWidth
		}
	}
	return size
}

const offsetWidth = 4

func rowSize(frame *signals.Frame, row, index int) int {
	const (
		numberWidth = 8
		codeWidth   = 2
		refWidth    = 4
	)
	size := 0
	for i := range frame.Fields {
		f := &frame.Fields[i]
		if f.Valid != nil && index%bitsPerByte == 0 {
			size++
		}
		switch f.Type {
		case signals.TypeTime, signals.TypeNumber, signals.TypeInt:
			if !f.OnGrid() {
				size += numberWidth
			}
		case signals.TypeString:
			size += len(f.Bytes(row)) + offsetWidth
		case signals.TypeBool:
			if index%bitsPerByte == 0 {
				size++
			}
		case signals.TypeEnum:
			size += codeWidth
		case signals.TypeSubject, signals.TypeSource:
			size += refWidth
		}
	}
	return size
}

func fitFrame(frame *signals.Frame, left int) (signals.Frame, bool) {
	header := *frame
	// Numeric projection packs one subject per row in request order. A cut must not
	// charge for or return the subjects of the omitted rows.
	numeric := frame.Meta.Kind == signals.KindNumeric
	if numeric {
		header.Meta.Subjects = nil
	}
	left -= headerSize(&header)
	var rows newest
	for i := range frame.Rows {
		if numeric {
			var subject signals.Frame
			subject.Meta.Subjects = frame.Meta.Subjects[i : i+1]
			left -= subject.Size()
		}
		left -= rowSize(frame, i, i)
		if left < 0 {
			break
		}
		rows = append(rows, pageRow{0, 0, i})
	}
	if len(rows) == 0 {
		var none signals.Frame
		return none, false
	}
	if numeric {
		header.Meta.Subjects = frame.Meta.Subjects[:len(rows)]
	}
	return copyRows(&header, rows), true
}

func copyRows(frame *signals.Frame, rows newest) signals.Frame {
	header := *frame
	header.Rows, header.Fields = len(rows), nil
	out := cloneFrame(&header)
	out.Fields = slices.Clone(frame.Fields)
	for i := range out.Fields {
		copyField(&out.Fields[i], &frame.Fields[i], rows)
	}
	return out
}

func copyField(out, field *signals.Field, rows newest) {
	out.Labels = slices.Clone(field.Labels)
	if field.Valid != nil {
		out.Valid = takeBits(rows, func(i int) bool { return !field.IsNull(i) })
	}
	switch field.Type {
	case signals.TypeTime:
		if !field.OnGrid() {
			out.Times = takeValues(field.Times, rows)
		}
	case signals.TypeInt:
		out.Ints = takeValues(field.Ints, rows)
	case signals.TypeNumber:
		out.Numbers = takeValues(field.Numbers, rows)
	case signals.TypeEnum:
		out.Codes = takeValues(field.Codes, rows)
	case signals.TypeBool:
		out.Bits = takeBits(rows, field.Bool)
	case signals.TypeSubject, signals.TypeSource:
		out.Refs = takeValues(field.Refs, rows)
	case signals.TypeString:
		out.Offsets = make([]uint32, len(rows)+1)
		for n, item := range rows {
			i := item.row
			out.Offsets[n+1] = out.Offsets[n] + (field.Offsets[i+1] - field.Offsets[i])
		}
		out.Blob = make([]byte, 0, out.Offsets[len(rows)])
		for _, item := range rows {
			out.Blob = append(out.Blob, field.Bytes(item.row)...)
		}
	}
}

func takeValues[T any](values []T, rows newest) []T {
	out := make([]T, len(rows))
	for i, item := range rows {
		out[i] = values[item.row]
	}
	return out
}

func takeBits(rows newest, set func(int) bool) []byte {
	out := make([]byte, (len(rows)+bitsPerByte-1)/bitsPerByte)
	for i, item := range rows {
		if set(item.row) {
			out[i/bitsPerByte] |= 1 << (i % bitsPerByte)
		}
	}
	return out
}
