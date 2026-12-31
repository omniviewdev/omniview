package actions

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"

	"github.com/google/uuid"
	"github.com/wailsapp/wails/v3/pkg/application"
	"go.opentelemetry.io/otel/attribute"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	"github.com/omniviewdev/omniview/backend/pkg/transportjson"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	sdkactivity "github.com/omniviewdev/plugin-sdk/pkg/activity"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const (
	laneUnary          = "unary"
	laneStream         = "stream"
	laneTracked        = "tracked"
	laneBulk           = "bulk"
	laneRetry          = "retry"
	laneDelete         = "delete"
	laneDeleteWithdraw = "delete-withdraw"
	laneApply          = "apply"
	laneCommand        = "command"
	laneHost           = "host"
	// lanePlan is the run of an action that accepts chosen objects ([Hub.RunPlanned]).
	lanePlan = "plan"
	// lanePlanStop stops a press of the plan lane, named by its token, while that call goes on to be answered.
	lanePlanStop = "plan-stop"
	// lanePlanForm reads what stands in the chosen objects for the form of such an action ([Hub.PlannedForm]).
	lanePlanForm = "plan-form"
	// planActionField is the plan lane's name of the action.
	planActionField = "action"
	// laneRunWithdraw withdraws a page's apply that the person has not yet approved.
	laneRunWithdraw = "run-withdraw"
	// lanePreview names the dry-run method in transport errors. It is not a Run lane.
	lanePreview = "preview"
)

// Leave room for JSON escaping without using the general resource message limit.
const maxEncodedCommandBytes = 128 << 10

// Delete control lanes carry a token.
const maxEncodedDeleteControlBytes = 512

type wailsController interface {
	GetActions(context.Context, string, resourcev2.AccessRoute, string) ([]sdkaction.Descriptor, error)
	GetBorrowedActions(context.Context, string, string, resourcev2.AccessRoute) ([]sdkaction.Descriptor, error)
	Action(context.Context, string, resourcev2.ActionRequest) (resourcev2.Value, error)
	RunPageAction(context.Context, string, resourcev2.ActionRequest) (resourcev2.Value, string, error)
	Preview(context.Context, string, resourcev2.ActionRequest) (sdkaction.Preview, ActionObservation, error)
	PreviewApply(context.Context, string, resourcev2.ActionRequest) (ApplyPreview, error)
	Access(context.Context, Target, []string) ([]resourcev2.ActionAccess, ActionObservation, error)
	StreamAction(context.Context, string, resourcev2.ActionRequest) (string, error)
	StartResourceAction(context.Context, sdkactivity.StartResourceActionRequest) (sdkactivity.Record, error)
	RunBulk(context.Context, string, BulkRequest) (sdkactivity.Record, error)
	RetryAction(context.Context, string, RetryRequest) (sdkactivity.Record, error)
	RunDeleteBatch(context.Context, string, DeleteBatchRequest) (DeleteBatchResult, error)
	RunApply(context.Context, string, ApplyRequest) (sdkactivity.Record, error)
	RunCreate(context.Context, string, CreateRequest) (CreateAnswer, error)
	// WithdrawCreate, PageRuns, DoRun and DismissRun are those of the [Hub].
	WithdrawCreate(ctx context.Context, plugin, press, call string) (bool, error)
	PageRuns(context.Context, string, PageRunsQuery) ([]PageRun, error)
	DoRun(ctx context.Context, plugin, run, do string) (PageRun, error)
	DismissRun(ctx context.Context, plugin, id string) error
	// RunPlanned runs an action that accepts chosen objects: see [Hub.RunPlanned].
	RunPlanned(context.Context, string, resourcev2.ActionRequest) (PlannedOutcome, error)
	PlannedForm(context.Context, string, resourcev2.ActionRequest) (resourcev2.Value, error)
	WithdrawDelete(context.Context, string, string) (bool, error)
	WithdrawPageApply(context.Context, string, ApplyRequest, string) (bool, error)
	ConfirmExtensionCommand(context.Context, invocation.AuthenticatedWindows, CommandResolver, string, CommandRequest) (bool, error)
	AttachStreamAction(context.Context, string) (ActionSnapshot, error)
	CancelStreamAction(context.Context, string) error
	ForgetReads(invocation.Principal)
}

// CatalogRoute selects an action catalog. An empty connection selects the
// plugin's own catalog, never a default connection.
type CatalogRoute struct {
	Connection string `json:"connection"`
	// Owner, when set, is the plugin whose connection this is: the catalog is then of the actions that run on it for a window,
	// by a grant.
	Owner string `json:"owner,omitempty"`
}

// UnmarshalJSON allows an explicit empty connection without relaxing the
// resource AccessRoute used by other Wails methods.
func (r *CatalogRoute) UnmarshalJSON(data []byte) error {
	if err := resourcev2.ValidateJSON(data); err != nil {
		return err
	}
	var connection, owner string
	fields := runObject{{name: "connection", destination: &connection, optional: false}, {name: "owner", destination: &owner, optional: true}}
	if err := fields.UnmarshalJSON(data); err != nil {
		return err
	}
	r.Connection, r.Owner = connection, owner
	return nil
}

// RunResult carries the result of one action lane.
type RunResult struct {
	Value  *resourcev2.Value   `json:"value,omitempty"`
	Handle string              `json:"handle,omitempty"`
	Record *sdkactivity.Record `json:"record,omitempty"`
	Delete *DeleteBatchResult  `json:"delete,omitempty"`
	// ActivityID is the record of a page's run that was answered while it goes on, and empty for every other run.
	ActivityID string `json:"activityId,omitempty"`
	// Question is what the window asks the person before this run: nothing has run and nothing is recorded ([Service.RunApproved]).
	Question *Question `json:"question,omitempty"`
	// Message is what the host says of a run on chosen objects beside its record, or where it made none.
	Message string `json:"message,omitempty"`
	// Sent says what became of each object that a run on chosen objects sent a write for: what a person who stopped it is shown.
	Sent []string `json:"sent,omitempty"`
	// Create is what came of a page's create, and Runs are the runs that a page asked for.
	Create *CreateAnswer `json:"create,omitempty"`
	Runs   []PageRun     `json:"runs,omitempty"`
}

// Question is what the window asks the person in its own dialog before a change that needs their yes.
type Question struct {
	// ID is what [Service.RunApproved] is sent back with: the yes is good for what was asked, once.
	ID    string `json:"id"`
	Title string `json:"title"`
	// Message is at most one line.
	Message string `json:"message,omitempty"`
	// Label is the verb of the button.
	Label string `json:"label"`
	// Destructive says that data is lost: the dialog starts on Cancel.
	Destructive bool `json:"destructive,omitempty"`
	// TypedName is what the person types before the verb works; empty where nothing is typed.
	TypedName string `json:"typedName,omitempty"`
	// Apart says that the question is asked in a window of the host's and there is nothing here to draw: the caller takes away what it drew itself and sends the yes with [Question.ID] at once.
	Apart bool `json:"apart,omitempty"`
	// Dependents is one quiet line of what else it takes with it, where the host knows.
	Dependents string `json:"dependents,omitempty"`
	// Given is what the action is given that the title does not say: quiet rows, for values the person did not enter.
	Given []access.Given `json:"given,omitempty"`
	// Warning is one line on what is not known of what a yes would do: that an object's record was not read. A yes given before it was shown does not stand.
	Warning string `json:"warning,omitempty"`
}

// Service binds the resource action pipeline to authenticated Wails callers.
type Service struct {
	controller      wailsController
	windows         invocation.AuthenticatedWindows
	commandResolver CommandResolver
	hostCatalog     *HostCatalog
	pageRuns        pageRunQuota
	asked           askedQuestions
	planStops       planStops
}

func NewService(controller wailsController, windows invocation.AuthenticatedWindows, commandResolver CommandResolver, hostCatalog *HostCatalog) *Service {
	return &Service{controller: controller, windows: windows, commandResolver: commandResolver, hostCatalog: hostCatalog}
}

func (s *Service) admit(ctx context.Context) (context.Context, *invocation.Scope, error) {
	if err := ctx.Err(); err != nil {
		return ctx, nil, apperror.ForResource(err, uuid.NewString())
	}
	_, scope, err := s.windows.AdmitCaller(ctx)
	if err == nil {
		return scope.Context(ctx), scope, nil
	}
	switch {
	case errors.Is(err, invocation.ErrBrowserWindowPending):
		err = apperror.WrapWithDetail(err, apperror.TypeConnectionFailed, http.StatusServiceUnavailable, "Window unavailable", "The browser window is reconnecting.")
	case errors.Is(err, invocation.ErrWindowUnavailable):
		err = apperror.WrapWithDetail(err, apperror.TypeResourceForbidden, http.StatusForbidden, "Access denied", "Resource actions require an authenticated window.")
	}
	return ctx, nil, apperror.ForResource(err, uuid.NewString())
}

func (s *Service) discover(ctx context.Context, pluginID string, route CatalogRoute, typ string) ([]sdkaction.Descriptor, error) {
	ctx, scope, err := s.admit(ctx)
	if err != nil {
		return nil, err
	}
	at := resourcev2.AccessRoute{Connection: route.Connection}
	if route.Owner == "" {
		return s.controller.GetActions(ctx, pluginID, at, typ)
	}
	// A page of a browser sees no question of the host's, so it is offered nothing that asks one. A borrowed connection has
	// no types of the plugin's.
	if !s.windows.HostWindow(scope.Principal()) || typ != "" {
		return []sdkaction.Descriptor{}, nil
	}
	return s.controller.GetBorrowedActions(ctx, pluginID, route.Owner, at)
}

// borrowedRun marks the run of an action whose pinned descriptor names a connection's owner; the registry holds the pin to
// what the plugin declares. Only a window that the host made runs one: the question about it is the host's own window's.
func (s *Service) borrowedRun(ctx context.Context, caller invocation.Principal, request *resourcev2.ActionRequest) (context.Context, error) {
	if !borrows(request.ExpectedDescriptor) {
		return ctx, nil
	}
	if !s.windows.HostWindow(caller) {
		err := apperror.ForResource(resourcev2.NewError(actionForbiddenCode, borrowedWindowOnly), uuid.NewString())
		return ctx, classifyRunError(finishRunDecode(ctx, "resource.Action", "", err), true)
	}
	return WithBorrowedRoute(ctx), nil
}

const borrowedWindowOnly = "Only the application's own window can run an action on another plugin's connection."

// List carries admitted descriptors as JSON text to preserve exact schema bounds.
func (s *Service) List(ctx context.Context, pluginID string, route CatalogRoute, typ string) (string, error) {
	catalog, err := s.discover(ctx, pluginID, route, typ)
	if err != nil {
		return "", err
	}
	return encodeActionDescriptors(catalog)
}

// ListPinned carries admitted descriptors and the native digest of each as JSON
// text, so retry selectors can compare pins without rounding schema numbers.
func (s *Service) ListPinned(ctx context.Context, pluginID string, route CatalogRoute, typ string) (string, error) {
	catalog, err := s.discover(ctx, pluginID, route, typ)
	if err != nil {
		return "", err
	}
	return encodePinnedActionCatalog(catalog)
}

func encodePinnedActionCatalog(catalog []sdkaction.Descriptor) (string, error) {
	if len(catalog) == 0 {
		return "[]", nil
	}

	// Build the same compact descriptor array as List, saving element
	// boundaries so projection can reuse its bytes after SDK validation.
	var raw bytes.Buffer
	encoder := json.NewEncoder(&raw)
	ends := make([]int, len(catalog))
	raw.WriteByte('[')
	for i := range catalog {
		if i != 0 {
			raw.WriteByte(',')
		}
		if err := encoder.Encode(&catalog[i]); err != nil {
			return "", apperror.ForResource(err, "")
		}
		raw.Truncate(raw.Len() - 1) // Encode appends a newline.
		ends[i] = raw.Len()
	}
	raw.WriteByte(']')
	if err := resourcev2.ValidateJSON(raw.Bytes()); err != nil {
		return "", apperror.ForResource(err, "")
	}

	// Host-generated metadata adds only this fixed overhead per descriptor;
	// descriptor count is already bounded by the SDK node limit.
	const prefix, digestKey, suffix = `{"descriptor":`, `,"digest":"`, `"}`
	const digestHexBytes = 64
	var projected strings.Builder
	projected.Grow(raw.Len() + len(ends)*(len(prefix)+len(digestKey)+digestHexBytes+len(suffix)))
	projected.WriteByte('[')
	start := 1
	for i, end := range ends {
		digest, err := sdkaction.DescriptorDigest(catalog[i])
		if err != nil {
			return "", apperror.ForResource(err, uuid.NewString())
		}
		if i != 0 {
			projected.WriteByte(',')
		}
		projected.WriteString(prefix)
		projected.Write(raw.Bytes()[start:end])
		projected.WriteString(digestKey)
		projected.WriteString(digest)
		projected.WriteString(suffix)
		start = end + 1
	}
	projected.WriteByte(']')
	return projected.String(), nil
}

// Get carries one admitted descriptor as JSON text, using the same catalog as List.
func (s *Service) Get(ctx context.Context, pluginID string, route CatalogRoute, typ, actionID string) (string, error) {
	catalog, err := s.discover(ctx, pluginID, route, typ)
	if err != nil {
		return "", err
	}
	for i := range catalog {
		if catalog[i].ID == actionID {
			return encodeActionDescriptors(&catalog[i])
		}
	}
	return "", apperror.ForResource(resourcev2.NewError("NOT_FOUND", "The action is not advertised for this resource type."), uuid.NewString())
}

func encodeActionDescriptors(value any) (string, error) {
	encoded, err := json.Marshal(value)
	if err == nil {
		err = resourcev2.ValidateJSON(encoded)
	}
	if err != nil {
		return "", apperror.ForResource(err, "")
	}
	return string(encoded), nil
}

// ListHost carries the host entries a window may see as JSON text: the pinned catalog of the entries the hub runs itself, and of a family's tool only when
// its descriptor sets Presentation.Palette (none does today), in an object with the revision they were read at. It reads no plugin.
func (s *Service) ListHost(ctx context.Context) (string, error) {
	_, scope, err := s.admit(ctx)
	if err != nil {
		return "", err
	}
	entries, revision, err := s.hostCatalog.Visible(scope.Principal().Kind())
	if err != nil {
		return "", apperror.ForResource(err, uuid.NewString())
	}
	return encodeHostCatalog(entries, revision)
}

// Run decodes the existing request envelope for the selected lane.
func (s *Service) Run(ctx context.Context, pluginID, lane, encoded string) (RunResult, error) {
	return s.serve(ctx, pluginID, lane, encoded, false, nil)
}

// RunAsking is [Service.Run] from a window that draws a [Question]: where the person's yes is needed it may be answered with one, and then nothing has run. A caller of Run is never answered with a question: it
// is asked in a window of the host's, so a window that draws none is never left with a change that silently did not happen.
func (s *Service) RunAsking(ctx context.Context, pluginID, lane, encoded string) (RunResult, error) {
	return s.serve(ctx, pluginID, lane, encoded, true, nil)
}

// serve is the one way out of every lane.
func (s *Service) serve(ctx context.Context, pluginID, lane, encoded string, asking bool, approval *string) (RunResult, error) {
	result, err := s.serveLane(ctx, pluginID, lane, encoded, asking, approval)
	if lane == laneCreate {
		err = createError(err)
	}
	return result, err
}

// serveLane runs a call of a lane. asking says that the caller draws a question; approval is nil for a call with no yes, else the id of the question the person answered, empty for a form's button.
func (s *Service) serveLane(ctx context.Context, pluginID, lane, encoded string, asking bool, approval *string) (RunResult, error) {
	ctx, scope, err := s.admit(ctx)
	if err != nil {
		// A call that is not admitted never reached the hub. A page reads that as a refusal before dispatch.
		return RunResult{}, classifyRunError(err, lane == laneDelete || lane == laneApply || lane == laneRun || lane == laneFront || lane == laneRead || lane == laneHost ||
			lane == laneTracked || lane == laneBulk || lane == laneRetry || lane == lanePlan || lane == lanePlanForm)
	}
	ctx, done := FollowCaller(ctx)
	defer done()
	// The dialog and its yes are a window of the host's: a page served to a browser is asked in the host's own window, as before.
	if !asking || !s.windows.HostWindow(scope.Principal()) {
		return s.dispatch(ctx, scope, pluginID, lane, encoded)
	}
	var before *askedQuestion
	if approval != nil {
		if *approval != "" {
			ctx = context.WithValue(ctx, resentKey{}, true)
		}
		if *approval == "" {
			ctx = withApproval(ctx)
		} else if asked, ok := s.asked.take(scope.Principal(), *approval, pluginID, lane, encoded); ok && asked.apart {
			// What the window was told is asked apart is no yes.
			ctx = context.WithValue(ctx, apartKey{}, true)
		} else if ok {
			before = &asked
			ctx = context.WithValue(withApproval(ctx), approvedDigestKey{}, asked.digest)
			ctx = context.WithValue(ctx, shownEvidenceKey{}, asked.shown)
			ctx = context.WithValue(ctx, askedStampKey{}, asked.stamp)
		}
		// A spent, expired, unknown or changed question is no yes: the run is judged again and asked again.
	}
	slot := &questionSlot{question: nil, digest: "", shown: nil, stamp: "", apart: false}
	result, err := s.dispatch(context.WithValue(ctx, questionSlotKey{}, slot), scope, pluginID, lane, encoded)
	if slot.question != nil {
		if before != nil && (before.digest != slot.digest || before.stamp != slot.stamp) {
			slot.question.Warning = strings.TrimSuffix(whyAskedAgain(before.digest == slot.digest, before.stamp, slot.stamp)+". "+slot.question.Warning, ". ")
		}
		slot.question.ID = s.asked.add(scope.Principal(), pluginID, lane, encoded, slot)
		return RunResult{Value: nil, Handle: "", Record: nil, Delete: nil, ActivityID: "", Question: slot.question, Message: "", Sent: nil}, nil
	}
	return result, err
}

func (s *Service) dispatch(ctx context.Context, scope *invocation.Scope, pluginID, lane, encoded string) (RunResult, error) {
	switch lane {
	case lanePlan:
		return s.runPlanned(ctx, scope.Principal(), pluginID, encoded)
	case lanePlanStop:
		return s.stopPlanned(ctx, scope.Principal(), pluginID, encoded)
	case lanePlanForm:
		return s.plannedForm(ctx, scope.Principal(), pluginID, encoded)
	case laneUnary, laneStream:
		return s.runAction(ctx, scope.Principal(), pluginID, lane, encoded)
	case laneFront, laneRun, laneRead:
		return s.runPageLane(ctx, scope.Principal(), pluginID, lane, encoded)
	case laneRunWithdraw:
		return s.runPageWithdraw(ctx, scope.Principal(), pluginID, encoded)
	case laneTracked:
		return s.runTracked(ctx, scope.Principal(), pluginID, encoded)
	case laneBulk:
		return s.runBulk(ctx, scope.Principal(), pluginID, encoded)
	case laneRetry:
		return s.runRetry(ctx, scope.Principal(), pluginID, encoded)
	case laneDelete:
		return s.runDelete(ctx, pluginID, encoded)
	case laneDeleteWithdraw:
		return s.runDeleteWithdraw(ctx, pluginID, encoded)
	case laneApply:
		return s.runApply(ctx, scope.Principal(), pluginID, encoded)
	case laneCreate:
		return s.runCreate(ctx, scope.Principal(), pluginID, encoded)
	case laneCreateWithdraw:
		return s.runCreateWithdraw(ctx, scope.Principal(), pluginID, encoded)
	case laneRuns:
		return s.listRuns(ctx, scope.Principal(), pluginID, encoded)
	case laneRunDo:
		return s.doRun(ctx, scope.Principal(), pluginID, encoded)
	case laneCommand:
		return s.runCommand(ctx, pluginID, encoded)
	case laneHost:
		return s.runHost(ctx, pluginID, encoded)
	default:
		return RunResult{}, invalidRun("Unknown resource action lane.")
	}
}

// RunApproved is [Service.Run] with the person's yes: the button of a form, the verb of the window's dialog (question is that [Question.ID]; empty for a form), or, for a page's call, that the page is on screen in
// the focused window. Only an authenticated window may call it, as Run.
func (s *Service) RunApproved(ctx context.Context, pluginID, lane, encoded, question string) (RunResult, error) {
	return s.serve(ctx, pluginID, lane, encoded, true, &question)
}

// withPluginFields adds the provider's field map to the refusal of a plugin's own action ([apperror.WithFields]). It is asked for
// by Preview, a finite run of a window, a page's run and a run on chosen objects, and nowhere else: they answer the person who
// gave the input. An action of the host (the apply) answers with the host's sentence only.
func withPluginFields(action string, err error) error {
	if inHostNamespace(action) {
		return err
	}
	return apperror.WithFields(err)
}

// Preview asks what an action would change and carries the answer as JSON text:
// `{"changes":[…],"warnings":[…],"blockers":[…]}`. It never runs the action. It
// opens no approval, activity record, journal entry or stream. The request is
// decoded as a unary run request is, so an origin, a context or an operation ID
// is refused. Only an authenticated window may ask. Plugin page code shares
// that window's JavaScript realm and can call this binding as the window.
func (s *Service) Preview(ctx context.Context, pluginID, encoded string) (string, error) {
	ctx, scope, err := s.admit(ctx)
	if err != nil {
		return "", err
	}
	var request resourcev2.ActionRequest
	if err = decodeRun(ctx, "resource.ActionPreview", pluginID, lanePreview, encoded, &request); err != nil {
		return "", err
	}
	if request.OperationID != "" {
		return "", finishRunDecode(ctx, "resource.ActionPreview", pluginID, invalidRun("Action operation IDs are reserved for the host."))
	}
	if request.Action == ApplyActionID {
		if err = s.requireHostWindow(ctx, scope.Principal()); err != nil {
			return "", err
		}
		apply, previewErr := s.controller.PreviewApply(ctx, pluginID, request)
		if previewErr != nil {
			return "", classifyRunError(previewErr, false)
		}
		return encodeActionDescriptors(apply)
	}
	preview, _, err := s.controller.Preview(ctx, pluginID, request)
	if err != nil {
		return "", withPluginFields(request.Action, classifyRunError(err, false))
	}
	// The window holds no run to a revision, and refuses a member it does not know.
	preview.Revision = ""
	return encodeActionDescriptors(preview)
}

// Access asks the plugin, once, whether the person's own credential allows the actions of one
// target that declare a provider arm, and carries the answers as a JSON array:
// `[{"action":"…","state":"allowed|denied|unknown","reason":"…"}]`, with a reason on a denial
// only. encoded holds the target and the action ids in the SDK's access wire form
// (`{"reference":{…},"typeTarget":{…},"actions":["…"]}`: a reference for an instance action, a
// type target for a type action, neither for a connection action); connection names the route.
// The answer can only disable or explain an item. It never enables one: a run is admitted,
// asked and recorded as it always is, and asks the provider again. The reason is the plugin's
// own text, cleaned and bounded: show it as quoted data under the plugin's name, never as host
// prose. Only an authenticated window may ask. Plugin page code shares that window's JavaScript
// realm and can call this binding as the window, as it can call Preview.
func (s *Service) Access(ctx context.Context, pluginID, connection, encoded string) (string, error) {
	ctx, _, err := s.admit(ctx)
	if err != nil {
		return "", err
	}
	request, err := decodeAccess(connection, encoded)
	if err != nil {
		return "", finishRunDecode(ctx, ProviderAccessOperation, pluginID, err)
	}
	answers, _, err := s.controller.Access(ctx, targetOfAccessRequest(pluginID, request), request.Actions)
	if err != nil {
		return "", classifyRunError(err, false)
	}
	return encodeActionDescriptors(answers)
}

// decodeAccess reads the request body strictly and within the SDK's bound, before any plugin is asked.
func decodeAccess(connection, encoded string) (resourcev2.ActionAccessRequest, error) {
	if len(encoded) > resourcev2.MaxActionAccessBytes {
		return resourcev2.ActionAccessRequest{}, apperror.ForResource(resourcev2.NewError("RESOURCE_LIMIT", "Encoded request JSON exceeds byte limit."), uuid.NewString())
	}
	request, err := resourcev2.DecodeActionAccessRequest(resourcev2.AccessRoute{Connection: connection}, []byte(encoded))
	if err != nil {
		return resourcev2.ActionAccessRequest{}, apperror.ForResource(err, uuid.NewString())
	}
	return request, nil
}

func (s *Service) runAction(ctx context.Context, caller invocation.Principal, pluginID, lane, encoded string) (RunResult, error) {
	operation := "resource.Action"
	if lane == laneStream {
		operation = "resource.StreamAction.Open"
	}
	var request resourcev2.ActionRequest
	if err := decodeRun(ctx, operation, pluginID, lane, encoded, &request); err != nil {
		return RunResult{}, err
	}
	ctx, err := s.borrowedRun(ctx, caller, &request)
	if err != nil {
		return RunResult{}, err
	}
	if lane == laneStream {
		handle, err := s.controller.StreamAction(ctx, pluginID, request)
		return RunResult{Value: nil, Handle: handle, Record: nil, Delete: nil, ActivityID: "", Question: nil, Message: "", Sent: nil}, err
	}
	value, err := s.controller.Action(ctx, pluginID, request)
	if err != nil {
		return RunResult{}, withPluginFields(request.Action, err)
	}
	return RunResult{Value: &value, Handle: "", Record: nil, Delete: nil, ActivityID: "", Question: nil, Message: "", Sent: nil}, nil
}

const (
	actionCatalogResetEvent = "action/catalog-reset"
	actionCatalogTokenField = "catalogToken"
	actionRequestField      = "request"
)

type actionCatalogToken string

func (token *actionCatalogToken) UnmarshalJSON(data []byte) error {
	var value string
	if err := json.Unmarshal(data, &value); err != nil {
		return err
	}
	if len(value) != 36 || uuid.Validate(value) != nil {
		return resourcev2.NewError("INVALID_REQUEST", "Invalid action catalog token.")
	}
	*token = actionCatalogToken(value)
	return nil
}

func (s *Service) withCatalogReset(ctx context.Context, caller invocation.Principal, token actionCatalogToken) context.Context {
	if token == "" {
		return ctx
	}
	window, _ := ctx.Value(application.WindowKey).(application.Window) // Already authenticated by admit.
	notify := sync.OnceFunc(func() {
		if !s.windows.CallerCurrent(ctx, caller) {
			return
		}
		// Server-mode Wails broadcasts events. The opaque token only matches
		// the issuing page's retained observation and carries no action data.
		if invocation.IsBrowserPage(window) {
			window.EmitEvent(actionCatalogResetEvent, string(token))
		} else {
			window.DispatchWailsEvent(&application.CustomEvent{Name: actionCatalogResetEvent, Data: string(token), Sender: ""})
		}
	})
	return context.WithValue(ctx, actionCatalogResetKey{}, notify)
}

func (s *Service) runTracked(ctx context.Context, caller invocation.Principal, pluginID, encoded string) (RunResult, error) {
	var input sdkactivity.StartResourceActionRequest
	var token actionCatalogToken
	// ParentID has no wire field. Only native batch admission can set it.
	if err := decodeRunObject(ctx, "resource.Action.Prepare", pluginID, laneTracked, encoded, runObject{
		{name: "pluginID", destination: &input.PluginID, optional: false},
		{name: actionRequestField, destination: &input.Request, optional: false},
		{name: "presentation", destination: &input.Presentation, optional: false},
		{name: "targetId", destination: &input.TargetID, optional: true},
		{name: "representation", destination: &input.Representation, optional: true},
		{name: "doneMessage", destination: &input.DoneMessage, optional: true},
		{name: actionCatalogTokenField, destination: &token, optional: true},
	}); err != nil {
		return RunResult{}, classifyRunError(err, true)
	}
	if input.PluginID != pluginID {
		return RunResult{}, classifyRunError(invalidRun("The tracked action plugin does not match the route."), true)
	}
	ctx, err := s.borrowedRun(ctx, caller, &input.Request)
	if err != nil {
		return RunResult{}, classifyRunError(err, true)
	}
	return admittedRun(s.controller.StartResourceAction(s.withCatalogReset(ctx, caller, token), input))
}

func (s *Service) runBulk(ctx context.Context, caller invocation.Principal, pluginID, encoded string) (RunResult, error) {
	var input BulkRequest
	var token actionCatalogToken
	if err := decodeRunObject(ctx, "resource.Action.Bulk", pluginID, laneBulk, encoded, runObject{
		{name: "requests", destination: &input.Requests, optional: false},
		{name: actionCatalogTokenField, destination: &token, optional: true},
	}); err != nil {
		return RunResult{}, classifyRunError(err, true)
	}
	return admittedRun(s.controller.RunBulk(s.withCatalogReset(ctx, caller, token), pluginID, input))
}

func (s *Service) runRetry(ctx context.Context, caller invocation.Principal, pluginID, encoded string) (RunResult, error) {
	var input RetryRequest
	var token actionCatalogToken
	if err := decodeRunObject(ctx, "resource.Action.Retry", pluginID, laneRetry, encoded, runObject{
		{name: actionRequestField, destination: &input.Request, optional: false},
		{name: "retryOf", destination: &input.RetryOf, optional: false},
		{name: actionCatalogTokenField, destination: &token, optional: true},
	}); err != nil {
		return RunResult{}, classifyRunError(err, true)
	}
	return admittedRun(s.controller.RetryAction(s.withCatalogReset(ctx, caller, token), pluginID, input))
}

func (s *Service) runDelete(ctx context.Context, pluginID, encoded string) (RunResult, error) {
	var input DeleteBatchRequest
	if err := decodeRunObject(ctx, "resource.DeleteBatch", pluginID, laneDelete, encoded, runObject{
		{name: "route", destination: &input.Route, optional: false},
		{name: "targets", destination: &input.Targets, optional: false},
		{name: "token", destination: &input.Token, optional: false},
	}); err != nil {
		return RunResult{}, classifyRunError(err, true)
	}
	result, err := s.controller.RunDeleteBatch(ctx, pluginID, input)
	err = classifyRunError(err, false)
	if result.Record.ID == "" {
		return RunResult{}, err
	}
	return RunResult{Value: nil, Handle: "", Record: nil, Delete: &result, ActivityID: "", Question: nil, Message: "", Sent: nil}, err
}

// runApply decodes `{route, reference, input}` strictly: no origin, context or operation id. The decode is bounded before allocation, and the object
// in input is bounded by the value decoder.
func (s *Service) runApply(ctx context.Context, caller invocation.Principal, pluginID, encoded string) (RunResult, error) {
	if err := s.requireHostWindow(ctx, caller); err != nil {
		return RunResult{}, err
	}
	var input ApplyRequest
	if err := decodeRunObject(ctx, applyOperation, pluginID, laneApply, encoded, runObject{
		{name: "route", destination: &input.Route, optional: false},
		{name: "reference", destination: &input.Reference, optional: false},
		{name: "input", destination: &input.Input, optional: false},
	}); err != nil {
		return RunResult{}, classifyRunError(err, true)
	}
	return recordRun(s.controller.RunApply(ctx, pluginID, input))
}

// requireHostWindow refuses a caller that is not a window the host made itself: an authenticated browser document reads no object for an apply and
// starts no run of one, since only the host's own consent window can show what it changes.
func (s *Service) requireHostWindow(ctx context.Context, caller invocation.Principal) error {
	if s.windows.HostWindow(caller) {
		return nil
	}
	err := apperror.ForResource(resourcev2.NewError(actionForbiddenCode, applyWindowOnly), uuid.NewString())
	return classifyRunError(finishRunDecode(ctx, applyOperation, "", err), true)
}

// plannedForm takes the owner's connection, the action as it was offered and what was chosen, and answers what stands
// in the fields of its form. It runs nothing.
func (s *Service) plannedForm(ctx context.Context, caller invocation.Principal, pluginID, encoded string) (RunResult, error) {
	if err := s.requireHostWindow(ctx, caller); err != nil {
		return RunResult{}, err
	}
	var request resourcev2.ActionRequest
	if err := decodeRunObject(ctx, planOperation, pluginID, lanePlanForm, encoded, runObject{
		{name: "route", destination: &request.Route, optional: false},
		{name: planActionField, destination: &request.Action, optional: false},
		{name: "input", destination: &request.Input, optional: false},
		{name: "chosen", destination: &request.Chosen, optional: false},
		{name: "expectedDescriptor", destination: &request.ExpectedDescriptor, optional: false},
	}); err != nil {
		return RunResult{}, classifyRunError(err, true)
	}
	value, err := s.controller.PlannedForm(ctx, pluginID, request)
	if err != nil {
		return RunResult{}, err
	}
	return RunResult{Value: &value, Handle: "", Record: nil, Delete: nil, ActivityID: "", Question: nil, Message: "", Sent: nil}, nil
}

// runPlanned takes the owner's connection, the action as it was offered with its input, what was chosen, and the token
// that stops the press. The yes is the host's own question about the plan: a form's button or a window's dialog is none.
func (s *Service) runPlanned(ctx context.Context, caller invocation.Principal, pluginID, encoded string) (RunResult, error) {
	if err := s.requireHostWindow(ctx, caller); err != nil {
		return RunResult{}, err
	}
	var request resourcev2.ActionRequest
	var token string
	if err := decodeRunObject(ctx, planOperation, pluginID, lanePlan, encoded, runObject{
		{name: "token", destination: &token, optional: false},
		{name: "route", destination: &request.Route, optional: false},
		{name: planActionField, destination: &request.Action, optional: false},
		{name: "input", destination: &request.Input, optional: false},
		{name: "chosen", destination: &request.Chosen, optional: false},
		{name: "expectedDescriptor", destination: &request.ExpectedDescriptor, optional: false},
	}); err != nil {
		return RunResult{}, classifyRunError(err, true)
	}
	run, done, err := s.followPress(ctx, caller, pluginID, token)
	if err != nil {
		return RunResult{}, classifyRunError(apperror.ForResource(err, uuid.NewString()), true)
	}
	defer done()
	// A stop that came before its press: nobody is asked anything, not even the plugin.
	if errors.Is(context.Cause(windowOf(run)), errPlanStopped) {
		return RunResult{Value: nil, Handle: "", Record: nil, Delete: nil, ActivityID: "", Question: nil, Message: "", Sent: nil}, nil
	}
	outcome, err := s.controller.RunPlanned(run, pluginID, request)
	if err != nil {
		// A press that its person stopped and that sent nothing is over: there is no failure to tell of.
		if len(outcome.Sent) == 0 && errors.Is(context.Cause(windowOf(run)), errPlanStopped) {
			return RunResult{Value: nil, Handle: "", Record: nil, Delete: nil, ActivityID: "", Question: nil, Message: "", Sent: nil}, nil
		}
		return RunResult{}, withPluginFields(request.Action, err)
	}
	var result RunResult
	if outcome.Record != nil {
		if result, err = recordRun(*outcome.Record, nil); err != nil {
			return RunResult{}, err
		}
	}
	result.Message, result.Sent = outcome.Message, outcome.Sent
	return result, nil
}

// followPress is the context of a press that writes several objects: [Service.StopPlan] stops it by the plugin and the
// token, and its window is told under the token how far it is. The caller calls the function once the press is over.
func (s *Service) followPress(ctx context.Context, caller invocation.Principal, pluginID, token string) (context.Context, func(), error) {
	key, err := planStopKeyOf(caller, pluginID, token)
	if err != nil {
		return nil, nil, err
	}
	run, stop, done := stoppable(ctx)
	release, err := s.planStops.begin(key, stop)
	if err != nil {
		done()
		return nil, nil, err
	}
	return s.withPlanProgress(run, caller, token), func() { release(); done() }, nil
}

// FollowPress is [Service.followPress] for a press that reaches the host by another service, which has admitted a window
// of the host's.
func FollowPress(ctx context.Context, s *Service, pluginID, token string) (context.Context, func(), error) {
	caller, ok := invocation.PrincipalOf(ctx)
	if !ok {
		return nil, nil, resourcev2.NewError(actionForbiddenCode, applyWindowOnly)
	}
	return s.followPress(ctx, caller, pluginID, token)
}

// PressStopped says that a person stopped the press of ctx.
func PressStopped(ctx context.Context) bool {
	return errors.Is(context.Cause(windowOf(ctx)), errPlanStopped)
}

// stopPlanned stops a press of the calling window, which is answered in its own call.
func (s *Service) stopPlanned(ctx context.Context, caller invocation.Principal, pluginID, encoded string) (RunResult, error) {
	const operation = "resource.Action.Stop"
	if err := s.requireHostWindow(ctx, caller); err != nil {
		return RunResult{}, err
	}
	var token string
	if err := decodeRunObject(ctx, operation, pluginID, lanePlanStop, encoded, runObject{
		{name: "token", destination: &token, optional: false},
	}); err != nil {
		return RunResult{}, classifyRunError(err, true)
	}
	key, err := planStopKeyOf(caller, pluginID, token)
	if err == nil {
		err = s.planStops.stop(key)
	}
	if err != nil {
		return RunResult{}, classifyRunError(apperror.ForResource(err, uuid.NewString()), true)
	}
	return boolRunResult(true), nil
}

func (s *Service) runDeleteWithdraw(ctx context.Context, pluginID, encoded string) (RunResult, error) {
	const operation = "resource.DeleteBatch.Withdraw"
	if len(encoded) > maxEncodedDeleteControlBytes {
		err := apperror.ForResource(resourcev2.NewError("RESOURCE_LIMIT", "Encoded delete withdrawal JSON exceeds byte limit."), uuid.NewString())
		return RunResult{}, finishRunDecode(ctx, operation, pluginID, err)
	}
	var token string
	if err := decodeRunObject(ctx, operation, pluginID, laneDeleteWithdraw, encoded, runObject{
		{name: "token", destination: &token, optional: false},
	}); err != nil {
		return RunResult{}, err
	}
	matched, err := s.controller.WithdrawDelete(ctx, pluginID, token)
	if err != nil {
		return RunResult{}, classifyRunError(err, false)
	}
	return boolRunResult(matched), nil
}

func (s *Service) runCommand(ctx context.Context, pluginID, encoded string) (RunResult, error) {
	if len(encoded) > maxEncodedCommandBytes {
		err := apperror.ForResource(resourcev2.NewError("RESOURCE_LIMIT", "Encoded command JSON exceeds byte limit."), uuid.NewString())
		return RunResult{}, finishRunDecode(ctx, commandOperation, pluginID, err)
	}
	var input CommandRequest
	var named CommandResource
	resource := runObject{
		{name: "plugin", destination: &named.Plugin, optional: false},
		{name: "key", destination: &named.Key, optional: false},
	}
	target := runObject{
		{name: "subject", destination: &input.Target.Subject, optional: false},
		{name: "scopeKey", destination: &input.Target.ScopeKey, optional: false},
		{name: "connection", destination: &input.Target.Connection, optional: true},
		{name: "label", destination: &input.Target.Label, optional: true},
		{name: "resource", destination: &resource, optional: true},
	}
	if err := decodeRunObject(ctx, commandOperation, pluginID, laneCommand, encoded, runObject{
		{name: "point", destination: &input.Point, optional: false},
		{name: "offer", destination: &input.Offer, optional: false},
		{name: "ownerGeneration", destination: &input.OwnerGeneration, optional: false},
		{name: "contributorGeneration", destination: &input.ContributorGeneration, optional: false},
		{name: "target", destination: &target, optional: false},
		{name: "input", destination: &input.Input, optional: false},
	}); err != nil {
		return RunResult{}, err
	}
	if named.Plugin != "" || named.Key != "" {
		input.Target.Resource = &named
	}
	allowed, err := s.controller.ConfirmExtensionCommand(ctx, s.windows, s.commandResolver, pluginID, input)
	if err != nil {
		return RunResult{}, classifyRunError(err, false)
	}
	return boolRunResult(allowed), nil
}

func boolRunResult(flag bool) RunResult {
	value := resourcev2.Value{
		Kind: "bool", Bool: flag, String: "", Int: "", Uint: "", Double: 0, Timestamp: "", List: nil, Map: nil,
	}
	return RunResult{Value: &value, Handle: "", Record: nil, Delete: nil, ActivityID: "", Question: nil, Message: "", Sent: nil}
}

// admittedRun is the answer to a write that is answered at its admission, before anything is sent: a failure it returns is of a run that sent nothing,
// and says so. The window takes one without that word for an answer lost on its way, after which the write may have been made.
func admittedRun(record sdkactivity.Record, err error) (RunResult, error) {
	return recordRun(record, classifyRunError(err, true))
}

func recordRun(record sdkactivity.Record, err error) (RunResult, error) {
	err = classifyRunError(err, false)
	if record.ID == "" {
		return RunResult{}, err
	}
	return RunResult{Value: nil, Handle: "", Record: &record, Delete: nil, ActivityID: "", Question: nil, Message: "", Sent: nil}, err
}

func classifyRunError(err error, notDispatched bool) error {
	if err == nil {
		return nil
	}
	var app *apperror.AppError
	if !errors.As(err, &app) {
		app = apperror.ForResource(err, uuid.NewString())
		app.NotDispatched = notDispatched
		return app
	}
	if app.RequestID != "" && (!notDispatched || app.NotDispatched) {
		return app
	}
	normalized := *app
	normalized.NotDispatched = app.NotDispatched || notDispatched
	if normalized.RequestID == "" {
		normalized.RequestID = uuid.NewString()
	}
	return &normalized
}

func invalidRun(message string) error {
	return apperror.ForResource(resourcev2.NewError("INVALID_REQUEST", message), uuid.NewString())
}

type runField struct {
	name        string
	destination any
	optional    bool
}

type runObject []runField

// UnmarshalJSON requires exact field names. Callers first check the message
// and duplicate-key limits.
func (o runObject) UnmarshalJSON(data []byte) error {
	var members map[string]json.RawMessage
	if err := json.Unmarshal(data, &members); err != nil {
		return err
	}
	for _, field := range o {
		value, exists := members[field.name]
		if !exists && field.optional {
			continue
		}
		if !exists || bytes.Equal(value, []byte("null")) {
			return resourcev2.NewError("INVALID_REQUEST", "Missing or null resource action field.")
		}
		decoder := json.NewDecoder(bytes.NewReader(value))
		decoder.DisallowUnknownFields()
		decoder.UseNumber()
		if err := decoder.Decode(field.destination); err != nil {
			return err
		}
		delete(members, field.name)
	}
	if len(members) > 0 {
		return resourcev2.NewError("INVALID_REQUEST", "Unknown resource action field.")
	}
	return nil
}

func decodeRunObject(ctx context.Context, operation, pluginID, lane, encoded string, fields runObject) error {
	return decodeRun(ctx, operation, pluginID, lane, encoded, &fields)
}

func decodeRun(ctx context.Context, operation, pluginID, lane, encoded string, out any) error {
	err := transportjson.Decode(encoded, out, pluginID, lane)
	if request, ok := out.(*resourcev2.ActionRequest); ok && err == nil {
		if refusal := refuseCallerRevision(request); refusal != nil {
			err = classifyRunError(refusal, true)
		}
	}
	return finishRunDecode(ctx, operation, pluginID, err)
}

func finishRunDecode(ctx context.Context, operation, pluginID string, err error) error {
	if err != nil {
		_, end := telemetryutil.StartOp(ctx, resourceTracer(), operation, attribute.String("plugin_id", pluginID))
		end(&err)
	}
	return err
}

// Attach returns a stream snapshot only to its admitted owner.
func (s *Service) Attach(ctx context.Context, id string) (ActionSnapshot, error) {
	ctx, _, err := s.admit(ctx)
	if err != nil {
		return ActionSnapshot{}, err
	}
	return s.controller.AttachStreamAction(ctx, id)
}

// ForgetPageReads drops the yeses that the window's pages hold for reads (read_yes.go): a tab of it closed, or one moved elsewhere.
func (s *Service) ForgetPageReads(ctx context.Context) error {
	_, scope, err := s.admit(ctx)
	if err != nil {
		return err
	}
	s.controller.ForgetReads(scope.Principal())
	return nil
}

// Cancel applies the pipeline's cancellation policy to an owned stream.
func (s *Service) Cancel(ctx context.Context, id string) error {
	ctx, _, err := s.admit(ctx)
	if err != nil {
		return err
	}
	return s.controller.CancelStreamAction(ctx, id)
}
