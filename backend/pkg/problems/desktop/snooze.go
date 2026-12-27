package desktop

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/problems"
	"github.com/omniviewdev/omniview/backend/pkg/transportjson"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	"github.com/omniviewdev/plugin-sdk/pkg/ident"
)

// SnoozeID is the action that hides one problem for a while, or shows it again.
const SnoozeID = "omniview/problems.snooze.v1"

// maxShownBytes bounds a name in what a person is asked.
const maxShownBytes = 512

type snoozeInput struct {
	ID string `json:"id"`
	// Until is empty to hide the problem until it says something else.
	Until string `json:"until"`
	Clear bool   `json:"clear"`
}

type snoozeArguments struct {
	Problem    string `json:"problem"`
	Severity   string `json:"severity"`
	Check      string `json:"check,omitempty"`
	Source     string `json:"source,omitempty"`
	Target     string `json:"target,omitempty"`
	Connection string `json:"connection,omitempty"`
	Until      string `json:"until,omitempty"`
	// Under is how many problems under this one the yes is also about.
	Under int `json:"under,omitempty"`
}

type snooze struct{ service *Service }

// shown is a name as a person is asked about it: one line, bounded.
func shown(text string) string {
	if len(text) > maxShownBytes {
		text = strings.ToValidUTF8(text[:maxShownBytes], "")
	}
	return clean(text)
}

// about is what the question of a problem is about and what kind of thing that is: its object, else its connection or
// plugin, so that two problems are not asked about alike.
func about(r *problems.Record) (string, string) {
	s := &r.Subject
	switch {
	case s.Kind == problems.SubjectResource && s.Reference != nil:
		name := s.Reference.Address.Type + " " + s.Reference.Address.ID
		if len(s.Reference.Address.Scope) != 0 {
			scope := make([]string, len(s.Reference.Address.Scope))
			for i, entry := range s.Reference.Address.Scope {
				scope[i] = entry.Dimension + " " + entry.Value
			}
			name += " (" + strings.Join(scope, ", ") + ")"
		}
		return shown(name), "resource"
	case r.TargetName != "":
		return shown(r.TargetName), "problem target"
	case s.Connection != "":
		return shown(s.Connection), "connection"
	case s.Plugin != "":
		return shown(s.Plugin), "plugin"
	case s.Page != "":
		return shown(s.Page), "page"
	}
	return shown(r.SourceName + " " + r.Key), "problem"
}

// wordedBy says who wrote what a row says where it is not the host, or "".
func wordedBy(r *problems.Record) string {
	switch {
	case strings.HasPrefix(r.Source.Name, windowSource):
		return "A window"
	// The alerts of plugins, and the problems that the tools of a linked plugin's source left.
	case r.Source.Name == "alerts" || r.Source.Name == "devtools":
		return "A plugin"
	}
	return ""
}

// failedConnection says a row is of a connection that failed: the word of its failure is the host's, and the sentence
// about it can be the plugin's own.
func failedConnection(r *problems.Record) bool {
	return r.Source.Name == "connections" && r.Subject.Kind == problems.SubjectConnection
}

// stalledRun says a row is of a run that is stalled: what it says of its progress moves, and a snooze of it is held to
// that it is stalled.
func stalledRun(r *problems.Record) bool {
	return r.Source.Name == "actions" && r.Class == "action.stuck"
}

// under are the problems that are hidden with a cause: those that the list draws under it. A run is what a person did
// and is no sign of the cause: it stays a row.
func (s snooze) under(of *problems.Record) []*problems.Record {
	below := problems.Below(s.service.config.Registry.Snapshot(), AccessOf(s.service.config.Host).Record, of)
	return slices.DeleteFunc(below, func(r *problems.Record) bool { return r.Source.Name == runsSource })
}

// stillUnder are those of asked that are under the cause still, as they were asked about.
func stillUnder(asked, now []*problems.Record) []*problems.Record {
	type of struct {
		source problems.Source
		key    string
	}
	there := make(map[of]bool, len(now))
	for _, r := range now {
		there[of{r.Source, r.Key}] = true
	}
	return slices.DeleteFunc(slices.Clone(asked), func(r *problems.Record) bool { return !there[of{r.Source, r.Key}] })
}

// personTime is a time as a question says it to the person whose computer this is.
func personTime(at time.Time) string { return at.Local().Format("2 Jan 2006, 15:04 MST") }

// problemCount is a number of problems, in words.
func problemCount(n int) string {
	if n == 1 {
		return "1 problem"
	}
	return strconv.Itoa(n) + " problems"
}

// words is the question of the yes: what is hidden or shown again, how far, and until when.
func words(what, thing string, r *problems.Record, until time.Time, tied bool, under int) string {
	if under == 0 || under > problems.MaxMuted {
		message := fmt.Sprintf("%s: this one %s is hidden %s.", what, thing, ends(r, until, tied))
		if under > 0 {
			message += " The " + problemCount(under) + " under it are not hidden."
		}
		return message
	}
	verb := "is"
	if under > 1 {
		verb = "are"
	}
	return fmt.Sprintf("%s: this %s and the %s under it %s hidden %s. One under it that says another thing or gets worse shows again.",
		what, thing, problemCount(under), verb, ends(r, until, tied))
}

// ends says in the question what ends the snooze: what the list compares it with, its time, or both.
func ends(r *problems.Record, until time.Time, tied bool) string {
	change := "what it says changes"
	switch {
	case stalledRun(r):
		change = "its run ends"
	case failedConnection(r):
		change = "it fails in another way"
	case r.Source.Name == "alerts" && !until.IsZero():
		change = "its title or severity changes"
	}
	switch {
	case until.IsZero():
		return "until " + change
	case !tied:
		return "until " + personTime(until) + ", or until it gets worse"
	}
	return "until " + personTime(until) + ", or until " + change
}

// parseID is the source and the key that the id of a row names.
func parseID(id string) (problems.Source, string, bool) {
	var none problems.Source
	encoded, err := base64.RawURLEncoding.Strict().DecodeString(id)
	if err != nil {
		return none, "", false
	}
	var parts []string
	if json.Unmarshal(encoded, &parts) != nil || len(parts) != 5 {
		return none, "", false
	}
	return problems.Source{Name: parts[0], Plugin: parts[1], Connection: parts[2], Window: parts[3]}, parts[4], true
}

// seen is the problem of an id as it is served now.
func (s snooze) seen(id string) (problems.Seen, bool) {
	source, key, ok := parseID(id)
	if !ok {
		return problems.Seen{}, false //nolint:exhaustruct // Of no problem.
	}
	seen, held := s.service.config.Registry.Seen(source, key)
	return seen, held && AccessOf(s.service.config.Host).Record(seen.Record)
}

// read takes the request, and the time that a snooze is to end, or zero for none.
func read(encoded []byte) (snoozeInput, time.Time, error) {
	var in snoozeInput
	var until time.Time
	if err := transportjson.Decode(string(encoded), &in); err != nil || in.ID == "" || len(in.ID) > maxIDBytes ||
		len(in.Until) > len(time.RFC3339Nano) || in.Clear && in.Until != "" {
		return in, until, actions.Refuse(codeInvalid, "The request is not valid.")
	}
	if in.Until == "" {
		return in, until, nil
	}
	parsed, err := time.Parse(time.RFC3339, in.Until)
	if err != nil || !parsed.After(time.Now()) {
		return in, until, actions.Refuse(codeInvalid, "A snooze ends at a time to come.")
	}
	return in, parsed.UTC(), nil
}

// Prepare implements [actions.HubRun].
func (s snooze) Prepare(_ context.Context, encoded []byte) (actions.HubCall, error) {
	var none actions.HubCall
	in, until, err := read(encoded)
	if err != nil {
		return none, err
	}
	seen, ok := s.seen(in.ID)
	if !ok {
		return none, actions.Refuse(codeNotFound, "The problem was not found.")
	}
	r := seen.Record
	subject, kind := about(r)
	connection := shown(r.Subject.Connection)
	var under []*problems.Record
	var muted int
	if in.Clear {
		muted = s.service.config.Registry.MutedWith(r.Source, r.Key)
	} else {
		under = s.under(r)
		muted = len(under)
		if muted > problems.MaxMuted {
			muted = 0
		}
	}
	arguments := snoozeArguments{
		Problem: clean(r.Title), Severity: string(r.Severity), Check: clean(r.Label), Source: clean(r.SourceName),
		Target: clean(r.TargetName), Connection: connection, Until: "", Under: muted,
	}
	// The label is quoted: it is what a source wrote, within a sentence of the host's.
	what := shown(r.Label)
	if what != "" {
		what = `"` + strings.ReplaceAll(what, `"`, "'") + `"`
	} else {
		what = "It"
	}
	author := wordedBy(r)
	if author != "" {
		what = author + " reported " + what
	}
	what += " (" + string(r.Severity) + ")"
	if plugin := shown(r.Subject.Plugin); plugin != "" {
		what += " of plugin " + plugin
	}
	if connection != "" {
		what += " on connection " + connection
	}
	noun := string(r.Severity) + " problem"
	if r.Note() {
		noun = "note"
	}
	title := "Snooze this " + noun + "?"
	thing := "problem"
	if r.Note() {
		thing = noun
	}
	tied := author != "" || failedConnection(r) || stalledRun(r)
	if !until.IsZero() {
		arguments.Until = personTime(until)
	}
	var message string
	switch {
	case in.Clear:
		title = "Show this " + noun + " again?"
		message = what + ": the snooze of this one " + thing + " ends now."
		if muted > 0 {
			message = what + ": the snooze of this " + thing + " and of the " + problemCount(muted) + " under it ends now."
		}
	default:
		message = words(what, thing, r, until, tied, len(under))
	}
	details, err := json.Marshal(arguments)
	if err != nil {
		return none, actions.Refuse(codeLimit, "The change is too large to be shown.")
	}
	// The call is the host's, whatever plugin the problem is of: it writes the host's own list, and a stopped plugin, whose
	// problem is one of those listed, is called for nothing.
	return actions.HubCall{
		Plugin: ident.HostPlugin, Connection: "", Subject: subject, Kind: kind, Title: title, Message: message, Arguments: details,
		Commit: func(context.Context) error {
			// The problem is served still, and says what the person was asked about.
			if !AccessOf(s.service.config.Host).Record(r) {
				return actions.ErrNothingWritten
			}
			var written error
			if in.Clear {
				written = s.service.config.Registry.UnsnoozeSeen(seen)
			} else {
				// The yes is to what was asked about: what has come under it since is a row, and what left it is not hidden.
				var still []*problems.Record
				if len(under) <= problems.MaxMuted {
					still = stillUnder(under, s.under(r))
				}
				// What another words it words as it likes: its row is hidden only while it says what was asked about.
				written = s.service.config.Registry.SnoozeSeen(seen, until, tied, still...)
			}
			if errors.Is(written, problems.ErrNoRecord) || errors.Is(written, problems.ErrChanged) {
				return actions.ErrNothingWritten
			}
			return written
		},
	}, nil
}

// SnoozeEntry is the action, as the host's catalog registers it.
func SnoozeEntry(service *Service) actions.HubEntry {
	text := sdkaction.SchemaProperty{Type: sdkaction.SchemaString}  //nolint:exhaustruct // A member declares its type alone.
	flag := sdkaction.SchemaProperty{Type: sdkaction.SchemaBoolean} //nolint:exhaustruct // As above.
	//nolint:exhaustruct // What an action of the host lane does not declare is left out.
	descriptor := sdkaction.Descriptor{
		ID: SnoozeID, Label: "Snooze a problem", Description: "Snooze a problem.",
		Scope: sdkaction.ScopePlugin, Effect: sdkaction.EffectWrite,
		ParamsSchema: sdkaction.Schema{
			Properties: map[string]sdkaction.SchemaProperty{"id": text, "until": text, "clear": flag},
			Required:   []string{"id"}, AdditionalProperties: new(false),
		}.Ptr(),
		Presentation: &sdkaction.Presentation{Palette: new(false), Agent: new(false)},
	}
	return actions.HubEntry{Descriptor: descriptor, Run: snooze{service: service}, NoConnection: true}
}
