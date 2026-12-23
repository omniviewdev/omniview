package signals

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

// The saved routes are what a person chose about the signals of a connection: which other plugins are told of its resources (bindings), and which source serves a
// signal that two claim (preferences). Both name connections by their ids, as the access rules do, so a connection that is renamed keeps them and one that is made
// again under the same id has them.

const (
	// MaxBindingsPerConnection is the most bindings of one connection's resources.
	MaxBindingsPerConnection = 8
	// MaxBindings is the most bindings in all.
	MaxBindings = 256
	// MaxPreferences is the most preferences.
	MaxPreferences = 1024
	// MaxSavedBytes is the most bytes of a saved document, which is checked before it is decoded.
	MaxSavedBytes = 256 << 10
)

// The documents of the saved routes, by the names that they are stored under.
const (
	routesDocument = "routes"
	// erasedDocument names the plugins whose erasure is owed: they were removed while the routes could not be read.
	erasedDocument = "erased"
	savedVersion   = 1
)

var errSavedUnreadable = errors.New("signals: the saved routes could not be read")

// Binding lets the provider's connection answer for the resources of the subject's, and so be told of them.
type Binding struct {
	Subject, Provider access.Key
	// Datasource is the datasource of the provider's connection that the person named, and empty for none. The provider is told of the resources whichever it reads.
	Datasource string
}

// Preference is the source that serves a signal of the subject's connection when more than one claims it. A preference with no source is none.
type Preference struct {
	Subject    access.Key
	Signal     string
	Source     access.Key
	Datasource string
}

// SavedStore keeps the saved documents. A document that was never saved is nil and no error, and one of more than limit bytes is an error.
type SavedStore interface {
	Load(name string, limit int) ([]byte, error)
	Save(name string, document []byte) error
}

// Saved holds the bindings and preferences in memory, over the store that keeps them. Its reads, which the hub makes for every read of signals, do no I/O.
//
// A document that cannot be read gives no bindings and no preferences, is reported by [NewSaved] and is never written over.
type Saved struct {
	store SavedStore
	// write is held across each change, the store's write included, so that changes are saved in the order that they are made.
	write sync.Mutex
	// mu guards what is below, and is never held across the store.
	mu      sync.RWMutex
	set     routeSet
	damaged bool
}

type routeSet struct {
	bindings    []Binding
	preferences []Preference
}

func (s routeSet) clone() routeSet {
	return routeSet{bindings: slices.Clone(s.bindings), preferences: slices.Clone(s.preferences)}
}

// without is the set with every record that names the plugin, on either side, left out, and the connections that lost one.
func (s routeSet) without(plugins []string) (routeSet, []access.Key) {
	named := func(keys ...access.Key) bool {
		return slices.ContainsFunc(keys, func(key access.Key) bool { return slices.Contains(plugins, key.Plugin) })
	}
	var lost []access.Key
	drop := func(subject, other access.Key) bool {
		if !named(subject, other) {
			return false
		}
		if !slices.Contains(lost, subject) {
			lost = append(lost, subject)
		}
		return true
	}
	out := s.clone()
	out.bindings = slices.DeleteFunc(out.bindings, func(b Binding) bool { return drop(b.Subject, b.Provider) })
	out.preferences = slices.DeleteFunc(out.preferences, func(p Preference) bool { return drop(p.Subject, p.Source) })
	return out, lost
}

type documentKey struct {
	Plugin     string `json:"plugin"`
	Connection string `json:"connection"`
}

type documentBinding struct {
	About      documentKey `json:"about"`
	Datasource string      `json:"datasource"`
	Told       documentKey `json:"told"`
}

type documentPreference struct {
	About      documentKey `json:"about"`
	Signal     string      `json:"signal"`
	Datasource string      `json:"datasource"`
	Source     documentKey `json:"source"`
}

type routesJSON struct {
	Version     int                  `json:"version"`
	Bindings    []documentBinding    `json:"bindings"`
	Preferences []documentPreference `json:"preferences"`
}

type erasedJSON struct {
	Version int      `json:"version"`
	Plugins []string `json:"plugins"`
}

// NewSaved reads the saved routes. It always answers a usable value: an error says that a document could not be read, or that an erasure that was owed could not be
// saved, and is the host's to report.
func NewSaved(store SavedStore) (*Saved, error) {
	s := &Saved{store: store, write: sync.Mutex{}, mu: sync.RWMutex{}, set: routeSet{bindings: nil, preferences: nil}, damaged: false}
	set, err := s.loadRoutes()
	var owed []string
	if err == nil {
		owed, err = s.loadErased()
	}
	switch {
	case err != nil:
		s.damaged = true
		return s, err
	case len(owed) == 0:
		s.set = set
		return s, nil
	}
	s.set, _ = set.without(owed)
	if err = s.save(s.set); err != nil {
		return s, err
	}
	return s, s.saveErased(nil)
}

// decodeExact reads a document that is exactly what the host writes: anything else, a member that it does not know or knows twice among it, is damage.
func decodeExact(document []byte, out any) error {
	if err := json.Unmarshal(document, out); err != nil {
		return errSavedUnreadable
	}
	written, err := json.Marshal(out)
	if err != nil || !bytes.Equal(written, document) {
		return errSavedUnreadable
	}
	return nil
}

func (s *Saved) load(name string) ([]byte, error) {
	document, err := s.store.Load(name, MaxSavedBytes)
	if err != nil || len(document) > MaxSavedBytes {
		return nil, errSavedUnreadable
	}
	return document, nil
}

func (s *Saved) loadRoutes() (routeSet, error) {
	var set routeSet
	document, err := s.load(routesDocument)
	if err != nil || document == nil {
		return set, err
	}
	var in routesJSON
	if err = decodeExact(document, &in); err != nil {
		return set, err
	}
	if in.Version != savedVersion || len(in.Bindings) > MaxBindings || len(in.Preferences) > MaxPreferences {
		return set, errSavedUnreadable
	}
	for _, b := range in.Bindings {
		binding := Binding{Subject: access.Key(b.About), Provider: access.Key(b.Told), Datasource: b.Datasource}
		if !binding.valid() || slices.Contains(set.bindings, binding) || boundTo(set.bindings, binding.Subject) == MaxBindingsPerConnection {
			return routeSet{bindings: nil, preferences: nil}, errSavedUnreadable
		}
		set.bindings = append(set.bindings, binding)
	}
	for _, p := range in.Preferences {
		preference := Preference{Subject: access.Key(p.About), Signal: p.Signal, Source: access.Key(p.Source), Datasource: p.Datasource}
		if !preference.valid() || slices.ContainsFunc(set.preferences, preference.sameSignal) {
			return routeSet{bindings: nil, preferences: nil}, errSavedUnreadable
		}
		set.preferences = append(set.preferences, preference)
	}
	return set, nil
}

func (s *Saved) loadErased() ([]string, error) {
	document, err := s.load(erasedDocument)
	if err != nil || document == nil {
		return nil, err
	}
	var in erasedJSON
	if err = decodeExact(document, &in); err != nil {
		return nil, err
	}
	if in.Version != savedVersion {
		return nil, errSavedUnreadable
	}
	return in.Plugins, nil
}

func (s *Saved) saveErased(plugins []string) error {
	return s.write1(erasedDocument, erasedJSON{Version: savedVersion, Plugins: plugins})
}

func (s *Saved) save(set routeSet) error {
	out := routesJSON{Version: savedVersion, Bindings: nil, Preferences: nil}
	for _, b := range set.bindings {
		out.Bindings = append(out.Bindings, documentBinding{About: documentKey(b.Subject), Datasource: b.Datasource, Told: documentKey(b.Provider)})
	}
	for _, p := range set.preferences {
		out.Preferences = append(out.Preferences, documentPreference{
			About: documentKey(p.Subject), Signal: p.Signal, Datasource: p.Datasource, Source: documentKey(p.Source),
		})
	}
	return s.write1(routesDocument, out)
}

// write1 encodes and saves one document. One that would be too long to read back is not saved.
func (s *Saved) write1(name string, value any) error {
	document, err := json.Marshal(value)
	if err != nil {
		return NewError(ClassFailed)
	}
	if len(document) > MaxSavedBytes {
		return NewError(ClassTooLarge)
	}
	if err = s.store.Save(name, document); err != nil {
		return NewError(ClassFailed)
	}
	return nil
}

// savedID reports whether a text can be an id that is saved: bounded, and with no character that is not seen.
func savedID(id string, limit int) bool {
	return id != "" && len(id) <= limit && utf8.ValidString(id) &&
		!strings.ContainsFunc(id, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) })
}

func savedKey(key access.Key) bool {
	return savedID(key.Plugin, signals.MaxIDBytes) && savedID(key.Connection, signals.MaxIDBytes)
}

func (b Binding) valid() bool {
	return savedKey(b.Subject) && savedKey(b.Provider) && b.Subject != b.Provider &&
		(b.Datasource == "" || savedID(b.Datasource, signals.MaxDatasourceIDBytes))
}

func (p Preference) valid() bool {
	return savedKey(p.Subject) && savedKey(p.Source) && savedID(p.Signal, signals.MaxNameBytes) &&
		(p.Datasource == "" || savedID(p.Datasource, signals.MaxDatasourceIDBytes))
}

func (p Preference) sameSignal(other Preference) bool {
	return p.Subject == other.Subject && p.Signal == other.Signal
}

func boundTo(bindings []Binding, subject access.Key) int {
	n := 0
	for _, b := range bindings {
		if b.Subject == subject {
			n++
		}
	}
	return n
}

// Sources are the connections that are bound to the subject's, each once. The hub asks its rules of each.
func (s *Saved) Sources(subject access.Key) []access.Key {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var out []access.Key
	for _, b := range s.set.bindings {
		if b.Subject == subject && !slices.Contains(out, b.Provider) {
			out = append(out, b.Provider)
		}
	}
	return out
}

// Bindings are the bindings of the subject's connection. It asks no rules: a caller of the host's own.
func (s *Saved) Bindings(subject access.Key) []Binding {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var out []Binding
	for _, b := range s.set.bindings {
		if b.Subject == subject {
			out = append(out, b)
		}
	}
	return out
}

func (s *Saved) preferences(subject access.Key) []Preference {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var out []Preference
	for _, p := range s.set.preferences {
		if p.Subject == subject {
			out = append(out, p)
		}
	}
	return out
}

// Prefer answers the candidate that the person's preference names, and none when there is no preference or its source is not among them.
func (s *Saved) Prefer(subject access.Key, signal string, candidates []signals.Source) int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	at := slices.IndexFunc(s.set.preferences, Preference{Subject: subject, Signal: signal, Source: access.Key{Plugin: "", Connection: ""}, Datasource: ""}.sameSignal)
	if at < 0 {
		return -1
	}
	chosen := s.set.preferences[at]
	return slices.IndexFunc(candidates, func(c signals.Source) bool {
		return c.PluginID == chosen.Source.Plugin && c.ConnectionID == chosen.Source.Connection && c.DatasourceUID == chosen.Datasource
	})
}

func (s *Saved) current() (routeSet, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.set, s.damaged
}

func (s *Saved) apply(set routeSet) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.set = set
}

// holds reports whether the binding is saved, and otherwise whether there is room for it.
func (s routeSet) holds(binding Binding) (bool, error) {
	if slices.Contains(s.bindings, binding) {
		return true, nil
	}
	if len(s.bindings) >= MaxBindings || boundTo(s.bindings, binding.Subject) >= MaxBindingsPerConnection {
		return false, NewError(ClassTooLarge)
	}
	return false, nil
}

// add saves a binding and then has it serve. still is asked with the change held, so that an erasure that comes after it removes what this adds.
func (s *Saved) add(binding Binding, still func() error) error {
	s.write.Lock()
	defer s.write.Unlock()
	if err := still(); err != nil {
		return err
	}
	set, damaged := s.current()
	if damaged {
		return NewError(ClassFailed)
	}
	held, err := set.holds(binding)
	if held || err != nil {
		return err
	}
	next := set.clone()
	next.bindings = append(next.bindings, binding)
	if err = s.save(next); err != nil {
		return err
	}
	s.apply(next)
	return nil
}

// remove stops the binding first and saves that it did, so that it stops also when it cannot be saved. It answers whether the binding was there.
func (s *Saved) remove(binding Binding) (bool, error) {
	s.write.Lock()
	defer s.write.Unlock()
	set, damaged := s.current()
	if damaged {
		return false, NewError(ClassFailed)
	}
	at := slices.Index(set.bindings, binding)
	if at < 0 {
		return false, nil
	}
	next := set.clone()
	next.bindings = slices.Delete(next.bindings, at, at+1)
	s.apply(next)
	return true, s.save(next)
}

// prefer saves a preference, or with no source removes that of the signal. It answers whether anything changed.
func (s *Saved) prefer(preference Preference) (bool, error) {
	s.write.Lock()
	defer s.write.Unlock()
	set, damaged := s.current()
	if damaged {
		return false, NewError(ClassFailed)
	}
	next := set.clone()
	at := slices.IndexFunc(next.preferences, preference.sameSignal)
	switch {
	case preference.Source == (access.Key{Plugin: "", Connection: ""}):
		if at < 0 {
			return false, nil
		}
		next.preferences = slices.Delete(next.preferences, at, at+1)
	case at >= 0:
		if next.preferences[at] == preference {
			return false, nil
		}
		next.preferences[at] = preference
	case len(next.preferences) >= MaxPreferences:
		return false, NewError(ClassTooLarge)
	default:
		next.preferences = append(next.preferences, preference)
	}
	if err := s.save(next); err != nil {
		return false, err
	}
	s.apply(next)
	return true, nil
}

// erase removes every record that names the plugin, and answers the connections that lost one. While the routes cannot be read, it saves that the erasure is owed.
func (s *Saved) erase(plugin string) ([]access.Key, error) {
	s.write.Lock()
	defer s.write.Unlock()
	set, damaged := s.current()
	if damaged {
		owed, err := s.loadErased()
		if err != nil {
			return nil, err
		}
		if slices.Contains(owed, plugin) {
			return nil, nil
		}
		return nil, s.saveErased(append(owed, plugin))
	}
	next, lost := set.without([]string{plugin})
	if len(lost) == 0 {
		return nil, nil
	}
	s.apply(next)
	return lost, s.save(next)
}

// ConnectionNames are the names that a person knows a connection and its plugin by. It fails for a connection that there is not.
type ConnectionNames func(key access.Key) (plugin, connection string, err error)

// BindCall is one binding that a window asks for.
type BindCall struct {
	Binding Binding
	Names   ConnectionNames
	// Current says whether the window is still the one that called, which is asked after the person has answered.
	Current func() error
}

// routesFor admits a window that reads or changes the saved routes of the subject's connection, and of the others that it names.
func (h *Hub) routesFor(caller invocation.Principal, subject access.Key, others ...access.Key) error {
	if caller.Kind() != invocation.KindWindow || !h.policy.Permits(caller, subject) {
		return denied()
	}
	for _, key := range others {
		if !h.policy.Permits(caller, key) {
			return denied()
		}
	}
	if h.saved == nil {
		return NewError(ClassUnsupported)
	}
	if _, damaged := h.saved.current(); damaged {
		return NewError(ClassFailed)
	}
	return nil
}

// AddBinding binds a provider's connection to the subject's, after a person has allowed it: the provider is told of the subject's resources from then on. The rules are
// asked of both connections, and again after the answer. A binding that is saved already is not asked again. The provider's plugin must have a signals provider, and
// the datasource, when one is named, must be one that it lists.
func (h *Hub) AddBinding(ctx context.Context, caller invocation.Principal, call BindCall) error {
	ctx, end := startOp(ctx, "signals.bind")
	// The span is ended however the call ends, and says a failure when a port panics.
	err := error(NewError(ClassFailed))
	defer end(&err)
	err = h.addBinding(ctx, caller, call)
	return err
}

func (h *Hub) addBinding(ctx context.Context, caller invocation.Principal, call BindCall) error {
	binding := call.Binding
	if err := h.routesFor(caller, binding.Subject, binding.Provider); err != nil {
		return err
	}
	if !binding.valid() || call.Names == nil || call.Current == nil {
		return NewError(ClassInvalid)
	}
	set, _ := h.saved.current()
	if held, err := set.holds(binding); held || err != nil {
		return err
	}
	// Both connections are taken, so that a retirement of either ends the question.
	op, err := h.beginConfig(ctx, binding.Provider, binding.Subject)
	if err != nil {
		return err
	}
	defer h.endConfig(op)
	target, question, err := h.bindingQuestion(op, caller, call)
	if err != nil {
		return err
	}
	if err = h.confirm(target, question); err != nil {
		return err
	}
	if !h.policy.Permits(caller, binding.Subject) {
		return denied()
	}
	if err = h.saved.add(binding, func() error { return h.configGone(op) }); err != nil {
		return err
	}
	h.Retire(binding.Subject.Plugin, binding.Subject.Connection)
	return nil
}

// bindingQuestion is what the person is asked about a binding: both sides by the names that they are known by, and the datasource that the provider lists.
func (h *Hub) bindingQuestion(op *configOp, caller invocation.Principal, call BindCall) (configTarget, ConfigQuestion, error) {
	binding := call.Binding
	question := ConfigQuestion{
		Operation: ConfigBind, Plugin: binding.Provider.Plugin, Connection: binding.Provider.Connection, DatasourceID: binding.Datasource, Datasource: "",
		Settings: nil, CredentialSlot: "", Origins: nil, Replaces: nil, Details: nil, Binding: nil,
	}
	target := configTarget{op: op, caller: caller, current: call.Current, provider: nil, settings: nil}
	named := func(key access.Key) (NamedConnection, error) {
		plugin, connection, err := call.Names(key)
		if err != nil {
			return NamedConnection{Plugin: "", PluginName: "", Connection: "", ConnectionName: ""}, NewError(ClassNotFound)
		}
		return NamedConnection{Plugin: key.Plugin, PluginName: plugin, Connection: key.Connection, ConnectionName: connection}, nil
	}
	about, err := named(binding.Subject)
	if err != nil {
		return target, question, err
	}
	told, err := named(binding.Provider)
	if err != nil {
		return target, question, err
	}
	question.Binding = &BindingQuestion{About: about, Told: told}
	provider, found := h.providers.Provider(binding.Provider.Plugin)
	if !found || provider == nil {
		return target, question, NewError(ClassUnavailable)
	}
	target.provider = provider
	if binding.Datasource == "" {
		return target, question, nil
	}
	settings, ok := provider.(signals.Configurer)
	if !ok {
		return target, question, NewError(ClassUnsupported)
	}
	target.settings = settings
	held, _, err := h.listed(target, binding.Datasource)
	question.Datasource = held.Name
	return target, question, err
}

// RemoveBinding removes a binding, which stops at once: the reads, watches and sessions of the subject's connection end. It asks no person, as it takes reach away, and
// needs the subject's connection alone, so that a binding to a connection that may no longer be read can be removed. Removing what is not there succeeds.
func (h *Hub) RemoveBinding(_ context.Context, caller invocation.Principal, binding Binding) error {
	if err := h.routesFor(caller, binding.Subject); err != nil {
		return err
	}
	removed, err := h.saved.remove(binding)
	if removed {
		h.Retire(binding.Subject.Plugin, binding.Subject.Connection)
	}
	return err
}

// ListBindings are the bindings of the subject's connection whose provider the caller may read.
func (h *Hub) ListBindings(caller invocation.Principal, subject access.Key) ([]Binding, error) {
	if err := h.routesFor(caller, subject); err != nil {
		return nil, err
	}
	return slices.DeleteFunc(h.saved.Bindings(subject), func(b Binding) bool { return !h.policy.Permits(caller, b.Provider) }), nil
}

// SetPreference saves which source serves a signal of the subject's connection, or with no source removes that choice. It asks no person: it adds no reach.
func (h *Hub) SetPreference(_ context.Context, caller invocation.Principal, preference Preference) error {
	clearing := preference.Source == (access.Key{Plugin: "", Connection: ""})
	var others []access.Key
	if !clearing {
		others = []access.Key{preference.Source}
	}
	if err := h.routesFor(caller, preference.Subject, others...); err != nil {
		return err
	}
	if clearing {
		// The signal and the subject name what is removed.
		if !savedKey(preference.Subject) || !savedID(preference.Signal, signals.MaxNameBytes) {
			return NewError(ClassInvalid)
		}
	} else if !preference.valid() {
		return NewError(ClassInvalid)
	}
	changed, err := h.saved.prefer(preference)
	if changed {
		h.Retire(preference.Subject.Plugin, preference.Subject.Connection)
	}
	return err
}

// ListPreferences are the preferences of the subject's connection whose source the caller may read.
func (h *Hub) ListPreferences(caller invocation.Principal, subject access.Key) ([]Preference, error) {
	if err := h.routesFor(caller, subject); err != nil {
		return nil, err
	}
	return slices.DeleteFunc(h.saved.preferences(subject), func(p Preference) bool { return !h.policy.Permits(caller, p.Source) }), nil
}

// EraseSaved removes every saved record that names the plugin, on either side, for a plugin that is uninstalled: a new plugin under the same id inherits nothing. A
// question about it that stands ends first. An error says that the erasure is not saved, and is to be tried again.
func (h *Hub) EraseSaved(plugin string) error {
	h.Retire(plugin, "")
	if h.saved == nil || plugin == "" {
		return nil
	}
	lost, err := h.saved.erase(plugin)
	for _, subject := range lost {
		h.Retire(subject.Plugin, subject.Connection)
	}
	return err
}
