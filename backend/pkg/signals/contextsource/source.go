// Package contextsource reads for page context the signals of one resource: what the page of the resource reads of the
// same hub, with a catalog of the subject, one read of the current values of each source and one of the newest events.
// It chooses no source and evaluates no recipe: the hub does.
//
// The reads are under rules of their own, the agent's telemetry permission, and not under the hub's policy for agents,
// which is that of the graph: the object is on the page already, and no graph is walked.
package contextsource

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/agentcontext"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	hub "github.com/omniviewdev/omniview/backend/pkg/signals"
	"github.com/omniviewdev/plugin-sdk/pkg/severity"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

// eventRows is how many of the newest events are looked at for a warning: no signal of the events of one object narrows
// them to warnings, so that the rows are as many as one read of the hub keeps.
const eventRows = hub.ReadRows

// Hub is what the source asks. [hub.Hub] implements it.
type Hub interface {
	Catalog(ctx context.Context, caller invocation.Principal, request hub.CatalogRequest) (hub.Catalog, error)
	Read(ctx context.Context, caller invocation.Principal, request hub.ReadRequest) (hub.ReadAnswer, error)
}

// Config is what the source stands on. Every member is required.
type Config struct {
	Hub Hub
	// Serves says whether the plugin serves signals at all.
	Serves func(plugin string) bool
}

// Source is the [agentcontext.Signals] of the host.
type Source struct{ config Config }

var _ agentcontext.Signals = (*Source)(nil)

// New returns a source over the ports of config.
func New(config Config) *Source { return &Source{config: config} }

// picked are the signals of a catalog that are told of: the number and series ones, and the first of the events ones.
type picked struct {
	values []signal
	events *signal
}

// signal is one signal that is told of, under the claim of a source that the caller may be shown.
type signal struct {
	hub.Claim
	// refused says that the page reads another claim, of a source that the caller may not be shown: it is not read.
	refused bool
}

// Facts reads the signals of one resource. A plugin that serves none and a resource of which the caller may be shown no
// signal both answer that there is nothing to say.
func (s *Source) Facts(ctx context.Context, request agentcontext.SignalRequest) agentcontext.SignalFacts {
	var out agentcontext.SignalFacts
	if !s.config.Serves(request.Plugin) {
		return out
	}
	one := reading{
		source: s, request: request, subject: signals.QuerySubject{PluginID: request.Plugin, Subject: request.Subject},
		owner:  access.Key{Plugin: request.Plugin, Connection: request.Subject.Route.Connection},
		window: signals.ReadWindow{Current: new(signals.CurrentRead), Range: nil, Rows: nil},
	}
	// The catalog names the claim of each signal that a current read takes. It is asked of every source, as the page asks
	// it, so that the claim is the page's: what the agent may not be shown is left out of what is read and said below.
	catalog, err := s.config.Hub.Catalog(ctx, request.Caller, hub.CatalogRequest{
		Subject: one.subject, Current: request.Current, Rules: func(access.Key) bool { return true }, Window: &one.window, Live: false,
	})
	if err != nil {
		out.NotRead = classOf(ctx, err)
		return out
	}
	for _, failure := range catalog.Failures {
		if one.shown(failure.Provider) {
			out.SourcesNotRead++
		}
	}
	chosen := pick(catalog.Descriptors, one.shown, &out)
	// Each source and the events are read at once, so that one that does not answer takes nothing of the others' time.
	var reads sync.WaitGroup
	values := one.values(ctx, &reads, chosen.values)
	reads.Go(func() { one.events(ctx, chosen.events, &out) })
	reads.Wait()
	// What a source answers that it does not serve is left out, as what no source serves is.
	out.Values = slices.DeleteFunc(values, func(value agentcontext.SignalValue) bool {
		return value.NotRead == string(signals.StatusUnsupported)
	})
	return out
}

// reading is the reads of the signals of one resource.
type reading struct {
	source  *Source
	request agentcontext.SignalRequest
	subject signals.QuerySubject
	// owner is the connection of the resource.
	owner  access.Key
	window signals.ReadWindow
}

// shown says whether the agent may be shown what a connection serves.
func (r *reading) shown(key access.Key) bool { return r.request.Source(key.Plugin, key.Connection) }

// of are the rules of a read of one source: the connection of the resource and that source, each where the agent may read
// its telemetry. No other source is waited for.
func (r *reading) of(provider access.Key) func(access.Key) bool {
	return func(key access.Key) bool { return (key == r.owner || key == provider) && r.shown(key) }
}

// pick keeps the signals that are told of, in the order of the catalog, and counts the value signals beyond them. A
// signal that no source serves is left out. Where the page reads a source that may not be shown, the signal is told as
// not read under what another source that may be shown says of it, and where none does, not at all.
func pick(choices []hub.Choice, shown func(access.Key) bool, out *agentcontext.SignalFacts) picked {
	var chosen picked
	for i := range choices {
		if choices[i].Selected.Status == signals.StatusUnsupported {
			continue
		}
		one := signal{Claim: choices[i].Selected, refused: !shown(choices[i].Selected.Provider)}
		if one.refused {
			others := choices[i].Alternatives
			other := slices.IndexFunc(others, func(claim hub.Claim) bool { return shown(claim.Provider) })
			if other < 0 {
				continue
			}
			one.Claim = others[other]
		}
		switch one.Descriptor.Kind {
		case signals.KindNumeric, signals.KindSeries:
			if len(chosen.values) == agentcontext.MaxSignalValues {
				out.More++
				continue
			}
			chosen.values = append(chosen.values, one)
		case signals.KindEvents:
			if chosen.events == nil {
				chosen.events = &one
			}
		case signals.KindLogs:
		}
	}
	return chosen
}

// batch is the signals that one source is asked for, and the place of each among the values.
type batch struct {
	provider access.Key
	ids      []string
	places   []int
}

// values is the value of each claim, in the order of the catalog. Those that can be read are filled by one read of each
// source, which reads does: they are whole when it is done.
func (r *reading) values(ctx context.Context, reads *sync.WaitGroup, claims []signal) []agentcontext.SignalValue {
	held := make([]agentcontext.SignalValue, len(claims))
	var batches []batch
	for i := range claims {
		claim := &claims[i]
		held[i] = agentcontext.SignalValue{
			Plugin: claim.Provider.Plugin, Connection: claim.Provider.Connection, ID: claim.Descriptor.ID, Name: claim.Descriptor.Display,
			Unit: string(claim.Descriptor.Unit), Value: nil, NotRead: "", Refused: claim.refused, ObservedAt: time.Time{},
		}
		if claim.refused {
			continue
		}
		if claim.Status != signals.StatusOK {
			held[i].NotRead = string(claim.Status)
			continue
		}
		at := slices.IndexFunc(batches, func(b batch) bool { return b.provider == claim.Provider })
		if at < 0 {
			at, batches = len(batches), append(batches, batch{provider: claim.Provider, ids: nil, places: nil})
		}
		batches[at].ids, batches[at].places = append(batches[at].ids, claim.Descriptor.ID), append(batches[at].places, i)
	}
	for _, asked := range batches {
		reads.Go(func() {
			var read hub.ReadRequest
			read.Subjects, read.Signals, read.Window = []signals.QuerySubject{r.subject}, asked.ids, r.window
			read.Current, read.Rules = r.request.Current, r.of(asked.provider)
			answer, err := r.source.config.Hub.Read(ctx, r.request.Caller, read)
			fill(held, claims, asked.places, &answer, classOrNone(ctx, err))
		})
	}
	return held
}

// fill puts into held what the answer says of the signals at places, which are those that were asked. No other place is
// written: the reads of other sources write theirs at the same time.
func fill(held []agentcontext.SignalValue, claims []signal, places []int, answer *hub.ReadAnswer, failed string) {
	if failed != "" {
		for _, i := range places {
			held[i].NotRead = failed
		}
		return
	}
	answered := make([]bool, len(claims))
	// take puts what the source says of one signal: a value, or why there is none.
	take := func(i int, status signals.Status, frame *signals.Frame) {
		answered[i] = true
		switch {
		case status == signals.StatusOK && frame != nil:
			setValue(&held[i], frame)
		case status != signals.StatusOK && status != signals.StatusMissing:
			held[i].NotRead = string(status)
		}
	}
	for _, none := range answer.NoData {
		take(places[none.Signal], answer.Frames[none.Frame].Meta.Status, nil)
	}
	for f := range answer.Frames {
		frame := &answer.Frames[f]
		if frame.Meta.Status != signals.StatusOK || frame.Meta.Kind != signals.KindNumeric || frame.Rows == 0 {
			continue
		}
		at := slices.IndexFunc(places, func(i int) bool { return claims[i].Descriptor.ID == frame.Fields[numericValue].Name })
		// A frame of another source than the claim's is not shown under it: the claim says whose words its name is.
		if at < 0 || frame.Meta.Source != claims[places[at]].Descriptor.Source {
			continue
		}
		take(places[at], signals.StatusFromCode(int(frame.Fields[numericStatus].Codes[0])), frame)
	}
	// A signal that nothing of the answer is about was not read.
	for _, i := range places {
		if !answered[i] {
			held[i].NotRead = string(hub.ClassFailed)
		}
	}
}

// setValue puts the value of the one row of a numeric frame, and when the source measured it.
func setValue(held *agentcontext.SignalValue, frame *signals.Frame) {
	value, observed := &frame.Fields[numericValue], &frame.Fields[numericObservedAt]
	if value.IsNull(0) {
		return
	}
	number := value.Numbers[0]
	held.Value = &number
	if !observed.IsNull(0) {
		held.ObservedAt = time.UnixMicro(observed.TimeAt(0))
	}
}

// The places of the fields of a numeric frame.
const (
	numericValue      = 1
	numericStatus     = 2
	numericObservedAt = 3
)

// events adds the newest events of severity warning or worse.
func (r *reading) events(ctx context.Context, claim *signal, out *agentcontext.SignalFacts) {
	if claim == nil {
		return
	}
	out.EventsAsked = true
	if claim.refused {
		out.EventsRefused = true
		return
	}
	if claim.Status != signals.StatusOK {
		out.EventsNotRead = string(claim.Status)
		return
	}
	var read hub.ReadRequest
	read.Subjects, read.Signals = []signals.QuerySubject{r.subject}, []string{claim.Descriptor.ID}
	read.Current, read.Rules = r.request.Current, r.of(claim.Provider)
	read.Window.Rows = &signals.RowsRead{Since: 0, Until: 0, Limit: eventRows, Cursor: "", Order: signals.OrderNewestFirst}
	answer, err := r.source.config.Hub.Read(ctx, r.request.Caller, read)
	if failed := classOrNone(ctx, err); failed != "" {
		out.EventsNotRead = failed
		out.EventsAsked = failed != string(hub.ClassUnsupported)
		return
	}
	out.EventsPartial = answer.NextCursor != "" || answer.Truncated.Truncated
	for f := range answer.Frames {
		frame := &answer.Frames[f]
		switch status := frame.Meta.Status; {
		case status == signals.StatusUnsupported:
			out.EventsAsked = false
		case status == signals.StatusMissing:
			out.EventsNoData = true
		case status != signals.StatusOK:
			out.EventsNotRead = string(status)
		case frame.Meta.Kind == signals.KindEvents && frame.Meta.Source == claim.Descriptor.Source:
			out.EventsPartial = out.EventsPartial || frame.Meta.Truncated.Truncated
			newest(frame, claim.Provider.Plugin, out)
		}
	}
}

// newest adds the events of the frame that are warnings or worse to those of out, which holds the newest of them. No text
// of another is copied.
func newest(frame *signals.Frame, plugin string, out *agentcontext.SignalFacts) {
	first, last, level := &frame.Fields[eventTime], &frame.Fields[eventLast], &frame.Fields[eventSeverity]
	scale := severity.All()
	for row := range frame.Rows {
		// The codes of a severity are its ranks on the scale.
		rank := int(level.Codes[row])
		if rank < severity.Warning.Rank() || rank > len(scale) {
			continue
		}
		at := first.TimeAt(row)
		if !last.IsNull(row) {
			at = last.TimeAt(row)
		}
		var when time.Time
		if at != 0 {
			when = time.UnixMicro(at)
		}
		place, _ := slices.BinarySearchFunc(out.Events, when, func(held agentcontext.SignalEvent, when time.Time) int {
			// Newest first, and of one instant the one that came first.
			return cmp.Or(when.Compare(held.At), -1)
		})
		if len(out.Events) == agentcontext.MaxSignalEvents {
			out.MoreEvents++
			if place == len(out.Events) {
				continue
			}
			out.Events = out.Events[:len(out.Events)-1]
		}
		event := agentcontext.SignalEvent{
			Plugin: plugin, At: when, Severity: scale[rank-1], Reason: string(frame.Fields[eventReason].Bytes(row)),
			Message: string(frame.Fields[eventMessage].Bytes(row)), Count: 0,
		}
		if count := &frame.Fields[eventCount]; !count.IsNull(row) {
			event.Count = count.Ints[row]
		}
		out.Events = slices.Insert(out.Events, place, event)
	}
}

// The places of the fields of an events frame.
const (
	eventTime     = 0
	eventLast     = 1
	eventSeverity = 2
	eventReason   = 3
	eventMessage  = 4
	eventCount    = 6
)

// classOrNone is the class of err, and empty for no error.
func classOrNone(ctx context.Context, err error) string {
	if err == nil {
		return ""
	}
	return classOf(ctx, err)
}

// classOf is the closed word for why the hub did not answer. No word of a provider is in it.
func classOf(ctx context.Context, err error) string {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded) {
		return string(hub.ClassDeadline)
	}
	return string(hub.ClassOf(err))
}
