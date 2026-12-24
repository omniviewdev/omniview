package graphquery

import (
	"crypto/sha256"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

// The cursor of a watch. The cursor a window holds is the position of its watch: the Settled of the last answer, which is per call and per list of populations, and never an
// instant of the history as a whole, which belongs to no reach and which the host never forwards to a caller. A window that comes back with its last cursor misses nothing and
// repeats nothing: the window of a delta begins where the one before it ended, and a window of more than one page keeps the end that its first page fixed, so that a change that
// commits late, stamped before the place the pages have reached, is in the window that follows. The cursor is the hub's own, sealed for the caller and the request it continues
// and written as text: it holds the cursors of the seam, and a window is never given one of them as it is.

// feedState says how far a feed of the seam has been read in the window of a position.
type feedState byte

const (
	// feedFirst means the feed was not read: ask for its first page.
	feedFirst feedState = '0'
	// feedMore means the feed was read and has another page, which its cursor goes on from.
	feedMore feedState = '1'
	// feedDone means the feed was read to its last page: it is not read again for the window.
	feedDone feedState = '2'
)

// feedPosition is where one feed of the seam stands in a window.
type feedPosition struct {
	state  feedState
	cursor string
}

// watchPosition is where a watch goes on reading: the reach the position was made for, the window that begins after an instant, and, for a window that has more than one page, the
// end that its first page fixed and where each of the two feeds stands, the changes and the runs.
type watchPosition struct {
	// reach is the signature of the reach of the caller that the position was made under. The watcher's own reads, which the cursor stands for, were made under it: a read that finds
	// the reach to be another tells the watcher to read again (see ResetReach). The last read's signature only controls nudges:
	// a read whose answer was lost, or a watch that continues one that ended, still compares against the caller's cursor.
	reach uint64
	// grants is sealed with the position. An expanded watch may still report a reach reset, but cannot resume changes across a revocation.
	grants uint64
	// after is the start of the window, exclusive: the Settled of the answer before it, and empty for the start of the history.
	after graphhistory.Instant
	// end is the end of the window, inclusive, once its first page said it, and empty before.
	end   graphhistory.Instant
	nodes feedPosition
	runs  feedPosition
	// skip is the projected prefix already shown when even a single instant
	// spans replies, or either underlying feed was already paging.
	skip [3]int
}

// positionAfter is the position of a window that begins after an instant and has not been read, under the reach that has the signature.
func positionAfter(after graphhistory.Instant, reach uint64) watchPosition {
	return watchPosition{reach: reach, grants: 0, after: after, end: "", nodes: feedPosition{state: feedFirst, cursor: ""}, runs: feedPosition{state: feedFirst, cursor: ""}, skip: [3]int{}}
}

// text writes the position: the signature of the reach, grant generation and two instants, each ended by a colon, then each feed as its state and its cursor, the cursor of the first with its
// length, so that it can be told from what follows. The signature, generation and instants are digits only, so nothing in them can be taken for a colon.
func (p *watchPosition) text() string {
	var text strings.Builder
	text.Grow(len(p.after) + len(p.end) + len(p.nodes.cursor) + len(p.runs.cursor) + positionFraming + 2*maxReachChars)
	var digits [maxReachChars]byte
	text.Write(strconv.AppendUint(digits[:0], p.reach, decimal))
	text.WriteByte(':')
	text.Write(strconv.AppendUint(digits[:0], p.grants, decimal))
	text.WriteByte(':')
	text.WriteString(string(p.after))
	text.WriteByte(':')
	text.WriteString(string(p.end))
	text.WriteByte(':')
	if p.skip != [3]int{} {
		text.WriteByte('+')
		for _, count := range p.skip {
			text.WriteString(strconv.Itoa(count))
			text.WriteByte(':')
		}
	}
	text.WriteByte(byte(p.nodes.state))
	text.WriteString(strconv.Itoa(len(p.nodes.cursor)))
	text.WriteByte(':')
	text.WriteString(p.nodes.cursor)
	text.WriteByte(byte(p.runs.state))
	text.WriteString(p.runs.cursor)
	return text.String()
}

// parsePosition reads a position the hub wrote, and says false for text that is not one: a cursor that opened is the hub's own, so that this is a defence and not a case.
func parsePosition(text string) (watchPosition, bool) {
	var position watchPosition
	for _, field := range [...]*uint64{&position.reach, &position.grants} {
		part, rest, found := strings.Cut(text, ":")
		value, err := strconv.ParseUint(part, decimal, 64)
		if !found || err != nil || strconv.FormatUint(value, decimal) != part {
			return position, false
		}
		*field, text = value, rest
	}
	after, rest, found := strings.Cut(text, ":")
	if !found {
		return position, false
	}
	end, rest, found := strings.Cut(rest, ":")
	if !found || rest == "" {
		return position, false
	}
	position.after, position.end = graphhistory.Instant(after), graphhistory.Instant(end)
	if rest[0] == '+' {
		rest = rest[1:]
		for i := range position.skip {
			part, tail, ok := strings.Cut(rest, ":")
			count, err := strconv.Atoi(part)
			if !ok || tail == "" || err != nil || count < 0 || count > MaxChangeEntries || strconv.Itoa(count) != part {
				return position, false
			}
			position.skip[i], rest = count, tail
		}
	}
	nodesState := feedState(rest[0])
	size, rest, found := strings.Cut(rest[1:], ":")
	length, err := strconv.Atoi(size)
	if !found || err != nil || length < 0 || length > len(rest)-1 {
		return position, false
	}
	position.nodes = feedPosition{state: nodesState, cursor: rest[:length]}
	position.runs = feedPosition{state: feedState(rest[length]), cursor: rest[length+1:]}
	return position, position.valid()
}

// valid says that the position is one the hub could have written: canonical instants, a state for each feed, and a cursor for the feeds that have one and for none other.
func (p *watchPosition) valid() bool {
	for _, instant := range [...]graphhistory.Instant{p.after, p.end} {
		if _, err := instant.Micros(); err != nil {
			return false
		}
	}
	for _, feed := range [...]feedPosition{p.nodes, p.runs} {
		switch feed.state {
		case feedFirst, feedDone:
			if feed.cursor != "" {
				return false
			}
		case feedMore:
			if feed.cursor == "" || len(feed.cursor) > graphhistory.MaxCursorBytes || !utf8.ValidString(feed.cursor) {
				return false
			}
		default:
			return false
		}
	}
	return true
}

// A cursor outlives the watch, but not a plugin process. Windows and reissued
// agent scopes resume by reach, under the permissions of the new call.
func (c *call) bindWatch(changes *WatchChanges) {
	rk := reachKeyOf(c.principal)
	f := &fields{sum: sha256.New()}
	f.text(append(rk.facts(), c.operation)...)
	if c.principal.Kind() == invocation.KindPlugin {
		f.text(c.principal.Holder())
	}
	f.count(len(c.extra))
	for i := range c.extra {
		f.text(c.extra[i].Provider, c.extra[i].Connection, c.extra[i].ResourceType)
	}
	f.selections(changes.Connections)
	if root := changes.Root; root != nil {
		f.count(1).target(&root.Target).count(root.Up).count(root.Down).list(root.Relationships).flag(root.Links)
	} else {
		f.count(0)
	}
	c.bound = f.digest()
}

// Bind the selection itself, not just the populations it happens to cover today.
func (f *fields) selections(connections []WatchConnection) {
	f.count(len(connections))
	for i := range connections {
		connection := &connections[i]
		f.text(connection.PluginID, connection.Connection).list(connection.Types)
		writeWatchScope(func(values ...string) { f.text(values...) }, func(n int) { f.count(n) }, connection.Scope)
	}
}

// sealPosition writes a position as the cursor a caller is given.
func (c *call) sealPosition(position *watchPosition) string {
	position.grants = c.grants
	return c.hub.cursors.sealText(position.text(), &c.bound)
}

// openPosition turns the cursor a caller sent into its position, for the caller and the changes the call is bound to, and refuses one that this hub did not seal for them, in the
// one answer to a forged cursor, to a cursor of another caller and of another watch. An empty cursor is no position: the caller says so.
func (c *call) openPosition(sealed string) (watchPosition, error) {
	if len(sealed) > MaxWatchCursorBytes {
		return watchPosition{}, refusedCursor()
	}
	text, ok := c.hub.cursors.openText(sealed, &c.bound)
	if !ok {
		return watchPosition{}, refusedCursor()
	}
	position, ok := parsePosition(text)
	if !ok {
		return watchPosition{}, refusedCursor()
	}
	return position, nil
}
