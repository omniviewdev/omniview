package signals

import (
	"context"
	"errors"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"time"
	"unicode"
	"uuid"

	"go.opentelemetry.io/otel/attribute"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

// ConfigCall is one operation on the datasource settings of a connection.
type ConfigCall struct {
	// Plugin is the plugin of the connection.
	Plugin string
	// Request names the connection and holds exactly one operation. Its deadline is the hub's and is not read. The Save of a new datasource has no id: the hub makes it.
	Request signals.ConfigureRequest
	// Current has the meaning of [QueryRequest.Current], for the window that asks. The hub asks it after a person's yes and before it answers.
	Current func() error
	// Names are the names of a connection and its plugin, which a preview of another plugin's subject needs.
	Names ConnectionNames
	// Front says that the call is the press of a button of the host's own form, which the person is at: what sends no sign-in anywhere new is then not asked
	// about again. Whoever sets it has held the call to the window's focus and to the rails of an unasked change.
	Front bool
	// Changed, where set, is told once a datasource was added or sends to another address than it did.
	Changed func(SourceChange)
}

// SourceChange is a datasource that was added, or one that sends to another address than it did, as a person is told it: its name, and the hosts of where it sends,
// which hold no path, query or user.
type SourceChange struct {
	Added   bool   `json:"added"`
	Name    string `json:"name"`
	Address string `json:"address"`
}

// configOp is the operation on the settings of a connection that is running. The hub runs one for a connection at a time.
type configOp struct {
	key access.Key
	// also are further connections that the operation holds: a retirement of any ends it.
	also []access.Key
	// ctx is the caller's, and ends too when the plugin or the connection is retired.
	ctx    context.Context //nolint:containedctx // The life of one operation, which a retirement ends.
	cancel context.CancelFunc
	// gaveUp says whether the caller's own context ended.
	gaveUp func() error
	// retired, caller and setsUp are guarded by the hub's lock.
	retired bool
	// caller is the window of a source that is tried or set up, and setsUp the datasource that is being set up.
	caller invocation.Principal
	setsUp string
}

func (op *configOp) retire() {
	op.retired = true
	op.cancel()
}

// configTarget is what one operation runs against: who asks, and the provider that was found before anything was asked.
type configTarget struct {
	op       *configOp
	caller   invocation.Principal
	current  func() error
	provider signals.Provider
	settings signals.Configurer
	// cross is set for a preview of a subject of another plugin, whose connection the operation holds too.
	cross *crossPreview
	// front has the meaning of [ConfigCall.Front].
	front bool
}

// Configure does one operation on the datasource settings of a connection, for a window that the rules let read it. Every other caller is refused before a provider is
// looked for. Settings and List are reads. Every other operation is put to a person first ([ConfigApprover]), with what the hub would send, and only that is sent, to the
// provider that was asked about; it needs a [ConfigCall.Current] to ask afterwards. A connection has one operation at a time: a second is [ErrBusy]. A Save or a Delete
// that was sent retires the connection unless the plugin refused it before doing it, and a new Save whose outcome is not known is an [UncertainSaveError].
//
// A read of the settings of a plugin that keeps no datasources is answered with no form: Settings is nil, and there is no error. Every other operation on it is refused
// with [ClassUnsupported].
//
// The request is copied: the caller may change it, and what it points to, once Configure has been called. A text that reads as a credential is refused wherever it stands.
func (h *Hub) Configure(ctx context.Context, caller invocation.Principal, call ConfigCall) (signals.ConfigureResponse, error) {
	ctx, end := startOp(ctx, "signals.configure")
	// The span is ended however the call ends, and says a failure when a port panics.
	err := error(NewError(ClassFailed))
	defer end(&err)
	response, err := h.configure(ctx, caller, call)
	if call.Request.Settings != nil && ClassOf(err) == ClassUnsupported {
		// Whether a plugin keeps datasources is what a read of the form asks, and no is an answer to it.
		err = nil
	}
	return response, err
}

func (h *Hub) configure(ctx context.Context, caller invocation.Principal, call ConfigCall) (signals.ConfigureResponse, error) {
	var none signals.ConfigureResponse
	key := access.Key{Plugin: call.Plugin, Connection: call.Request.Connection}
	if caller.Kind() != invocation.KindWindow || !h.policy.Permits(caller, key) {
		return none, denied()
	}
	if err := checkKey(key); err != nil {
		return none, err
	}
	asked := call.Request.Settings == nil && call.Request.List == nil
	if asked && call.Current == nil {
		return none, NewError(ClassInvalid)
	}
	// A preview of another plugin's subject: the provider is sent its own connection in the subject's route, which the
	// SDK requires, and the subject's own is kept.
	var subject *access.Key
	if asked := call.Request.Preview; asked != nil && asked.Subject.PluginID != key.Plugin {
		subject = &access.Key{Plugin: asked.Subject.PluginID, Connection: asked.Subject.Subject.Route.Connection}
		sent := *asked
		sent.Subject.Subject.Route.Connection = key.Connection
		call.Request.Preview = &sent
	}
	request, fresh, err := ownRequest(call.Request)
	if err != nil {
		return none, err
	}
	if request.Preview != nil && !previewable(request.Preview) {
		return none, NewError(ClassInvalid)
	}
	var also []access.Key
	if subject != nil {
		// Before anything says that the connection is busy, or what is bound to it.
		if !h.policy.Permits(caller, *subject) {
			return none, denied()
		}
		if err = checkKey(*subject); err != nil {
			return none, err
		}
		also = append(also, *subject)
	}
	// The connection is taken before its provider is looked for, so that a retirement from here on finds the operation.
	op, err := h.beginConfig(ctx, key, also...)
	if err != nil {
		return none, err
	}
	defer h.endConfig(op)
	// Both connections are held from here on, so that a retirement of either ends what is read of them.
	var cross *crossPreview
	if subject != nil {
		if cross, err = h.crossPreview(key, *subject, request.Preview, call.Names); err != nil {
			return none, err
		}
		if err = h.configGone(op); err != nil {
			return none, err
		}
	}
	target, err := h.configTarget(op, caller, call.Current)
	if err != nil {
		return none, err
	}
	target.cross, target.front = cross, call.Front
	h.settle(target)
	if request.Settings != nil && !h.keepsDatasources(target) {
		if err = h.mayAnswer(target); err == nil {
			err = NewError(ClassUnsupported)
		}
		return none, err
	}
	// What a set-up left and its plugin could not remove is no datasource.
	if h.unfinished(key.Plugin, namedDatasource(request)) {
		return none, NewError(ClassNotFound)
	}
	if request.Save != nil && h.refusal(key.Plugin, *request.Save) != nil {
		return none, NewError(ClassInvalid)
	}
	var question ConfigQuestion
	if asked {
		if question, err = h.askFirst(target, request, fresh, call.Names); err != nil {
			return none, err
		}
	}
	response, err := h.send(target, request)
	if err == nil && request.Save != nil && call.Changed != nil {
		tellChanged(call.Changed, fresh, response.Saved.Name, &question)
	}
	if err == nil && request.Test != nil {
		response.Test, err = h.vettedByHub(target, *request.Test, response.Test)
	}
	if err == nil && request.List != nil {
		response.List = &signals.DatasourceList{Datasources: slices.DeleteFunc(slices.Clone(response.List.Datasources), func(d signals.Datasource) bool {
			return h.unfinished(key.Plugin, d.ID)
		})}
	}
	if err == nil {
		err = h.mayAnswer(target)
	}
	if err != nil {
		if fresh && !refusedUnrun(err) {
			return none, &UncertainSaveError{DatasourceID: request.Save.ID, cause: err}
		}
		return none, err
	}
	if cross != nil {
		cross.restore(response.Preview)
	}
	if request.Delete != nil {
		h.dropDeleted(key, request.Delete.ID)
	}
	return response, nil
}

// dropDeleted takes out what named the datasource that was deleted, and that alone: no list is asked what else is gone, so that a plugin that lists wrongly loses
// nothing that a person shared. The delete stands where the store fails.
func (h *Hub) dropDeleted(provider access.Key, id string) {
	if h.saved == nil {
		return
	}
	subjects, dropped := h.saved.prune(provider, id)
	if !dropped {
		return
	}
	// Before the store is written, which may be slow or fail.
	for _, subject := range subjects {
		h.Retire(subject.Plugin, subject.Connection)
	}
	// A store that cannot be written keeps the change, and writes it at the next one.
	_ = h.saved.persist()
}

// namedDatasource is the datasource that a request names, and empty for none.
func namedDatasource(request signals.ConfigureRequest) string {
	switch {
	case request.Save != nil:
		return request.Save.ID
	case request.Delete != nil:
		return request.Delete.ID
	case request.Test != nil:
		return request.Test.ID
	case request.Discover != nil:
		return request.Discover.Datasource
	case request.Preview != nil:
		return request.Preview.Datasource
	}
	return ""
}

// previewable reports whether a preview may be asked about: a cursor is the provider's own text, which a person cannot be told the meaning of, and a recipe has no
// descriptor that would say that it selects sources.
func previewable(request *signals.PreviewRequest) bool {
	rows := request.Window.Rows
	return rows == nil || rows.Cursor == "" && rows.Selection == nil
}

// retireConfigsLocked ends the operations on the settings of what is retired, the write that retires it aside.
func (h *Hub) retireConfigsLocked(matches func(access.Key) bool, writing *configOp) {
	for key, op := range h.configuring {
		if op != writing && matches(key) {
			op.retire()
		}
	}
}

// tellChanged tells of a save that added a datasource, or that sends to other hosts than the datasource did.
func tellChanged(tell func(SourceChange), added bool, name string, question *ConfigQuestion) {
	now := addressesOf(question.Settings)
	if !added && (question.Replaces == nil || slices.Equal(now, addressesOf(question.Replaces.Settings))) {
		return
	}
	tell(SourceChange{Added: added, Name: name, Address: hostsOf(now)})
}

// hostsOf says the origins as a person reads where something goes: the host, and the port where it is not the scheme's own.
func hostsOf(origins []string) string {
	hosts := make([]string, 0, len(origins))
	for _, origin := range origins {
		at, err := url.Parse(origin)
		if err != nil {
			continue
		}
		host := at.Host
		if port := at.Port(); port == "443" && at.Scheme == "https" || port == "80" && at.Scheme == "http" {
			host = strings.TrimSuffix(host, ":"+port)
		}
		hosts = append(hosts, host)
	}
	return strings.Join(hosts, ", ")
}

// askFirst puts an operation that is not a read to a person, and answers what it asked about.
func (h *Hub) askFirst(target configTarget, request signals.ConfigureRequest, fresh bool, names ConnectionNames) (ConfigQuestion, error) {
	question, err := h.question(target, request, fresh)
	if err != nil {
		return question, err
	}
	if request.Delete != nil {
		question.Stops = h.readersOf(target.op.key, request.Delete.ID, names)
	}
	if target.cross != nil {
		about, receiver := target.cross.about, target.cross.receiver
		question.Subject, question.Receiver = &about, &receiver
		// The resource's plugin is named above the details, which name it again as the provider of the resource.
		question.Details = slices.DeleteFunc(question.Details, func(d QuestionDetail) bool {
			return d.Kind == DetailSubject && d.Name == "provider" && d.Value.Text == about.Plugin
		})
	}
	return question, h.confirm(target, question, target.front && h.formSays(target, request, &question))
}

// readersOf are the connections that read a datasource of a provider's connection: those bound to it, and those bound to every datasource of that connection. One that the
// names no longer know is named by its ids.
func (h *Hub) readersOf(provider access.Key, datasource string, names ConnectionNames) []NamedConnection {
	if h.saved == nil {
		return nil
	}
	set, _ := h.saved.current()
	var out []NamedConnection
	for _, binding := range set.bindings {
		if binding.Provider != provider || (binding.Datasource != datasource && binding.Datasource != "") {
			continue
		}
		reader := NamedConnection{
			Plugin: binding.Subject.Plugin, PluginName: binding.Subject.Plugin, Connection: binding.Subject.Connection, ConnectionName: binding.Subject.Connection,
		}
		if names != nil {
			if plugin, connection, err := names(binding.Subject); err == nil {
				reader.PluginName, reader.ConnectionName = plugin, connection
			}
		}
		out = append(out, reader)
	}
	return out
}

// refusedUnrun reports whether a failure says that the operation was refused before anything was done: the SDK answers InvalidArgument for a request that it or the
// provider refuses as it is, and Unimplemented for a provider that does not serve it. Any other failure may follow a write that was made.
func refusedUnrun(err error) bool {
	class := ClassOf(err)
	return class == ClassInvalid || class == ClassUnsupported
}

func (h *Hub) beginConfig(ctx context.Context, key access.Key, also ...access.Key) (*configOp, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	busy := func(key access.Key) bool { return h.configuring[key] != nil }
	switch {
	case h.closed:
		return nil, NewError(ClassUnavailable)
	case busy(key) || slices.ContainsFunc(also, busy):
		return nil, &Error{Class: ClassUnavailable, cause: ErrBusy}
	}
	gaveUp := ctx.Err
	ctx, cancel := context.WithCancel(ctx)
	op := &configOp{key: key, also: also, ctx: ctx, cancel: cancel, gaveUp: gaveUp, retired: false, caller: invocation.Principal{}, setsUp: ""}
	h.configuring[key] = op
	for _, held := range also {
		h.configuring[held] = op
	}
	h.work.Add(1)
	return op, nil
}

func (h *Hub) endConfig(op *configOp) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.configuring, op.key)
	for _, held := range op.also {
		delete(h.configuring, held)
	}
	op.cancel()
	h.work.Done()
}

// configGone says why an operation can no longer go on: its plugin or connection was retired or the hub closed, or its caller gave up.
func (h *Hub) configGone(op *configOp) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if op.retired {
		return NewError(ClassUnavailable)
	}
	return op.ctx.Err()
}

func (h *Hub) configTarget(op *configOp, caller invocation.Principal, current func() error) (configTarget, error) {
	target := configTarget{op: op, caller: caller, current: current, provider: nil, settings: nil, cross: nil, front: false}
	provider, found := h.providers.Provider(op.key.Plugin)
	if !found || provider == nil {
		return target, NewError(ClassUnavailable)
	}
	settings, ok := provider.(signals.Configurer)
	if !ok {
		return target, NewError(ClassUnsupported)
	}
	target.provider, target.settings = provider, settings
	return target, nil
}

// keepsDatasources reports whether the provider may serve settings, by what its catalog declares: the one that the hub holds, or else one that is read for it. A catalog that
// cannot be read says nothing, and the provider is then asked for the settings themselves.
func (h *Hub) keepsDatasources(target configTarget) bool {
	h.mu.Lock()
	held := h.catalogs[target.op.key]
	if held != nil && held.job == nil && held.failure == "" && time.Now().Before(held.expires) {
		keeps := held.catalog.Configure
		h.mu.Unlock()
		return keeps
	}
	h.mu.Unlock()
	ctx, cancel := context.WithTimeout(target.op.ctx, DescribeDeadline)
	defer cancel()
	catalog, err := target.provider.Describe(ctx, signals.DescribeRequest{Connection: target.op.key.Connection})
	return err != nil || catalog.Configure
}

// mayAnswer asks again what let the caller in: its window is still there, and the rules still let it read the connection; and then whether the operation still stands,
// since either may be where a retirement comes from. No lock is held.
func (h *Hub) mayAnswer(target configTarget) error {
	if target.current != nil && target.current() != nil {
		return NewError(ClassUnavailable)
	}
	if !h.policy.Permits(target.caller, target.op.key) {
		return denied()
	}
	if target.cross != nil {
		if err := h.stillShared(target.caller, target.op.key, target.cross); err != nil {
			return err
		}
	}
	return h.configGone(target.op)
}

type gaveUpKey struct{}

// GaveUp says whether the caller of the question that ctx is asked with gave up itself, rather than the host having taken the question down.
func GaveUp(ctx context.Context) bool {
	if gaveUp, ok := ctx.Value(gaveUpKey{}).(func() error); ok {
		return gaveUp() != nil
	}
	return ctx.Err() != nil
}

// confirm puts the question to a person, unless their press on the host's own form said it, and then asks again everything that let it be put: a yes does nothing for a caller,
// a connection or a plugin that changed while the question stood. A host that could ask nobody does nothing that is asked about, whatever said it.
func (h *Hub) confirm(target configTarget, question ConfigQuestion, said bool) error {
	verdict := ErrNotConfirmed
	switch {
	case h.approver == nil:
	case said:
		verdict = nil
	default:
		// A question is taken down with the window that asked.
		ctx, cancel := context.WithCancel(context.WithValue(target.op.ctx, gaveUpKey{}, target.op.gaveUp))
		defer cancel()
		defer context.AfterFunc(target.caller.WindowLifetime(), cancel)()
		question.Session = target.caller.Owner()
		verdict = h.approver.ApproveConfig(ctx, question)
	}
	if err := h.mayAnswer(target); err != nil {
		return err
	}
	if provider, found := h.providers.Provider(target.op.key.Plugin); !found || provider != target.provider {
		return NewError(ClassUnavailable)
	}
	// Last, so that a retirement or a caller that gave up, also while the above were asked, is seen.
	if err := h.configGone(target.op); err != nil {
		return err
	}
	switch {
	case errors.Is(verdict, ErrQuestionTooLong):
		return &Error{Class: ClassTooLarge, cause: ErrQuestionTooLong}
	case errors.Is(verdict, ErrSignInUnread):
		return &Error{Class: ClassUnavailable, cause: ErrSignInUnread}
	case errors.Is(verdict, ErrAskedTooSoon):
		return &Error{Class: ClassDenied, cause: ErrAskedTooSoon}
	case verdict != nil:
		return &Error{Class: ClassDenied, cause: ErrNotConfirmed}
	}
	return nil
}

// send has the provider do one operation, on a time of its own, and holds the answer to the request. A Save or a Delete retires the connection, whatever becomes of its
// answer, unless the plugin refused it before doing it. That retirement does not end this operation.
func (h *Hub) send(target configTarget, request signals.ConfigureRequest) (signals.ConfigureResponse, error) {
	var none signals.ConfigureResponse
	ctx, cancel := context.WithTimeout(target.op.ctx, request.Deadline+DeadlineGrace)
	defer cancel()
	ctx, end := startOp(ctx, "signals.configure.call", attribute.String("signals.plugin", target.op.key.Plugin))
	err := error(NewError(ClassFailed))
	defer end(&err)
	response, err := target.settings.Configure(ctx, request)
	gone := h.configGone(target.op)
	if (request.Save != nil || request.Delete != nil) && (err == nil || !refusedUnrun(NewError(ProviderClassOf(err)))) {
		var written string
		if request.Save != nil {
			written = request.Save.ID
		} else {
			written = request.Delete.ID
		}
		h.retireExcept(target.op.key.Plugin, target.op.key.Connection, target.op, written)
	}
	switch {
	case gone != nil:
		return none, gone
	case err != nil:
		h.recordTest(target.op, request.Test, verdict{good: false, failed: sourceFailure(err, false), unanswered: false})
		return none, NewError(ProviderClassOf(err))
	}
	response = response.Redacted()
	if response.Validate(request) != nil {
		return none, NewError(ClassFailed)
	}
	if response.Settings != nil && !h.lends(target.op.key.Plugin) {
		// No plugin process is given a lease for one datasource: what it says of trying a sign-in is not believed.
		form := *response.Settings
		form.Types = slices.Clone(form.Types)
		for i := range form.Types {
			form.Types[i].TriesSignIn = false
		}
		response.Settings = &form
	}
	h.recordTest(target.op, request.Test, testVerdict(response.Test))
	if request.Preview != nil {
		response.Preview = admitPreview(target.op.key, request.Preview, response.Preview, time.Now())
	}
	return response, nil
}

// lookUp sends Settings or List for an operation that needs them to know what it would do.
func (h *Hub) lookUp(target configTarget, request signals.ConfigureRequest) (signals.ConfigureResponse, error) {
	request.Connection, request.Deadline = target.op.key.Connection, RowsDeadline
	return h.send(target, request)
}

// ownRequest is the hub's own copy of the request of a call, held to its caps, with the hub's deadline. A test of values that are not saved holds no id and no slot, and
// the Save of a new datasource holds an id that the hub made, which fresh says.
func ownRequest(asked signals.ConfigureRequest) (signals.ConfigureRequest, bool, error) {
	var none signals.ConfigureRequest
	fresh := false
	asked.Deadline = RowsDeadline
	switch {
	case asked.Save != nil:
		saved := *asked.Save
		if saved.ID == "" {
			fresh, saved.ID = true, uuid.NewV4().String()
		}
		asked.Save = &saved
	case asked.Test != nil && !asked.Test.ByID():
		// The type stays: the form's rules for the values are those of the type, and it names no sign-in by itself.
		asked.Test = &signals.Datasource{ID: "", Name: asked.Test.Name, Values: asked.Test.Values, CredentialSlot: "", Type: asked.Test.Type}
	}
	// The caps are checked before anything is copied.
	if asked.Validate() != nil {
		return none, false, NewError(ClassInvalid)
	}
	// The wire's form of a request shares nothing with it but the one pointer of a reference, which the SDK hands on.
	own, err := signals.ConfigureRequestFromProto(asked.ToProto())
	if err != nil || holdsSecret(reflect.ValueOf(own)) || namesCredential(own) {
		return none, false, NewError(ClassInvalid)
	}
	if own.Preview != nil {
		if ref := own.Preview.Subject.Subject.Reference; ref != nil && ref.Incarnation != nil {
			ref.Incarnation = new(*ref.Incarnation)
		}
	}
	return own, fresh, nil
}

// namesCredential reports whether a matcher or a parameter is named for a credential, whatever its value is.
func namesCredential(request signals.ConfigureRequest) bool {
	var names []string
	if request.Discover != nil {
		for _, matcher := range request.Discover.Matchers {
			names = append(names, matcher.Key)
		}
	}
	if request.Preview != nil {
		for _, param := range request.Preview.Recipe.Params {
			names = append(names, param.Name)
		}
	}
	return slices.ContainsFunc(names, namedForCredential)
}

// namedForCredential reports whether a name is one of a credential.
func namedForCredential(name string) bool {
	var answer signals.ConfigureResponse
	answer.Saved = &signals.Datasource{ID: "", Name: "", Values: []signals.SettingValue{{Name: name, Value: ""}}, CredentialSlot: "", Type: ""}
	return answer.Redacted().DroppedValues != 0
}

// holdsSecret reports whether any text of a value reads as a credential. It walks the whole value, so a member that the SDK adds is checked with the rest.
func holdsSecret(value reflect.Value) bool {
	switch value.Kind() { //nolint:exhaustive // Only the kinds that hold a text or other values.
	case reflect.String:
		return looksSecret(value.String())
	case reflect.Pointer, reflect.Interface:
		return !value.IsNil() && holdsSecret(value.Elem())
	case reflect.Struct:
		for i := range value.NumField() {
			if holdsSecret(value.Field(i)) {
				return true
			}
		}
	case reflect.Slice, reflect.Array:
		for i := range value.Len() {
			if holdsSecret(value.Index(i)) {
				return true
			}
		}
	case reflect.Map:
		for entries := value.MapRange(); entries.Next(); {
			if holdsSecret(entries.Key()) || holdsSecret(entries.Value()) {
				return true
			}
		}
	}
	return false
}

// looksSecret reports whether a text, or a word of it such as a quoted value of an expression, reads as a credential.
func looksSecret(text string) bool {
	if readsAsSecret(text) {
		return true
	}
	for word := range strings.FieldsFuncSeq(text, betweenWords) {
		if len(word) != len(text) && readsAsSecret(word) {
			return true
		}
	}
	return false
}

func betweenWords(r rune) bool {
	return unicode.IsSpace(r) || strings.ContainsRune("\"'`()[]{},;|=:/&", r)
}

// readsAsSecret asks the SDK's own rule, which it applies to a name of an answer.
func readsAsSecret(text string) bool {
	var answer signals.ConfigureResponse
	answer.Saved = &signals.Datasource{ID: "", Name: text, Values: nil, CredentialSlot: "", Type: ""}
	return answer.Redacted().DroppedValues != 0
}
