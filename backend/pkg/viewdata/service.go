package viewdata

import (
	"context"
	"errors"
	"slices"
	"sync"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The operations that a call of the service is admitted for. A call is admitted by the arm that serves it, with the principal that the window's realm issued, as every
// read of the host is; the names are labels of the admission and of its record, and the decision is the arm's.
const (
	// OperationOpen is the operation of opening a view, and of a source's own reader that is admitted as a view of a window is.
	OperationOpen = "viewdata.Open"
	// OperationSync is the operation of asking a view for its snapshot again.
	OperationSync = "viewdata.Sync"
	// OperationRefresh is the operation of reading the upstream of a view again.
	OperationRefresh = "viewdata.Refresh"
	// OperationClose is the operation of closing a view.
	OperationClose = "viewdata.Close"
	// OperationVisible is the operation of telling the host that a view's panel is shown or hidden.
	OperationVisible = "viewdata.Visible"
	// OperationChange is the operation of changing which connections a view of a union binding reads.
	OperationChange = "viewdata.Change"
	// OperationPull is the operation of a page of a browser pulling the events of its own views.
	OperationPull = "viewdata.Pull"
)

const codeNotFound = "NOT_FOUND"

// Opened is what opening a view answers. The events of the view come on the window's topic ([EventViewData]) with the view's ID, once the window asks the view to sync.
type Opened struct {
	// ViewID names the view to the window that opened it, and to no other window.
	ViewID string `json:"viewId"`
	// Mode says how the upstream reads its source: a snapshot only, or a snapshot and the updates that follow it.
	Mode string `json:"mode"`
	// PullCursor is private to the opener. It is the right to read the view's events from a page of a browser, which the host cannot address, and no event of the view itself holds it. A list of several connections (KindUnion) tells the views of its connections in its own events, which only its window can read.
	PullCursor string `json:"pullCursor"`
	// Target is the resource target resolved by the host for this view.
	Target resourcev2.ReadTarget `json:"target"`
	// TargetID is the label of the target that the records of the view are keyed by: the reader's own when it gave one, and the host's otherwise. No record carries it: the view tells it once, here
	// and with the event that ends each snapshot. A source that delivers no records leaves it empty.
	TargetID string `json:"targetId"`
}

// OpenRequest is what a window asks to open.
type OpenRequest struct {
	// Binding is the binding to read, as the text of the JSON value omniview.binding/v1 ([Decode] reads it, with its strictness).
	Binding string `json:"binding"`
	// Projection is what the reader takes of each record, as the text of a JSON value ([DecodeProjection] reads it). Empty names nothing: the reader takes whole records.
	Projection string `json:"projection,omitempty"`
	// Document names the document of the window that asks: a window that reloads is another document under the same owner, and an arm that holds views retires those of the document before.
	Document string `json:"document,omitempty"`
	// TargetID is the label that the records of the view are keyed by, for a reader that already holds a resolved target and gives the same label to its other calls. Empty lets the host make one. The view tells the label back ([Opened]), so a reader that gives none still knows it.
	TargetID string `json:"targetId,omitempty"`
	// ExpectedProvider and ExpectedAuthority pin a previously resolved target. A mismatch requires the page to resolve it again. A reader that gives a TargetID holds a resolved target,
	// and gives both: the host refuses the label of a target that does not say which provider and authority it was resolved for. A reader that holds no target may give neither.
	ExpectedProvider  *string `json:"expectedProvider,omitempty"`
	ExpectedAuthority *string `json:"expectedAuthority,omitempty"`
	// Contributor names the plugin that reads what another plugin lends it, where the window opens the view for a contribution to that plugin's page. Empty is the reader's own binding.
	// Only a list and an object are lent. The window says who the contributor is, as it says the plugin of a binding: it is what the lending is asked about, and no proof.
	Contributor string `json:"contributor,omitempty"`
}

// Reader is what one reader of a binding chooses for itself and the key of the binding leaves out. The arm that opens the view keeps it with the view.
type Reader struct {
	// Document names the document of the window that reads. Empty names none, and retires nothing.
	Document string
	// Projection is what the reader takes of each record. The zero value names nothing.
	Projection Projection
	// TargetID is the label the records of the view carry. Empty lets the arm make one.
	TargetID string
	// Contributor is the plugin that the view is lent to ([OpenRequest.Contributor]). Empty for a view that is not lent.
	Contributor string
	// The preconditions of a reader that already resolved its target: the provider and authority it resolved it for. A reader that gives a TargetID gives both.
	ExpectedProvider  *string
	ExpectedAuthority *string
}

// Arm is one arm of the data plane: the owner that answers the bindings of the sources it serves, and keeps the views of its readers. The service decodes a binding, finds the arm
// that serves its source and hands it the binding. An arm admits every call with the principal in the context that it is given, and answers a view that is not its own as
// not found, so that the service may ask the next arm.
type Arm interface {
	// Sources are the sources of bindings that the arm serves. A source that no arm serves is refused as unsupported.
	Sources() []Source
	// Open opens a view of the binding for the caller of ctx. The binding is valid: [Decode] read it, or it was made in Go by a caller that [KeyOf] accepts.
	Open(ctx context.Context, binding Binding, reader Reader) (Opened, error)
	// Sync tells the view's window its snapshot again.
	Sync(ctx context.Context, id string) error
	// Refresh reads the upstream of the view again, once for every reader of it.
	Refresh(ctx context.Context, id string) error
	// Close closes the view. A view that is not the caller's, or does not exist, is no error and no effect.
	Close(ctx context.Context, id string) error
	// Visible tells the arm that the view's panel is shown or hidden. A panel that stays hidden for [HiddenPause] has its view closed by the arm, with nothing told to the reader: a view whose pause
	// ended answers not found to a reader that is shown after that, which opens another. A panel that is shown within the pause loses nothing.
	Visible(ctx context.Context, id string, visible bool) error
}

// Puller answers the pull of a page of a browser from the one delivery of its windows, which every arm gives its events to.
type Puller interface {
	// Pull returns one batch for the requested views of the admitted owner, as [Delivery.Pull] says.
	Pull(ctx context.Context, ids []string, since map[string]string) (Batch, error)
}

// Service is the one Wails service through which a window opens data: every method of it is bound to the page. A binding is a value, and its arm answers it.
//
// The window is the one the call came from: the realm issues the principal that every arm admits, and a view belongs to the window that opened it and to no other. A page of a
// browser (server mode) reads its own events by pulling, as an authenticated window only.
type Service struct {
	windows invocation.AuthenticatedWindows
	puller  Puller
	arms    []Arm

	mu sync.Mutex
	// unasked are the views that no Sync has asked for yet, each with the pause that closes it. The mu guards the map.
	unasked map[string]*Hidden
}

// NewService makes the service over the arms of the data plane. Every call must come from an authenticated window.
func NewService(windows invocation.AuthenticatedWindows, puller Puller, arms ...Arm) *Service {
	return &Service{windows: windows, puller: puller, arms: slices.Clone(arms), mu: sync.Mutex{}, unasked: make(map[string]*Hidden)}
}

// Authenticate before decoding a request or looking up a view, even when no arm holds it.
func (s *Service) windowContext(ctx context.Context) (context.Context, error) {
	if s.windows.WindowRealm != nil {
		_, scope, err := s.windows.AdmitCaller(ctx)
		switch {
		case err == nil:
			return scope.Context(ctx), nil
		case errors.Is(err, invocation.ErrWindowLimit):
			return nil, err
		case errors.Is(err, invocation.ErrBrowserWindowPending):
			return nil, apperror.ForResource(resourcev2.NewError("UNAVAILABLE", "The browser window is reconnecting."), "")
		}
	}
	return nil, apperror.ForResource(resourcev2.NewError(codeForbidden, "Source views require an authenticated window."), "")
}

// armOf is the arm that serves the source, or nil when none does.
func (s *Service) armOf(source Source) Arm {
	for _, arm := range s.arms {
		if slices.Contains(arm.Sources(), source) {
			return arm
		}
	}
	return nil
}

// Open opens one view of a binding for the calling window. The binding is read strictly: a member it does not define, a member of another source, a value over a cap is refused as
// INVALID_REQUEST naming the field, and a source that no arm serves (or that the format only reserves) is refused as UNSUPPORTED. A projection that names fields for a source that
// delivers no records is refused too.
//
// A window that no longer wants the view cancels the call, which ends ctx: the arm stops what it does for it. An answer that was already on its way is lost with the call, and the window never
// learns the id to close: a view that its window has not asked to sync within [HiddenPause] is closed, as that of a hidden panel is.
func (s *Service) Open(ctx context.Context, request OpenRequest) (Opened, error) {
	ctx, err := s.windowContext(ctx)
	if err != nil {
		return Opened{}, err
	}
	binding, err := Decode([]byte(request.Binding))
	if err != nil {
		return Opened{}, err
	}
	var projection Projection
	if request.Projection != "" {
		if projection, err = DecodeProjection([]byte(request.Projection)); err != nil {
			return Opened{}, err
		}
	}
	if err = projection.CheckFor(binding); err != nil {
		return Opened{}, err
	}
	if request.Contributor != "" {
		if source := binding.Source(); source != SourceResources && source != SourceObject {
			return Opened{}, refuseUnsupported(memberSource, "is not lent to a contributor")
		}
		if len(request.Contributor) > maxTokenBytes {
			return Opened{}, refuse("contributor", reasonInvalid)
		}
	}
	arm := s.armOf(binding.Source())
	if arm == nil {
		return Opened{}, refuseUnsupported(memberSource, "has no arm that reads it yet")
	}
	opened, err := arm.Open(ctx, binding, Reader{
		Document: request.Document, Projection: projection, TargetID: request.TargetID, Contributor: request.Contributor,
		ExpectedProvider: request.ExpectedProvider, ExpectedAuthority: request.ExpectedAuthority,
	})
	if err == nil {
		s.awaitSync(context.WithoutCancel(ctx), arm, opened.ViewID)
	}
	return opened, err
}

// awaitSync closes the view if its window does not ask for it within the pause.
func (s *Service) awaitSync(ctx context.Context, arm Arm, id string) {
	pause := new(Hidden)
	s.mu.Lock()
	s.unasked[id] = pause
	s.mu.Unlock()
	pause.Hide(AfterFunc, func() {
		_ = arm.Close(ctx, id)
		s.mu.Lock()
		defer s.mu.Unlock()
		delete(s.unasked, id)
	})
}

// asked ends the pause of a view that its window asks for. It says false when the pause had ended: the view is closed or is being closed.
func (s *Service) asked(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	pause := s.unasked[id]
	if pause == nil {
		return true
	}
	if !pause.Show() {
		return false
	}
	delete(s.unasked, id)
	return true
}

// Sync tells the window the snapshot of one of its views again. It is how a view that is new, that lost the sequence of its events or that was reset is made whole.
func (s *Service) Sync(ctx context.Context, id string) error {
	return s.ownerOf(ctx, func(ctx context.Context, arm Arm) error {
		if !s.asked(id) {
			return resourcev2.NewError(codeNotFound, "Source view not found.")
		}
		return arm.Sync(ctx, id)
	})
}

// Refresh reads the upstream of one of the window's views again. Every reader of the upstream is told the new snapshot: one read serves them all.
//
// It answers when the host has taken the request. The read goes on, and what the view told of the read before may still reach the window: where the answer is above zero, the verdict
// that answers this request is the first status of the view that carries it, or a later mark (HostSourceStatus.Answers). Zero is an arm that marks no answer.
func (s *Service) Refresh(ctx context.Context, id string) (uint64, error) {
	var mark uint64
	err := s.ownerOf(ctx, func(ctx context.Context, arm Arm) error {
		if marking, ok := arm.(markingArm); ok {
			var failed error
			mark, failed = marking.RefreshMarked(ctx, id)
			return failed
		}
		return arm.Refresh(ctx, id)
	})
	return mark, err
}

// markingArm is an arm whose views say which refresh a verdict answers.
type markingArm interface {
	RefreshMarked(ctx context.Context, id string) (uint64, error)
}

// Visible tells the host that the panel of one of the window's views is shown or hidden. The host closes the view of a panel that stays hidden for [HiddenPause], in every arm, and tells nobody:
// the call that says the panel is shown again, or any other on that view, answers not found, as for every view that is gone.
func (s *Service) Visible(ctx context.Context, id string, visible bool) error {
	return s.ownerOf(ctx, func(ctx context.Context, arm Arm) error { return arm.Visible(ctx, id, visible) })
}

// changingArm is an arm whose views can go on with another binding.
type changingArm interface {
	Change(ctx context.Context, id string, binding UnionBinding) error
}

// Change gives an open view of a union binding other connections. Those that stay are not read again and keep their views, and those that gave no rows are tried again: the binding that the
// view has asks for that alone. A binding of another type, scope or representation is refused: it is another list. Nothing is connected.
func (s *Service) Change(ctx context.Context, id, binding string) error {
	return s.ownerOf(ctx, func(ctx context.Context, arm Arm) error {
		changing, ok := arm.(changingArm)
		if !ok {
			return resourcev2.NewError(codeNotFound, "Source view not found.")
		}
		decoded, err := Decode([]byte(binding))
		if err != nil {
			return err
		}
		union, ok := decoded.(UnionBinding)
		if !ok {
			return refuse(memberSource, "is not one whose connections can be changed")
		}
		return changing.Change(ctx, id, union)
	})
}

// Close closes one of the window's views. An id that is none, or another window's, is no error and no effect.
func (s *Service) Close(ctx context.Context, id string) error {
	ctx, err := s.windowContext(ctx)
	if err != nil {
		return err
	}
	s.asked(id)
	for _, arm := range s.arms {
		if err = arm.Close(ctx, id); err != nil {
			return err
		}
	}
	return nil
}

// Pull is how a page of a browser, which the host cannot address, reads the events of its own views: it names its views and the private cursor of each, and is answered with its own
// events and no other's ([Delivery.Pull] says how the cursors work). Only an authenticated window may pull.
func (s *Service) Pull(ctx context.Context, ids []string, since map[string]string) (Batch, error) {
	ctx, err := s.windowContext(ctx)
	if err != nil {
		return Batch{}, err
	}
	return s.puller.Pull(ctx, ids, since)
}

// ownerOf asks each arm in turn to do what it is asked for a view, until one does not say that the view is not its own. A view that no arm holds is not found.
func (s *Service) ownerOf(ctx context.Context, call func(context.Context, Arm) error) error {
	ctx, err := s.windowContext(ctx)
	if err != nil {
		return err
	}
	for _, arm := range s.arms {
		if err = call(ctx, arm); resourcev2.ErrorCode(err) != codeNotFound {
			return err
		}
	}
	return resourcev2.NewError(codeNotFound, "Source view not found.")
}

// refuseUnsupported is the refusal of a field that the host does not read yet. It names the field and never repeats a value.
func refuseUnsupported(field, reason string) error {
	return resourcev2.NewError(codeUnsupported, "Binding field "+fieldLabel(field)+" "+reason+".")
}
