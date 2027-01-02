package desktop

import (
	"encoding/json/jsontext"
	"slices"
	"strconv"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/omniviewdev/omniview/backend/pkg/logengine"
	"github.com/omniviewdev/plugin-sdk/pkg/text/scan"
)

// The lines of a payload are columns, which a page reads without an object for each line:
//
//	{"first":1201,"levels":"30","flags":"A4","sources":[1,2],"times":[1767225600123456,null,1200],"texts":["…","…"],"spans":["AHC…",""]}
//
// first is the number of the first line, and the others follow it with none left out. A digit of levels is the rank of the level of a line, 0 for none. A time is in
// microseconds: the first since the Unix epoch, each later one since the one before it, and null for a line without. A text is as a person reads it, without the color codes
// of its writer; the text of a marker is the count of the lines that it stands before.
//
// flags and spans are numbers as source maps write them, each a run of the 64 digits of base64 of which the last is below 32: five bits to a digit, the lowest first, and 32
// says that another follows. So a page keeps the colors of a line as one short text until it draws it. flags has one number for a line: 1 a marker, 2 a line of the instance
// before, 4 one that the SDK wrote, 8 one that the source already held when its stream opened. A text of spans has three for each place to color, in their order: how many
// UTF-16 units lie between the place before it and it, how many it has, and its color:
//
//	1 key   2 text, path and URL   3 number, duration and size   4 true, false, null, method and keyword   5 id and address   6 time   7 bracket, comma and equals sign
//	8 level
//	16 and more: what the writer chose, in place of the color of the kind: 16, and 1 when it is bold, and 2 for each of red, green, yellow, blue, magenta, cyan, bright
//	black, bright red, …, bright cyan up to the one it is
const (
	colorKey = iota + 1
	colorString
	colorNumber
	colorKeyword
	colorVariable
	colorTime
	colorPunct
	colorLevel

	colorWriter = 16
	bold        = 1
	perHue      = 2
)

// The flags of a line that a window is told.
const (
	flagMarker = 1 << iota
	flagPrevious
	flagSystem
	flagReplay
)

// digits are those of base64, and digitBits how many bits a number has in one.
const (
	digits    = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/"
	digitBits = 5
	more      = 1 << digitBits
)

func appendNumber(out []byte, n int) []byte {
	for ; n >= more; n >>= digitBits {
		out = append(out, digits[n&(more-1)|more])
	}
	return append(out, digits[n])
}

// lineColumns writes the lines of a payload.
type lineColumns struct {
	levels, flags, sources, times, texts, spans []byte
	// plain is room for the text of a line without its color codes, and time the last one written.
	plain []byte
	time  int64
}

// appendLines writes the lines of a page, of which there is one at the least.
func appendLines(out []byte, engine *logengine.Engine, lines []logengine.Line) []byte {
	var c lineColumns
	size := 0
	for i := range lines {
		size += len(lines[i].Text)
	}
	c.texts = make([]byte, 0, size+size/8) // Most texts have few characters to escape.
	for i := range lines {
		line := &lines[i]
		c.levels = append(c.levels, byte('0'+line.Level.Rank())) //nolint:gosec // At most 6.
		c.flags = appendNumber(c.flags, flagsOf(line.Flags))
		c.sources = append(strconv.AppendUint(c.sources, uint64(line.Source), decimal), ',')
		if line.Time == 0 {
			c.times = append(c.times, "null,"...)
		} else {
			c.times = append(strconv.AppendInt(c.times, line.Time-c.time, decimal), ',')
			c.time = line.Time
		}
	}
	engine.Spans(lines, c.text)
	out = slices.Grow(out, len(c.texts)+len(c.spans)+len(c.times)+len(c.sources)+len(c.flags)+len(c.levels)+envelopeBytes)
	out = append(out, `{"first":`...)
	out = strconv.AppendUint(out, lines[0].Number, decimal)
	out = append(append(out, `,"levels":"`...), c.levels...)
	out = append(append(out, `","flags":"`...), c.flags...)
	out = append(append(out, `","sources":[`...), c.sources[:len(c.sources)-1]...)
	out = append(append(out, `],"times":[`...), c.times[:len(c.times)-1]...)
	out = append(append(out, `],"texts":[`...), c.texts[:len(c.texts)-1]...)
	out = append(append(out, `],"spans":[`...), c.spans[:len(c.spans)-1]...)
	return append(out, `]}`...)
}

func flagsOf(flags logengine.Flags) int {
	out := 0
	for _, each := range [...]struct {
		held logengine.Flags
		said int
	}{
		{logengine.FlagJoined, flagMarker},
		{logengine.FlagPrevious, flagPrevious},
		{logengine.FlagSystem, flagSystem},
		{logengine.FlagReplay, flagReplay},
	} {
		if flags&each.held != 0 {
			out |= each.said
		}
	}
	return out
}

// text writes the text of a line and its places to color. Neighbors of one color are one place.
func (c *lineColumns) text(line *logengine.Line, spans []scan.Span, styles []scan.Style) {
	text := line.Text
	if line.Flags&logengine.FlagJoined != 0 {
		text = strconv.AppendInt(nil, int64(line.Joined), decimal)
	}
	c.texts, _ = jsontext.AppendQuote(c.texts, c.withoutEscapes(text, spans)) // It writes U+FFFD for what is no UTF-8, and says so.
	c.texts = append(c.texts, ',')

	units := unitsIn(text)
	c.spans = append(c.spans, '"')
	var open place
	at := uint32(0)
	for i := range spans {
		span := &spans[i]
		c.extend(&open, units(text[at:span.Start]), 0)
		if span.Kind != scan.KindEscape {
			c.extend(&open, units(text[span.Start:span.End]), colorOf(span, styles))
		}
		at = span.End
	}
	c.close(&open)
	c.spans = append(c.spans, '"', ',')
}

func (c *lineColumns) withoutEscapes(text []byte, spans []scan.Span) []byte {
	c.plain = c.plain[:0]
	at := uint32(0)
	for i := range spans {
		if spans[i].Kind == scan.KindEscape {
			c.plain = append(c.plain, text[at:spans[i].Start]...)
			at = spans[i].End
		}
	}
	if at == 0 {
		return text
	}
	c.plain = append(c.plain, text[at:]...)
	return c.plain
}

// place is a place to color that may still grow: how far it is from the one before it, how long it is, zero while there is none, and its color.
type place struct{ gap, length, color int }

func (c *lineColumns) extend(open *place, length, color int) {
	if length == 0 {
		return
	}
	if open.length > 0 && open.color != color {
		c.close(open)
	}
	if color == 0 {
		open.gap += length
	} else {
		open.length, open.color = open.length+length, color
	}
}

func (c *lineColumns) close(open *place) {
	if open.length > 0 {
		c.spans = appendNumber(appendNumber(appendNumber(c.spans, open.gap), open.length), open.color)
	}
	*open = place{gap: 0, length: 0, color: 0}
}

// unitsIn is what counts the UTF-16 units of a part of the text, which are its bytes where all of it is ASCII.
func unitsIn(text []byte) func([]byte) int {
	for _, b := range text {
		if b >= utf8.RuneSelf {
			return func(part []byte) int {
				n := 0
				for len(part) > 0 {
					r, size := utf8.DecodeRune(part)
					n, part = n+utf16.RuneLen(r), part[size:]
				}
				return n
			}
		}
	}
	return func(part []byte) int { return len(part) }
}

// colorOf is the color of a place, and zero for none: the one that the writer chose, or that of the kind.
func colorOf(span *scan.Span, styles []scan.Style) int {
	if span.Style != 0 {
		return writerColor(styles[span.Style-1])
	}
	return colorOfKind(span.Kind)
}

func colorOfKind(kind scan.Kind) int {
	switch kind {
	case scan.KindKey:
		return colorKey
	case scan.KindText, scan.KindPath, scan.KindURL:
		return colorString
	case scan.KindNumber, scan.KindDuration, scan.KindSize:
		return colorNumber
	case scan.KindBool, scan.KindNull, scan.KindMethod, scan.KindKeyword:
		return colorKeyword
	case scan.KindID, scan.KindAddress:
		return colorVariable
	case scan.KindTime:
		return colorTime
	case scan.KindPunct:
		return colorPunct
	case scan.KindLevel:
		return colorLevel
	case scan.KindNone, scan.KindMessage, scan.KindEscape:
	}
	return 0
}

// writerColor is the color of a style: one of the sixteen of a terminal but for black and the two whites, which are the color that the text has anyway, and no other.
func writerColor(style scan.Style) int {
	const gray, lastBright = 8, 14
	hue := 0
	if n := int(style.Text - scan.PaletteColor); style.Text >= scan.PaletteColor && style.Text < scan.TrueColor {
		switch {
		case n > 0 && n < gray-1:
			hue = n
		case n >= gray && n <= lastBright:
			hue = n - 1
		}
	}
	switch {
	case style.Bold:
		return colorWriter + bold + perHue*hue
	case hue > 0:
		return colorWriter + perHue*hue
	}
	return 0
}
