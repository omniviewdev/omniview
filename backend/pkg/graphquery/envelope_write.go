package graphquery

import (
	"strconv"
	"time"
	"unicode/utf8"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// What the hub writes of an envelope, in the one form of JSON that a window and [ReadEnvelope] read: the form that encoding/json writes the same values in, with the escaping of what
// HTML reads off, so that the bytes of a text are its own. It is written by hand because an answer of thousands of nodes is written in the time that a reflection of a tenth of them
// takes; a test holds each of these to what encoding/json writes.

// jsonHexDigits are the digits of the escape of a control character.
const jsonHexDigits = "0123456789abcdef"

// The two characters that JavaScript reads as the end of a line, which encoding/json writes as escapes whatever it writes, in UTF-8.
const (
	lineSeparator      = "\u2028"
	paragraphSeparator = "\u2029"
)

// appendQuoted writes a text as a JSON string: what is not valid UTF-8 as the replacement character, the line separator and the paragraph separator as escapes, and the control characters
// and the two that a string cannot hold as they are as escapes, as encoding/json writes them (a test holds it to the encoder of the toolchain).
func appendQuoted[S ~string | ~[]byte](dst []byte, text S) []byte {
	dst = append(dst, '"')
	start := 0
	for i := 0; i < len(text); {
		if b := text[i]; b < utf8.RuneSelf {
			if b >= ' ' && b != '"' && b != '\\' {
				i++
				continue
			}
			dst = appendEscape(append(dst, text[start:i]...), b)
			i++
			start = i
			continue
		}
		var window [utf8.UTFMax]byte
		r, size := utf8.DecodeRune(window[:copy(window[:], text[i:])])
		switch {
		case r == utf8.RuneError && size == 1:
			dst = append(append(dst, text[start:i]...), string(utf8.RuneError)...)
		case r == '\u2028' || r == '\u2029':
			dst = append(append(dst, text[start:i]...), `\u202`...)
			dst = append(dst, jsonHexDigits[r&0xF])
		default:
			i += size
			continue
		}
		i += size
		start = i
	}
	return append(append(dst, text[start:]...), '"')
}

// appendEscape writes the escape of a byte that a JSON string does not hold as it is.
func appendEscape(dst []byte, b byte) []byte {
	switch b {
	case '\\', '"':
		return append(dst, '\\', b)
	case '\b':
		return append(dst, '\\', 'b')
	case '\f':
		return append(dst, '\\', 'f')
	case '\n':
		return append(dst, '\\', 'n')
	case '\r':
		return append(dst, '\\', 'r')
	case '\t':
		return append(dst, '\\', 't')
	}
	return append(dst, '\\', 'u', '0', '0', jsonHexDigits[b>>4], jsonHexDigits[b&0xF])
}

// appendInstant writes an instant of the hub: microseconds since the epoch in base ten, in a string, and the empty string for none, which is zero.
func appendInstant(dst []byte, micros int64) []byte {
	if micros == 0 {
		return append(dst, '"', '"')
	}
	return append(strconv.AppendInt(append(dst, '"'), micros, decimal), '"')
}

// The form of an instant of the envelope that the history writes, in UTC with six fractional digits: a zero is a digit, and anything else is itself. The numbers that
// the digits make, between the characters that are not digits, are the year, the month, the day, the hour, the minute, the second and the microseconds.
const (
	instantForm   = "0000-00-00T00:00:00.000000Z"
	instantFields = 7
	// secondsPerMinute, minutesPerHour and hoursPerDay bound the fields of a time of day, as a clock counts.
	secondsPerMinute = 60
	minutesPerHour   = 60
	hoursPerDay      = 24
	nanosPerMicro    = 1000
)

// instantMicros reads an instant of the envelope in the one form the history writes it, and returns it as microseconds since the epoch. Text that is not in that form, that is not a time
// that exists, or that is not after the epoch, is none: no recorded fact is as old as the epoch.
func instantMicros(text []byte) (int64, bool) {
	if len(text) != len(instantForm) {
		return 0, false
	}
	var field [instantFields]int
	count, value := 0, 0
	for i := range len(instantForm) {
		c := text[i]
		if instantForm[i] == '0' {
			if c < '0' || c > '9' {
				return 0, false
			}
			value = value*decimal + int(c-'0')
			continue
		}
		if c != instantForm[i] {
			return 0, false
		}
		field[count], count, value = value, count+1, 0
	}
	year, month, day, hour, minute, second, micro := field[0], field[1], field[2], field[3], field[4], field[5], field[6]
	if hour >= hoursPerDay || minute >= minutesPerHour || second >= secondsPerMinute {
		return 0, false
	}
	at := time.Date(year, time.Month(month), day, hour, minute, second, micro*nanosPerMicro, time.UTC)
	y, m, d := at.Date()
	if y != year || int(m) != month || d != day {
		return 0, false
	}
	micros := at.UnixMicro()
	return micros, micros > 0
}

// A resource without a handle, incarnation or part has just two variable
// fields within a route and scope: the ID and that same JSON string at the
// end of the SDK's AddressKey array. Keep the surrounding bytes by offset
// in the output, so growing it cannot retain an old backing array.
type resourceForm struct {
	plugin, connection, provider, authority, kind string
	scope                                         []resourcev2.ScopeEntry
	start, id, afterID, keyID                     int
}

func (f *resourceForm) appendID(dst []byte, id string) []byte {
	dst = append(dst, dst[f.start:f.id]...)
	start := len(dst)
	dst = appendQuoted(dst, id)
	quotedID := dst[start:]
	dst = append(dst, dst[f.afterID:f.keyID]...)
	dst = appendKeyText(dst, quotedID)
	return append(dst, `]"}`...)
}

// appendResource writes a resource as encoding/json writes it: its plugin, its route, its reference, its part and its key, and its handle when it has one.
func appendResource(dst []byte, resource *Resource, addressKey []byte, form *resourceForm) []byte {
	start := len(dst)
	dst = append(dst, `{"pluginID":`...)
	dst = appendQuoted(dst, resource.PluginID)
	dst = append(dst, `,"route":{"connection":`...)
	dst = appendQuoted(dst, resource.Route.Connection)
	dst = append(dst, '}')
	if reference := resource.Reference; reference != nil {
		dst = appendReference(append(dst, `,"reference":`...), reference, form)
	} else {
		// shown strips the reference for a foreign handle. Its key is private too.
		addressKey = nil
	}
	if part := resource.Part; part != nil {
		dst = append(dst, `,"part":{"kind":`...)
		dst = appendQuoted(dst, part.Kind)
		dst = append(dst, `,"name":`...)
		dst = appendQuoted(dst, part.Name)
		dst = append(dst, '}')
	}
	// AppendAddressKey already escaped controls and line separators in
	// the compact JSON key. Only its quotes and backslashes need escaping
	// again when the document itself becomes a JSON string.
	dst = append(dst, `,"addressKey":"`...)
	if form != nil {
		form.start = start
		// AddressKey ends in the quoted ID and the closing bracket.
		split := len(addressKey) - (form.afterID - form.id) - 1
		dst = appendKeyText(dst, addressKey[:split])
		form.keyID = len(dst)
		addressKey = addressKey[split:]
	}
	dst = append(appendKeyText(dst, addressKey), '"')
	if resource.Handle != "" {
		dst = append(dst, `,"handle":`...)
		dst = appendQuoted(dst, resource.Handle)
	}
	return append(dst, '}')
}

func appendKeyText(dst, text []byte) []byte {
	for _, b := range text {
		if b == '"' || b == '\\' {
			dst = append(dst, '\\')
		}
		dst = append(dst, b)
	}
	return dst
}

// appendReference writes the reference of a resource: its address and, when the history recorded one, its incarnation.
func appendReference(dst []byte, reference *resourcev2.ResourceReference, form *resourceForm) []byte {
	address := &reference.Address
	dst = append(dst, `{"address":{"provider":`...)
	dst = appendQuoted(dst, address.Provider)
	dst = append(dst, `,"authority":`...)
	dst = appendQuoted(dst, address.Authority)
	dst = append(dst, `,"type":`...)
	dst = appendQuoted(dst, address.Type)
	dst = append(dst, `,"scope":[`...)
	for i, entry := range address.Scope {
		if i > 0 {
			dst = append(dst, ',')
		}
		dst = append(dst, `{"dimension":`...)
		dst = appendQuoted(dst, entry.Dimension)
		dst = append(dst, `,"value":`...)
		dst = appendQuoted(dst, entry.Value)
		dst = append(dst, '}')
	}
	dst = append(dst, ']')
	dst = append(dst, `,"id":`...)
	id := len(dst)
	dst = appendQuoted(dst, address.ID)
	if form != nil {
		form.id, form.afterID = id, len(dst)
	}
	dst = append(dst, '}')
	if reference.Incarnation != nil {
		dst = append(dst, `,"incarnation":`...)
		dst = appendQuoted(dst, *reference.Incarnation)
	}
	return append(dst, '}')
}

// appendPopulation writes a population as the hub names one: the connection of the caller that observes it, its type and its scope.
func appendPopulation(dst []byte, population Population) []byte {
	dst = append(dst, `{"connection":`...)
	dst = appendQuoted(dst, population.Connection)
	dst = append(dst, `,"type":`...)
	dst = appendQuoted(dst, population.Type)
	dst = append(dst, `,"scope":`...)
	dst = appendQuoted(dst, population.Scope)
	return append(dst, '}')
}
