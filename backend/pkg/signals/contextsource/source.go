// Package contextsource reads for page context the signals of one resource: what the page of the resource reads of the
// same hub, with a catalog of the subject, one read of the current values and one of the newest events. It chooses no
// source and evaluates no recipe: the hub does, under the rules of the caller.
package contextsource

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/agentcontext"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	hub "github.com/omniviewdev/omniview/backend/pkg/signals"
	"github.com/omniviewdev/plugin-sdk/pkg/severity"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

// eventRows is how many of the newest events are looked at for a warning, as many as the watch of a page's events holds.
const eventRows = 500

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

// picked are the signals of a catalog that are read: the number and series ones, and the first of the events ones.
type picked struct {
	values []hub.Claim
	events *hub.Claim
}

// Facts reads the signals of one resource. A plugin that serves none, a caller that the hub refuses and a resource of
// which the caller may be shown no signal all answer that there is nothing to say.
func (s *Source) Facts(ctx context.Context, request agentcontext.SignalRequest) agentcontext.SignalFacts {
	var out agentcontext.SignalFacts
	if !s.config.Serves(request.Plugin) {
		return out
	}
	subject := signals.QuerySubject{PluginID: request.Plugin, Subject: request.Subject}
	current := signals.ReadWindow{Current: new(signals.CurrentRead), Range: nil, Rows: nil}
	// The catalog of a current read names the claim of each signal that the read takes.
	catalog, err := s.config.Hub.Catalog(ctx, request.Caller, hub.CatalogRequest{
		Subject: subject, Current: request.Current, Window: &current, Live: false,
	})
	if err != nil {
		if class := classOf(ctx, err); class != string(hub.ClassDenied) {
			out.NotRead = class
		}
		return out
	}
	for _, failure := range catalog.Failures {
		if request.Source(failure.Provider.Plugin, failure.Provider.Connection) {
			out.SourcesNotRead++
		}
	}
	chosen := pick(catalog.Descriptors, request.Source, &out)
	s.values(ctx, request, subject, current, chosen.values, &out)
	s.events(ctx, request, subject, chosen.events, &out)
	return out
}

// pick keeps the claims whose source the caller may be shown. What it may not is left out before anything is counted.
func pick(choices []hub.Choice, shown func(plugin, connection string) bool, out *agentcontext.SignalFacts) picked {
	var chosen picked
	for i := range choices {
		claim := choices[i].Selected
		if !readable(&choices[i], shown) {
			continue
		}
		switch claim.Descriptor.Kind {
		case signals.KindNumeric, signals.KindSeries:
			if len(chosen.values) == agentcontext.MaxSignalValues {
				out.More++
				continue
			}
			chosen.values = append(chosen.values, claim)
		case signals.KindEvents:
			if chosen.events == nil {
				chosen.events = &choices[i].Selected
			}
		case signals.KindLogs:
		}
	}
	return chosen
}

// readable says whether the claim that the hub selected may be shown. The frames of a read say their source and not the
// connection that served them, so that every claim of the same source must be one that may be shown: a choice that is
// made again while the read runs then gives nothing that may not be.
func readable(choice *hub.Choice, shown func(plugin, connection string) bool) bool {
	allowed := func(claim *hub.Claim) bool { return shown(claim.Provider.Plugin, claim.Provider.Connection) }
	return allowed(&choice.Selected) && !slices.ContainsFunc(choice.Alternatives, func(other hub.Claim) bool {
		return other.Descriptor.Source == choice.Selected.Descriptor.Source && !allowed(&other)
	})
}

// values adds the current value of each claim, in the order of the catalog, with one read for those that can be read.
func (s *Source) values(
	ctx context.Context, request agentcontext.SignalRequest, subject signals.QuerySubject, window signals.ReadWindow,
	claims []hub.Claim, out *agentcontext.SignalFacts,
) {
	if len(claims) == 0 {
		return
	}
	held := make([]agentcontext.SignalValue, len(claims))
	var ids []string
	var asked []int
	for i := range claims {
		claim := &claims[i]
		held[i] = agentcontext.SignalValue{
			Plugin: claim.Provider.Plugin, ID: claim.Descriptor.ID, Name: claim.Descriptor.Display, Unit: string(claim.Descriptor.Unit),
			Value: nil, NotRead: "", ObservedAt: time.Time{},
		}
		if claim.Status != signals.StatusOK {
			held[i].NotRead = string(claim.Status)
			continue
		}
		ids, asked = append(ids, claim.Descriptor.ID), append(asked, i)
	}
	if len(ids) != 0 {
		var read hub.ReadRequest
		read.Subjects, read.Signals, read.Window, read.Current = []signals.QuerySubject{subject}, ids, window, request.Current
		answer, err := s.config.Hub.Read(ctx, request.Caller, read)
		denied := fill(held, claims, asked, &answer, classOrNone(ctx, err))
		// What the hub refuses is left out as if it were not there.
		index := 0
		held = slices.DeleteFunc(held, func(agentcontext.SignalValue) bool { index++; return denied[index-1] })
	}
	out.Values = held
}

// fill puts into held what the answer says of the signals that were asked, and answers which of held the hub refused.
func fill(held []agentcontext.SignalValue, claims []hub.Claim, asked []int, answer *hub.ReadAnswer, failed string) []bool {
	denied := make([]bool, len(held))
	if failed != "" {
		for _, i := range asked {
			held[i].NotRead, denied[i] = failed, failed == string(hub.ClassDenied)
		}
		return denied
	}
	answered := make([]bool, len(held))
	// take puts what the source says of one signal: a value, or why there is none.
	take := func(i int, status signals.Status, frame *signals.Frame) {
		answered[i] = true
		switch {
		case status == signals.StatusDenied:
			denied[i] = true
		case status == signals.StatusOK && frame != nil:
			setValue(&held[i], frame)
		case status != signals.StatusOK && status != signals.StatusMissing:
			held[i].NotRead = string(status)
		}
	}
	for _, none := range answer.NoData {
		take(asked[none.Signal], answer.Frames[none.Frame].Meta.Status, nil)
	}
	for f := range answer.Frames {
		frame := &answer.Frames[f]
		if frame.Meta.Status != signals.StatusOK || frame.Meta.Kind != signals.KindNumeric || frame.Rows == 0 {
			continue
		}
		i := slices.IndexFunc(claims, func(claim hub.Claim) bool { return claim.Descriptor.ID == frame.Fields[numericValue].Name })
		// A frame of another source than the one that was looked at is not shown: nothing says that it may be.
		if i < 0 || frame.Meta.Source != claims[i].Descriptor.Source {
			continue
		}
		take(i, signals.StatusFromCode(int(frame.Fields[numericStatus].Codes[0])), frame)
	}
	// A signal that nothing of the answer is about was not read.
	for _, i := range asked {
		if !answered[i] {
			held[i].NotRead = string(hub.ClassFailed)
		}
	}
	return denied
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
func (s *Source) events(
	ctx context.Context, request agentcontext.SignalRequest, subject signals.QuerySubject, claim *hub.Claim, out *agentcontext.SignalFacts,
) {
	if claim == nil {
		return
	}
	if claim.Status != signals.StatusOK {
		out.EventsAsked, out.EventsNotRead = true, string(claim.Status)
		return
	}
	var read hub.ReadRequest
	read.Subjects, read.Signals, read.Current = []signals.QuerySubject{subject}, []string{claim.Descriptor.ID}, request.Current
	read.Window.Rows = &signals.RowsRead{Since: 0, Until: 0, Limit: eventRows, Cursor: "", Order: signals.OrderNewestFirst}
	answer, err := s.config.Hub.Read(ctx, request.Caller, read)
	if failed := classOrNone(ctx, err); failed != "" {
		out.EventsAsked = failed != string(hub.ClassDenied)
		if out.EventsAsked {
			out.EventsNotRead = failed
		}
		return
	}
	out.EventsAsked, out.EventsPartial = true, answer.NextCursor != "" || answer.Truncated.Truncated
	for f := range answer.Frames {
		frame := &answer.Frames[f]
		switch status := frame.Meta.Status; {
		case status == signals.StatusDenied:
			out.EventsAsked, out.Events, out.MoreEvents = false, nil, 0
			return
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
