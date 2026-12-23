package signals

import (
	"slices"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

// crossPreview is what lets a provider preview a recipe for a subject of another plugin's connection: a saved binding that
// already lets the previewed datasource be told of that connection. A preview is no new way to disclose one.
type crossPreview struct {
	// key is the subject's connection. about names it for the question, and receiver the provider and its connection.
	key        access.Key
	about      NamedConnection
	receiver   NamedConnection
	datasource string
	// values are the binding's, which fill the recipe's empty params and must be the same until the answer.
	values []BindingValue
}

// crossPreview admits a preview of another plugin's subject by the provider of key, and fills the recipe from the binding.
func (h *Hub) crossPreview(
	caller invocation.Principal, key, subject access.Key, request *signals.PreviewRequest, names ConnectionNames,
) (*crossPreview, error) {
	// Before the bindings are read, which the rules for the subject's connection keep from a caller.
	if !h.policy.Permits(caller, subject) {
		return nil, denied()
	}
	if err := checkKey(subject); err != nil {
		return nil, err
	}
	values, shared := h.sharedWith(subject, key, request.Datasource)
	if !shared || names == nil {
		return nil, NewError(ClassInvalid)
	}
	named := func(of access.Key) (NamedConnection, error) {
		plugin, connection, err := names(of)
		if err != nil {
			return NamedConnection{Plugin: "", PluginName: "", Connection: "", ConnectionName: ""}, NewError(ClassNotFound)
		}
		return NamedConnection{Plugin: of.Plugin, PluginName: plugin, Connection: of.Connection, ConnectionName: connection}, nil
	}
	about, err := named(subject)
	if err != nil {
		return nil, err
	}
	receiver, err := named(key)
	if err != nil {
		return nil, err
	}
	request.Recipe = *filled(&request.Recipe, values)
	return &crossPreview{key: subject, about: about, receiver: receiver, datasource: request.Datasource, values: values}, nil
}

// sharedWith says whether a saved binding lets the datasource of provider be told of the subject's connection, and returns
// the values that the bindings give it.
func (h *Hub) sharedWith(subject, provider access.Key, datasource string) ([]BindingValue, bool) {
	if h.bindings == nil {
		return nil, false
	}
	var every, named *Binding
	for _, binding := range h.bindings.Bindings(subject) {
		switch {
		case binding.Provider != provider:
		case binding.Datasource == "":
			every = &binding
		case binding.Datasource == datasource:
			named = &binding
		}
	}
	// The binding of the datasource wins over the one of every datasource, as for a recipe.
	switch {
	case named != nil:
		return named.Values, true
	case every != nil:
		return every.Values, true
	}
	return nil, false
}

// stillShared asks again what let another plugin's subject be previewed.
func (h *Hub) stillShared(caller invocation.Principal, provider access.Key, cross *crossPreview) error {
	if !h.policy.Permits(caller, cross.key) {
		return denied()
	}
	if values, shared := h.sharedWith(cross.key, provider, cross.datasource); !shared || !slices.Equal(values, cross.values) {
		return NewError(ClassUnavailable)
	}
	return nil
}

// restore gives the frames' subjects the route that the window asked with. The SDK's checks of the answer have held
// each to the one subject that was sent.
func (c *crossPreview) restore(response *signals.QueryResponse) {
	for i := range response.Frames {
		subjects := slices.Clone(response.Frames[i].Meta.Subjects)
		for j := range subjects {
			subjects[j].Subject.Route.Connection = c.key.Connection
		}
		response.Frames[i].Meta.Subjects = subjects
	}
}

// admitPreview holds the frames of a preview, which have passed the SDK's checks, to what was asked, as [Admit] holds a read's: the kind of the window, the plugin and the
// datasource that were asked, the window's span and rows, the host's clock, and the host's words for a frame of no data. A preview has a recipe and no descriptor, so no
// signal and no unit is checked. A frame that fails is replaced by one of no data.
func admitPreview(key access.Key, request *signals.PreviewRequest, response *signals.QueryResponse, now time.Time) *signals.QueryResponse {
	out := &signals.QueryResponse{Frames: make([]signals.Frame, 0, len(response.Frames)), NextCursor: ""}
	points, rows := 0, 0
	for i := range response.Frames {
		frame := &response.Frames[i]
		kind := frame.Meta.Kind
		var message string
		switch {
		case !previewKind(request.Window, kind):
			message = refusedKind
			kind = previewFallback(request.Window)
		case !previewSource(key, request.Datasource, frame):
			message = refusedSource
		case kind == signals.KindSeries && frame.Meta.Status == signals.StatusOK && !inRange(frame, request.Window.Range):
			message = refusedWindow
		case kind == signals.KindSeries:
			if points += frame.Rows; points > signals.MaxPoints {
				message = refusedPoints
			}
		case kind == signals.KindLogs || kind == signals.KindEvents:
			if rows += frame.Rows; rows > request.Window.Rows.Limit {
				message = refusedResponseRows
			}
		}
		admitted, clamped := clampClock(frame, now.UnixMicro())
		switch {
		case message != "":
		case admitted.Meta.Status != signals.StatusOK:
			admitted.Meta.Message = frameSentence(admitted.Meta.Status)
		case kind == signals.KindNumeric:
			markStale(&admitted, request.Window.Current, clamped)
		}
		if message == "" && clamped && admitted.Validate(nil) != nil {
			message = refusedClock
		}
		if message != "" {
			admitted = signals.NoData(kind, signals.StatusFailed, message)
		}
		out.Frames = append(out.Frames, admitted)
	}
	return out
}

func previewKind(window signals.ReadWindow, kind signals.Kind) bool {
	switch {
	case window.Current != nil:
		return kind == signals.KindNumeric
	case window.Range != nil:
		return kind == signals.KindSeries
	}
	return kind == signals.KindLogs || kind == signals.KindEvents
}

func previewFallback(window signals.ReadWindow) signals.Kind {
	switch {
	case window.Current != nil:
		return signals.KindNumeric
	case window.Range != nil:
		return signals.KindSeries
	}
	return signals.KindLogs
}

// previewSource reports whether a frame says it is of the provider and the datasource that were asked. A frame of no data may say no source.
func previewSource(key access.Key, datasource string, frame *signals.Frame) bool {
	source := frame.Meta.Source
	var none signals.Source
	if frame.Meta.Status != signals.StatusOK && source == none {
		return true
	}
	return source.PluginID == key.Plugin && source.ConnectionID == key.Connection && source.DatasourceUID == datasource
}
