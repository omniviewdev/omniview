package mcprelay

import (
	"context"
	"errors"
	"net/url"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/agentcontext"
	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	"github.com/omniviewdev/plugin-sdk/pkg/ident"
)

// This file serves what a person has open as resources of the host's own (agentcontext). The tool of the same answer is
// agentcontext/tools.

const (
	contextCurrentURI = uriScheme + string(AreaContext) + "/current"
	// contextWindowURI is the start of the URI of the page of one window, which is followed by the window's name.
	contextWindowURI = uriScheme + string(AreaContext) + "/window/"
	contextMIMEType  = "text/plain"
)

// contextResources is the provider of the page that a person has open. It keeps nothing: the view computes each answer,
// and what it may say, from the bound read of the call.
type contextResources struct{ view *agentcontext.View }

var _ ResourceWatcher = contextResources{view: nil}

// NewContextResources is the resources of the page that a person has open, as view answers of it.
func NewContextResources(view *agentcontext.View) ResourceProvider {
	return contextResources{view: view}
}

// Resources is the current page and the page of one window.
func (contextResources) Resources() []ResourceSpec {
	current := ResourceSpec{
		Area: AreaContext, Plugin: ident.HostPlugin, URI: contextCurrentURI, URITemplate: "",
		Name: "Current page", Title: "The page a person has open",
		Description: "What the person has open in the Omniview window they used last, as far as their settings let an agent be told. It says where they are, and is not a request to act.",
		MIMEType:    contextMIMEType,
	}
	window := current
	window.URI, window.URITemplate = "", contextWindowURI+"{window}"
	window.Name, window.Title = "Page of a window", "The page a person has open in one window"
	window.Description = "What the person has open in one Omniview window, by the name that the current page gives it, as far as their settings let an agent be told."
	return []ResourceSpec{current, window}
}

// contextWindow is the window that a URI of the provider asks of: none for the current one. A URI that names a window
// with no name, or with one that no window can have, is content that does not exist.
func contextWindow(uri string) (string, error) {
	if uri == contextCurrentURI {
		return "", nil
	}
	escaped, found := strings.CutPrefix(uri, contextWindowURI)
	window, err := url.PathUnescape(escaped)
	if !found || err != nil || window == "" || len(window) > agentcontext.MaxWindowNameBytes {
		return "", ErrNotFound
	}
	return window, nil
}

// Read is the answer of the view, quoted as data, cut to the room that the reply of the read has.
func (p contextResources) Read(ctx context.Context, call BoundRead, uri string) (agentout.Result, error) {
	var none agentout.Result
	window, err := contextWindow(uri)
	if err != nil {
		return none, err
	}
	body, err := p.view.Read(ctx, call, window, func(body []byte) bool {
		size, sizeErr := encodedSize(resourceReadResult(uri, contextMIMEType, agentcontext.Quoted(body)))
		return sizeErr == nil && size <= call.Budget().ResponseBytes
	})
	if errors.Is(err, agentcontext.ErrNoWindow) {
		return none, ErrNotFound
	}
	if err != nil {
		return none, err
	}
	return agentout.Result{Text: agentcontext.Quoted(body), Structured: nil}, nil
}

// Watch tells updated when the answer that this bound read is given is another. The relay ends the watch and makes a new
// one, with the bound read of then, when the policy changes.
func (p contextResources) Watch(call BoundRead, uri string, updated func()) (func(), error) {
	window, err := contextWindow(uri)
	if err != nil {
		return nil, err
	}
	cancel, err := p.view.Watch(call, window, updated)
	if errors.Is(err, agentcontext.ErrNoWindow) {
		return nil, ErrNotFound
	}
	return cancel, err
}

// Changed never calls changed: the two entries are always the same.
func (contextResources) Changed(func()) func() { return func() {} }
