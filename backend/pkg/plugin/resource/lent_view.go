package resource

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/google/uuid"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/resourcecatalog"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// A lent view is the view that a window opens for a plugin that contributes to a page of another plugin: the data is the owner's, read for the person through the session that the
// owner's own views read, and what the view tells is a copy as the owner lends it ([access.Policy.MayRead], [controller.Withheld]). The session, and what every other reader of it
// is told, are not changed.

// LentPolicy says what a plugin may read of another plugin's connection, and which window asks. The host's [access.Policy] is it.
type LentPolicy interface {
	AuthenticatedWindow(context.Context) (invocation.Principal, bool)
	MayRead(ctx context.Context, contributor invocation.Principal, owner access.Key, typ, operation string) access.Lending
}

// SetLending gives the controller what lends between the windows of plugins. Without it no lent view opens. Native composition only.
func (c *controller) SetLending(policy LentPolicy) { c.lending.Store(&policy) }

const (
	// maxLentViews is the most lent views that one contributing plugin holds in one window.
	maxLentViews = 16
	// lentSchemaAge is how long a lent view tells records by the schema it has read before it reads it again. A catalog that changes has it read again at once; nothing reads it
	// while the view has nothing to tell.
	lentSchemaAge = time.Minute

	lentOperationGet       = "get"
	lentOperationEnumerate = "enumerate"
	lentOperationUpdate    = "update"

	// lentResetRevoked is the reason of the reset that says that a lent view tells nothing more, and that what it told is to be forgotten.
	lentResetRevoked = "revoked"

	// The reasons of a state that a lent read alone has.
	lentReasonNotLent    = "not_lent"
	lentReasonNotRunning = "not_running"
	// lentReasonNotOffered ends a view of a type that the owner stopped offering. The window is told lentReasonNotLent, with the sentence of its own.
	lentReasonNotOffered = "not_offered"

	codeGrantDenied      = "GRANT_DENIED"
	codeOwnerUnavailable = "OWNER_UNAVAILABLE"

	// lentReadWait bounds what a lent view waits for the owner's plugin while it tells its window.
	lentReadWait = 10 * time.Second
	// lentGrowth is how much larger the encoding of a record can be once its marked values are replaced by a text.
	lentGrowth = 3

	lentNotLent      = "This is not shared with this plugin."
	lentNotOffered   = "The owner of this does not offer it to other plugins."
	lentNotRunning   = "The plugin that serves this is not running."
	lentNotRead      = "What this type holds is not read yet. Try again."
	lentSourceFailed = "The source could not read this data."
	lentSourceLimit  = "The source limited its read of this data."
)

// lentRead is what one lent view reads, and for whom. Each view has one of its own.
type lentRead struct {
	policy      LentPolicy
	contributor invocation.Principal
	owner       access.Key
	typ         string
	operation   string
	// ctx is what the host reads the schema with while the view tells its window. It is the host's own, keeps the values of the call that opened the view, and ends with the view.
	ctx    context.Context
	cancel context.CancelFunc
	// moved counts the catalogs that the host came to hold of the owner's connection while the view stands: a schema read before the last one is not used.
	moved atomic.Uint64
	// away says that no panel shows the view: it does not count against what the contributor may hold, and the host closes it soon.
	away atomic.Bool
	// schema is what the records are withheld by, as it was last read, and nil when it has to be read. The worker of the view reads it; a catalog that changes takes it.
	schema atomic.Pointer[lentSchema]
	// marked says that the schema of the type marks a value, so that a record may grow as it is lent.
	marked atomic.Bool
	// view is the view that reads, set as it is published.
	view  *sourceView
	ended atomic.Bool
}

// lentRefusal is a refusal of the lending itself, as a host envelope: a window keeps the code of one, and tells "not shared with this plugin" apart from a person's own lack of access.
func lentRefusal(code string) *apperror.AppError {
	refusal := apperror.New(apperror.TypeResourceForbidden, http.StatusForbidden, "Not shared", lentNotLent)
	if code == codeOwnerUnavailable {
		refusal = apperror.New(apperror.TypeConnectionFailed, http.StatusServiceUnavailable, "Not running", lentNotRunning)
	}
	refusal.Code, refusal.Class = code, apperror.ClassOf(code)
	return refusal
}

// lentAdmission refuses a lent read in the host's words. It is nil for a type that is lent.
func lentAdmission(lending access.Lending) error {
	switch {
	case lending.State == access.Lent:
		return nil
	case lending.State == access.LendingUnknown:
		return resourcev2.NewError(sourceReadUnavailableCode, lentNotRead)
	case lending.Reason == access.LendingNotRunning:
		return lentRefusal(codeOwnerUnavailable)
	}
	refusal := lentRefusal(codeGrantDenied)
	// What the owner does not offer is said apart from what this plugin was not allowed.
	if lending.Reason == access.LendingNotLent {
		refusal.Detail = lentNotOffered
	}
	return refusal
}

// lentError is a failure of a lent read without the words of the owner's plugin, which may hold what is not lent: the class's own words for its code.
func lentError(err error) error {
	if err == nil {
		return nil
	}
	// The limit is the host's own sentence, and the one that the contributor's author needs.
	if errors.Is(err, errLentLimit) {
		return apperror.ForResource(err, "")
	}
	var refusal *apperror.AppError
	if errors.As(err, &refusal) && (refusal.Code == codeGrantDenied || refusal.Code == codeOwnerUnavailable) {
		rebuilt := lentRefusal(refusal.Code)
		// The host has two sentences for what is not lent, and both are its own.
		if refusal.Detail == lentNotOffered {
			rebuilt.Detail = lentNotOffered
		}
		return rebuilt
	}
	return apperror.ForResource(resourcev2.NewError(apperror.ForResource(err, "").Code, ""), "")
}

// lentReadOf is the lent read that a binding of contributor asks for, admitted: the window is one the host authenticated, the owner lends the type to the contributor, and the
// person may read the connection. It opens nothing and starts no connection.
func (c *controller) lentReadOf(ctx context.Context, binding viewdata.Binding, contributor string) (*lentRead, error) {
	held := c.lending.Load()
	if held == nil {
		return nil, lentRefusal(codeGrantDenied)
	}
	policy := *held
	window, authenticated := policy.AuthenticatedWindow(ctx)
	if !authenticated || window.Kind() != invocation.KindWindow {
		return nil, resourcev2.NewError("FORBIDDEN", "Lent data is read by the person's own window.")
	}
	// Before anything is read or listed: the publication of a view asks once more, for two opens at once.
	c.sources.mu.Lock()
	full := c.sources.lentFullLocked(window.Owner(), contributor)
	c.sources.mu.Unlock()
	if full {
		return nil, errLentLimit
	}
	lent := new(lentRead)
	lent.policy, lent.contributor = policy, invocation.ForPluginUI(contributor, window).Principal()
	lent.ctx, lent.cancel = context.WithCancel(invocation.HostContext(context.WithoutCancel(ctx)))
	switch b := binding.(type) {
	case viewdata.ResourcesBinding:
		lent.owner, lent.typ, lent.operation = access.Key{Plugin: b.Plugin, Connection: b.Connection}, b.Type, lentOperationEnumerate
	case viewdata.ObjectBinding:
		if b.Subject.Reference == nil {
			return nil, resourcev2.NewError("INVALID_REQUEST", "A lent object is named by its reference.")
		}
		lent.owner, lent.typ, lent.operation = access.Key{Plugin: b.Plugin, Connection: b.Subject.Route.Connection}, b.Subject.Reference.Address.Type, lentOperationGet
	default:
		return nil, resourcev2.NewError("UNSUPPORTED", "Only a list and an object are lent.")
	}
	lending := policy.MayRead(ctx, lent.contributor, lent.owner, lent.typ, lent.operation)
	if lending.State == access.LendingUnknown {
		// What the type holds is in the owner's catalog, which is read for the person as every page reads it.
		if _, err := c.Catalog(ctx, lent.owner.Plugin, resourcev2.CatalogRequest{Route: resourcev2.AccessRoute{Connection: lent.owner.Connection}, Refresh: false}); err != nil {
			return nil, err
		}
		lending = policy.MayRead(ctx, lent.contributor, lent.owner, lent.typ, lent.operation)
	}
	return lent, lentAdmission(lending)
}

// lentSchema is one read of the schema of a lent type: nil places mean that nothing of it is marked.
type lentSchema struct {
	representation string
	moved          uint64
	places         *checkSchema
	read           time.Time
}

// prime reads the schema that the records of the view are withheld by, before anything is read: a view whose values cannot be told apart is not opened.
func (l *lentRead) prime(ctx context.Context, c *controller, representation string) error {
	_, err := l.readSchema(ctx, c, representation)
	return err
}

// readSchema is the schema that the records are withheld by, read where the view holds none that is current: the owner's plugin is not asked for each change of a row.
func (l *lentRead) readSchema(ctx context.Context, c *controller, representation string) (*checkSchema, error) {
	// Counted before the read: a catalog that moves while the schema is read leaves what is stored unused.
	moved := l.moved.Load()
	if held := l.schema.Load(); held != nil && held.representation == representation && held.moved == moved && c.sources.now().Sub(held.read) < lentSchemaAge {
		return held.places, nil
	}
	ctx, done := context.WithTimeout(ctx, lentReadWait)
	defer done()
	places, err := c.lendingSchema(ctx, l.owner.Plugin, resourcev2.AccessRoute{Connection: l.owner.Connection}, l.typ, representation)
	if err != nil {
		return nil, err
	}
	l.marked.Store(places != nil)
	l.schema.Store(&lentSchema{representation: representation, moved: moved, places: places, read: c.sources.now()})
	return places, nil
}

// withhold is the records as the owner lends them: without the values that its schema marks, without those that a page of the owner covers by the host's rule of what may be
// secret (conceal.go), and without the words of its plugin. The records given are changed. It answers, for each record, the pointers of the values that the rule covered.
func (l *lentRead) withhold(c *controller, representation string, records []resourcev2.Record) ([]resourcev2.Record, [][]string, error) {
	places, err := l.readSchema(l.ctx, c, representation)
	if err != nil {
		return nil, nil, err
	}
	if places != nil {
		places.lendEach(l.ctx, records)
	}
	covered := make([][]string, len(records))
	var unmarked resourcecatalog.WriteOnly
	for i := range records {
		records[i].Derived = nil
		if records[i].Coverage.Reason != "" {
			records[i].Coverage.Reason = lentSourceLimit
		}
		// What the schema marks is out already: what is left is judged by names, shapes and copies kept as text.
		found, tooMany := coveredOf(records[i].Body, unmarked)
		if tooMany != nil {
			// More than the host lists, in this record alone: nothing of its body is told, and the others are.
			records[i].Body = resourcev2.Value{Kind: packedSourceMapKind, Map: map[string]resourcev2.Value{}, String: "", Bool: false, Int: "", Uint: "", Double: 0, Timestamp: "", List: nil}
			records[i].Coverage.Kind, records[i].Coverage.Reason = readCoveragePartial, lentSourceLimit
			continue
		}
		for _, path := range found {
			setNull(&records[i].Body, path)
			covered[i] = append(covered[i], coveredPointer(path))
		}
	}
	return records, covered, l.ctx.Err()
}

// clean takes out of an event what names the owner's connection and what the owner's plugin wrote in its own words. What the event shares with the session and with other views is
// copied before it is changed.
func (l *lentRead) clean(event *viewdata.Event) {
	if event.Route != nil {
		event.Route = &resourcev2.AccessRoute{Connection: ""}
	}
	if event.Status == nil || event.Status.Error == nil && (event.Status.Coverage == nil || len(event.Status.Coverage.Limitations) == 0) {
		return
	}
	status := *event.Status
	if status.Error != nil {
		code := apperror.ForResource(status.Error, "").Code
		status.Error = &resourcev2.ResourceOperationError{Code: code, Message: lentSourceFailed, Err: nil, Title: "", Suggestions: nil, Fields: nil}
	}
	if status.Coverage != nil && len(status.Coverage.Limitations) != 0 {
		coverage := *status.Coverage
		coverage.Limitations = []string{lentSourceLimit}
		status.Coverage = &coverage
	}
	event.Status = &status
}

// still says why the view may no longer be told anything, and "" while it may. A catalog that is being read again refuses nothing: its commit asks again.
func (l *lentRead) still() string {
	lending := l.policy.MayRead(l.ctx, l.contributor, l.owner, l.typ, l.operation)
	switch {
	case lending.State != access.LendingRefused:
		return ""
	case lending.Reason == access.LendingNotRunning:
		return lentReasonNotRunning
	case lending.Reason == access.LendingNotLent:
		return lentReasonNotOffered
	}
	return lentReasonNotLent
}

// AdmitDelivery is the view's own admission of what it is about to tell ([viewdata.Admitter]): the session's, for the person, and the lending, for the contributor.
func (l *lentRead) AdmitDelivery(owner string) bool {
	if l.ended.Load() || !l.view.session.AdmitDelivery(owner) {
		return false
	}
	reason := l.still()
	if reason == "" {
		return true
	}
	// The delivery asks under no lock of its queue, and the end of the view waits for its own events: it does not wait for the end.
	go l.view.ctrl.revokeLent(l, reason)
	return false
}

// revokeLent ends a lent view: it is told that what it was told is to be forgotten, and nothing more, and it lets go of the session.
func (c *controller) revokeLent(l *lentRead, reason string) {
	if !l.ended.CompareAndSwap(false, true) {
		return
	}
	v := l.view
	phase, code, message := viewdata.PhaseDenied, codeGrantDenied, lentNotLent
	switch reason {
	case lentReasonNotRunning:
		phase, code, message = viewdata.PhaseUnavailable, codeOwnerUnavailable, lentNotRunning
	case lentReasonNotOffered:
		reason, message = lentReasonNotLent, lentNotOffered
	}
	v.mu.Lock()
	if v.generation == "" {
		v.generation = uuid.NewString()
	}
	event := v.nextLocked(viewdata.KindReset)
	revision := v.deliveryRevision
	v.mu.Unlock()
	event.Reset = &viewdata.HostSourceViewReset{Reason: lentResetRevoked, Message: message, Provider: "", Authority: "", Mode: ""}
	stateError := viewdata.NewStateError(code, message)
	stateError.Reason = reason
	event.State = &viewdata.DataState{
		Phase: phase, Freshness: viewdata.FreshnessStale, Coverage: viewdata.CoverageUnknown, Truncated: viewdata.TruncationNone, AsOf: time.Time{}, HeldCoverage: "",
		Source: viewdata.StateSource{Owner: viewdata.OwnerSessions, Key: v.viewKey.String()}, Error: stateError,
	}
	// The view first: what waits to be told is dropped, and it closes with no word of its own. What is told after it says why. Its reader stays subscribed, so that a page of a
	// browser pulls it too.
	v.mu.Lock()
	v.quiet = true
	v.mu.Unlock()
	c.sources.releaseInterest(c.sources.unlinkView(v.session, v, false))
	c.sources.delivery.Add(viewdata.Item{
		View: v, Revision: revision, Event: event, Bytes: viewdata.ControlBytes + viewdata.StateBytes, Retained: true, Immediate: true, AwaitImmediate: false, Done: nil,
	})
}

// lentViews are the lent views that wanted picks.
func (sc *sourceCoordinator) lentViews(wanted func(*lentRead) bool) []*lentRead {
	sc.mu.Lock()
	defer sc.mu.Unlock()
	var lent []*lentRead
	for _, v := range sc.views {
		if v.lent != nil && wanted(v.lent) {
			lent = append(lent, v.lent)
		}
	}
	return lent
}

// errLentLimit refuses a lent view over `maxLentViews`.
var errLentLimit = apperror.Busy(apperror.New(apperror.TypeResourceLimit, http.StatusTooManyRequests, "Resource limit", fmt.Sprintf("This plugin has %d reads open here, the most it may.", maxLentViews)))

// lentFullLocked says that the contributor holds as many lent views in the window as it may. The coordinator's lock is held.
func (sc *sourceCoordinator) lentFullLocked(owner, contributor string) bool {
	held := 0
	for _, v := range sc.views {
		if v.owner == owner && v.lent != nil && !v.lent.away.Load() && v.lent.contributor.Plugin() == contributor {
			held++
		}
	}
	return held >= maxLentViews
}

// RevokeLent ends every lent view that a plugin is a party to, when the plugin stops or is replaced: what it lent is no longer lent by what runs, and what it borrowed is not
// borrowed by it.
func (c *controller) RevokeLent(pluginID string) {
	// The checks of the plugins that borrow look again too.
	c.checkHost.Load().LendingChanged()
	for _, l := range c.sources.lentViews(func(l *lentRead) bool { return l.owner.Plugin == pluginID || l.contributor.Plugin() == pluginID }) {
		reason := lentReasonNotLent
		if l.owner.Plugin == pluginID {
			reason = lentReasonNotRunning
		}
		c.revokeLent(l, reason)
	}
}

// recheckLent ends the lent views of a connection that the owner no longer lends, after a catalog of the connection is committed: a type may have become one that is never lent. The
// others read their schema again before they tell another record.
func (c *controller) recheckLent(pluginID, connection string) {
	for _, l := range c.sources.lentViews(func(l *lentRead) bool { return l.owner.Plugin == pluginID && l.owner.Connection == connection }) {
		l.moved.Add(1)
		if reason := l.still(); reason != "" {
			// The end of a view can wait for its window, and the read of the catalog that found this does not.
			go c.revokeLent(l, reason)
		}
	}
}
