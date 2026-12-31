package runs

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const (
	maxTexts = 32  // As in a report of the SDK.
	maxText  = 256 // The SDK cuts a text there, by bytes.

	// shortestValue is the length from which a value of the input is taken out of a text.
	shortestValue = 4
	// shortestLine is the length from which one line of a value of several lines is taken out.
	shortestLine = 8

	longHandle = "The plugin gave a handle that is too long. It was left out." // As the SDK says it.

	unnamedWait = "something that the plugin named"
)

// fit cuts objects, then texts, until the file has at most the size of a report. The end and the handle are never cut. The
// next look brings the same objects again, so Store.change takes them out of what was cut before.
func (f *File) fit() ([]byte, error) {
	all, cut := len(f.Objects), f.Cut
	for {
		raw, err := json.Marshal(f)
		if err != nil || len(raw) <= resourcev2.MaxReportBytes {
			return raw, err
		}
		switch {
		case len(f.Objects) > 0:
			f.Objects = declaredFirst(f.Objects)[:len(f.Objects)/2]
			f.Cut, f.Complete = count(int(cut)+all-len(f.Objects)), false
		case len(f.Warnings) > 0:
			f.Warnings = f.Warnings[:len(f.Warnings)/2]
		case len(f.Waits) > 0:
			f.Waits = f.Waits[:len(f.Waits)/2]
		case len(f.Paths) > 0:
			f.Paths = f.Paths[:len(f.Paths)/2]
		case f.Reference != nil:
			f.Reference = nil // Without it the button is missing, and the words stay.
		default:
			return nil, errors.New("the run is too long for its file")
		}
	}
}

// TakeHandle takes the handle of an answer. An empty one is none. One that is too long leaves the earlier one and a warning.
func (f *File) TakeHandle(h resourcev2.Handle) {
	if len(h.Data) == 0 {
		return
	}
	earlier := f.Handle
	f.Handle = &Handle{Format: h.Format, Data: h.Data}
	f.boundHandle(earlier)
}

// boundHandle leaves out a handle that is longer than one may be: no later state of the run would fit in its file. The
// earlier one stays.
func (f *File) boundHandle(earlier *Handle) {
	if f.Handle == nil || len(f.Handle.Data) <= resourcev2.MaxHandleBytes {
		return
	}
	f.Handle = earlier
	if !slices.Contains(f.Warnings, longHandle) {
		f.Warnings = append([]string{longHandle}, f.Warnings...) // First, so that no limit cuts it.
	}
}

func count(n int) uint32 {
	return uint32(min(max(n, 0), math.MaxUint32))
}

// declaredFirst puts the objects of a declared side effect first: a person was told of them.
func declaredFirst(objects []resourcev2.RunObject) []resourcev2.RunObject {
	out := slices.Clone(objects)
	slices.SortStableFunc(out, func(a, b resourcev2.RunObject) int {
		switch {
		case (a.Effect != "") == (b.Effect != ""):
			return 0
		case a.Effect != "":
			return -1
		}
		return 1
	})
	return out
}

// StripInput makes the texts of a plugin fit for the file. It cleans them, and takes out each text that holds a value of
// the input with 4 or more characters, other than the name of the object. Only the text goes, never its object. Without the
// input, after a restart, nil cleans alone.
func (f *File) StripInput(held *Held) {
	fit := func(text string) (string, bool) {
		if held.in(text) {
			return "", false
		}
		return apperror.PublicText(text, maxText)
	}
	var waits, warnings []string
	for _, wait := range f.Waits[:min(len(f.Waits), maxTexts)] {
		text, ok := fit(wait)
		if !ok {
			text = unnamedWait
		}
		if !slices.Contains(waits, text) {
			waits = append(waits, text)
		}
	}
	for _, warning := range f.Warnings[:min(len(f.Warnings), maxTexts)] {
		if warning == longHandle { // It is of the host.
			warnings = append(warnings, warning)
		} else if text, ok := fit(warning); ok {
			warnings = append(warnings, text)
		}
	}
	f.Waits, f.Warnings, f.Paths = waits, warnings, held.cleanPaths(f.Paths)
	if f.Code != "" && (f.Code != CodeClosed || f.EndedBy != EndedByHost) { // That one is of the host.
		f.Code = resourcev2.ErrorCode(resourcev2.NewError(f.Code, ""))
	}
	f.stripObjects(fit)
}

// TakeName keeps the name that the server gave with a reference other than known, the one before. A name that holds a value which the question hid
// is left out, and stays out as long as the reference is the same.
//
// The input is never on the disk, so held is nil after a restart: an ID that comes first then cannot be checked, and is kept. Reference holds it
// anyway, and a good name is worth more.
func (f *File) TakeName(known *resourcev2.ResourceReference, held *Held) {
	if f.Head.Name != "" || f.Reference == nil || known != nil && known.Address.ID == f.Reference.Address.ID {
		return
	}
	f.Named = ""
	if id := []rune(f.Reference.Address.ID); held == nil || !held.hidden.in(string(id)) {
		f.Named = string(id[:min(len(id), maxText+1)]) // One more than a line shows, so that Called marks the cut.
	}
}

func (f *File) stripObjects(fit func(string) (string, bool)) {
	for i := range f.Objects {
		o := &f.Objects[i]
		declared, known := f.declared(o.Effect)
		if !known {
			o.Effect = "" // It is a word that nobody was told.
		}
		if _, ok := changeWords()[o.Change]; !ok {
			o.Change = ""
		}
		if text, ok := fit(o.Label); ok {
			o.Label = text
		} else {
			o.Label = f.typeOf(*o)
			if known {
				o.Label = declared.Label
			}
		}
	}
}

func (f *File) typeOf(o resourcev2.RunObject) string {
	if o.Reference != nil {
		return o.Reference.Address.Type
	}
	return f.Head.Target.Type
}

// cleanPaths keeps the paths of the fields that a refusal named, but for those that hold a value: a key can be one.
func (h *Held) cleanPaths(paths []string) []string {
	var out []string
	for _, path := range paths[:min(len(paths), maxTexts)] {
		if text := apperror.CleanDisplayText(path); text != "" && len(text) <= maxText && !h.in(path) {
			out = append(out, text)
		}
	}
	return out
}

func (f File) declared(id string) (resourcev2.SideEffect, bool) {
	i := slices.IndexFunc(f.Effects, func(e resourcev2.SideEffect) bool { return e.ID == id })
	if i < 0 {
		return zero[resourcev2.SideEffect](), false
	}
	return f.Effects[i], true
}

// Held are the values of the input of one run, in the ways in which a text can repeat them. It is made once for a run, and
// nothing changes it after that.
type Held struct {
	// parts are in lower case, by their first bytes, so that a text is read once for all of them.
	parts    map[beginning][]string
	shortest int // Bytes of the shortest part.
	// hidden are the values that the question did not show.
	hidden *Held
}

type beginning [shortestValue]byte

// HeldOf reads the input of a run. hidden are the values in it that the question did not show, and name is that of the object, which a text may say.
func HeldOf(input resourcev2.Value, hidden []resourcev2.Value, name string) *Held {
	h := heldIn([]resourcev2.Value{input}, name)
	h.hidden = heldIn(hidden, name)
	return h
}

func heldIn(values []resourcev2.Value, name string) *Held {
	all := collected{}
	for _, value := range values {
		all.add(value, name)
	}
	h := &Held{parts: map[beginning][]string{}, shortest: math.MaxInt, hidden: nil}
	for part := range all {
		h.parts[beginning([]byte(part))] = append(h.parts[beginning([]byte(part))], part)
		h.shortest = min(h.shortest, len(part))
	}
	return h
}

// collected are parts while they are gathered. Each has shortestValue characters or more, so as many bytes.
type collected map[string]bool

func (h collected) add(v resourcev2.Value, name string) {
	for _, item := range v.List {
		h.add(item, name)
	}
	for _, item := range v.Map {
		h.add(item, name)
	}
	switch v.Kind {
	case "bool":
		h.text(strconv.FormatBool(v.Bool), name)
	case "double":
		h.text(strconv.FormatFloat(v.Double, 'g', -1, 64), name)
		h.text(strconv.FormatFloat(v.Double, 'f', -1, 64), name)
	default:
		for _, text := range []string{v.String, v.Int, v.Uint, v.Timestamp} {
			h.text(text, name)
		}
	}
}

// text adds a value as it is, without its escapes, and as what it encodes.
func (h collected) text(value, name string) {
	if value == name {
		return
	}
	h.form(value)
	if plain := unescape(value); plain != value && plain != name {
		h.form(plain)
	}
	if raw := decode(strings.Join(strings.Fields(value), "")); raw != name && utf8.ValidString(raw) {
		h.form(raw)
	}
}

func (h collected) form(value string) {
	if !h.part(value, shortestValue) {
		return
	}
	h.part(apperror.CleanDisplayText(value), shortestValue)
	quoted := strconv.Quote(value)
	h.part(quoted[1:len(quoted)-1], shortestValue)
	if strings.Contains(value, "\n") {
		for line := range strings.Lines(value) {
			h.part(strings.TrimSpace(line), shortestLine)
		}
	}
}

func (h collected) part(text string, shortest int) bool {
	if utf8.RuneCountInString(text) < shortest {
		return false
	}
	h[strings.ToLower(text)] = true
	return true
}

// in says that a text holds a value, or a form of one.
func (h *Held) in(text string) bool {
	if h == nil || len(h.parts) == 0 {
		return false
	}
	cut := len(text) > maxText-utf8.UTFMax // The SDK can have cut the text in the middle of a value.
	plain := unescape(text)
	if h.said(text, cut) || h.said(apperror.CleanDisplayText(text), cut) ||
		plain != text && (h.said(plain, cut) || h.said(apperror.CleanDisplayText(plain), cut)) {
		return true
	}
	shortest := h.shortest
	if cut {
		shortest = shortestValue
	}
	// A run of base64 can stand right behind another word, so it is read from each of its first four characters.
	const group = 4 // Characters that make three bytes.
	for _, run := range encodedRun.FindAllString(plain, -1) {
		for from := range group {
			if base64.RawStdEncoding.DecodedLen(len(run)-from) >= shortest && h.said(decode(run[from:]), cut) {
				return true
			}
		}
	}
	return false
}

// said looks for the parts in one reading of a text. A text that was cut can end with the beginning of one.
func (h *Held) said(text string, cut bool) bool {
	text = strings.ToLower(text)
	for ; len(text) >= shortestValue; text = text[1:] {
		for _, part := range h.parts[beginning([]byte(text[:shortestValue]))] {
			if strings.HasPrefix(text, part) || cut && strings.HasPrefix(part, text) {
				return true
			}
		}
	}
	return false
}

var (
	jsonEscape = regexp.MustCompile(`(?:\\u[0-9a-fA-F]{4})+|\\["\\/bfnrt]`)
	// encodedRun is what can be base64 of the shortest value, in either alphabet.
	encodedRun = regexp.MustCompile(`[A-Za-z0-9+/_-]{6,}`)
)

func unescape(text string) string {
	return jsonEscape.ReplaceAllStringFunc(text, func(escape string) string {
		var plain string
		if json.Unmarshal([]byte(`"`+escape+`"`), &plain) != nil {
			return escape
		}
		return plain
	})
}

// decode reads base64 of either alphabet, with and without padding, also where its end was cut off.
func decode(text string) string {
	text = strings.ReplaceAll(strings.ReplaceAll(strings.TrimRight(text, "="), "-", "+"), "_", "/")
	const group = 4
	if len(text)%group == 1 {
		text = text[:len(text)-1]
	}
	raw, err := base64.RawStdEncoding.DecodeString(text)
	if err != nil {
		return ""
	}
	return string(raw)
}
