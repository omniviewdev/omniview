package signals

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"
	"uuid"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/plugin-sdk/pkg/credential"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
	signalsplugin "github.com/omniviewdev/plugin-sdk/pkg/signals/plugin"
)

// SignInYes is how long a person's yes to sending a saved sign-in holds, for the same window, plugin, connection, type, slot, sign-in and values.
const SignInYes = 10 * time.Minute

// ErrNotSetUp is a set-up that failed after it began. What it made is not shown, not offered and not leased, and what is left of it is removed later.
var ErrNotSetUp = errors.New("signals: the source was not set up")

// SignIns is the host's side of the sign-ins of datasources: the credentials that a person saved or typed, lent for one test and bound to a datasource
// that is set up. No method answers anything of a secret.
type SignIns interface {
	// Lends reports whether the plugin's provider is given a lease for each datasource, which only a built-in of the host is.
	Lends(plugin string) bool
	// Bound is the id of the sign-in that is bound to the slot of the plugin's datasource, and "" for none.
	Bound(ctx context.Context, plugin, datasource, slot string) (string, error)
	// Saved says what a saved sign-in is, when the slot of the plugin takes it.
	Saved(ctx context.Context, plugin, slot, id string) (SavedSignIn, error)
	// Typed says whether the slot of the plugin takes what was typed, and keeps nothing.
	Typed(plugin, slot, typeID string, material credential.Material) error
	// Lend has the plugin's lease of the datasource's slot answer with the saved sign-in of the id, or, with no id, with what was typed, for an address
	// of the origin alone, until end is called. end may be called more than once.
	Lend(plugin, datasource, slot, origin, id, typeID string, material credential.Material) (end func(), err error)
	// NewID is an id that no sign-in has.
	NewID(ctx context.Context) (string, error)
	// Keep saves what was typed under the id, and writes nothing over a sign-in that has it.
	Keep(ctx context.Context, id, typeID, name string, material credential.Material) error
	// Discard removes the sign-in of the id, and succeeds for one that is not there.
	Discard(ctx context.Context, id string) error
	// Bind binds the sign-in to the slot of the plugin's datasource.
	Bind(ctx context.Context, plugin, datasource, slot, id string) error
	// Unbind forgets what is bound to the datasource.
	Unbind(ctx context.Context, plugin, datasource string)
	// Withhold has no lease given of a datasource that unfinished says is not finished.
	Withhold(unfinished func(plugin, datasource string) bool)
}

// SavedSignIn is what the host says of a saved sign-in, and nothing of its secret.
type SavedSignIn struct {
	// Name is the one that a person gave it, Type the id of its type and Created when it was saved.
	Name, Type string
	Created    time.Time
	// Revision counts the changes of its secret.
	Revision uint64
}

// SignIn is what a source is tried or set up with: the saved sign-in of an id, or one that was typed now.
type SignIn struct {
	Credential string
	// Type, Name and Material are of a typed sign-in.
	Type, Name string
	Material   credential.Material
}

// NewSignIn is the saved sign-in of an id, or the one of a type that was typed now, by the text of its fields.
func NewSignIn(id, typeID, name string, fields map[string]string) *SignIn {
	out := &SignIn{Credential: id, Type: typeID, Name: name, Material: nil}
	if len(fields) != 0 {
		out.Material = make(credential.Material, len(fields))
		for field, value := range fields {
			out.Material[field] = []byte(value)
		}
	}
	return out
}

// SourceCall is a source that is not saved, as a window drafts it.
type SourceCall struct {
	// Plugin and Connection are of the connection that the source is made on.
	Plugin, Connection string
	// Source has no id: the hub makes it.
	Source signals.Datasource
	// SignIn is nil for a source with none.
	SignIn *SignIn
	// Current has the meaning of [ConfigCall.Current].
	Current func() error
	Names   ConnectionNames
	// Front has the meaning of [ConfigCall.Front].
	Front bool
	// Changed has the meaning of [ConfigCall.Changed], for a set-up.
	Changed func(SourceChange)
}

// Share is a connection that is told the names of its resources to the new source, and the values of the recipes' inputs for it.
type Share struct {
	Subject access.Key
	Values  []BindingValue
}

// SetUpCall saves a source, binds its sign-in and shares it, all or none.
type SetUpCall struct {
	SourceCall
	Share []Share
}

// maxAllowances is the most yeses to sending a saved sign-in that are remembered at once.
const maxAllowances = 64

// allowanceKey is what a yes to sending a saved sign-in was said to: the window, and a digest of the connection, the type, the slot, the sign-in and
// every value.
type allowanceKey struct {
	caller invocation.Principal
	what   [sha256.Size]byte
}

type allowance struct {
	connection access.Key
	until      time.Time
}

// SetSignIns gives the hub what lends and binds sign-ins, and removes what an earlier run of the host left of set-ups that did not finish, as far as
// that needs no plugin. It is called once, before any plugin starts.
func (h *Hub) SetSignIns(ctx context.Context, signIns SignIns) {
	h.signIns = signIns
	signIns.Withhold(h.unfinished)
	if h.saved == nil {
		return
	}
	for _, left := range h.saved.unfinishedSetups() {
		// What cannot be removed now is tried again before the next operation on the connection.
		_ = h.forgetSignIn(ctx, left)
	}
}

// unfinished reports whether the datasource of the plugin is of a set-up that is not finished, whether or not it is running.
func (h *Hub) unfinished(plugin, datasource string) bool {
	return h.saved != nil && h.saved.unfinished(plugin, datasource)
}

// ForgetWindow ends what a window that is retired has under way, and forgets what it was allowed.
func (h *Hub) ForgetWindow(caller invocation.Principal) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, op := range h.configuring {
		if op.caller == caller {
			op.retire()
		}
	}
	maps.DeleteFunc(h.allowed, func(key allowanceKey, _ allowance) bool { return key.caller == caller })
}

// forgetAllowedLocked forgets the yeses of a connection that is retired: what answers for it may be another since. The hub's lock is held.
func (h *Hub) forgetAllowedLocked(plugin, connection string) {
	maps.DeleteFunc(h.allowed, func(_ allowanceKey, held allowance) bool { return retires(plugin, connection, held.connection) })
}

func allowedFor(
	caller invocation.Principal, connection access.Key, source *signals.Datasource, id string, revision uint64,
) (allowanceKey, error) {
	values := slices.Clone(source.Values)
	slices.SortFunc(values, func(a, b signals.SettingValue) int { return strings.Compare(a.Name, b.Name) })
	shown, err := json.Marshal([]any{connection.Plugin, connection.Connection, source.Type, source.CredentialSlot, id, revision, values})
	if err != nil {
		return allowanceKey{}, NewError(ClassFailed)
	}
	return allowanceKey{caller: caller, what: sha256.Sum256(shown)}, nil
}

func (h *Hub) isAllowed(key allowanceKey) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	held, found := h.allowed[key]
	return found && time.Now().Before(held.until)
}

// allow remembers a yes, for [SignInYes] from now.
func (h *Hub) allow(key allowanceKey, op *configOp) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if op.retired {
		return
	}
	now := time.Now()
	maps.DeleteFunc(h.allowed, func(_ allowanceKey, held allowance) bool { return !now.Before(held.until) })
	if len(h.allowed) >= maxAllowances {
		var oldest allowanceKey
		var first time.Time
		for candidate, held := range h.allowed {
			if first.IsZero() || held.until.Before(first) {
				oldest, first = candidate, held.until
			}
		}
		delete(h.allowed, oldest)
	}
	h.allowed[key] = allowance{connection: op.key, until: now.Add(SignInYes)}
}

// drafted is the hub's own copy of a source that is not saved, and of its sign-in.
func drafted(call SourceCall) (signals.Datasource, *SignIn, error) {
	var none signals.Datasource
	if call.Current == nil || call.Names == nil || call.Source.ID != "" {
		return none, nil, NewError(ClassInvalid)
	}
	// The rules of a request of settings hold it: its caps, its texts, and no value that reads as a credential.
	var asked signals.ConfigureRequest
	asked.Connection = call.Connection
	asked.Test = &signals.Datasource{ID: "", Name: call.Source.Name, Values: call.Source.Values, CredentialSlot: "", Type: call.Source.Type}
	own, _, err := ownRequest(asked)
	if err != nil {
		return none, nil, err
	}
	source := *own.Test
	source.CredentialSlot = call.Source.CredentialSlot
	if call.SignIn == nil {
		return source, nil, nil
	}
	signIn := *call.SignIn
	// One of the two: a saved sign-in, or what was typed.
	if (signIn.Credential == "") == (len(signIn.Material) == 0) {
		return none, nil, NewError(ClassInvalid)
	}
	signIn.Material = make(credential.Material, len(call.SignIn.Material))
	for name, value := range call.SignIn.Material {
		signIn.Material[name] = slices.Clone(value)
	}
	if signIn.Name == "" {
		signIn.Name = source.Name
	}
	return source, &signIn, nil
}

func (s *SignIn) wipe() {
	if s != nil {
		for _, value := range s.Material {
			clear(value)
		}
	}
}

// lends reports whether the plugin is given a lease for each of its datasources.
func (h *Hub) lends(plugin string) bool { return h.signIns != nil && h.signIns.Lends(plugin) }

// form reads the form of the provider.
func (h *Hub) form(target configTarget) (*signals.Form, error) {
	var ask signals.ConfigureRequest
	ask.Settings = &signals.ReadSettings{}
	response, err := h.lookUp(target, ask)
	if err != nil {
		return nil, err
	}
	return response.Settings, nil
}

// formStands refuses a form that is not the one that was checked before a question: what a person was asked about is then not what would be done.
func (h *Hub) formStands(target configTarget, checked *signals.Form) error {
	form, err := h.form(target)
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(form, checked) {
		return NewError(ClassInvalid)
	}
	return nil
}

// typedAs refuses a datasource with no type of a form that has types, a sign-in with no slot to go to, and a slot with no sign-in of a provider that is
// given a lease per datasource. A slot of another provider is bound to its connection, not by the host here.
func typedAs(form *signals.Form, source *signals.Datasource, signIn *SignIn, lends bool) error {
	slot := source.CredentialSlot != ""
	if (len(form.Types) != 0 && source.Type == "") || (signIn != nil && !slot) || (signIn == nil && slot && lends) {
		return NewError(ClassInvalid)
	}
	return nil
}

func typeOf(form *signals.Form, id string) *signals.SourceType {
	for i := range form.Types {
		if form.Types[i].ID == id {
			return &form.Types[i]
		}
	}
	return nil
}

// named is the sign-in of a source as a question names it, once the slot is found to take it, and nil for a source with none. The revision is that of
// a saved one's secret.
func (h *Hub) named(ctx context.Context, plugin, slot string, signIn *SignIn) (*QuestionSignIn, uint64, error) {
	var out *QuestionSignIn
	switch {
	case signIn == nil:
		return out, 0, nil
	case signIn.Credential != "":
		saved, err := h.signIns.Saved(ctx, plugin, slot, signIn.Credential)
		if err != nil {
			return nil, 0, err
		}
		return &QuestionSignIn{Name: saved.Name, Typed: false, Type: saved.Type, Created: saved.Created}, saved.Revision, nil
	}
	if err := h.signIns.Typed(plugin, slot, signIn.Type, signIn.Material); err != nil {
		return nil, 0, err
	}
	return &QuestionSignIn{Name: signIn.Name, Typed: true, Type: "", Created: time.Time{}}, 0, nil
}

// signInStands refuses a saved sign-in whose secret is another than the one that was there before a question.
func (h *Hub) signInStands(ctx context.Context, plugin, slot string, signIn *SignIn, revision uint64) error {
	if signIn == nil || signIn.Credential == "" {
		return nil
	}
	saved, err := h.signIns.Saved(ctx, plugin, slot, signIn.Credential)
	if err == nil && saved.Revision != revision {
		err = NewError(ClassInvalid)
	}
	return err
}

// sourceQuestion is what a person is asked about a source that is not saved: every value, where it sends, and the sign-in.
func sourceQuestion(
	operation ConfigOperation, key access.Key, form *signals.Form, source *signals.Datasource, signIn *QuestionSignIn, names ConnectionNames,
) (ConfigQuestion, error) {
	named, ok := nameDestination(form, source)
	if !ok {
		return ConfigQuestion{}, NewError(ClassInvalid)
	}
	plugin, _, err := names(key)
	if err != nil {
		return ConfigQuestion{}, NewError(ClassNotFound)
	}
	// Only the URL of the source is an address: any other setting that holds one is a value like the rest, whatever its place among them.
	for i := range named.settings {
		setting := &named.settings[i]
		if !slices.ContainsFunc(form.Fields, func(f signals.SettingField) bool { return f.Name == setting.Name && f.Type == signals.SettingURL }) {
			setting.URL, setting.URLOrigins = false, nil
		}
	}
	var origin string
	if signIn != nil {
		if origin, err = sendsTo(form, source); err != nil {
			return ConfigQuestion{}, err
		}
	}
	return ConfigQuestion{
		Operation: operation, Plugin: key.Plugin, Connection: key.Connection, DatasourceID: "", Datasource: source.Name, Type: productOf(form, source.Type),
		Settings: named.settings, CredentialSlot: source.CredentialSlot, Origins: named.origins, Replaces: nil, Details: nil, Binding: nil,
		PluginName: plugin, SignIn: signIn, SendsTo: origin, Shares: nil, Subject: nil, Receiver: nil, Session: "", Fields: form.Fields,
	}, nil
}

// sendsTo is the one origin that the source's URL has.
func sendsTo(form *signals.Form, source *signals.Datasource) (string, error) {
	var origin string
	for _, value := range source.Values {
		isURL := slices.ContainsFunc(form.Fields, func(f signals.SettingField) bool { return f.Name == value.Name && f.Type == signals.SettingURL })
		if !isURL || value.Value == "" {
			continue
		}
		named, ok := originOf(value.Value)
		if !ok || origin != "" {
			return "", NewError(ClassInvalid)
		}
		origin = named
	}
	if origin == "" {
		return "", NewError(ClassInvalid)
	}
	return origin, nil
}

// TrySource tests a source that is not saved. With a sign-in, saved or typed, the hub makes a fresh id and opens a lease of that id and the slot for
// this one test, to the origin of the source's URL alone; only a provider that is given a lease for each datasource is sent one. A test of a saved
// sign-in is asked about as such, and a yes to it holds for [SignInYes] for the same window, connection, type, slot, sign-in and values. Every other
// test is put to a person, as a test of settings is.
func (h *Hub) TrySource(ctx context.Context, caller invocation.Principal, call SourceCall) (signals.TestResult, error) {
	ctx, end := startOp(ctx, "signals.source.try")
	// The span is ended however the call ends, and says a failure when a port panics.
	err := error(NewError(ClassFailed))
	defer end(&err)
	result, err := h.trySource(ctx, caller, call)
	return result, err
}

func (h *Hub) trySource(ctx context.Context, caller invocation.Principal, call SourceCall) (signals.TestResult, error) {
	var none signals.TestResult
	key := access.Key{Plugin: call.Plugin, Connection: call.Connection}
	if caller.Kind() != invocation.KindWindow || !h.policy.Permits(caller, key) {
		return none, denied()
	}
	if err := checkKey(key); err != nil {
		return none, err
	}
	source, signIn, err := drafted(call)
	if err != nil {
		return none, err
	}
	defer signIn.wipe()
	op, err := h.beginConfig(ctx, key)
	if err != nil {
		return none, err
	}
	defer h.endConfig(op)
	h.heldBy(op, caller, "")
	target, err := h.configTarget(op, caller, call.Current)
	if err != nil {
		return none, err
	}
	target.front = call.Front
	h.settle(target)
	form, origin, err := h.draftedTest(target, &source, signIn)
	if err != nil {
		return none, err
	}
	if refused := h.refusal(key.Plugin, source); refused != nil {
		return *refused, nil
	}
	named, revision, err := h.named(op.ctx, key.Plugin, source.CredentialSlot, signIn)
	if err != nil {
		return none, err
	}
	if err = h.askToTry(target, call, form, &source, signIn, named, revision, origin); err != nil {
		return none, err
	}
	if err = h.formStands(target, form); err != nil {
		return none, err
	}
	if err = h.signInStands(op.ctx, key.Plugin, source.CredentialSlot, signIn, revision); err != nil {
		return none, err
	}
	return h.tryOnce(target, form, source, signIn, origin)
}

// draftedTest reads the form and holds the source to it by the host's own run of its rules: the plugin's run of them is not believed. A source with a
// sign-in is given a fresh id, and answers the origin that the sign-in goes to.
func (h *Hub) draftedTest(target configTarget, source *signals.Datasource, signIn *SignIn) (*signals.Form, string, error) {
	form, err := h.form(target)
	if err != nil {
		return nil, "", err
	}
	if err = typedAs(form, source, signIn, h.lends(target.op.key.Plugin)); err != nil {
		return nil, "", err
	}
	if signIn == nil {
		if form.CheckTest(*source) != nil {
			return nil, "", NewError(ClassInvalid)
		}
		// A test with no sign-in names no slot: nothing is sent through one.
		source.CredentialSlot = ""
		return form, "", nil
	}
	if !h.lends(target.op.key.Plugin) {
		return nil, "", NewError(ClassUnsupported)
	}
	kind := typeOf(form, source.Type)
	switch {
	case kind == nil && len(form.Types) != 0:
		return nil, "", NewError(ClassInvalid)
	// A form with no types tries no sign-in.
	case kind == nil || !kind.TriesSignIn:
		return nil, "", NewError(ClassUnsupported)
	}
	source.ID = uuid.NewV4().String()
	if form.CheckSignInTest(*source) != nil || signalsplugin.CheckPins(*form, *source) != nil {
		return nil, "", NewError(ClassInvalid)
	}
	origin, err := sendsTo(form, source)
	return form, origin, err
}

// askToTry puts the test to a person, unless it is one of a saved sign-in that was allowed to go there lately, or one that the host's own form sends with no sign-in, or
// with one that was allowed to go to that address lately.
func (h *Hub) askToTry(
	target configTarget, call SourceCall, form *signals.Form, source *signals.Datasource, signIn *SignIn, named *QuestionSignIn, revision uint64, origin string,
) error {
	operation := ConfigTest
	saved := named != nil && !named.Typed
	var yes, sent allowanceKey
	var err error
	if target.front && named != nil {
		if sent, err = sentFor(target, source, signIn, revision, origin); err != nil {
			return err
		}
		if h.isAllowed(sent) {
			return h.mayAnswer(target)
		}
	}
	if saved {
		if yes, err = allowedFor(target.caller, target.op.key, source, signIn.Credential, revision); err != nil {
			return err
		}
		if h.isAllowed(yes) {
			return h.mayAnswer(target)
		}
		operation = ConfigSendSignIn
	}
	question, err := sourceQuestion(operation, target.op.key, form, source, named, call.Names)
	if err != nil {
		return err
	}
	if err = h.confirm(target, question, target.front && named == nil); err != nil {
		return err
	}
	if saved {
		h.allow(yes, target.op)
	}
	if target.front && named != nil {
		h.allow(sent, target.op)
	}
	return nil
}

// sentFor is what a yes to sending a sign-in from the host's own form was said of: the window, the connection, the product, the slot, the sign-in and the address it went to.
// Whatever else of the source is changed, the sign-in goes to nobody new.
func sentFor(target configTarget, source *signals.Datasource, signIn *SignIn, revision uint64, origin string) (allowanceKey, error) {
	sum := sha256.New()
	// A typed sign-in is told apart by all that was typed, each part with its length before it.
	for _, name := range slices.Sorted(maps.Keys(signIn.Material)) {
		fmt.Fprintf(sum, "%d:%s%d:", len(name), name, len(signIn.Material[name]))
		sum.Write(signIn.Material[name])
	}
	what, err := json.Marshal([]any{"sent", target.op.key.Plugin, target.op.key.Connection, source.Type, source.CredentialSlot, signIn.Credential, signIn.Type, revision, sum.Sum(nil), origin})
	if err != nil {
		return allowanceKey{}, NewError(ClassFailed)
	}
	return allowanceKey{caller: target.caller, what: sha256.Sum256(what)}, nil
}

// formSays reports whether the press on the host's own form is the yes of a datasource operation: it removes nothing, and no sign-in goes anywhere that it has not been
// allowed to. Whatever it cannot say of that is asked.
func (h *Hub) formSays(target configTarget, request signals.ConfigureRequest, question *ConfigQuestion) bool {
	switch {
	case request.Test != nil:
		// Values that are not saved name no slot, and a saved source is tried with what it holds, where it was saved to send it.
		return question.CredentialSlot == "" || request.Test.ByID()
	case request.Save == nil:
		return false
	case question.CredentialSlot == "":
		return true
	}
	replaced := question.Replaces
	if replaced == nil || replaced.SlotChanged || replaced.TypeChanged || replaced.Incomplete {
		return false
	}
	// A plugin of its own holds its sign-in itself, and may send it wherever any setting says: a destination need not be a URL. Only the built-ins are known to send to
	// their address alone.
	changed := func(setting QuestionSetting) bool { return setting.Changed }
	if !h.lends(target.op.key.Plugin) && (slices.ContainsFunc(question.Settings, changed) || slices.ContainsFunc(replaced.Settings, changed)) {
		return false
	}
	now, before := addressesOf(question.Settings), addressesOf(replaced.Settings)
	if len(now) != 1 {
		return false
	}
	return slices.Equal(now, before) || h.sentLately(target, request.Save, now[0])
}

// addressesOf are the origins that the settings which take a URL send to.
func addressesOf(settings []QuestionSetting) []string {
	var out []string
	for _, setting := range settings {
		out = append(out, setting.URLOrigins...)
	}
	slices.Sort(out)
	return out
}

// sentLately reports whether the sign-in that the datasource holds was allowed to go to the origin lately, as a test of the new address was.
func (h *Hub) sentLately(target configTarget, datasource *signals.Datasource, origin string) bool {
	plugin := target.op.key.Plugin
	if h.signIns == nil || !h.lends(plugin) {
		return false
	}
	id, err := h.signIns.Bound(target.op.ctx, plugin, datasource.ID, datasource.CredentialSlot)
	if err != nil || id == "" {
		return false
	}
	saved, err := h.signIns.Saved(target.op.ctx, plugin, datasource.CredentialSlot, id)
	if err != nil {
		return false
	}
	key, err := sentFor(target, datasource, &SignIn{Credential: id, Type: "", Name: "", Material: nil}, saved.Revision, origin)
	return err == nil && h.isAllowed(key)
}

// tryOnce sends the test, with the lease of its sign-in open for this call alone: it ends on return, when the time of the call is up, and when the
// plugin, the connection or the window is retired.
func (h *Hub) tryOnce(
	target configTarget, form *signals.Form, source signals.Datasource, signIn *SignIn, origin string,
) (signals.TestResult, error) {
	var none signals.TestResult
	over, cancel := context.WithTimeout(target.op.ctx, RowsDeadline+DeadlineGrace)
	defer cancel()
	if signIn != nil {
		end, err := h.signIns.Lend(
			target.op.key.Plugin, source.ID, source.CredentialSlot, origin, signIn.Credential, signIn.Type, signIn.Material)
		if err != nil {
			return none, err
		}
		end = sync.OnceFunc(end)
		defer end()
		defer context.AfterFunc(over, end)()
	}
	response, err := h.send(target, signals.ConfigureRequest{
		Connection: target.op.key.Connection, Deadline: RowsDeadline, Settings: nil, List: nil, Save: nil, Delete: nil, Test: &source,
		Discover: nil, Preview: nil,
	})
	switch {
	case err != nil:
		return none, err
	case errors.Is(over.Err(), context.DeadlineExceeded):
		return none, NewError(ClassDeadline)
	}
	result, err := vetted(form, source, response.Test, false)
	if err != nil {
		return none, err
	}
	return result, h.mayAnswer(target)
}

// vetted is the answer of a test as the host passes it on: its issues name fields of the form, what it offers is of a field of the tested type that is
// no URL and reads as no credential, and a saved source with no slot says nothing of a sign-in.
func vetted(form *signals.Form, tested signals.Datasource, answered *signals.TestResult, saved bool) (signals.TestResult, error) {
	var none signals.TestResult
	var response signals.ConfigureResponse
	response.Test = answered
	response, err := form.Conform(response)
	if err != nil {
		return none, NewError(ClassFailed)
	}
	out := *response.Test
	if out.Choices != nil {
		offered := form.Offered(tested.Type, *out.Choices)
		if offered != nil {
			count := len(offered.Choices)
			offered.Choices = slices.DeleteFunc(offered.Choices, func(c signals.TestChoice) bool { return looksSecret(c.Value) || looksSecret(c.Name) })
			offered.More = offered.More || len(offered.Choices) != count
		}
		out.Choices = offered
	}
	if saved && tested.CredentialSlot == "" {
		out.Checks = withoutSignIn(out.Checks)
	}
	return out, nil
}

func withoutSignIn(checks []signals.TestCheck) []signals.TestCheck {
	return slices.DeleteFunc(slices.Clone(checks), func(c signals.TestCheck) bool { return c.Step == signals.CheckSignedIn })
}

// vettedByHub is [vetted] for a test that [Hub.Configure] sent. The type and the slot of a saved datasource are those that its plugin lists it with;
// where they cannot be read, nothing is offered and nothing is said of a sign-in.
func (h *Hub) vettedByHub(target configTarget, tested signals.Datasource, answered *signals.TestResult) (*signals.TestResult, error) {
	form, err := h.form(target)
	if err != nil {
		return nil, err
	}
	of, saved := tested, tested.ByID()
	if saved {
		if of, _, err = h.listed(target, tested.ID); err != nil {
			unknown := *answered
			unknown.Choices, unknown.Checks = nil, withoutSignIn(unknown.Checks)
			of, answered = signals.Datasource{ID: tested.ID, Name: "", Values: nil, CredentialSlot: "", Type: ""}, &unknown
		}
	}
	out, err := vetted(form, of, answered, saved)
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// heldBy says whose window an operation is, and which datasource it sets up.
func (h *Hub) heldBy(op *configOp, caller invocation.Principal, setsUp string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	op.caller, op.setsUp = caller, setsUp
}

// settingUp is the operation that sets the datasource up, and nil for none.
func (h *Hub) settingUp(datasource string) *configOp {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, op := range h.configuring {
		if datasource != "" && op.setsUp == datasource {
			return op
		}
	}
	return nil
}

// making is one set-up, after its yes.
type making struct {
	target   configTarget
	owed     setup
	source   signals.Datasource
	signIn   *SignIn
	bindings []Binding
	fence    uint64
	// unsure is set when the plugin did not say whether it saved the datasource.
	unsure bool
	// hosts is where the source sends, as a person is told it once it is set up.
	hosts string
}

// SetUpSource saves a source, binds its sign-in and shares it with connections, after one question about all of it: all or none. What is to be undone
// is written down before the first of them is made, and is taken off once the sharing is saved, so that a host that stops in between removes what
// was made when it starts again. The plugin's own datasource waits for its plugin, and until then is not shown, not offered and not
// leased. A failure after the yes is [ErrNotSetUp].
func (h *Hub) SetUpSource(ctx context.Context, caller invocation.Principal, call SetUpCall) (signals.Datasource, error) {
	ctx, end := startOp(ctx, "signals.source.setup")
	// The span is ended however the call ends, and says a failure when a port panics.
	err := error(NewError(ClassFailed))
	defer end(&err)
	made, err := h.setUpSource(ctx, caller, call)
	return made, err
}

// setUpBindings are the bindings of a set-up, which name the datasource that it makes.
func setUpBindings(provider access.Key, datasource string, shares []Share) ([]Binding, []access.Key, error) {
	if len(shares) > MaxBindings {
		return nil, nil, NewError(ClassTooLarge)
	}
	var bindings []Binding
	var subjects []access.Key
	for _, share := range shares {
		values := slices.Clone(share.Values)
		slices.SortFunc(values, func(a, b BindingValue) int { return strings.Compare(a.Name, b.Name) })
		binding := Binding{Subject: share.Subject, Provider: provider, Datasource: datasource, Values: values}
		if !binding.valid() || holdsCredential(values) || slices.Contains(subjects, share.Subject) {
			return nil, nil, NewError(ClassInvalid)
		}
		bindings, subjects = append(bindings, binding), append(subjects, share.Subject)
	}
	return bindings, subjects, nil
}

func (h *Hub) setUpSource(ctx context.Context, caller invocation.Principal, call SetUpCall) (signals.Datasource, error) {
	var none signals.Datasource
	key := access.Key{Plugin: call.Plugin, Connection: call.Connection}
	// Taken before the caller is admitted: what is erased from here on is not saved.
	var fence uint64
	if h.saved != nil {
		fence = h.saved.fence()
	}
	others := make([]access.Key, 0, len(call.Share))
	for _, share := range call.Share {
		others = append(others, share.Subject)
	}
	if err := h.routesFor(caller, key, others...); err != nil {
		return none, err
	}
	if err := checkKey(key); err != nil {
		return none, err
	}
	source, signIn, err := drafted(call.SourceCall)
	if err != nil {
		return none, err
	}
	defer signIn.wipe()
	// The id is the hub's: no window says which datasource is written, or removed when the set-up fails.
	source.ID = uuid.NewV4().String()
	bindings, subjects, err := setUpBindings(key, source.ID, call.Share)
	if err != nil {
		return none, err
	}
	// Nothing succeeds while the store is behind.
	if err = h.saved.persist(); err != nil {
		return none, err
	}
	op, err := h.beginConfig(ctx, key, subjects...)
	if err != nil {
		return none, err
	}
	defer h.endConfig(op)
	h.heldBy(op, caller, source.ID)
	target, err := h.configTarget(op, caller, call.Current)
	if err != nil {
		return none, err
	}
	target.front = call.Front
	h.settle(target)
	work := &making{
		target: target, owed: setup{provider: key, datasource: source.ID, credential: ""}, source: source, signIn: signIn,
		bindings: bindings, fence: fence, unsure: false, hosts: "",
	}
	if err = h.askToSetUp(work, call); err != nil {
		return none, err
	}
	if signIn != nil && signIn.Credential == "" {
		if work.owed.credential, err = h.signIns.NewID(op.ctx); err != nil {
			return none, err
		}
	}
	if err = h.saved.begin(fence, work.owed); err != nil {
		return none, err
	}
	saved, err := h.make(work)
	if err != nil {
		h.undo(target, work.owed, work.unsure)
		return none, &Error{Class: ClassOf(err), cause: ErrNotSetUp}
	}
	// What was described while the set-up ran left the datasource out.
	h.retireExcept(key.Plugin, key.Connection, op, source.ID)
	for _, subject := range subjects {
		h.retireExcept(subject.Plugin, subject.Connection, op, "")
	}
	if call.Changed != nil {
		call.Changed(SourceChange{Added: true, Name: saved.Name, Address: work.hosts})
	}
	return saved, nil
}

// askToSetUp holds the source to the form and puts all of the set-up to a person, and then asks again everything that let it be put.
func (h *Hub) askToSetUp(work *making, call SetUpCall) error {
	target, source := work.target, &work.source
	form, err := h.form(target)
	if err != nil {
		return err
	}
	if err = typedAs(form, source, work.signIn, h.lends(target.op.key.Plugin)); err != nil {
		return err
	}
	if work.signIn != nil && !h.lends(target.op.key.Plugin) {
		return NewError(ClassUnsupported)
	}
	if form.CheckSave(*source) != nil || signalsplugin.CheckPins(*form, *source) != nil ||
		(source.CredentialSlot != "" && lacksURL(form, source)) || h.refusal(target.op.key.Plugin, *source) != nil {
		return NewError(ClassInvalid)
	}
	// What a failed set-up removes is what it made: an id that the plugin has already is not one to make.
	var list signals.ConfigureRequest
	list.List = &signals.ListDatasources{}
	held, err := h.lookUp(target, list)
	if err != nil {
		return err
	}
	if slices.ContainsFunc(held.List.Datasources, func(d signals.Datasource) bool { return d.ID == source.ID }) {
		return NewError(ClassFailed)
	}
	named, revision, err := h.named(target.op.ctx, target.op.key.Plugin, source.CredentialSlot, work.signIn)
	if err != nil {
		return err
	}
	question, err := sourceQuestion(ConfigSetUp, target.op.key, form, source, named, call.Names)
	if err != nil {
		return err
	}
	if question.Shares, err = h.shareQuestions(target, work.bindings, call.Names); err != nil {
		return err
	}
	work.hosts = hostsOf(addressesOf(question.Settings))
	// The form's press says the whole of a set-up that sends no sign-in, and of one whose sign-in was allowed to go there, as its test was.
	said := target.front && work.signIn == nil && source.CredentialSlot == ""
	var sent allowanceKey
	if target.front && work.signIn != nil {
		var origin string
		if origin, err = sendsTo(form, source); err != nil {
			return err
		}
		if sent, err = sentFor(target, source, work.signIn, revision, origin); err != nil {
			return err
		}
		said = h.isAllowed(sent)
	}
	if err = h.confirm(target, question, said); err != nil {
		return err
	}
	// Only a yes that was just said is remembered: what an earlier one allowed does not lengthen it.
	if target.front && work.signIn != nil && !said {
		h.allow(sent, target.op)
	}
	for _, binding := range work.bindings {
		if !h.policy.Permits(target.caller, binding.Subject) {
			return denied()
		}
	}
	if err = h.formStands(target, form); err != nil {
		return err
	}
	return h.signInStands(target.op.ctx, target.op.key.Plugin, source.CredentialSlot, work.signIn, revision)
}

// shareQuestions say of each connection that the source is shared with who it is, and what its sharing changes.
func (h *Hub) shareQuestions(target configTarget, bindings []Binding, names ConnectionNames) ([]BindingQuestion, error) {
	set, _ := h.saved.current()
	named := func(key access.Key) (NamedConnection, error) {
		plugin, connection, err := names(key)
		if err != nil {
			return NamedConnection{}, NewError(ClassNotFound)
		}
		return NamedConnection{Plugin: key.Plugin, PluginName: plugin, Connection: key.Connection, ConnectionName: connection}, nil
	}
	var out []BindingQuestion
	var datasources map[string]string
	for _, binding := range bindings {
		if _, found := h.providers.Provider(binding.Subject.Plugin); !found {
			return nil, &Error{Class: ClassUnsupported, cause: ErrNoSignals}
		}
		if _, err := set.holds(binding); err != nil {
			return nil, err
		}
		about, err := named(binding.Subject)
		if err != nil {
			return nil, err
		}
		told, err := named(binding.Provider)
		if err != nil {
			return nil, err
		}
		share := BindingQuestion{About: about, Told: told, Values: slices.Clone(binding.Values), Replaces: nil, Wide: nil, Kept: nil, Names: nil}
		share.Replaces, share.Wide, share.Kept = set.replaced(binding)
		if len(share.Kept) != 0 && datasources == nil {
			datasources = h.datasourceNames(target)
		}
		share.Names = datasources
		out = append(out, share)
	}
	return out, nil
}

// make does the parts of a set-up, in the order that they can be undone in: the typed sign-in, the datasource, its binding, and last the sharing,
// in the write that takes the set-up off what is owed.
func (h *Hub) make(work *making) (signals.Datasource, error) {
	var none signals.Datasource
	target, op := work.target, work.target.op
	bound := ""
	if work.signIn != nil {
		bound = work.signIn.Credential
		if work.owed.credential != "" {
			bound = work.owed.credential
			if err := h.signIns.Keep(op.ctx, bound, work.signIn.Type, work.signIn.Name, work.signIn.Material); err != nil {
				return none, err
			}
		}
	}
	if err := h.configGone(op); err != nil {
		return none, err
	}
	var save signals.ConfigureRequest
	save.Save = &work.source
	save.Connection, save.Deadline = op.key.Connection, RowsDeadline
	response, err := h.send(target, save)
	if err != nil {
		work.unsure = !refusedUnrun(err)
		return none, err
	}
	if bound != "" {
		if err = h.signIns.Bind(op.ctx, op.key.Plugin, work.source.ID, work.source.CredentialSlot, bound); err != nil {
			return none, err
		}
	}
	if err = h.mayAnswer(target); err != nil {
		return none, err
	}
	if err = h.saved.finish(work.fence, work.owed, work.bindings); err != nil {
		return none, err
	}
	return *response.Saved, nil
}

// forgetSignIn removes the binding and the typed sign-in of a set-up, which needs no plugin.
func (h *Hub) forgetSignIn(ctx context.Context, owed setup) error {
	if h.signIns != nil {
		h.signIns.Unbind(ctx, owed.provider.Plugin, owed.datasource)
	}
	switch {
	case owed.credential == "":
		return nil
	case h.signIns == nil:
		return NewError(ClassUnavailable)
	}
	return h.signIns.Discard(ctx, owed.credential)
}

// undo removes what a set-up made: what it keeps is the id of the datasource and of the typed sign-in, which the hub made, so nothing that was there
// before is touched. It takes the set-up off what is owed once nothing of it is left; one whose save the plugin did not answer for is kept, and
// removed once more later, since the save may still land. A removal that fails ends nothing that runs.
func (h *Hub) undo(target configTarget, owed setup, unsure bool) {
	op := target.op
	// A set-up that is undone because it was retired or given up is undone all the same.
	ctx := context.WithoutCancel(op.ctx)
	forgot := h.forgetSignIn(ctx, owed)
	ctx, cancel := context.WithTimeout(ctx, RowsDeadline)
	defer cancel()
	var remove signals.ConfigureRequest
	remove.Connection, remove.Deadline, remove.Delete = op.key.Connection, RowsDeadline, &signals.DeleteDatasource{ID: owed.datasource}
	_, err := target.settings.Configure(ctx, remove)
	if err == nil {
		h.retireExcept(op.key.Plugin, op.key.Connection, op, owed.datasource)
	}
	if forgot != nil || unsure || (err != nil && ProviderClassOf(err) != ClassNotFound) {
		return
	}
	// A store that cannot be written keeps it, and it is removed again, which changes nothing.
	_ = h.saved.drop(owed)
}

// settle removes what is left of the set-ups of the connection that did not finish. The caller holds the connection's operation, which a set-up holds
// while it runs, so none of them is running. A datasource that the plugin does not list is not removed again: there is nothing to remove, and a
// removal ends what runs on the connection.
func (h *Hub) settle(target configTarget) {
	if h.saved == nil {
		return
	}
	for _, left := range h.saved.setupsOf(target.op.key) {
		if _, _, err := h.listed(target, left.datasource); ClassOf(err) != ClassNotFound {
			h.undo(target, left, false)
		} else if h.forgetSignIn(context.WithoutCancel(target.op.ctx), left) == nil {
			_ = h.saved.drop(left)
		}
	}
}

// eraseSetups removes what the set-ups of an uninstalled plugin left: their datasources went with the plugin.
func (h *Hub) eraseSetups(plugin string) error {
	if h.saved == nil {
		return nil
	}
	var failed error
	for _, left := range h.saved.unfinishedSetups() {
		if left.provider.Plugin != plugin {
			continue
		}
		if err := h.forgetSignIn(context.Background(), left); err != nil {
			failed = errors.Join(failed, err)
			continue
		}
		failed = errors.Join(failed, h.saved.drop(left))
	}
	return failed
}

// withheld leaves out of a catalog what is of a datasource that is not finished.
func (h *Hub) withheld(plugin string, catalog *signals.Catalog) {
	if h.saved == nil || !h.saved.anyUnfinished() {
		return
	}
	catalog.Descriptors = slices.DeleteFunc(catalog.Descriptors, func(d signals.Descriptor) bool {
		return h.unfinished(plugin, d.Source.DatasourceUID)
	})
	catalog.Evaluators = slices.DeleteFunc(catalog.Evaluators, func(e signals.Evaluator) bool {
		return h.unfinished(plugin, e.Source.DatasourceUID)
	})
}

// Refusal is what a built-in refuses of a source of the connection as it is typed, and nil for nothing: the same check that a test, a save and a set-up make. It asks
// no person, no provider and no network, for a page to say it at the field.
func (h *Hub) Refusal(caller invocation.Principal, connection access.Key, source signals.Datasource) (*signals.TestResult, error) {
	if caller.Kind() != invocation.KindWindow || !h.policy.Permits(caller, connection) {
		return nil, denied()
	}
	return h.refusal(connection.Plugin, source), nil
}
