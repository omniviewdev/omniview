package logengine

import (
	"slices"
	"time"
	"unsafe"

	"github.com/omniviewdev/plugin-sdk/pkg/severity"
	"github.com/omniviewdev/plugin-sdk/pkg/text/scan"
)

// A block is sealed once it holds this many lines or this much text.
const (
	maxBlockLines = 4096
	maxBlockText  = 1 << 20
)

// Flags say what a line is besides its text.
type Flags uint8

const (
	// FlagJoined is an entry that is no line but a marker: the lines that a source already held when it joined the log follow it, [Line.Joined] of them.
	FlagJoined Flags = 1 << iota
	// FlagPrevious is a line of the instance before the current one.
	FlagPrevious
	// FlagSystem is a line that the SDK wrote, and not the source.
	FlagSystem
	// FlagReplay is a line that the source already held when its stream opened.
	FlagReplay
	// FlagLevelDerived is a line that states no level, whose level was worked out, as from the status of a request.
	FlagLevelDerived
)

// entry is a line on its way into a block.
type entry struct {
	text []byte
	// time is in microseconds since the Unix epoch, and zero for none. A marker has the count of its lines here.
	time int64
	from *source
	// level is a [severity.Severity.Rank] and format a code of formatOf.
	level, format uint8
	flags         Flags
	marks         marks
}

// marks are the places of a line that stand out and the styles that they name. read is false for a line that has to be read for them again.
type marks struct {
	spans  []scan.Span
	styles []scan.Style
	read   bool
}

// block is a run of entries: their text end to end, and a column for each thing that is known of them. It only grows, and it is never changed once it is sealed, so a copy of the
// struct that was made under the lock of the log is read without it. What is in reach of a copy stays as it is while the block grows behind it.
type block struct {
	// first is the number of the first entry.
	first uint64
	// sealed is when the block was sealed, which is when its newest line came. It is zero for the open block of a log.
	sealed time.Time

	text    []byte
	ends    []uint32 // Where the text of each entry ends.
	times   []int64
	sources []uint32
	levels  []uint8
	formats []uint8
	flags   []Flags
	// marks are those of the last lines, as many as there are, and markSize the bytes that they point to. They save the readers that follow a log from reading each line again,
	// take more than most lines do, and so go with [block.forgetMarks] before long.
	marks    []marks
	markSize int64
}

func newBlock(first uint64) *block {
	return &block{first: first, sealed: time.Time{}, text: nil, ends: nil, times: nil, sources: nil, levels: nil, formats: nil, flags: nil, marks: nil, markSize: 0}
}

func (b *block) len() int     { return len(b.ends) }
func (b *block) next() uint64 { return b.first + uint64(len(b.ends)) }
func (b *block) full() bool   { return len(b.ends) >= maxBlockLines || len(b.text) >= maxBlockText }

// size is the bytes that the block keeps from others, whether or not they are used yet.
func (b *block) size() int64 {
	return room(b.text) + room(b.ends) + room(b.times) + room(b.sources) + room(b.levels) + room(b.formats) + room(b.flags) +
		room(b.marks) + b.markSize
}

// room is the bytes that a slice can grow to without a new one.
func room[E any](s []E) int64 {
	var element E
	return int64(cap(s)) * int64(unsafe.Sizeof(element)) //nolint:gosec // A few bytes.
}

func (b *block) add(e *entry) {
	b.text = append(b.text, e.text...)
	b.ends = append(b.ends, uint32(len(b.text))) //nolint:gosec // A block takes one line past maxBlockText, and a line is at most 1 MiB.
	b.times = append(b.times, e.time)
	b.sources = append(b.sources, e.from.Number)
	b.levels = append(b.levels, e.level)
	b.formats = append(b.formats, e.format)
	b.flags = append(b.flags, e.flags)
	if !e.marks.read {
		b.forgetMarks() // They are those of the last lines.
		return
	}
	b.marks = append(b.marks, e.marks)
	b.markSize += e.marks.size()
}

func (b *block) forgetMarks() { b.marks, b.markSize = nil, 0 }

func (m *marks) size() int64 { return room(m.spans) + room(m.styles) }

// seal gives back the room that the block had left to grow. Its columns are new ones, so what a reader has of the old stays as it was.
func (b *block) seal(now time.Time) {
	b.sealed = now
	b.text, b.ends, b.times, b.sources = slices.Clone(b.text), slices.Clone(b.ends), slices.Clone(b.times), slices.Clone(b.sources)
	b.levels, b.formats, b.flags = slices.Clone(b.levels), slices.Clone(b.formats), slices.Clone(b.flags)
}

// start is where the text of entry i begins.
func (b *block) start(i int) uint32 {
	if i == 0 {
		return 0
	}
	return b.ends[i-1]
}

// offset is the place of the number in the block: zero for one before it, and the length for one behind it.
func (b *block) offset(number uint64) int {
	return int(min(max(number, b.first)-b.first, uint64(len(b.ends)))) //nolint:gosec // At most the length of the block.
}

func (b *block) line(i int) Line {
	line := Line{
		Number: b.first + uint64(i), //nolint:gosec // A place in the block.
		Text:   b.text[b.start(i):b.ends[i]:b.ends[i]], Time: b.times[i], Level: levelOf(b.levels[i]), Source: b.sources[i], Format: formatOf(b.formats[i]), Flags: b.flags[i],
		Joined: 0, marks: marks{spans: nil, styles: nil, read: false},
	}
	if marked := i - (len(b.ends) - len(b.marks)); marked >= 0 {
		line.marks = b.marks[marked]
	}
	if line.Flags&FlagJoined != 0 {
		line.Joined, line.Time = int(line.Time), 0
	}
	return line
}

// levelOf is the step of a [severity.Severity.Rank].
func levelOf(rank uint8) severity.Severity {
	return [...]severity.Severity{"", severity.Trace, severity.Debug, severity.Info, severity.Warning, severity.Error, severity.Fatal}[rank]
}

// formatOf is the format that a block holds as the code. A format that the SDK adds is plain text here until it has a place in the list.
func formatOf(code uint8) scan.FormatID {
	return [...]scan.FormatID{scan.Plain, scan.JSON, scan.Logfmt, scan.Klog, scan.Access}[code]
}

// codeOf is the code of a format.
func codeOf(format scan.FormatID) uint8 {
	for code := uint8(4); code > 0; code-- { //nolint:mnd // The last of formatOf.
		if formatOf(code) == format {
			return code
		}
	}
	return 0
}
