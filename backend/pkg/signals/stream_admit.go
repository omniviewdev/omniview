package signals

import (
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
// the frame it is given. A frame that is refused takes nothing into the session.
//
// The SDK's Validate is the check of the frame itself, which reads each body of a logs frame once. The host looks at no line besides: the time of a log is when the source
// wrote it, and is not made right.
func (a *streamAdmission) admit(frame *signals.Frame, now time.Time) (signals.Frame, bool) {
	var none signals.Frame
	meta := &frame.Meta
	if !a.follows(meta) || frame.Validate(&a.tables) != nil || !a.asked(meta.Subjects) {
		return none, false
	}
	admitted, clamped := clampClock(frame, now.UnixMicro())
	// A clamp can put events out of their order, which is checked before the session takes the frame's entries.
	if clamped && admitted.Validate(&a.tables) != nil {
		return none, false
	}
	if a.tables.Add(frame) != nil {
		return none, false
	}
	a.seq++
	a.subjects += uint32(len(meta.Subjects)) //nolint:gosec // Validate holds a table to MaxTableEntries.
	a.sources += uint32(len(meta.Sources))   //nolint:gosec // Validate holds a table to MaxTableEntries.
	if admitted.Meta.Status != signals.StatusOK {
		admitted.Meta.Message = frameSentence(admitted.Meta.Status)
	}
	if a.route != "" && len(admitted.Meta.Subjects) != 0 {
		admitted.Meta.Subjects = slices.Clone(admitted.Meta.Subjects)
		for i := range admitted.Meta.Subjects {
			admitted.Meta.Subjects[i].Subject.Route.Connection = a.route
		}
	}
	return admitted, true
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
	return (len(meta.Subjects) == 0 || meta.Subjects[0].N == a.subjects) && (len(meta.Sources) == 0 || meta.Sources[0].N == a.sources)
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
