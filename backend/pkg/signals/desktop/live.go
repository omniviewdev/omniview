package desktop

import (
	"context"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	hub "github.com/omniviewdev/omniview/backend/pkg/signals"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

// Open starts a live session of one logs or events signal of a subject, and sends what it reads to the window on the topic of the session, which the window has subscribed
// to before it calls. The session is the window's until the window closes it or is gone; one that has ended is listed until it is closed.
func (s *Service) Open(ctx context.Context, request string) error {
	scope, err := s.scope(ctx)
	if err != nil {
		return err
	}
	var in openRequest
	if err = decode(request, &in); err != nil {
		return err
	}
	if !sessionID(in.Session) {
		return classError(hub.ClassInvalid)
	}
	return s.start(ctx, scope, in.Session, func(made *session) error { return s.open(ctx, made, in) })
}

// open asks the hub for the live session of the reserved one.
func (s *Service) open(ctx context.Context, made *session, in openRequest) error {
	// The session lives under its own context, which its release ends. Until the hub has answered, the call's cancellation ends it too.
	own, end := context.WithCancel(context.WithoutCancel(ctx))
	opened := false
	defer func() {
		if !opened {
			end()
		}
	}()
	unbind := context.AfterFunc(ctx, end)
	defer unbind()
	subjects, current, err := s.admit(ctx, []subjectRequest{in.Subject})
	if err != nil {
		return err
	}
	queue, err := s.queueOf(made.id)
	if err != nil {
		return err
	}
	s.mu.Lock()
	gone := made.gone
	if !gone {
		made.queue, made.end = queue, end
	}
	s.mu.Unlock()
	if gone {
		return sessionError(hub.ClassNotFound, sentenceNoSession)
	}
	// The admission is checked before the provider is told of the reference, and again when it has answered: a plugin that started again in between was told of a reference
	// that it did not admit.
	if current != nil && current() != nil {
		return classError(hub.ClassUnavailable)
	}
	selection := signals.DefaultSelection()
	if in.Selection != nil {
		selection = in.Selection.selection()
	}
	// The sink can run before Open returns.
	live, err := s.config.Hub.Open(own, made.scope.Principal(), hub.LiveRequest{
		Origin: subjects[0], Signal: in.Signal, Selection: selection, Since: in.Since, Tail: in.Tail, Follow: in.Follow, Previous: in.Previous,
	}, liveSink{service: s, made: made, queue: queue})
	s.mu.Lock()
	gone, refused := made.gone, made.refused
	if !gone && err == nil {
		made.feed, made.live = live, live
	}
	s.mu.Unlock()
	switch {
	case gone:
		if live != nil {
			live.Close()
		}
		return sessionError(hub.ClassNotFound, sentenceNoSession)
	case !unbind():
		return appError(context.Canceled)
	case err != nil:
		return appError(err)
	case current != nil && current() != nil:
		return classError(hub.ClassUnavailable)
	case refused:
		live.Close()
	}
	opened = true
	return nil
}

// liveSink gives the queue what a live session sends. None of its calls waits for the window. What the queue does not take ends the session: the queue has ended it for the
// window, or is closed.
type liveSink struct {
	service *Service
	made    *session
	queue   *Queue
}

func (l liveSink) Frame(frame signals.Frame) {
	if !l.queue.Frame(frame) {
		l.service.refuse(l.made)
	}
}

func (l liveSink) Report(event signals.SessionEvent) {
	if !l.queue.Report(event) {
		l.service.refuse(l.made)
	}
}

func (l liveSink) End(cause hub.EndCause) { l.queue.End(string(cause)) }

// liveOf is the live session of the id that the window of ctx holds, and the principal that its call is made as.
func (s *Service) liveOf(ctx context.Context, id string) (*hub.Live, invocation.Principal, error) {
	var none invocation.Principal
	scope, err := s.scope(ctx)
	if err != nil {
		return nil, none, err
	}
	s.mu.Lock()
	var live *hub.Live
	watched := false
	if found := s.findLocked(id, scope); found != nil {
		live, watched = found.live, found.watched
	}
	s.mu.Unlock()
	switch {
	case watched:
		return nil, none, classError(hub.ClassUnsupported)
	case live == nil:
		return nil, none, sessionError(hub.ClassNotFound, sentenceNoSession)
	}
	return live, scope.Principal(), nil
}

// UpdateSelection replaces the selection of a live session, and its limit unless it is zero. Lines that the source sent before it applied the selection can follow this
// answer on the topic; they come before the first summary whose revision is at least the one answered.
func (s *Service) UpdateSelection(ctx context.Context, id, request string) (*SelectionAnswer, error) {
	live, caller, err := s.liveOf(ctx, id)
	if err != nil {
		return nil, err
	}
	var in selectionChange
	if err = decode(request, &in); err != nil {
		return nil, err
	}
	applied, err := live.Update(ctx, caller, in.Selection.selection())
	if err != nil {
		return nil, appError(err)
	}
	return &SelectionAnswer{Revision: applied.Revision, Limit: applied.Limit}, nil
}

// ListSources returns a page of the sources of a live session.
func (s *Service) ListSources(ctx context.Context, id, request string) (*SourcesAnswer, error) {
	live, caller, err := s.liveOf(ctx, id)
	if err != nil {
		return nil, err
	}
	var in sourcesRequest
	if err = decode(request, &in); err != nil {
		return nil, err
	}
	page, err := live.ListSources(ctx, caller, signals.SourcesRequest{
		Text: in.Text, Where: filtersOf(in.Where), States: in.States, Cursor: in.Cursor, Limit: in.Limit,
	})
	if err != nil {
		return nil, appError(err)
	}
	return sourcesAnswer(page), nil
}

// ListFacetValues returns a page of the values of one dimension of the sources of a live session.
func (s *Service) ListFacetValues(ctx context.Context, id, request string) (*FacetValuesAnswer, error) {
	live, caller, err := s.liveOf(ctx, id)
	if err != nil {
		return nil, err
	}
	var in facetValuesRequest
	if err = decode(request, &in); err != nil {
		return nil, err
	}
	page, err := live.ListFacetValues(ctx, caller, signals.FacetValuesRequest{Key: in.Key, Text: in.Text, Cursor: in.Cursor, Limit: in.Limit})
	if err != nil {
		return nil, appError(err)
	}
	return &FacetValuesAnswer{Values: facetValues(page.Values), Next: page.Next}, nil
}

// SelectionAnswer is what UpdateSelection applied.
type SelectionAnswer struct {
	Revision uint64 `json:"revision"`
	Limit    int    `json:"limit"`
}

// SourcesAnswer is one page of the sources of a session. Total and Matching are left out when the source does not say.
type SourcesAnswer struct {
	Sources  []SessionSource `json:"sources"`
	Next     string          `json:"next"`
	Revision uint64          `json:"revision"`
	Total    *int            `json:"total,omitempty"`
	Matching *int            `json:"matching,omitempty"`
	Facets   []Facet         `json:"facets"`
}

// Facet is the values of one dimension that come with a page of sources.
type Facet struct {
	Key    string       `json:"key"`
	Values []FacetValue `json:"values"`
	More   bool         `json:"more"`
}

// FacetValue is one value of a dimension. Count is left out when the source does not know it.
type FacetValue struct {
	Value string `json:"value"`
	Count *int   `json:"count,omitempty"`
}

// FacetValuesAnswer is one page of the values of a dimension.
type FacetValuesAnswer struct {
	Values []FacetValue `json:"values"`
	Next   string       `json:"next"`
}

// sourcesAnswer is a page, which the hub held to its bounds, as a window is told it.
func sourcesAnswer(page signals.SourcePage) *SourcesAnswer {
	out := &SourcesAnswer{
		Sources: make([]SessionSource, 0, len(page.Sources)), Next: page.Next, Revision: page.Revision, Total: page.Total,
		Matching: page.Matching, Facets: make([]Facet, 0, len(page.Facets)),
	}
	for i := range page.Sources {
		out.Sources = append(out.Sources, sessionSource(&page.Sources[i]))
	}
	for i := range page.Facets {
		facet := &page.Facets[i]
		out.Facets = append(out.Facets, Facet{Key: facet.Key, Values: facetValues(facet.Values), More: facet.More})
	}
	return out
}

func facetValues(values []signals.FacetValue) []FacetValue {
	out := make([]FacetValue, 0, len(values))
	for _, value := range values {
		out = append(out, FacetValue(value))
	}
	return out
}
