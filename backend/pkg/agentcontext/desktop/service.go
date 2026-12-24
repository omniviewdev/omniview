package desktop

import (
	"context"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/agentcontext"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// maxDocumentBytes is the longest name that a page gives itself: a UUID is 36.
const maxDocumentBytes = 64

// Windows is the window realm as the service asks it. [invocation.AuthenticatedWindows] implements it.
type Windows interface {
	AdmitCaller(ctx context.Context) (invocation.WindowIdentity, *invocation.Scope, error)
	HostWindow(principal invocation.Principal) bool
	WindowOf(owner string) (application.Window, error)
	CallerCurrent(ctx context.Context, principal invocation.Principal) bool
	OnScopeRetire(fn func(invocation.WindowIdentity, *invocation.Scope))
}

// Service is the Wails service of page context. Each exported method is bound to the page.
type Service struct {
	windows Windows
	store   *agentcontext.Store
}

// New returns the service that keeps in store what the windows send, and has store drop what a window that closes held.
func New(windows Windows, store *agentcontext.Store) *Service {
	windows.OnScopeRetire(func(_ invocation.WindowIdentity, scope *invocation.Scope) { store.Retire(scope) })
	return &Service{windows: windows, store: store}
}

// Wants answers how much of the page a window is to send now, and notes that the page named document has loaded: what
// another page of the window sent is dropped. A page calls it before it sends anything.
func (s *Service) Wants(ctx context.Context, document string) (agentcontext.Sharing, error) {
	window, current, err := s.caller(ctx, document)
	if err != nil {
		return "", err
	}
	if err := s.store.Arrive(window, current); err != nil {
		return "", err
	}
	return s.store.Sharing(), nil
}

// Publish takes the record of the page on screen of the window that calls, as the JSON of PageContextV1. The empty
// string says that there is none.
func (s *Service) Publish(ctx context.Context, document, record string) error {
	window, current, err := s.caller(ctx, document)
	if err != nil {
		return err
	}
	return s.store.Publish(window, record, current)
}

// caller is the window of the host that makes the call, and what says that it is still open.
func (s *Service) caller(ctx context.Context, document string) (agentcontext.Window, func() bool, error) {
	var none agentcontext.Window
	_, scope, err := s.windows.AdmitCaller(ctx)
	if err != nil || !s.windows.HostWindow(scope.Principal()) {
		return none, nil, refusal("FORBIDDEN", "Only a window of the host says what it shows.")
	}
	if document == "" || len(document) > maxDocumentBytes {
		return none, nil, refusal("INVALID_REQUEST", "The request is not valid.")
	}
	principal := scope.Principal()
	window, err := s.windows.WindowOf(principal.Owner())
	if err != nil {
		return none, nil, refusal("FORBIDDEN", "The window has closed.")
	}
	current := func() bool { return s.windows.CallerCurrent(ctx, principal) }
	return agentcontext.Window{Name: window.Name(), Scope: scope, Document: document}, current, nil
}

// refusal is an error as a window is told it: a code and the host's own sentence, and nothing of what was sent.
func refusal(code, sentence string) error {
	out := apperror.ForResource(resourcev2.NewError(code, ""), "")
	out.Detail = sentence
	return out
}
