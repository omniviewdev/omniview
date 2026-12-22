package main

import (
	"context"
	"crypto/sha256"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/omniviewdev/omniview/backend/pkg/plugin"
	hubsignals "github.com/omniviewdev/omniview/backend/pkg/signals"
)

const (
	// maxQuestionLines is the most lines of a question's message. A native dialog does not scroll, so a question that is longer would hide what it asks about: it is
	// not put, and is a no.
	maxQuestionLines = 48
	// questionColumns is where a line of a message is wrapped: about what a native dialog shows on one line, so that a wrapped line is marked as such by the host and
	// not broken again by the dialog where a text of a plugin chooses.
	questionColumns = 44
	// continuation starts each further line of a wrapped one, which no text can do: no text of a question holds a line break.
	continuation = "    ↪ "
	// wideRune is the first code point that is taken to be two columns wide: every East Asian wide character is at or above it.
	wideRune = 0x1100
)

// configApproverFor is who answers the questions of datasource settings: whoever answers those of credential grants. A development instance says yes to both, and every
// other puts both in the native dialog, one at a time between them. An instance with neither does nothing that asks.
func configApproverFor(grants plugin.GrantApprover) hubsignals.ConfigApprover {
	switch approver := grants.(type) {
	case autoApprover:
		return approver
	case *dialogApprover:
		return &signalsApprover{dialogs: approver, mu: sync.Mutex{}, refused: map[[sha256.Size]byte]time.Time{}}
	}
	return nil
}

// ApproveConfig says yes for a development instance.
func (autoApprover) ApproveConfig(context.Context, hubsignals.ConfigQuestion) bool { return true }

// signalsApprover puts a question about datasource settings in the native dialog of the grants' approver, whose turn, window, clock, time limit and cool-down it uses.
// A page can make the host ask, so one dialog stands at a time, a second question is a no and is not kept, and the same question is not asked again for a cool-down after
// a person said no to it. Every failure is a no.
type signalsApprover struct {
	dialogs *dialogApprover

	mu sync.Mutex
	// refused is when each question that a person said no to may be put again. A person's press alone adds to it.
	refused map[[sha256.Size]byte]time.Time
}

// ApproveConfig answers true only when a person pressed the button that allows the question as it was shown.
func (a *signalsApprover) ApproveConfig(ctx context.Context, question hubsignals.ConfigQuestion) bool {
	title, message, fits := configQuestionText(question)
	if !fits || ctx.Err() != nil {
		return false
	}
	asked := sha256.Sum256([]byte(title + "\n" + message))
	if a.coolingDown(asked) || !a.dialogs.takeTurn() {
		return false
	}
	if a.dialogs.reach() != nil {
		a.dialogs.release()
		return false
	}
	decided := make(chan bool, 1)
	var once sync.Once
	answer := func(yes bool) func() {
		return func() {
			once.Do(func() {
				if !yes {
					a.refuse(asked)
				}
				a.dialogs.release()
				decided <- yes
			})
		}
	}
	// Shown on a goroutine of its own: a platform whose dialog is modal returns from the call only when it is answered.
	failed := make(chan struct{})
	go func() {
		if a.dialogs.show(title, message, answer(true), answer(false)) != nil {
			a.dialogs.release()
			close(failed)
		}
	}()
	// As for a grant, a dialog that the call gave up on stands, and keeps the turn until a person answers it.
	timer := time.NewTimer(a.dialogs.timeout)
	defer timer.Stop()
	select {
	case yes := <-decided:
		return yes && ctx.Err() == nil
	case <-failed:
	case <-timer.C:
	case <-ctx.Done():
	}
	return false
}

func (a *signalsApprover) coolingDown(asked [sha256.Size]byte) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := a.dialogs.now()
	for question, until := range a.refused {
		if !now.Before(until) {
			delete(a.refused, question)
		}
	}
	_, cooling := a.refused[asked]
	return cooling
}

func (a *signalsApprover) refuse(asked [sha256.Size]byte) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.refused[asked] = a.dialogs.now().Add(a.dialogs.cooldown)
}

// configQuestionText is the title and the message of a question, in the host's words. Every text that a window or a plugin chose is quoted and cleaned ([visible]), no
// setting is cut, and a text that the hub cut says its whole length. It answers false for a question that a dialog cannot show whole.
func configQuestionText(q hubsignals.ConfigQuestion) (string, string, bool) {
	title, asks := questionTitle(&q)
	out := &questionLines{lines: nil}
	out.addf("A page of Omniview asks to %s.", asks)
	out.addf("Plugin: %s", quoted(q.Plugin))
	out.addf("Connection: %s", quoted(q.Connection))
	ownSource := writeDatasource(out, &q)
	writeSettings(out, &q)
	if !ownSource {
		writeCredential(out, &q)
	}
	for _, detail := range q.Details {
		writeDetail(out, detail)
	}
	out.addf("")
	out.addf("Allow this only if you asked for it yourself.")
	message, fits := out.wrapped()
	return title, message, fits
}

func questionTitle(q *hubsignals.ConfigQuestion) (string, string) {
	switch q.Operation {
	case hubsignals.ConfigSave:
		if q.Replaces != nil {
			return "Replace a datasource?", "replace a datasource"
		}
		return "Save a new datasource?", "save a new datasource"
	case hubsignals.ConfigDelete:
		return "Delete a datasource?", "delete a datasource"
	case hubsignals.ConfigTest:
		return "Test a datasource?", "test a datasource"
	case hubsignals.ConfigDiscover:
		return "Read label values?", "read the values of a label"
	case hubsignals.ConfigPreview:
		return "Run a query preview?", "run a query preview"
	}
	return "Change datasource settings?", "change datasource settings"
}

// writeDatasource says which datasource the question is about, and answers whether it is the connection's own source.
func writeDatasource(out *questionLines, q *hubsignals.ConfigQuestion) bool {
	switch {
	case q.DatasourceID == "" && q.Operation == hubsignals.ConfigTest:
		out.addf("Settings that are not saved: %s. No credential is sent.", quoted(q.Datasource))
	case q.DatasourceID == "":
		out.addf("Datasource: the connection's own source")
		return true
	case q.Operation == hubsignals.ConfigSave && q.Replaces == nil:
		out.addf("New datasource: %s", quoted(q.Datasource))
	case q.Replaces != nil:
		out.addf("Datasource: %s", quoted(q.Datasource))
		name := "stays"
		if q.Replaces.NameChanged {
			name = "changes"
		}
		out.addf("It replaces %s. The name %s.", quoted(q.Replaces.Name), name)
		out.addf("Id: %s", quoted(q.DatasourceID))
		if q.Replaces.Incomplete {
			out.addf("Some saved values could not be read, so this may not show every change.")
		}
	default:
		out.addf("Saved datasource: %s", quoted(q.Datasource))
		out.addf("Id: %s", quoted(q.DatasourceID))
	}
	return false
}

func writeSettings(out *questionLines, q *hubsignals.ConfigQuestion) {
	if len(q.Settings) == 0 && q.Replaces == nil {
		return
	}
	var old []hubsignals.QuestionSetting
	if q.Replaces != nil {
		old = q.Replaces.Settings
	}
	named := func(name string) func(hubsignals.QuestionSetting) bool {
		return func(s hubsignals.QuestionSetting) bool { return s.Name == name }
	}
	out.addf("Settings:")
	for _, setting := range q.Settings {
		at := slices.IndexFunc(old, named(setting.Name))
		mark := ""
		switch {
		case q.Replaces != nil && at < 0:
			mark = " (new)"
		case q.Replaces != nil && setting.Changed:
			mark = " (changed)"
		}
		out.addf(" %s%s = %s", visible(setting.Name), mark, quoted(setting.Value))
		writeDestination(out, "   ", "sends to", setting)
		if at >= 0 && setting.Changed {
			out.addf("   was %s", quoted(old[at].Value))
			writeDestination(out, "     ", "sent to", old[at])
		}
	}
	for _, setting := range old {
		if !slices.ContainsFunc(q.Settings, named(setting.Name)) {
			out.addf("Removed: %s = %s", visible(setting.Name), quoted(setting.Value))
			writeDestination(out, "   ", "sent to", setting)
		}
	}
}

// writeDestination says where a setting's value sends, by the origins that the host read from it, and marks a value that may not be what it looks like.
func writeDestination(out *questionLines, indent, verb string, setting hubsignals.QuestionSetting) {
	if len(setting.URLOrigins) != 0 {
		out.addf("%s%s %s", indent, verb, visible(strings.Join(setting.URLOrigins, ", ")))
		return
	}
	if setting.URL {
		out.addf("%smentions an address that cannot be named", indent)
	}
	if strings.ContainsFunc(setting.Value, func(r rune) bool { return r >= utf8.RuneSelf }) {
		out.addf("%sWARNING: not all of this is plain ASCII, and no address could be read from it.", indent)
	}
}

func writeCredential(out *questionLines, q *hubsignals.ConfigQuestion) {
	was := ""
	if old := q.Replaces; old != nil && old.SlotChanged {
		was = " (was none)"
		if old.CredentialSlot != "" {
			was = " (was " + quoted(old.CredentialSlot) + ")"
		}
	}
	if q.CredentialSlot == "" {
		out.addf("Credential: none%s", was)
		return
	}
	out.addf("Credential slot: %s%s", quoted(q.CredentialSlot), was)
	if len(q.Origins) == 0 {
		out.addf("The plugin has this slot pinned to no address: it goes where the settings say.")
		return
	}
	out.addf("Sent only to: %s", visible(strings.Join(q.Origins, ", ")))
}

func writeDetail(out *questionLines, detail hubsignals.QuestionDetail) {
	var label string
	switch detail.Kind {
	case hubsignals.DetailMetric:
		label = "Metric"
	case hubsignals.DetailLabel:
		label = "Label"
	case hubsignals.DetailMatcher:
		label = "Matching " + visible(detail.Name)
	case hubsignals.DetailWindow:
		label = "Window"
	case hubsignals.DetailRecipe:
		label = "Recipe"
	case hubsignals.DetailEvaluator:
		label = "Evaluator"
	case hubsignals.DetailExpression:
		label = "Expression"
	case hubsignals.DetailParam:
		label = "Parameter " + visible(detail.Name)
	case hubsignals.DetailSubject:
		label = "Subject " + visible(detail.Name)
	default:
		label = visible(string(detail.Kind))
	}
	cut := ""
	if detail.Value.Bytes > len(detail.Value.Text) {
		cut = fmt.Sprintf(" (cut: %d bytes in all)", detail.Value.Bytes)
	}
	out.addf("%s: %s%s", label, quoted(detail.Value.Text), cut)
}

// quoted is a text of a window or a plugin between quotes, cleaned.
func quoted(text string) string { return `"` + visible(text) + `"` }

// visible is a text with every character that could hide, reorder or imitate written as its code point: controls (line breaks among them), format characters such as
// bidirectional overrides and zero-width ones, characters that draw nothing, spaces other than a single one between others, and bytes that are no text. A quote and a
// backslash are escaped, so that no text ends its quotes or forges an escape.
func visible(text string) string {
	var out strings.Builder
	marks := 0
	for i := 0; i < len(text); {
		r, size := utf8.DecodeRuneInString(text[i:])
		marks++
		if !unicode.Is(unicode.Mn, r) {
			marks = 0
		}
		switch {
		case r == utf8.RuneError && size == 1:
			fmt.Fprintf(&out, `\x{%02X}`, text[i])
		case r == '"' || r == '\\':
			out.WriteByte('\\')
			out.WriteRune(r)
		case r == ' ' && i > 0 && i+1 < len(text) && text[i-1] != ' ' && text[i+1] != ' ':
			out.WriteByte(' ')
		case drawsNothing(r) || marks > 2:
			fmt.Fprintf(&out, `\u{%04X}`, r)
		default:
			out.WriteRune(r)
		}
		i += size
	}
	return out.String()
}

// drawsNothing reports whether a character is not seen for what it is. A blank braille pattern is a symbol that looks like a space.
func drawsNothing(r rune) bool {
	return !unicode.IsGraphic(r) || unicode.IsSpace(r) || r == '\u2800' ||
		unicode.In(r, unicode.Zs, unicode.Other_Default_Ignorable_Code_Point, unicode.Variation_Selector)
}

type questionLines struct{ lines []string }

func (q *questionLines) addf(format string, args ...any) {
	q.lines = append(q.lines, fmt.Sprintf(format, args...))
}

// wrapped is the lines as the message, each cut into lines of at most [questionColumns], and false when they are more than [maxQuestionLines].
func (q *questionLines) wrapped() (string, bool) {
	var out []string
	for _, line := range q.lines {
		prefix := ""
		for columns(prefix+line) > questionColumns {
			end, width, space := 0, columns(prefix), 0
			for i, r := range line {
				if width += columns(string(r)); width > questionColumns {
					break
				}
				end = i + utf8.RuneLen(r)
				if r == ' ' {
					space = end
				}
			}
			// After a space where there is one that leaves at least half a line; a long word is cut where it is.
			if space > end/2 {
				end = space
			}
			out = append(out, prefix+line[:end])
			line, prefix = line[end:], continuation
		}
		out = append(out, prefix+line)
	}
	return strings.Join(out, "\n"), len(out) <= maxQuestionLines
}

// columns is how wide a line is taken to be.
func columns(line string) int {
	width := 0
	for _, r := range line {
		width++
		if r >= wideRune {
			width++
		}
	}
	return width
}
