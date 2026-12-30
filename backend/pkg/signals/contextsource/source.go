// Package contextsource reads for page context the signals of one resource: what the page of the resource reads of the
// same hub, with a catalog of the subject, one read of the current values of each source and one of the newest events.
// It chooses no source and evaluates no recipe: the hub does.
//
// The reads are under rules of their own, the agent's telemetry permission, and not under the hub's policy for agents,
// which is that of the graph: the object is on the page already, and no graph is walked.
//
// The hub keeps no failed read and no rows, and an agent that polls a page would have its sources asked on every read. What
// came of the reads of one object, the list of its signals, their values and its events, is therefore kept in memory for
// a step of the grid of the values, [hub.CurrentStep]: what a source did not answer as a closed word, and each text of an
// event as an answer would say it. It is dropped when the step ends. It is shown only to a call whose gate says of every
// source what the gate of the call that read it said, so that each call is gated as if it had read, and callers with other
// rights keep reads of their own. A read that a limit of the hub stopped in part is not kept: the limit can be of the
// caller's own session.
package contextsource

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/agentcontext"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	hub "github.com/omniviewdev/omniview/backend/pkg/signals"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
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
	// Now is the clock of the steps for which what was read of an object is kept, and AfterFunc runs a function once after a
	// time of that clock: what is kept is dropped when its step ends.
	Now       func() time.Time
	AfterFunc func(time.Duration, func())
}

// keptReads is the most reads that are kept for one step: one of each resource for each of the rights that read it.
const keptReads = 32

// Source is the [agentcontext.Signals] of the host.
type Source struct {
	config Config

	mu sync.Mutex
	// step is the step of the grid whose reads are in kept, count of them: a later step drops them. A list of kept is not
	// changed once it is there, but replaced or appended to.
	step  time.Time
	kept  map[object][]read
	count int
}

// object is what is read of: a resource, or one part of it.
type object struct{ plugin, connection, address, incarnation, kind, partName string }

// read is what came of reading the signals of one object.
type read struct {
	// gated is what the gate of the call said of each connection that the reads asked it of.
	gated map[access.Key]bool
	facts agentcontext.SignalFacts
}

var _ agentcontext.Signals = (*Source)(nil)

// New returns a source over the ports of config.
func New(config Config) *Source {
	return &Source{config: config, mu: sync.Mutex{}, step: time.Time{}, kept: make(map[object][]read), count: 0}
}

func objectOf(request *agentcontext.SignalRequest) object {
	subject := &request.Subject
	// The record that names the subject was taken only with an address that has a key.
	address, _ := resourcev2.AddressKey(subject.Reference.Address)
	of := object{plugin: request.Plugin, connection: subject.Route.Connection, address: address, incarnation: "", kind: "", partName: ""}
	if incarnation := subject.Reference.Incarnation; incarnation != nil {
		of.incarnation = *incarnation
	}
	if part := subject.Part; part != nil {
		of.kind, of.partName = part.Kind, part.Name
	}
	return of
}

// held is what was read of an object in step by a call of whose gate gate says the same. What it answers is shared and is
// not changed.
func (s *Source) held(of object, step time.Time, gate func(plugin, connection string) bool) (agentcontext.SignalFacts, bool) {
	s.mu.Lock()
	reads := s.kept[of]
	if !s.step.Equal(step) {
		reads = nil
	}
	s.mu.Unlock()
	// The gate is asked with no lock held.
	for _, held := range reads {
		if held.gatedAs(gate) {
			return held.facts, true
		}
	}
	var none agentcontext.SignalFacts
	return none, false
}

// gatedAs says whether gate says of every connection what the gate of the read said.
func (r *read) gatedAs(gate func(plugin, connection string) bool) bool {
	for key, allowed := range r.gated {
		if gate(key.Plugin, key.Connection) != allowed {
			return false
		}
	}
	return true
}

// keep holds what was read in step until the step ends. A read that ends after its step keeps nothing.
func (s *Source) keep(of object, step time.Time, taken read) {
	left := step.Add(hub.CurrentStep).Sub(s.config.Now())
	s.mu.Lock()
	defer s.mu.Unlock()
	if left <= 0 || step.Before(s.step) {
		return
	}
	if step.After(s.step) {
		s.step, s.count = step, 0
		clear(s.kept)
		s.config.AfterFunc(left, func() { s.drop(step) })
	}
	reads := s.kept[of]
	switch same := slices.IndexFunc(reads, func(one read) bool { return maps.Equal(one.gated, taken.gated) }); {
	case same >= 0:
		reads = slices.Clone(reads)
		reads[same] = taken
	case s.count < keptReads:
		reads = append(reads, taken)
		s.count++
	default:
		return
	}
	s.kept[of] = reads
}

// drop lets go of what was read in step, unless a later step has taken its place.
func (s *Source) drop(step time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.step.Equal(step) {
		s.step, s.count = time.Time{}, 0
		clear(s.kept)
	}
}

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

// Facts reads the signals of one resource, or answers what was read of it in this step. A plugin that serves none and a
// resource of which the caller may be shown no signal both answer that there is nothing to say.
func (s *Source) Facts(ctx context.Context, request agentcontext.SignalRequest) agentcontext.SignalFacts {
	if !s.config.Serves(request.Plugin) {
		var none agentcontext.SignalFacts
		return none
	}
	of, step, gate := objectOf(&request), s.config.Now().Truncate(hub.CurrentStep), request.Source
	if facts, found := s.held(of, step, gate); found {
		return facts
	}
	var mu sync.Mutex
	gated := make(map[access.Key]bool)
	request.Source = func(plugin, connection string) bool {
		allowed := gate(plugin, connection)
		mu.Lock()
		defer mu.Unlock()
		gated[access.Key{Plugin: plugin, Connection: connection}] = allowed
		return allowed
	}
	facts := s.read(ctx, request)
	// A read that ended because its caller did, or because the object is no longer shown, says nothing of the sources, and
	// what a limit of the hub stopped may be said of this caller alone.
	if !overLimit(&facts) && (request.Current == nil || request.Current() == nil) {
		mu.Lock()
		defer mu.Unlock()
		s.keep(of, step, read{gated: maps.Clone(gated), facts: facts})
	}
	return facts
}

// overLimit says whether a limit of the hub stopped a part of a read.
func overLimit(facts *agentcontext.SignalFacts) bool {
	word := string(hub.ClassTooLarge)
	return facts.NotRead == word || facts.EventsNotRead == word ||
		slices.ContainsFunc(facts.Values, func(value agentcontext.SignalValue) bool { return value.NotRead == word })
}

// read reads the signals of one resource from their sources.
func (s *Source) read(ctx context.Context, request agentcontext.SignalRequest) agentcontext.SignalFacts {
	var out agentcontext.SignalFacts
	one := reading{
		source: s, request: request, subject: signals.QuerySubject{PluginID: request.Plugin, Subject: request.Subject},
		owner:  access.Key{Plugin: request.Plugin, Connection: request.Subject.Route.Connection},
		window: signals.ReadWindow{Current: new(signals.CurrentRead), Range: nil, Rows: nil},
	}
	// The catalog names the claim of each signal that a current read takes. It asks no source that the agent may not be
	// shown, and says of a claim where such a source would be read in its place, from what the hub already holds.
	catalog, err := s.config.Hub.Catalog(ctx, request.Caller, hub.CatalogRequest{
		Subject: one.subject, Current: request.Current, Rules: one.shown, Window: &one.window, Live: false,
	})
	if err != nil {
		out.NotRead = classOf(ctx, err)
		return out
	}
	out.SourcesNotRead = len(catalog.Failures)
	chosen := pick(catalog.Descriptors, &out)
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
// not read under what a source that may be shown says of it.
func pick(choices []hub.Choice, out *agentcontext.SignalFacts) picked {
	var chosen picked
	for i := range choices {
		one := signal{Claim: choices[i].Selected, refused: choices[i].Refused}
		if !one.refused && one.Status == signals.StatusUnsupported {
			continue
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
	// by parts the recipes of another plugin, so that a slow one costs the source own values nothing.
	by       string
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
			Plugin: claim.Provider.Plugin, Connection: claim.Provider.Connection, By: claim.By, ID: claim.Descriptor.ID, Name: claim.Descriptor.Display,
			Unit: string(claim.Descriptor.Unit), Value: nil, NotRead: "", Refused: claim.refused, ObservedAt: time.Time{},
		}
		if claim.refused {
			continue
		}
		if claim.Status != signals.StatusOK {
			held[i].NotRead = string(claim.Status)
			continue
		}
		at := slices.IndexFunc(batches, func(b batch) bool { return b.provider == claim.Provider && b.by == claim.By })
		if at < 0 {
			at, batches = len(batches), append(batches, batch{provider: claim.Provider, by: claim.By, ids: nil, places: nil})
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
			Plugin: plugin, At: when, Severity: scale[rank-1], Reason: agentcontext.EventText(string(frame.Fields[eventReason].Bytes(row))),
			Message: agentcontext.EventText(string(frame.Fields[eventMessage].Bytes(row))), Count: 0,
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
