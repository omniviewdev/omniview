package agentcontext

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/severity"
)

// The most signal values and events of one resource that an answer holds.
const (
	MaxSignalValues = 6
	MaxSignalEvents = 5
)

const (
	// maxEventBytes is the most of the message of one event.
	maxEventBytes = 512
	// signalDeadline is how long one read waits for the signals of all that it shows.
	signalDeadline = 2 * time.Second
)

// What is said of a value or of events that there is none of. A value that could not be read, one that the source does not
// hold and one whose age the source does not say read apart.
const (
	stateNoData  = "no data"
	stateNotRead = "not read"
	stateNone    = "none"
	ageNotKnown  = "not known"
	// whyRecordGone is why nothing of a read is said when the window shows another page by the time that it ends.
	whyRecordGone = "unavailable"
)

// Signals is what the sources of the signals of a resource say now, as its page reads them.
type Signals interface {
	// Facts reads the signals of one resource. It may ask plugins, and ends when ctx does; no lock is held when it is
	// called, and it may be called from many goroutines.
	Facts(ctx context.Context, request SignalRequest) SignalFacts
}

// SignalRequest is one resource whose signals an agent is to be shown. Every gate of the resource itself has passed.
type SignalRequest struct {
	// Caller is the agent that the sources are read for.
	Caller invocation.Principal
	// Plugin owns the connection of the resource.
	Plugin  string
	Subject resourcev2.Subject
	// Source says whether the agent may be shown what a connection serves. It is asked of every source of a signal:
	// nothing is read of one that it refuses, nothing that only it serves is said, and nothing of it is counted.
	Source func(plugin, connection string) bool
	// Current says whether what admitted the request is still there.
	Current func() error
}

// SignalFacts is what was read of one resource. The zero value is that there is nothing to say: no signal that the agent
// may be shown.
type SignalFacts struct {
	// NotRead is the class of the error for which no signal could be read, and empty where the sources were asked.
	NotRead string
	// Values are the first [MaxSignalValues] number and series signals in the order of the catalog, and More counts the
	// others.
	Values []SignalValue
	More   int
	// Events are the newest events of severity warning or worse, newest first, at most [MaxSignalEvents].
	Events     []SignalEvent
	MoreEvents int
	// EventsAsked says that there is an events signal. EventsNotRead is then why it could not be read, or EventsNoData
	// that its source holds nothing to say for the resource, or else what was read is in Events. EventsPartial says that
	// the source holds more rows than were looked at.
	EventsAsked   bool
	EventsNotRead string
	EventsNoData  bool
	// EventsRefused says that the page reads the events from a source that may not be shown: they are not read.
	EventsRefused bool
	EventsPartial bool
	// SourcesNotRead counts the sources that could not say which signals they serve.
	SourcesNotRead int
}

// SignalValue is one signal and its current value.
type SignalValue struct {
	// Plugin is the plugin that serves the signal, and Connection the connection of it that does.
	Plugin     string
	Connection string
	// By is the plugin whose definition the signal is, where it is one that is lent the object's type: its name is that
	// plugin's content.
	By         string
	ID         string
	Name, Unit string
	// Value is nil where there is none: NotRead then says why the signal could not be read, and empty, that its source
	// holds no value.
	Value   *float64
	NotRead string
	// Refused says that the page reads the signal from a source that may not be shown: it is not read, and no word says
	// why.
	Refused bool
	// ObservedAt is when the source measured the value, and zero where it does not say.
	ObservedAt time.Time
}

// SignalEvent is one event of a resource. Its texts are the source's own.
type SignalEvent struct {
	// Plugin is the plugin that serves the event.
	Plugin string
	// At is when it last happened, and zero where the source does not say.
	At       time.Time
	Severity severity.Severity
	Reason   string
	Message  string
	// Count is how often it happened, and zero where the source does not say.
	Count int64
}

// answerSignals is what the sources of signals say of a resource now.
type answerSignals struct {
	NotRead string        `json:"notRead,omitempty"`
	Values  []answerValue `json:"values,omitempty"`
	// MoreSignals counts the signals beyond those that are listed.
	MoreSignals int           `json:"moreSignals,omitempty"`
	Events      []answerEvent `json:"events,omitempty"`
	MoreEvents  int           `json:"moreEvents,omitempty"`
	// EventsState is said where no event is listed: none of severity warning or worse, no data, or why they were not read.
	EventsState    string `json:"eventsState,omitempty"`
	EventsPartial  bool   `json:"eventsPartial,omitempty"`
	SourcesNotRead int    `json:"sourcesNotRead,omitempty"`
}

type answerValue struct {
	Signal string `json:"signal"`
	// Source is the name of the connection that serves the signal, and empty for one that may not be shown.
	Source string `json:"source,omitempty"`
	Name   string `json:"name,omitempty"`
	// By is the plugin whose definition the signal is, where it is not the plugin of the object.
	By    string   `json:"by,omitempty"`
	Unit  string   `json:"unit,omitempty"`
	Value *float64 `json:"value,omitempty"`
	// State is said where there is no value, and Why with a signal that was not read.
	State string `json:"state,omitempty"`
	Why   string `json:"why,omitempty"`
	// Age is how long before the read the source measured the value.
	Age string `json:"age,omitempty"`
}

type answerEvent struct {
	At       string            `json:"at,omitempty"`
	Age      string            `json:"age"`
	Severity severity.Severity `json:"severity"`
	Reason   string            `json:"reason,omitempty"`
	Message  string            `json:"message,omitempty"`
	Count    int64             `json:"count,omitempty"`
}

// signalsOf asks the sources about the subject and the focus of an answer. It holds no lock. It answers an error only
// when ctx ended, which is when the call is no longer admitted or nobody waits for it.
func (v *View) signalsOf(ctx context.Context, gate Gate, out *answer) error {
	bounded, cancel := context.WithTimeout(ctx, signalDeadline)
	defer cancel()
	// current says whether what a subject was read for is still there: the call, and the window's page with the object on
	// it.
	current := func(shown *answerSubject) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if record, found := v.store.Get(out.Window); !found || !stillShows(record, out.record, shown.read) {
			return ErrNoWindow
		}
		return nil
	}
	source := func(plugin, connection string) bool {
		return asIs(plugin) && gate.PluginOn(plugin) && gate.ReadsTelemetry(plugin, connection)
	}
	// Both are read at once: the hub batches what they ask of one source, and neither waits out the other's time.
	var reads sync.WaitGroup
	asked := false
	for _, shown := range []*answerSubject{out.Subject, out.Focus} {
		if shown == nil || shown.read == nil {
			continue
		}
		asked = true
		reads.Go(func() {
			facts := v.signals.Facts(bounded, SignalRequest{
				Caller: gate.Principal(), Plugin: shown.plugin, Subject: shown.read.Subject, Source: source,
				Current: func() error { return current(shown) },
			})
			shown.Signals = v.saidOf(gate, shown.plugin, &facts)
		})
	}
	reads.Wait()
	if !asked {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	// What was read for an object that the window no longer shows is not said.
	for _, shown := range []*answerSubject{out.Subject, out.Focus} {
		if shown != nil && shown.Signals != nil && current(shown) != nil {
			gone := new(answerSignals)
			gone.NotRead = whyRecordGone
			shown.Signals = gone
		}
	}
	return nil
}

// stillShows says whether record is of the page of asked and still has object where asked has it, as its subject or as
// its focus. A window publishes again for each change of its page, such as a title, a selection or an unsaved edit, and
// none of those is another object.
func stillShows(record, asked *Record, object *Subject) bool {
	if record.Connection != asked.Connection || record.Page.Plugin != asked.Page.Plugin || record.Page.Kind != asked.Page.Kind ||
		record.Page.Contribution != asked.Page.Contribution {
		return false
	}
	now := record.Subject
	if object == asked.Focus {
		now = record.Focus
	}
	return now != nil && sameObject(now, object)
}

// sameObject says whether two subjects name one resource, or one part of it. A subject that says no incarnation, as before
// its page has read the object, names the object of any.
func sameObject(a, b *Subject) bool {
	if a.Kind != b.Kind || a.Route != b.Route || a.AddressKey != b.AddressKey || (a.Part == nil) != (b.Part == nil) ||
		a.Part != nil && *a.Part != *b.Part {
		return false
	}
	before, after := a.Reference.Incarnation, b.Reference.Incarnation
	return before == nil || after == nil || *before == *after
}

// saidOf is the facts as gate is told them, and nil where there is nothing to say. The words of a plugin are said only to
// an agent that may be shown the content of the plugin of the resource and of the one that serves them.
func (v *View) saidOf(gate Gate, plugin string, facts *SignalFacts) *answerSignals {
	now := v.now()
	content := func(served string) bool { return gate.PluginContent(plugin) && gate.PluginContent(served) }
	out := new(answerSignals)
	out.NotRead, out.MoreSignals, out.SourcesNotRead = facts.NotRead, facts.More, facts.SourcesNotRead
	for _, held := range facts.Values {
		// A plugin that is off for agents says nothing to them, through another's source either.
		if held.By != "" && !gate.PluginOn(held.By) {
			continue
		}
		// A signal whose id cannot be shown as it is is only counted.
		if !asIs(held.ID) {
			out.MoreSignals++
			continue
		}
		var value answerValue
		value.Signal, value.Unit, value.Value = held.ID, shownID(held.Unit), held.Value
		value.By = shownID(held.By)
		if content(held.Plugin) && (held.By == "" || gate.PluginContent(held.By)) {
			value.Name = shownText(held.Name)
		}
		if !held.Refused {
			value.Source = v.sourceName(held.Plugin, held.Connection)
		}
		switch {
		case held.Value != nil:
			value.Age = ageOf(now, held.ObservedAt)
		case held.Refused:
			value.State = stateNotRead
		case held.NotRead != "":
			value.State, value.Why = stateNotRead, held.NotRead
		default:
			value.State = stateNoData
		}
		out.Values = append(out.Values, value)
	}
	for _, held := range facts.Events {
		var event answerEvent
		event.Age, event.Severity, event.Count = ageOf(now, held.At), held.Severity, held.Count
		if !held.At.IsZero() {
			event.At = held.At.UTC().Format(time.RFC3339)
		}
		if content(held.Plugin) {
			event.Reason, event.Message = EventText(held.Reason), EventText(held.Message)
		}
		out.Events = append(out.Events, event)
	}
	out.MoreEvents, out.EventsPartial = facts.MoreEvents, facts.EventsPartial
	switch {
	case !facts.EventsAsked || len(out.Events) != 0:
	case facts.EventsRefused:
		out.EventsState = stateNotRead
	case facts.EventsNotRead != "":
		out.EventsState = stateNotRead + ": " + facts.EventsNotRead
	case facts.EventsNoData:
		out.EventsState = stateNoData
	default:
		out.EventsState = stateNone
	}
	if out.NotRead == "" && len(out.Values) == 0 && out.MoreSignals == 0 && !facts.EventsAsked && out.SourcesNotRead == 0 {
		return nil
	}
	return out
}

// sourceName is what a person calls the connection of a source: its name, or for one that the host fixes and no plugin
// lists, the name of its plugin.
func (v *View) sourceName(plugin, connection string) string {
	name, listed := v.connections.Name(plugin, connection)
	if !listed {
		name, _ = v.connections.PluginName(plugin)
	}
	return shownText(name)
}

// ageOf is how long before now a source says that something was, in whole seconds, and that it is not known where it does
// not say.
func ageOf(now, at time.Time) string {
	if at.IsZero() {
		return ageNotKnown
	}
	return max(now.Sub(at), 0).Truncate(time.Second).String()
}

// EventText is a text of an event on one line, without compressed data and credentials, cut to [maxEventBytes]: what an
// answer says of it, and the most of it that a source has to keep.
func EventText(text string) string {
	return strings.TrimSpace(agentout.Inline(agentout.RedactText(text), maxEventBytes))
}

// cutSignal takes the last event of an answer out, of the focus first, or else its last value, and counts it.
func (a *answer) cutSignal() bool {
	for _, subject := range []*answerSubject{a.Focus, a.Subject} {
		if subject != nil && subject.Signals != nil && len(subject.Signals.Events) > 0 {
			subject.Signals.Events = subject.Signals.Events[:len(subject.Signals.Events)-1]
			a.Truncated.Events++
			return true
		}
	}
	for _, subject := range []*answerSubject{a.Focus, a.Subject} {
		if subject != nil && subject.Signals != nil && len(subject.Signals.Values) > 0 {
			subject.Signals.Values = subject.Signals.Values[:len(subject.Signals.Values)-1]
			a.Truncated.Signals++
			return true
		}
	}
	return false
}
