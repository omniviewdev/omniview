package logengine

import (
	"errors"
	"slices"
	"sort"

	"github.com/omniviewdev/plugin-sdk/pkg/severity"
	"github.com/omniviewdev/plugin-sdk/pkg/text/scan"
)

// ErrNotHeld is the answer for a line that the log let go of, or that it does not have yet.
var ErrNotHeld = errors.New("the log does not hold the line")

// Line is a line as the log holds it, or a marker between lines (see [FlagJoined]).
type Line struct {
	// Number is the place of the line in the log, from 1. It never changes, and no number is left out.
	Number uint64
	// Text is a view of what the log holds and not a copy. It is not to be changed, and whoever keeps it copies it, as it keeps a whole block from being freed.
	Text []byte
	// Time is when the line was written, in microseconds since the Unix epoch, and zero for none. It is the time that the source gave, or else the one that the line holds.
	Time int64
	// Level is the one that the source gave, or else the one that the line holds. It is empty for none.
	Level severity.Severity
	// Source is the [Source.Number] of its source.
	Source uint32
	Format scan.FormatID
	Flags  Flags
	// Joined is how many lines of its source follow a marker.
	Joined int
	marks  marks
}

// Page is what one read finds. The lines held are those from First up to Next, which is the number that the next line gets, so a reader whose next line is before First has lost
// those between.
type Page struct {
	First, Next uint64
	Lines       []Line
}

// Read returns the lines from the number on, or from the first that is held when that is later: at most the given lines, and at most the given bytes of text unless the first
// line alone is longer.
func (l *Log) Read(from uint64, lines, bytes int) (Page, error) {
	l.mu.Lock()
	page, err := l.emptyPageLocked()
	if err != nil {
		l.mu.Unlock()
		return page, err
	}
	from = max(from, page.First)
	var parts []block
	count, text := 0, 0
	for i := l.blockOfLocked(from); i < len(l.blocks) && count < lines && (text < bytes || count == 0); i++ {
		part := *l.blocks[i]
		parts = append(parts, part)
		at := part.offset(from)
		count += part.len() - at
		text += len(part.text) - int(part.start(at))
	}
	l.mu.Unlock()

	page.Lines = make([]Line, 0, min(count, max(lines, 0)))
	room := lines > 0
	for i := 0; i < len(parts) && room; i++ {
		for at := parts[i].offset(from); at < parts[i].len() && room; at++ {
			room = page.add(parts[i].line(at), &bytes)
		}
	}
	return page, nil
}

// ReadBack returns the last lines before the number, in their order, within the bounds of [Log.Read].
func (l *Log) ReadBack(before uint64, lines, bytes int) (Page, error) {
	l.mu.Lock()
	page, err := l.emptyPageLocked()
	if err != nil {
		l.mu.Unlock()
		return page, err
	}
	before = max(min(before, page.Next), page.First)
	var parts []block
	count, text := 0, 0
	for i := l.blockOfLocked(before - 1); i >= 0 && before > page.First && count < lines && (text < bytes || count == 0); i-- {
		part := *l.blocks[i]
		parts = append(parts, part)
		at := part.offset(before)
		count += at
		text += int(part.start(at))
	}
	l.mu.Unlock()

	page.Lines = make([]Line, 0, min(count, max(lines, 0)))
	room := lines > 0
	for i := 0; i < len(parts) && room; i++ {
		for at := parts[i].offset(before) - 1; at >= 0 && room; at-- {
			room = page.add(parts[i].line(at), &bytes)
		}
	}
	slices.Reverse(page.Lines)
	return page, nil
}

// add takes a line when it fits in the bytes that are left, as the first line always does, and says whether another may follow.
func (p *Page) add(line Line, bytes *int) bool {
	*bytes -= len(line.Text)
	if *bytes < 0 && len(p.Lines) > 0 {
		return false
	}
	p.Lines = append(p.Lines, line)
	return len(p.Lines) < cap(p.Lines)
}

// emptyPageLocked is the page of a read that found nothing yet, or why the log refuses it.
func (l *Log) emptyPageLocked() (Page, error) {
	page := Page{First: 0, Next: 0, Lines: nil}
	if l.refused == nil {
		page.First, page.Next = l.blocks[0].first, l.blocks[len(l.blocks)-1].next()
	}
	return page, l.refused
}

// blockOfLocked is the place of the block that holds the number, or that of the next block when no block does.
func (l *Log) blockOfLocked(number uint64) int {
	return sort.Search(len(l.blocks), func(i int) bool { return l.blocks[i].next() > number })
}
