package signals

import (
	"errors"
	"slices"
	"strconv"
	"time"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

// The places of the fields that admission reads in a frame, which the SDK's kinds fix: the value of a series or a numeric frame, the observed time of a numeric one, and the time
// and the last time of an events frame.
const (
	valueField      = 1
	observedAtField = 3
	eventTimeField  = 0
	eventLastField  = 1
)

// The sentences of a refusal. They are the host's, and no provider's text is in one: a refusal goes into a frame's message, which reaches a window, a log and an agent.
const (
	refusedFrame        = "the provider's frame was refused: it breaks the contract of a frame"
	refusedKind         = "the provider's frame was refused: its kind is not the kind of what was asked"
	refusedSignal       = "the provider's frame was refused: it answers for a signal that was not asked"
	refusedSubject      = "the provider's frame was refused: it names a subject that was not asked"
	refusedSource       = "the provider's frame was refused: its source is not the one that was asked"
	refusedSeries       = "the provider's frame was refused: the subject has more series for the signal than the cap allows"
	refusedResponseSize = "the provider's response was refused: it holds more bytes than the cap allows"
	refusedResponseRows = "the provider's response was refused: it holds more points than the cap allows"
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
	// Now is the host's clock when the response arrived. It is the only clock admission reads: a time in a frame is never used to order or to age anything.
	Now time.Time
}

// Refusal says that admission replaced a frame, and why. Message is a sentence of the host's.
type Refusal struct {
	// Index is the position of the frame in the response.
	Index   int
	Message string
}

// Admitted is what a provider's response is after admission: the frames of the response in their order, each one the provider's frame (with the times that are ahead of the
// host's clock made right, and the truncation that says so) or [signals.NoData] of the status failed, with the sentence of its refusal in place of it. A caller finds in
// Refused which frames were replaced and treats a pair that no frame answers as a status of its own.
type Admitted struct {
	Frames  []signals.Frame
	Refused []Refusal
}

// Admit checks every frame of a response that a provider answered, which is untrusted. A frame is kept only when it passes the SDK's validation; it is of the kind of the
// descriptor of its signal and its value field names a signal that was asked; every subject of its table was asked, through the connection of the request; its source is the
// source that was asked; and a subject has at most [signals.MaxSeriesPerSubject] series of a signal. The response is under [signals.MaxResponseBytes] and
// [signals.MaxPoints] together, and is refused as a whole when it is not.
//
// A source time that is ahead of the host's clock by at most [signals.MaxClockSkew] is kept as it is. One that is further ahead is made the host's clock, and the frame's
// truncation gets [signals.CauseClockSkew]. The times of a series are the request's own grid and are not changed, and a logs frame is not checked line by line: the line of a
// log is when the source wrote it, and a source may be wrong about it without the frame being so.
func Admit(ask *Ask, response signals.QueryResponse) Admitted {
	frames := response.Frames
	out := Admitted{Frames: make([]signals.Frame, len(frames)), Refused: nil}
	if message := refuseWhole(frames); message != "" {
		for i := range frames {
			out.refuse(ask, i, &frames[i], message)
		}
		return out
	}
	run := newAdmission(ask)
	for i := range frames {
		frame, message := run.admit(&frames[i])
		if message != "" {
			out.refuse(ask, i, &frames[i], message)
			continue
		}
		out.Frames[i] = frame
	}
	return out
}

// refuseWhole returns the sentence that refuses a whole response, and the empty text for a response that is within its caps.
func refuseWhole(frames []signals.Frame) string {
	if len(frames) > maxFrames {
		return refusedResponseLen
	}
	size, points := 0, 0
	for i := range frames {
		size += frames[i].Size()
		if frames[i].Meta.Kind == signals.KindSeries {
			points += frames[i].Rows
		}
		if size > signals.MaxResponseBytes {
			return refusedResponseSize
		}
		if points > signals.MaxPoints {
			return refusedResponseRows
		}
	}
	return ""
}

// refuse puts the frame of no data in place of frame i, of the kind that the provider's frame named when that is a kind, and of the first kind that was asked when it is not.
func (a *Admitted) refuse(ask *Ask, i int, frame *signals.Frame, message string) {
	kind := frame.Meta.Kind
	if !slices.Contains(signals.Kinds(), kind) {
		kind = firstKind(ask)
	}
	a.Frames[i] = signals.NoData(kind, signals.StatusFailed, message)
	a.Refused = append(a.Refused, Refusal{Index: i, Message: message})
}

// firstKind is the kind of frame that the first signal asked would be answered with, in the order of the kinds, and the numeric kind when no signal was asked.
func firstKind(ask *Ask) signals.Kind {
	asked := askedKinds(ask)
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

// admission is the state of one response: what was asked, and the series seen so far.
type admission struct {
	ask      *Ask
	kinds    map[signals.Kind]bool
	subjects map[string]struct{}
	asked    map[string]struct{}
	series   map[seriesKey]int
	nowMicro int64
}

// seriesKey is a subject and a signal: the series of one are counted against the cap.
type seriesKey struct {
	subject string
	signal  string
}

func newAdmission(ask *Ask) *admission {
	run := &admission{
		ask:      ask,
		kinds:    askedKinds(ask),
		subjects: make(map[string]struct{}, len(ask.Request.Subjects)),
		asked:    make(map[string]struct{}, len(ask.Request.Signals)),
		series:   make(map[seriesKey]int),
		nowMicro: ask.Now.UnixMicro(),
	}
	for i := range ask.Request.Subjects {
		subject := &ask.Request.Subjects[i]
		run.subjects[subjectID(subject.PluginID, &subject.Subject)] = struct{}{}
	}
	for _, id := range ask.Request.Signals {
		run.asked[id] = struct{}{}
	}
	return run
}

// admit returns the frame as it is admitted, or the sentence that refuses it.
func (r *admission) admit(frame *signals.Frame) (signals.Frame, string) {
	var none signals.Frame
	if err := frame.Validate(nil); err != nil {
		return none, refusedFrame + " (rule " + ruleOf(err) + ")"
	}
	if message := r.checkMeta(frame); message != "" {
		return none, message
	}
	if message := r.checkSeries(frame); message != "" {
		return none, message
	}
	admitted, clamped := clampClock(frame, r.nowMicro)
	if clamped {
		if err := admitted.Validate(nil); err != nil {
			return none, refusedClock
		}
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
		if _, asked := r.subjects[subjectID(entry.PluginID, &entry.Subject)]; !asked {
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
	name := frame.Fields[valueField].Name
	if _, asked := r.asked[name]; !asked {
		return refusedSignal
	}
	if kind, ok := r.ask.Descriptors[name].FrameKind(r.ask.Request.Window); !ok || kind != frame.Meta.Kind {
		return refusedKind
	}
	return ""
}

// checkSeries counts the series of a subject and a signal, and refuses the one that passes the cap.
func (r *admission) checkSeries(frame *signals.Frame) string {
	if frame.Meta.Kind != signals.KindSeries || frame.Meta.Status != signals.StatusOK || len(frame.Meta.Subjects) == 0 {
		return ""
	}
	entry := &frame.Meta.Subjects[0]
	key := seriesKey{subject: subjectID(entry.PluginID, &entry.Subject), signal: frame.Fields[valueField].Name}
	r.series[key]++
	if r.series[key] > signals.MaxSeriesPerSubject {
		return refusedSeries
	}
	return ""
}

// subjectID is text that two subjects share exactly when they name one subject of one plugin through one connection. Each part of it is led by its length, so that no two
// subjects write alike.
func subjectID(plugin string, subject *resourcev2.Subject) string {
	id := part(nil, plugin)
	id = part(id, subject.Route.Connection)
	if ref := subject.Reference; ref != nil {
		key, err := resourcev2.AddressKey(ref.Address)
		if err != nil {
			// An address with no key names nothing that a query asked, whatever its text: it is given a part that no request has.
			return string(part(id, "\x00invalid"))
		}
		id = part(id, "r"+key)
	} else {
		id = part(id, "")
	}
	if p := subject.Part; p != nil {
		id = part(id, "p"+p.Kind)
		id = part(id, p.Name)
	}
	return string(id)
}

func part(dst []byte, text string) []byte {
	dst = strconv.AppendInt(dst, int64(len(text)), 10) //nolint:mnd // The decimal base.
	dst = append(dst, ':')
	return append(dst, text...)
}

// clampClock makes right the source times of a frame that are ahead of the host's clock by more than [signals.MaxClockSkew]: the observed time of a series, the observed times
// of a numeric frame, and the times of the events of an events frame. It returns the frame as it was, with false, when no time is, and otherwise a copy that shares every
// column it did not change, with the truncation that says so. It never changes the frame it is given.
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
	causes := append(slices.Clone(frame.Meta.Truncated.Causes), signals.CauseClockSkew)
	out.Meta.Truncated = signals.Cut(causes...)
	return out, true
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
