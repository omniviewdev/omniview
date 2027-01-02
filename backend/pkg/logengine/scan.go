package logengine

import (
	"slices"

	"github.com/omniviewdev/plugin-sdk/pkg/signals"
	"github.com/omniviewdev/plugin-sdk/pkg/text/scan"
)

// scanner reads one line at a time and has the names of the fields that it met.
type scanner struct {
	*scan.Scanner
	keys   *scan.Keys
	record scan.Record
}

func newScanner() *scanner {
	keys := scan.NewKeys()
	return &scanner{Scanner: scan.NewScanner(keys), keys: keys, record: scan.Record{}} //nolint:exhaustruct // The scanner fills it.
}

// scanner returns one that no other goroutine uses until it is given back.
func (e *Engine) scanner() *scanner {
	s, _ := e.scanners.Get().(*scanner)
	s.Near = e.clock.Now().UnixMicro()
	return s
}

// release gives a scanner back. One that might not have room for the names of the next line goes, as that line would lose its fields.
func (e *Engine) release(s *scanner) {
	if s.keys.Len() <= scan.MaxKeys-scan.MaxFields {
		e.scanners.Put(s)
	}
}

// scanned is a line of a frame after it was read.
type scanned struct {
	entry

	// ownTime is the time that the text of the line holds, and zero for none.
	ownTime int64
}

// spansAtOnce is how many places of lines have one array.
const spansAtOnce = 1024

// scanFrame reads the lines of a logs frame. They stay views of the frame, which nobody changes. The level that the source gave wins over the one that the line holds. With marked
// the lines have their marks.
func (e *Engine) scanFrame(frame *signals.Frame, marked bool) []scanned {
	if frame.Rows == 0 || len(frame.Fields) == 0 {
		return nil
	}
	s := e.scanner()
	defer e.release(s)
	times, bodies, levels := &frame.Fields[columnTime], &frame.Fields[columnBody], &frame.Fields[columnSeverity]
	origins, replays := &frame.Fields[columnOrigin], &frame.Fields[columnReplay]
	lines := make([]scanned, frame.Rows)
	var spans []scan.Span // One array for those of many lines.
	for i := range lines {
		text := bodies.Bytes(i)
		s.Scan(text, &s.record)
		line := &lines[i]
		line.text, line.time, line.ownTime, line.format = text, times.TimeAt(i), s.record.Time, codeOf(s.record.Format)
		if levels.IsNull(i) || levels.Codes[i] == 0 {
			line.level = uint8(s.record.Level.Rank()) //nolint:gosec // At most 6.
			if s.record.Flags&scan.FlagLevelDerived != 0 {
				line.flags |= FlagLevelDerived
			}
		} else {
			line.level = uint8(levels.Codes[i]) //nolint:gosec // At most 6, which the hub has checked.
		}
		switch int(origins.Codes[i]) {
		case signals.OriginPrevious.Code():
			line.flags |= FlagPrevious
		case signals.OriginSystem.Code():
			line.flags |= FlagSystem
		}
		if replays.Bool(i) {
			line.flags |= FlagReplay
		}
		if marked {
			if cap(spans)-len(spans) < len(s.record.Spans) {
				spans = make([]scan.Span, 0, max(len(s.record.Spans), spansAtOnce))
			}
			at := len(spans)
			spans = append(spans, s.record.Spans...)
			line.marks = marks{spans: spans[at:len(spans):len(spans)], styles: slices.Clone(s.record.Styles), read: true}
		}
	}
	return lines
}

// Spans gives each of the lines in turn with the places that stand out and the styles that these name, for a reader that draws them. It reads a line again when the log did not
// keep them. They are not to be changed, and are the callee's only until it returns. A marker has none.
func (e *Engine) Spans(lines []Line, each func(line *Line, spans []scan.Span, styles []scan.Style)) {
	s := e.scanner()
	defer e.release(s)
	for i := range lines {
		line := &lines[i]
		if line.marks.read || line.Flags&FlagJoined != 0 { // A marker has no text to read.
			each(line, line.marks.spans, line.marks.styles)
			continue
		}
		s.Scan(line.Text, &s.record)
		each(line, s.record.Spans, s.record.Styles)
	}
}

// Detail is a line with what can be read from its text.
type Detail struct {
	Line

	// Message is what the line tells a person, without color codes. It is the whole line when no part of it is marked as the message, and empty for a JSON line without one.
	Message string
	Fields  []Field
	// Cut says that the line is over a limit of the scanner, so that not all of its fields are here.
	Cut bool
}

// Field is a name in a line and its value.
type Field struct {
	Name, Value string
	Kind        scan.Kind
}

// Detail reads the line with the number, or returns [ErrNotHeld].
func (l *Log) Detail(number uint64) (Detail, error) {
	page, err := l.Read(number, 1, 0)
	if err != nil {
		return Detail{}, err
	}
	if len(page.Lines) == 0 || page.Lines[0].Number != number {
		return Detail{}, ErrNotHeld
	}
	line := page.Lines[0]
	s := l.engine.scanner()
	defer l.engine.release(s)
	s.Scan(line.Text, &s.record)
	detail := Detail{Line: line, Message: string(s.record.Bytes(line.Text, s.record.Message)), Fields: make([]Field, len(s.record.Fields)), Cut: s.record.Flags&scan.FlagCut != 0}
	for i, field := range s.record.Fields {
		detail.Fields[i] = Field{Name: s.keys.Name(field.Key), Value: string(s.record.Bytes(line.Text, field.Value)), Kind: field.Kind}
	}
	return detail, nil
}
