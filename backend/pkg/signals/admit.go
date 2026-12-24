package signals

import (
	"errors"
	"slices"
	"time"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

// The SDK fixes the order of the columns for each frame kind.
const (
	seriesTimeField = 0
	subjectField    = 0
	valueField      = 1
	statusField     = 2
	observedAtField = 3
	eventTimeField  = 0
	eventLastField  = 1
)

// The sentences of a refusal. They are the host's, and no provider's text is in one: a refusal goes into a frame's message, which reaches a window, a log and an agent.
const (
	refusedFrame        = "the provider's frame was refused: it breaks the contract of a frame"
	refusedKind         = "the provider's frame was refused: its kind is not the kind of what was asked"
	refusedSignal       = "the provider's frame was refused: it answers for a signal that was not asked"
	refusedUnit         = "the provider's frame was refused: its unit does not match the signal"
	refusedWindow       = "the provider's frame was refused: a point is outside the requested range or grid"
	refusedPair         = "the provider's frame was refused: a subject already has a value or status for this signal"
	refusedSubject      = "the provider's frame was refused: it names a subject that was not asked"
	refusedSource       = "the provider's frame was refused: its source is not the one that was asked"
	refusedSeries       = "the provider's frame was refused: the subject has more series for the signal than the cap allows"
	refusedResponseSize = "the provider's response was refused: it holds more bytes than the cap allows"
	refusedPoints       = "the provider's response was refused: it holds more points than the cap allows"
	refusedResponseRows = "the provider's response was refused: it holds more rows than were requested"
	refusedResponseLen  = "the provider's response was refused: it holds more frames than a query can ask for"
	refusedClock        = "the provider's frame was refused: it is not valid once its clock is made right"
)

// maxFrames is the most frames a response holds: one for each series that a subject and a signal may have.
const maxFrames = signals.MaxSubjects * signals.MaxSignals * signals.MaxSeriesPerSubject

// Ask is what admission checks a provider's response against: the request the hub made, the source it asked, the descriptors of the signals it asked for, and the host's clock.
type Ask struct {
	// Request is the request that was sent to the provider.
	Request signals.QueryRequest
	// Source is the source that the hub asked. A frame with data names it, and no other.
	Source signals.Source
	// Descriptors are the descriptors of the signals of the request, by signal id. A signal that is not in it was not asked.
	Descriptors map[string]signals.Descriptor
	// Now is the host's clock when the response arrived. It bounds clock skew; sample freshness is relative to the request's At.
	Now time.Time
}

// Refusal says that admission replaced a frame, and why. Message is a sentence of the host's.
type Refusal struct {
	// Index is the position of the frame in the response, or -1 for one refusal in place of an oversized response.
	Index   int
	Message string
}

// Admitted holds the frames in response order, replacing a refused frame with [signals.NoData] and a host sentence.
// If the frame count or the replacements themselves exceed the response budget, one refusal stands for the whole response.
type Admitted struct {
	Frames  []signals.Frame
	Refused []Refusal
}

// Admit checks each untrusted frame against the SDK and the request's subjects, source, signals, units and window.
// A subject and signal get one numeric answer or at most [signals.MaxSeriesPerSubject] series. Stale samples become missing.
// The byte, point and requested row budgets apply across frames. Exceeding any of them refuses the response as a whole.
//
// A source time that is ahead of the host's clock by at most [signals.MaxClockSkew] is kept as it is. One that is further ahead is made the host's clock, and the frame's
// truncation gets [signals.CauseClockSkew]. The times of a series are the request's own grid and are not changed, and a logs frame is not checked line by line: the line of a
// log is when the source wrote it, and a source may be wrong about it without the frame being so.
func Admit(ask *Ask, response signals.QueryResponse) Admitted {
	frames := response.Frames
	kinds := askedKinds(ask)
	fallback := firstKind(kinds)
	if len(frames) > maxFrames {
		return responseRefusal(fallback, refusedResponseLen)
	}

	// Empty and malformed frames can cost zero bytes on input. Grow only as admitted frames fit the output budget.
	capacity := min(len(frames), signals.MaxResponseBytes/signals.MaxMessageBytes)
	out := Admitted{Frames: make([]signals.Frame, 0, capacity), Refused: nil}
	run := newAdmission(ask, kinds)
	input, output := 0, 0
	for i := range frames {
		frame := &frames[i]
		size := frame.Size()
		input += size
		if input > signals.MaxResponseBytes {
			return out.refuseAll(frames, fallback, refusedResponseSize)
		}
		if err := frame.Validate(nil); err != nil {
			out.refuse(frame.Meta.Kind, fallback, refusedFrame+" (rule "+ruleOf(err)+")")
		} else if limit := run.chargeRows(frame); limit != "" {
			return out.refuseAll(frames, fallback, limit)
		} else if admitted, message := run.admit(frame); message != "" {
			out.refuse(frame.Meta.Kind, fallback, message)
		} else {
			out.Frames = append(out.Frames, admitted)
		}
		// Only a replacement, a host message or a newly nullable value column changes the byte count.
		answer := &out.Frames[i]
		if answer.Meta.Status != signals.StatusOK {
			size = answer.Size()
		} else if answer.Meta.Kind == signals.KindNumeric {
			size += len(answer.Fields[valueField].Valid) - len(frame.Fields[valueField].Valid)
		}
		output += size
		if output > signals.MaxResponseBytes {
			return responseRefusal(fallback, refusedResponseSize)
		}
	}
	return out
}

func responseRefusal(kind signals.Kind, message string) Admitted {
	return Admitted{
		Frames:  []signals.Frame{signals.NoData(kind, signals.StatusFailed, message)},
		Refused: []Refusal{{Index: -1, Message: message}},
	}
}

// refuseAll preserves frame positions when the replacements fit. Never amplify an oversized response into oversized diagnostics.
func (a Admitted) refuseAll(frames []signals.Frame, fallback signals.Kind, message string) Admitted {
	if len(frames) > signals.MaxResponseBytes/len(message) {
		return responseRefusal(fallback, message)
	}
	a.Frames = a.Frames[:0]
	a.Refused = a.Refused[:0]
	for i := range frames {
		a.refuse(frames[i].Meta.Kind, fallback, message)
	}
	return a
}

func (a *Admitted) refuse(kind, fallback signals.Kind, message string) {
	if kind.Code() == 0 {
		kind = fallback
	}
	a.Refused = append(a.Refused, Refusal{Index: len(a.Frames), Message: message})
	a.Frames = append(a.Frames, signals.NoData(kind, signals.StatusFailed, message))
}

// firstKind chooses a requested kind for a refusal when the provider didn't supply a valid one.
func firstKind(asked map[signals.Kind]bool) signals.Kind {
	for _, kind := range signals.Kinds() {
		if asked[kind] {
			return kind
		}
	}
	return signals.KindNumeric
}

// askedKinds is the set of kinds of frame that the request can be answered with.
func askedKinds(ask *Ask) map[signals.Kind]bool {
	kinds := make(map[signals.Kind]bool, len(signals.Kinds()))
	for _, id := range ask.Request.Signals {
		if kind, ok := ask.Descriptors[id].FrameKind(ask.Request.Window); ok {
			kinds[kind] = true
		}
	}
	return kinds
}

// Each requested signal gets a counter per request subject on its first answer. Frame-local table numbers do not identify subjects across frames.
type admission struct {
	ask      *Ask
	kinds    map[signals.Kind]bool
	subjects map[subjectKey]int
	counts   map[string][]uint8
	points   int
	rows     int
	nowMicro int64
}

func newAdmission(ask *Ask, kinds map[signals.Kind]bool) *admission {
	run := &admission{
		ask:      ask,
		kinds:    kinds,
		subjects: make(map[subjectKey]int, len(ask.Request.Subjects)),
		counts:   make(map[string][]uint8, len(ask.Request.Signals)),
		points:   0,
		rows:     0,
		nowMicro: ask.Now.UnixMicro(),
	}
	for i := range ask.Request.Subjects {
		subject := &ask.Request.Subjects[i]
		var address string
		if ref := subject.Subject.Reference; ref != nil {
			key, err := resourcev2.AddressKey(ref.Address)
			if err != nil {
				continue // An invalid address cannot match a validated subject.
			}
			address = key
		}
		run.subjects[subjectID(subject.PluginID, address, &subject.Subject)] = i
	}
	for _, id := range ask.Request.Signals {
		run.counts[id] = nil
	}
	return run
}

// chargeRows runs only after Validate has bounded Rows and checked it against every column.
func (r *admission) chargeRows(frame *signals.Frame) string {
	switch frame.Meta.Kind {
	case signals.KindSeries:
		r.points += frame.Rows
		if r.points > signals.MaxPoints {
			return refusedPoints
		}
	case signals.KindLogs, signals.KindEvents:
		r.rows += frame.Rows
		if rows := r.ask.Request.Window.Rows; rows != nil && r.rows > rows.Limit {
			return refusedResponseRows
		}
	case signals.KindNumeric:
	}
	return ""
}

// admit checks a validated frame against the request, then normalizes it without changing the provider's frame.
func (r *admission) admit(frame *signals.Frame) (signals.Frame, string) {
	var none signals.Frame
	if message := r.checkMeta(frame); message != "" {
		return none, message
	}
	admitted, clamped := clampClock(frame, r.nowMicro)
	if admitted.Meta.Status != signals.StatusOK {
		admitted.Meta.Message = frameSentence(admitted.Meta.Status)
	} else if admitted.Meta.Kind == signals.KindNumeric {
		markStale(&admitted, r.ask.Request.Window.Current, clamped)
	}
	if clamped {
		if err := admitted.Validate(nil); err != nil {
			return none, refusedClock
		}
	}
	if message := r.claimPairs(&admitted); message != "" {
		return none, message
	}
	return admitted, ""
}

// ruleOf names the rule of a refusal of the SDK. The name is a word of the SDK's, never a provider's text.
func ruleOf(err error) string {
	var refusal *signals.Error
	if errors.As(err, &refusal) {
		return string(refusal.Rule)
	}
	return "unknown"
}

// checkMeta checks what a frame says about itself against what was asked: its kind, its signal, its source and its subjects.
func (r *admission) checkMeta(frame *signals.Frame) string {
	var noSource signals.Source
	meta := &frame.Meta
	if !r.kinds[meta.Kind] {
		return refusedKind
	}
	if meta.Status == signals.StatusOK {
		if meta.Source != r.ask.Source {
			return refusedSource
		}
		if message := r.checkSignal(frame); message != "" {
			return message
		}
	} else if meta.Source != noSource && meta.Source != r.ask.Source {
		return refusedSource
	}
	for i := range meta.Subjects {
		entry := &meta.Subjects[i]
		if _, asked := r.subjects[entryID(entry)]; !asked {
			return refusedSubject
		}
	}
	return ""
}

// checkSignal checks that the value field of a series or a numeric frame names a signal that was asked, and that the signal is answered by a frame of this kind. A logs or an
// events frame has no value field: the signal it answers is told by its kind, which checkMeta has held to what was asked.
func (r *admission) checkSignal(frame *signals.Frame) string {
	if frame.Meta.Kind != signals.KindSeries && frame.Meta.Kind != signals.KindNumeric {
		return ""
	}
	field := &frame.Fields[valueField]
	if _, asked := r.counts[field.Name]; !asked {
		return refusedSignal
	}
	desc := r.ask.Descriptors[field.Name]
	if kind, ok := desc.FrameKind(r.ask.Request.Window); !ok || kind != frame.Meta.Kind {
		return refusedKind
	}
	if field.Unit != desc.Unit {
		return refusedUnit
	}
	if frame.Meta.Kind == signals.KindSeries && !inRange(frame, r.ask.Request.Window.Range) {
		return refusedWindow
	}
	return ""
}

// Validate established increasing times and checked the frame's own window. The request may have a different origin, step or end.
func inRange(frame *signals.Frame, window *signals.Window) bool {
	if frame.Rows == 0 {
		return true
	}
	times := &frame.Fields[seriesTimeField]
	if times.TimeAt(0) < window.From || times.TimeAt(frame.Rows-1) > window.To {
		return false
	}
	if window.Step == 0 {
		return true
	}
	if times.OnGrid() {
		return (times.Grid.From-window.From)%window.Step == 0 && (frame.Rows == 1 || times.Grid.Step%window.Step == 0)
	}
	for _, at := range times.Times {
		if (at-window.From)%window.Step != 0 {
			return false
		}
	}
	return true
}

// claimPairs commits the whole frame or none of it. A refused numeric frame must not block a later answer for a different pair.
func (r *admission) claimPairs(frame *signals.Frame) string {
	kind := frame.Meta.Kind
	if frame.Meta.Status != signals.StatusOK || (kind != signals.KindSeries && kind != signals.KindNumeric) {
		return ""
	}
	signal := frame.Fields[valueField].Name
	counts := r.counts[signal]
	if counts == nil {
		counts = make([]uint8, len(r.ask.Request.Subjects))
		r.counts[signal] = counts
	}
	subject := func(n uint32) int { return r.subjects[entryID(&frame.Meta.Subjects[n])] }
	if kind == signals.KindSeries {
		id := subject(0)
		if counts[id] >= signals.MaxSeriesPerSubject {
			return refusedSeries
		}
		counts[id]++
		return ""
	}
	refs := frame.Fields[subjectField].Refs
	for i, n := range refs {
		id := subject(n)
		if counts[id] != 0 {
			for _, earlier := range refs[:i] {
				counts[subject(earlier)] = 0
			}
			return refusedPair
		}
		counts[id] = 1
	}
	return ""
}

// subjectKey uses the canonical address and the incarnation separately: a recreated resource has the same address.
type subjectKey struct {
	plugin, connection, address string
	incarnation                 string
	hasIncarnation              bool
	partKind, partName          string
}

func entryID(entry *signals.SubjectEntry) subjectKey {
	// Validate has already checked AddressKey against the reference.
	return subjectID(entry.PluginID, entry.AddressKey, &entry.Subject)
}

func subjectID(plugin, address string, subject *resourcev2.Subject) subjectKey {
	var id subjectKey
	id.plugin, id.connection, id.address = plugin, subject.Route.Connection, address
	if ref := subject.Reference; ref != nil && ref.Incarnation != nil {
		id.hasIncarnation = true
		id.incarnation = *ref.Incarnation
	}
	if part := subject.Part; part != nil {
		id.partKind, id.partName = part.Kind, part.Name
	}
	return id
}

// markStale leaves existing failures alone. With an explicit age limit, a value with no observation time cannot establish freshness.
func markStale(frame *signals.Frame, read *signals.CurrentRead, ownFields bool) {
	if read.MaxSampleAge == 0 {
		return
	}
	oldest := read.At - read.MaxSampleAge.Microseconds()
	observed := &frame.Fields[observedAtField]
	changed := false
	for i, at := range observed.Times {
		if frame.Fields[valueField].IsNull(i) || (!observed.IsNull(i) && at >= oldest) {
			continue
		}
		if !changed {
			if !ownFields {
				frame.Fields = slices.Clone(frame.Fields)
			}
			copyNumericValues(frame)
			changed = true
		}
		frame.Fields[valueField].Numbers[i] = 0
		frame.Fields[valueField].Valid[i/bitsPerByte] &^= 1 << (i % bitsPerByte)
		frame.Fields[statusField].Codes[i] = uint16(signals.StatusMissing.Code()) //nolint:gosec // Status codes are the SDK's uint16 vocabulary.
	}
}

const bitsPerByte = 8

// copyNumericValues makes the mutable columns private. Nil validity means all rows were present; unused bits must stay clear.
func copyNumericValues(frame *signals.Frame) {
	value := &frame.Fields[valueField]
	value.Numbers = slices.Clone(value.Numbers)
	frame.Fields[statusField].Codes = slices.Clone(frame.Fields[statusField].Codes)
	if value.Valid != nil {
		value.Valid = slices.Clone(value.Valid)
		return
	}
	value.Valid = make([]byte, (frame.Rows+bitsPerByte-1)/bitsPerByte)
	for i := range frame.Rows {
		value.Valid[i/bitsPerByte] |= 1 << (i % bitsPerByte)
	}
}

// clampClock makes right the source times of a frame that are ahead of the host's clock by more than [signals.MaxClockSkew]: the observed time of a series, the observed times
// of a numeric frame, and the times of the events of an events frame. It returns the frame as it was, with false, when no time is, and otherwise a copy that shares every
// column it did not change, with the truncation that says so. It never changes the frame it is given. An events frame that was clamped is leveled too ([levelEvents]),
// for a read and for a live frame alike.
func clampClock(frame *signals.Frame, nowMicro int64) (signals.Frame, bool) {
	limit := nowMicro + signals.MaxClockSkew.Microseconds()
	out := *frame
	changed := false
	if at := out.Meta.ObservedAt; at != nil && *at > limit {
		out.Meta.ObservedAt = &nowMicro
		changed = true
	}
	switch frame.Meta.Kind {
	case signals.KindNumeric:
		changed = clampField(&out, observedAtField, limit, nowMicro) || changed
	case signals.KindEvents:
		changed = clampField(&out, eventTimeField, limit, nowMicro) || changed
		changed = clampField(&out, eventLastField, limit, nowMicro) || changed
	case signals.KindSeries, signals.KindLogs:
	}
	if !changed {
		return *frame, false
	}
	if frame.Meta.Kind == signals.KindEvents {
		levelEvents(&out, nowMicro)
	}
	causes := append(slices.Clone(frame.Meta.Truncated.Causes), signals.CauseClockSkew)
	out.Meta.Truncated = signals.Cut(causes...)
	return out, true
}

// levelEvents makes every time of an events frame that was clamped the host's clock at most. Moving only the times that are too far ahead can put a valid frame out of its
// newest-first order, and a host with a slow clock would then refuse every read and end every live session. The smaller of a time and the clock keeps the order.
func levelEvents(frame *signals.Frame, nowMicro int64) {
	fields := slices.Clone(frame.Fields)
	for _, index := range [...]int{eventTimeField, eventLastField} {
		times := slices.Clone(fields[index].Times)
		for i := range times {
			times[i] = min(times[i], nowMicro)
		}
		fields[index].Times = times
	}
	frame.Fields = fields
}

// clampField makes the times of one field of the frame that are after limit the host's clock. The frame holds a copy of the field before the first change, and shares the rest.
func clampField(frame *signals.Frame, index int, limit, nowMicro int64) bool {
	if index >= len(frame.Fields) {
		return false
	}
	field := frame.Fields[index]
	if field.Type != signals.TypeTime || field.OnGrid() {
		return false
	}
	first := -1
	for i, at := range field.Times {
		if at > limit && !field.IsNull(i) {
			first = i
			break
		}
	}
	if first < 0 {
		return false
	}
	times := slices.Clone(field.Times)
	for i := first; i < len(times); i++ {
		if times[i] > limit && !field.IsNull(i) {
			times[i] = nowMicro
		}
	}
	fields := slices.Clone(frame.Fields)
	field.Times = times
	fields[index] = field
	frame.Fields = fields
	return true
}
