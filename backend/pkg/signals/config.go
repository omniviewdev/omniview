package signals

import (
	"context"
	"reflect"
	"strings"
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
}

// configOp is the operation on the settings of a plugin that is running. The hub runs one for a plugin at a time.
type configOp struct {
	key access.Key
	// ctx is the caller's, and ends too when the plugin or the connection is retired.
	ctx    context.Context //nolint:containedctx // The life of one operation, which a retirement ends.
	cancel context.CancelFunc
	// retired is guarded by the hub's lock.
	retired bool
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
}

// Configure does one operation on the datasource settings of a connection, for a window that the rules let read it. Every other caller is refused before a provider is
// looked for. Settings and List are reads. Every other operation is put to a person first ([ConfigApprover]), with what the hub would send, and only that is sent, to the
// provider that was asked about. A plugin has one operation at a time: a second is [ErrBusy]. A Save or a Delete that the provider did retires the connection.
//
// The request is copied: the caller may change it, and what it points to, once Configure has been called. A text that reads as a credential is refused wherever it stands.
func (h *Hub) Configure(ctx context.Context, caller invocation.Principal, call ConfigCall) (signals.ConfigureResponse, error) {
	ctx, end := startOp(ctx, "signals.configure")
	response, err := h.configure(ctx, caller, call)
	end(&err)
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
	request, fresh, err := ownRequest(call.Request)
	if err != nil {
		return none, err
	}
	// The rules were asked about this plugin's connection alone, so its provider is told of no other plugin's subject.
	if request.Preview != nil && request.Preview.Subject.PluginID != key.Plugin {
		return none, NewError(ClassInvalid)
	}
	// The plugin is taken before its provider is looked for, so that a retirement from here on finds the operation.
	op, err := h.beginConfig(ctx, key)
	if err != nil {
		return none, err
	}
	defer h.endConfig(op)
	target, err := h.configTarget(op, caller, call.Current)
	if err != nil {
		return none, err
	}
	if request.Settings == nil && request.List == nil {
		question, prepareErr := h.question(target, request, fresh)
		if prepareErr != nil {
			return none, prepareErr
		}
		if err = h.confirm(target, question); err != nil {
			return none, err
		}
	}
	response, err := h.send(target, request)
	if err != nil {
		return none, err
	}
	if err = h.mayAnswer(target); err != nil {
		return none, err
	}
	return response, nil
}

func (h *Hub) beginConfig(ctx context.Context, key access.Key) (*configOp, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	switch {
	case h.closed:
		return nil, NewError(ClassUnavailable)
	case h.configuring[key.Plugin] != nil:
		return nil, &Error{Class: ClassUnavailable, cause: ErrBusy}
	}
	ctx, cancel := context.WithCancel(ctx)
	op := &configOp{key: key, ctx: ctx, cancel: cancel, retired: false}
	h.configuring[key.Plugin] = op
	h.work.Add(1)
	return op, nil
}

func (h *Hub) endConfig(op *configOp) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.configuring, op.key.Plugin)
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
	target := configTarget{op: op, caller: caller, current: current, provider: nil, settings: nil}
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

// mayAnswer asks again what let the caller in: its window is still there, and the rules still let it read the connection. No lock is held.
func (h *Hub) mayAnswer(target configTarget) error {
	if target.current != nil && target.current() != nil {
		return NewError(ClassUnavailable)
	}
	if !h.policy.Permits(target.caller, target.op.key) {
		return denied()
	}
	return nil
}

// confirm puts the question to a person, and then asks again everything that let it be put: a yes does nothing for a caller, a connection or a plugin that changed while
// the question stood.
func (h *Hub) confirm(target configTarget, question ConfigQuestion) error {
	yes := h.approver != nil && h.approver.ApproveConfig(target.op.ctx, question)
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
	if !yes {
		return &Error{Class: ClassDenied, cause: ErrNotConfirmed}
	}
	return nil
}

// send has the provider do one operation, on a time of its own, and holds the answer to the request. A provider that says it saved or removed a datasource has the
// connection retired, whatever becomes of its answer.
func (h *Hub) send(target configTarget, request signals.ConfigureRequest) (signals.ConfigureResponse, error) {
	var none signals.ConfigureResponse
	ctx, cancel := context.WithTimeout(target.op.ctx, request.Deadline)
	defer cancel()
	ctx, end := startOp(ctx, "signals.configure.call", attribute.String("signals.plugin", target.op.key.Plugin))
	response, err := target.settings.Configure(ctx, request)
	end(&err)
	gone := h.configGone(target.op)
	if err == nil && (request.Save != nil || request.Delete != nil) {
		h.Retire(target.op.key.Plugin, target.op.key.Connection)
	}
	switch {
	case gone != nil:
		return none, gone
	case err != nil:
		return none, NewError(ProviderClassOf(err))
	}
	response = response.Redacted()
	if response.Validate(request) != nil {
		return none, NewError(ClassFailed)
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
		asked.Test = &signals.Datasource{ID: "", Name: asked.Test.Name, Values: asked.Test.Values, CredentialSlot: ""}
	}
	// The caps are checked before anything is copied.
	if asked.Validate() != nil {
		return none, false, NewError(ClassInvalid)
	}
	// The wire's form of a request shares nothing with it.
	own, err := signals.ConfigureRequestFromProto(asked.ToProto())
	if err != nil || holdsSecret(reflect.ValueOf(own)) {
		return none, false, NewError(ClassInvalid)
	}
	return own, fresh, nil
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

func betweenWords(r rune) bool { return unicode.IsSpace(r) || strings.ContainsRune("\"'`()[]{},;|", r) }

// readsAsSecret asks the SDK's own rule, which it applies to a name of an answer.
func readsAsSecret(text string) bool {
	var answer signals.ConfigureResponse
	answer.Saved = &signals.Datasource{ID: "", Name: text, Values: nil, CredentialSlot: ""}
	return answer.Redacted().DroppedValues != 0
}
