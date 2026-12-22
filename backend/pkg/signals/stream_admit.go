package signals

import (
	"math"
	"slices"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

// streamAdmission is what the frames and the reports of one live session are held to: what was asked, and what the session already holds. It keeps the numbers and the
// weights of the table entries, which the SDK bounds, and nothing of their text. It is used by one delivery at a time.
type streamAdmission struct {
	kind   signals.Kind
	source signals.Source
	// plugin is the origin's, which every subject of the session is of, and connection the provider's, which every subject is reached through as the provider was asked.
	plugin, connection string
	// route is the origin's connection, which every subject is given back, and empty when it is the provider's.
	route  string
	tables signals.SessionTables
	// seq is the number of the last frame taken, and subjects and sources the numbers that the next new entries get. A number is never used again.
	seq               uint64
	subjects, sources uint32
}

func newStreamAdmission(desc *signals.Descriptor, plugin string, origin, source access.Key) streamAdmission {
	a := streamAdmission{
		kind: desc.Kind, source: desc.Source, plugin: plugin, connection: source.Connection,
		route: "", tables: signals.SessionTables{}, seq: 0, subjects: 0, sources: 0,
	}
	if source.Connection != origin.Connection {
		a.route = origin.Connection
	}
	return a
}

// admit checks an untrusted stream frame and returns the one the sink is given, which shares every column of the provider's that it did not have to change. It never changes
// the frame it is given. A frame that is refused takes nothing into the session. What is checked, and charged to the session's caps, is what the sink is given: with the
// origin's route, which may be longer than the provider's.
//
// The SDK's Validate is the check of the frame itself, which reads each body of a logs frame once. The host looks at no line besides: the time of a log is when the source
// wrote it, and is not made right.
func (a *streamAdmission) admit(frame *signals.Frame, now time.Time) (signals.Frame, bool) {
	var none signals.Frame
	meta := &frame.Meta
	if !a.follows(meta) || !a.asked(meta.Subjects) {
		return none, false
	}
	projected := a.project(frame)
	if projected.Validate(&a.tables) != nil {
		return none, false
	}
	admitted, clamped := clampClock(&projected, now.UnixMicro())
	if clamped && a.kind == signals.KindEvents {
		levelEvents(&admitted, now.UnixMicro())
	}
	if a.tables.Add(&projected) != nil {
		return none, false
	}
	a.seq++
	a.subjects += uint32(len(meta.Subjects)) //nolint:gosec // Validate holds a table to MaxTableEntries.
	a.sources += uint32(len(meta.Sources))   //nolint:gosec // Validate holds a table to MaxTableEntries.
	if admitted.Meta.Status != signals.StatusOK {
		admitted.Meta.Message = frameSentence(admitted.Meta.Status)
	}
	return admitted, true
}

// project returns the frame with its new subjects on the origin's route. It shares everything else.
func (a *streamAdmission) project(frame *signals.Frame) signals.Frame {
	out := *frame
	if a.route != "" && len(out.Meta.Subjects) != 0 {
		out.Meta.Subjects = slices.Clone(out.Meta.Subjects)
		for i := range out.Meta.Subjects {
			out.Meta.Subjects[i].Subject.Route.Connection = a.route
		}
	}
	return out
}

// levelEvents makes every time of a live events frame that was clamped the host's clock at most. [clampClock] moves only the times that are too far ahead, which can put a
// valid frame out of its newest-first order, and a host with a slow clock would then end the session on every open. The smaller of a time and the clock keeps the order.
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

// follows says whether a frame is the next of the session: its number, its kind, its source and the numbers of its new entries.
func (a *streamAdmission) follows(meta *signals.Meta) bool {
	if meta.Seq == nil || *meta.Seq != a.seq+1 || meta.Kind != a.kind {
		return false
	}
	// A frame of no data may name no source.
	var none signals.Source
	if meta.Source != a.source && (meta.Status == signals.StatusOK || meta.Source != none) {
		return false
	}
	subjects, sources := len(meta.Subjects), len(meta.Sources)
	// The counts are held before anything is made of them.
	if subjects > signals.MaxTableEntries || sources > signals.MaxTableEntries {
		return false
	}
	// A number is never used again, so a session whose counter cannot count the new entries takes none of them.
	if uint64(a.subjects)+uint64(subjects) > math.MaxUint32 || uint64(a.sources)+uint64(sources) > math.MaxUint32 {
		return false
	}
	return (subjects == 0 || meta.Subjects[0].N == a.subjects) && (sources == 0 || meta.Sources[0].N == a.sources)
}

// asked says whether every new subject is of the origin's plugin, on the connection that the provider was asked on.
func (a *streamAdmission) asked(subjects []signals.SubjectEntry) bool {
	for i := range subjects {
		entry := &subjects[i]
		if entry.PluginID != a.plugin || entry.Subject.Route.Connection != a.connection {
			return false
		}
	}
	return true
}

// report checks a report, and takes a retirement out of the session's tables.
func (a *streamAdmission) report(event *signals.SessionEvent) bool {
	if event.Validate() != nil {
		return false
	}
	return event.Kind != signals.SessionRetired || a.tables.Retire(event.Retired) == nil
}
