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
	"github.com/omniviewdev/plugin-sdk/pkg/signals/promql/recipe"
)

// The saved routes are what a person chose about the signals of a connection: which other plugins are told of its resources (bindings), and which source serves a
// signal that two claim (preferences). Both name connections by their ids, as the access rules do, so a connection that is renamed keeps them. A connection that is
// removed, and a plugin that is uninstalled, take every record that names them with them, so that one made again under the id starts with none.

const (
	// MaxBindingsPerConnection is the most bindings of one connection's resources.
	MaxBindingsPerConnection = 8
	// MaxBindings is the most bindings in all.
	MaxBindings = 256
	// MaxPreferences is the most preferences.
	MaxPreferences = 1024
	// MaxSavedBytes is the most bytes of a saved document, which is checked before it is decoded.
	MaxSavedBytes = 256 << 10
	// MaxBindingValues is the most values of one binding, and MaxBindingValueBytes the most bytes of one.
	MaxBindingValues     = 16
	MaxBindingValueBytes = 1 << 10
)

// The documents of the saved routes, by the names that they are stored under.
const (
	routesDocument = "routes"
	// erasedDocument names the plugins and connections whose erasure is owed: they were removed while the routes could not be read or written.
	erasedDocument = "erased"
	// setupsDocument names the set-ups that are not finished. It is its own document so that a build from before set-ups reads the routes while one
	// is pending: it takes a document only as it would write it itself.
	setupsDocument = "setups"
	savedVersion   = 1
)

var errSavedUnreadable = errors.New("signals: the saved routes could not be read")

// Binding lets the provider's connection answer for the resources of the subject's, and so be told of them.
type Binding struct {
	Subject, Provider access.Key
	// Datasource is the datasource of the provider's connection that the person named, and empty for none. The provider is told of the resources whichever it reads.
	Datasource string
	// Values are what the person gave for the inputs of recipes, by name.
	Values []BindingValue
}

// BindingValue is the value of an input of a recipe.
type BindingValue struct {
	Name  string `json:"name"`
	Value string `json:"value"`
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
// A change that adds is saved and then serves. A change that takes away serves at once and is then saved, so that memory can be ahead of the store: nothing succeeds
// until the store has caught up.
//
// A document that cannot be read gives no bindings and no preferences, is reported by [NewSaved] and is never written over.
type Saved struct {
	store SavedStore
	// writing is held across each write of the store, so that writes are made in the order of what they hold. It is a channel so that a wait for it is one that a test's
	// bubble sees. owedClear is its holder's: the erasures that are owed on the store have been made, and are to be taken off it.
	writing   chan struct{}
	owedClear bool
	// setupsOwed, the writer's too, says that memory holds fewer set-ups than the store, which is to be written before the routes: a binding that a
	// person takes away from a finished set-up must not leave the set-up looking unfinished. setupsDamaged says that they could not be read, so that
	// none is made and the document is left as it is.
	setupsOwed, setupsDamaged bool
	// pending, the writer's too, are erasures that the store has not been told of: neither the routes nor the owed erasures could be written.
	pending []erasure
	// mu guards what is below, and is never held across the store.
	mu      sync.RWMutex
	set     routeSet
	setups  []setup
	damaged bool
	// hidden is what a person hid of what was found in connections (found.go).
	hidden []hiddenFound
	// version counts the changes of set, and durable is the one that the store holds.
	version, durable uint64
	// erasures counts the erasures, and erasedAt the one that last removed a plugin (no connection) or a connection: a change that was admitted before it saves
	// nothing of them. A removal of a binding takes its place in the same order, when it is asked: removedAt is the last one
	// of each pair of connections that an addition is under way for (adding counts them), and an addition that was asked
	// before it is dropped. Both are forgotten when the pair's last addition ends.
	erasures  uint64
	erasedAt  map[erasure]uint64
	removedAt map[pairOfConnections]uint64
	adding    map[pairOfConnections]int
}

// pairOfConnections is the connection whose resources a binding names, and the one that is told of them.
type pairOfConnections struct{ subject, provider access.Key }

// erasure names what is erased: a plugin, or one connection of it.
type erasure struct {
	Plugin     string `json:"plugin"`
	Connection string `json:"connection"`
}

func (e erasure) names(key access.Key) bool {
	return e.Plugin == key.Plugin && (e.Connection == "" || e.Connection == key.Connection)
}

type routeSet struct {
	bindings    []Binding
	preferences []Preference
}

// setup is a set-up of a datasource that is not finished: what is to be undone. It is written before anything of it is made. One that shares is
// finished once the routes hold a binding of its datasource, and one that shares nothing once it is taken off.
type setup struct {
	// provider is the connection that the datasource is made on.
	provider   access.Key
	datasource string
	// credential is the typed sign-in that the set-up keeps, and empty for none.
	credential string
}

// maxSetups is the most set-ups that are not finished at once.
const maxSetups = 64

func (s setup) valid() bool {
	return savedKey(s.provider) && savedID(s.datasource, signals.MaxDatasourceIDBytes) &&
		(s.credential == "" || savedID(s.credential, signals.MaxIDBytes))
}

func (s routeSet) clone() routeSet {
	return routeSet{bindings: slices.Clone(s.bindings), preferences: slices.Clone(s.preferences)}
}

// without is the set with every record that names what is erased, on either side, left out, and the connections that lost one.
func (s routeSet) without(erased []erasure) (routeSet, []access.Key) {
	var lost []access.Key
	drop := func(subject, other access.Key) bool {
		if !slices.ContainsFunc(erased, func(e erasure) bool { return e.names(subject) || e.names(other) }) {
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
	// Values is left out when there are none, so that a document of before them reads as it was written.
	Values []BindingValue `json:"values,omitempty"`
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

type setupsJSON struct {
	Version int             `json:"version"`
	Setups  []documentSetup `json:"setups"`
}

type documentSetup struct {
	At         documentKey `json:"at"`
	Datasource string      `json:"datasource"`
	Credential string      `json:"credential,omitempty"`
}

type erasedJSON struct {
	Version int       `json:"version"`
	Erased  []erasure `json:"erased"`
}

// NewSaved reads the saved routes. It always answers a usable value: an error says that a document could not be read, or that an erasure that was owed could not be
// saved, and is the host's to report.
func NewSaved(store SavedStore) (*Saved, error) {
	s := &Saved{
		store: store, writing: make(chan struct{}, 1), owedClear: false, pending: nil, mu: sync.RWMutex{}, set: routeSet{bindings: nil, preferences: nil}, damaged: false,
		setups: nil, setupsOwed: false, setupsDamaged: false, hidden: nil,
		version: 0, durable: 0, erasures: 0, erasedAt: map[erasure]uint64{}, removedAt: map[pairOfConnections]uint64{}, adding: map[pairOfConnections]int{},
	}
	hidden := s.loadHidden()
	set, err := s.loadRoutes()
	var owed []erasure
	if err == nil {
		owed, err = s.loadErased()
	}
	if err != nil {
		s.damaged = true
		return s, errors.Join(err, hidden)
	}
	s.set = set
	// Against the routes as they were saved: an erasure that is owed takes bindings away, which unfinishes nothing.
	s.setups, s.setupsOwed, err = s.loadSetups(set)
	s.setupsDamaged = err != nil
	if len(owed) != 0 {
		// What is owed is made before anything serves; while it cannot be saved, nothing else is.
		s.set, _ = set.without(owed)
		s.version, s.owedClear = 1, true
	}
	return s, errors.Join(err, hidden, s.flush())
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
		binding := Binding{Subject: access.Key(b.About), Provider: access.Key(b.Told), Datasource: b.Datasource, Values: b.Values}
		if !binding.valid() || slices.ContainsFunc(set.bindings, binding.sameRoute) || boundTo(set.bindings, binding.Subject) == MaxBindingsPerConnection {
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

func (s *Saved) loadErased() ([]erasure, error) {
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
	return in.Erased, nil
}

// loadSetups reads the set-ups that are not finished, and says whether some that it read were. One whose datasource the routes already hold a binding
// of was finished: the host stopped before it was taken off.
func (s *Saved) loadSetups(routes routeSet) ([]setup, bool, error) {
	document, err := s.load(setupsDocument)
	if err != nil || document == nil {
		return nil, false, err
	}
	var in setupsJSON
	if err = decodeExact(document, &in); err != nil {
		return nil, false, err
	}
	if in.Version != savedVersion || len(in.Setups) > maxSetups {
		return nil, false, errSavedUnreadable
	}
	var out []setup
	for _, entry := range in.Setups {
		owed := setup{provider: access.Key(entry.At), datasource: entry.Datasource, credential: entry.Credential}
		if !owed.valid() {
			return nil, false, errSavedUnreadable
		}
		if !slices.ContainsFunc(routes.bindings, func(b Binding) bool { return b.Provider == owed.provider && b.Datasource == owed.datasource }) {
			out = append(out, owed)
		}
	}
	return out, len(out) != len(in.Setups), nil
}

func (s *Saved) saveSetups(setups []setup) error {
	out := setupsJSON{Version: savedVersion, Setups: nil}
	for _, owed := range setups {
		out.Setups = append(out.Setups, documentSetup{At: documentKey(owed.provider), Datasource: owed.datasource, Credential: owed.credential})
	}
	return s.write1(setupsDocument, out)
}

func (s *Saved) saveErased(erased []erasure) error {
	return s.write1(erasedDocument, erasedJSON{Version: savedVersion, Erased: erased})
}

func (s *Saved) save(set routeSet) error {
	out := routesJSON{Version: savedVersion, Bindings: nil, Preferences: nil}
	for _, b := range set.bindings {
		out.Bindings = append(out.Bindings, documentBinding{
			About: documentKey(b.Subject), Datasource: b.Datasource, Told: documentKey(b.Provider), Values: b.Values,
		})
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

// valid holds a binding to its shape. Its values are in the order of their names, each once, so that one binding is
// written one way.
func (b Binding) valid() bool {
	if len(b.Values) > MaxBindingValues {
		return false
	}
	for i, value := range b.Values {
		// A value that begins as a word of a recipe about the subject would be read as one.
		if !savedID(value.Name, signals.MaxNameBytes) || !savedID(value.Value, MaxBindingValueBytes) || recipe.ReservedInput(value.Value) ||
			(i > 0 && b.Values[i-1].Name >= value.Name) {
			return false
		}
	}
	return b.routed()
}

// routed reports whether the binding names two connections and a datasource that can be saved.
func (b Binding) routed() bool {
	return savedKey(b.Subject) && savedKey(b.Provider) && b.Subject != b.Provider &&
		(b.Datasource == "" || savedID(b.Datasource, signals.MaxDatasourceIDBytes))
}

// underWay says that an addition of the pair has begun, so that a removal of it from here on is kept for it, and returns
// what says that it has ended.
func (s *Saved) underWay(pair pairOfConnections) func() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.adding[pair]++
	return func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.adding[pair]--; s.adding[pair] == 0 {
			delete(s.adding, pair)
			delete(s.removedAt, pair)
		}
	}
}

// holdsCredential reports whether a value reads as a credential, or is named for one, as a preview refuses them.
func holdsCredential(values []BindingValue) bool {
	return slices.ContainsFunc(values, func(v BindingValue) bool { return namedForCredential(v.Name) || looksSecret(v.Value) })
}

// sameRoute says whether the two bind one datasource of one connection to one other, whatever their values.
func (b Binding) sameRoute(other Binding) bool {
	return b.Subject == other.Subject && b.Provider == other.Provider && b.Datasource == other.Datasource
}

// same says whether the two are the binding that a person allowed.
func (b Binding) same(other Binding) bool {
	return b.sameRoute(other) && slices.Equal(b.Values, other.Values)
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
			b.Values = slices.Clone(b.Values)
			out = append(out, b)
		}
	}
	return out
}

// Snapshot is the preferences as they are, which a later change does not alter.
func (s *Saved) Snapshot() Preferences {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return preferenceSnapshot(s.set.preferences)
}

var _ ChosenSources = preferenceSnapshot(nil)

// Chosen is the source that the person named for the signal, and whether they named one.
func (p preferenceSnapshot) Chosen(subject access.Key, signal string) (access.Key, bool) {
	at := slices.IndexFunc(p, Preference{Subject: subject, Signal: signal, Source: access.Key{Plugin: "", Connection: ""}, Datasource: ""}.sameSignal)
	if at < 0 {
		return access.Key{Plugin: "", Connection: ""}, false
	}
	return p[at].Source, true
}

// Prefer answers the candidate that the person's preference names, and none when there is no preference or its source is not among them.
func (s *Saved) Prefer(subject access.Key, signal string, candidates []signals.Source) int {
	return s.Snapshot().Prefer(subject, signal, candidates)
}

// preferenceSnapshot is the preferences of one moment. A change of the saved set makes a new list and leaves this one.
type preferenceSnapshot []Preference

func (p preferenceSnapshot) Prefer(subject access.Key, signal string, candidates []signals.Source) int {
	at := slices.IndexFunc(p, Preference{Subject: subject, Signal: signal, Source: access.Key{Plugin: "", Connection: ""}, Datasource: ""}.sameSignal)
	if at < 0 {
		return -1
	}
	chosen := p[at]
	return slices.IndexFunc(candidates, func(c signals.Source) bool {
		return c.PluginID == chosen.Source.Plugin && c.ConnectionID == chosen.Source.Connection && c.DatasourceUID == chosen.Datasource
	})
}

func (s *Saved) current() (routeSet, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.set, s.damaged
}

func (s *Saved) lockWriting() func() {
	s.writing <- struct{}{}
	return func() { <-s.writing }
}

// owe tells the store of the erasures that it has not been told of, as owed.
func (s *Saved) owe() error {
	if len(s.pending) == 0 {
		return nil
	}
	owed, err := s.loadErased()
	if err != nil {
		return err
	}
	for _, erased := range s.pending {
		if !slices.Contains(owed, erased) {
			owed = append(owed, erased)
		}
	}
	if err = s.saveErased(owed); err != nil {
		return err
	}
	s.pending = nil
	return nil
}

// flush has the store catch up with memory. While the routes cannot be read or written, the store is told that an erasure is owed, so that it is made before anything
// of them is used. The caller holds writing.
func (s *Saved) flush() error {
	s.mu.RLock()
	set, version, durable, damaged := s.set, s.version, s.durable, s.damaged
	s.mu.RUnlock()
	if damaged {
		return s.owe()
	}
	if s.setupsOwed {
		if err := s.saveSetups(s.setups); err != nil {
			return err
		}
		s.setupsOwed = false
	}
	if version != durable {
		if err := s.save(set); err != nil {
			if len(s.pending) != 0 && s.owe() == nil {
				s.owedClear = true
			}
			return err
		}
		s.mu.Lock()
		s.durable = version
		s.mu.Unlock()
	}
	s.pending = nil
	if s.owedClear {
		if err := s.saveErased(nil); err != nil {
			return err
		}
		s.owedClear = false
	}
	return nil
}

func (s *Saved) persist() error {
	defer s.lockWriting()()
	return s.flush()
}

// fence marks what has been erased so far, for [Saved.erasedSince].
func (s *Saved) fence() uint64 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.erasures
}

// erasedSinceLocked reports whether one of the connections or its plugin was erased after the fence. The caller holds mu.
func (s *Saved) erasedSinceLocked(fence uint64, keys ...access.Key) bool {
	return slices.ContainsFunc(keys, func(key access.Key) bool {
		return s.erasedAt[erasure{Plugin: key.Plugin, Connection: ""}] > fence || s.erasedAt[erasure{Plugin: key.Plugin, Connection: key.Connection}] > fence
	})
}

// commit saves what change makes of the set and then has it serve. change answers false when there is nothing to do, and is asked again of the set as it is after the
// save, which a removal may have changed. What was erased after the fence is not saved, nor is a change that a later request overtook (overtaken, which is asked
// with mu held, and is nil for a change that nothing overtakes). The caller holds writing.
func (s *Saved) commit(fence uint64, keys []access.Key, overtaken func() bool, change func(routeSet) (routeSet, bool, error)) error {
	if err := s.flush(); err != nil {
		return err
	}
	gone := func() bool { return s.erasedSinceLocked(fence, keys...) || (overtaken != nil && overtaken()) }
	s.mu.RLock()
	set, version, damaged, erased := s.set, s.version, s.damaged, gone()
	s.mu.RUnlock()
	switch {
	case damaged:
		return NewError(ClassFailed)
	case erased:
		return NewError(ClassUnavailable)
	}
	next, changes, err := change(set)
	if err != nil || !changes {
		return err
	}
	if err = s.save(next); err != nil {
		return err
	}
	s.mu.Lock()
	erased = gone()
	if !erased {
		unchanged := s.version == version
		if !unchanged {
			next, _, _ = change(s.set)
		}
		s.set = next
		s.version++
		if unchanged {
			s.durable = s.version
		}
	} else {
		// The store holds what memory does not.
		s.version++
	}
	s.mu.Unlock()
	if erased {
		if err = s.flush(); err != nil {
			return err
		}
		return NewError(ClassUnavailable)
	}
	return nil
}

// replaced says what of the saved bindings of its two connections a binding changes: the one of its own datasource, whose
// place it takes, and, for the binding of one datasource, the one of every datasource, which it narrows and so ends. The
// others stay.
func (s routeSet) replaced(binding Binding) (*Binding, *Binding, []Binding) {
	var replaces, wide *Binding
	var kept []Binding
	for _, other := range s.bindings {
		other.Values = slices.Clone(other.Values)
		switch {
		case other.Subject != binding.Subject || other.Provider != binding.Provider:
		case binding.sameRoute(other):
			replaces = &other
		case other.Datasource == "" && binding.Datasource != "":
			wide = &other
		default:
			kept = append(kept, other)
		}
	}
	return replaces, wide, kept
}

// holds reports whether the binding is saved as it is asked for, and otherwise whether there is room for it.
func (s routeSet) holds(binding Binding) (bool, error) {
	replaces, wide, _ := s.replaced(binding)
	if wide == nil && slices.ContainsFunc(s.bindings, binding.same) {
		return true, nil
	}
	if replaces != nil || wide != nil {
		return false, nil
	}
	if len(s.bindings) >= MaxBindings || boundTo(s.bindings, binding.Subject) >= MaxBindingsPerConnection {
		return false, NewError(ClassTooLarge)
	}
	return false, nil
}

// unfinishedSetups are the set-ups that are to be undone: none while the routes cannot be read, which would say of one that it was finished.
func (s *Saved) unfinishedSetups() []setup {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.damaged {
		return nil
	}
	return slices.Clone(s.setups)
}

func (s *Saved) setupsOf(provider access.Key) []setup {
	return slices.DeleteFunc(s.unfinishedSetups(), func(owed setup) bool { return owed.provider != provider })
}

func (s *Saved) unfinished(plugin, datasource string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return datasource != "" && slices.ContainsFunc(s.setups, func(owed setup) bool {
		return owed.provider.Plugin == plugin && owed.datasource == datasource
	})
}

func (s *Saved) anyUnfinished() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.setups) != 0
}

// begin writes down what a set-up is about to make, and only then holds it.
func (s *Saved) begin(fence uint64, owed setup) error {
	defer s.lockWriting()()
	if err := s.flush(); err != nil {
		return err
	}
	s.mu.RLock()
	held, damaged, erased := s.setups, s.damaged || s.setupsDamaged, s.erasedSinceLocked(fence, owed.provider)
	s.mu.RUnlock()
	switch {
	case damaged:
		return NewError(ClassFailed)
	case erased:
		return NewError(ClassUnavailable)
	case !owed.valid() || len(held) >= maxSetups:
		return NewError(ClassTooLarge)
	}
	next := append(slices.Clone(held), owed)
	if err := s.saveSetups(next); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.setups = next
	return nil
}

// finish saves what a set-up shares and then takes it off what is owed. With sharing, the write of the routes finishes it, and a failure to take
// it off after that is made up for later; with none, taking it off is what finishes it.
func (s *Saved) finish(fence uint64, owed setup, bindings []Binding) error {
	defer s.lockWriting()()
	keys := []access.Key{owed.provider}
	for _, binding := range bindings {
		keys = append(keys, binding.Subject)
	}
	err := s.commit(fence, keys, nil, func(set routeSet) (routeSet, bool, error) {
		next := set.clone()
		for _, binding := range bindings {
			if _, err := next.holds(binding); err != nil {
				return set, false, err
			}
			next.put(binding)
		}
		return next, len(bindings) != 0, nil
	})
	if err != nil {
		return err
	}
	s.mu.RLock()
	left := slices.DeleteFunc(slices.Clone(s.setups), func(other setup) bool { return other == owed })
	s.mu.RUnlock()
	err = s.saveSetups(left)
	if err != nil && len(bindings) == 0 {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.setups, s.setupsOwed = left, err != nil
	return nil
}

// drop takes a set-up of which nothing is left off what is owed.
func (s *Saved) drop(owed setup) error {
	defer s.lockWriting()()
	s.mu.Lock()
	if at := slices.Index(s.setups, owed); at >= 0 {
		s.setups = slices.Delete(slices.Clone(s.setups), at, at+1)
		s.setupsOwed = true
	}
	s.mu.Unlock()
	return s.flush()
}

// put places a binding in the set: in the place of the one of its datasource, and for a binding of one datasource without that of every one.
func (s *routeSet) put(binding Binding) {
	if binding.Datasource != "" {
		s.bindings = slices.DeleteFunc(s.bindings, func(other Binding) bool {
			return other.Datasource == "" && other.Subject == binding.Subject && other.Provider == binding.Provider
		})
	}
	if at := slices.IndexFunc(s.bindings, binding.sameRoute); at >= 0 {
		s.bindings[at] = binding
	} else {
		s.bindings = append(s.bindings, binding)
	}
}

// add saves a binding and then has it serve. still is asked with the write held, so that a retirement that the question's answer did not see is seen.
func (s *Saved) add(fence uint64, binding Binding, still func() error) error {
	defer s.lockWriting()()
	if err := still(); err != nil {
		return err
	}
	pair := pairOfConnections{binding.Subject, binding.Provider}
	removed := func() bool { return s.removedAt[pair] > fence }
	return s.commit(fence, []access.Key{binding.Subject, binding.Provider}, removed, func(set routeSet) (routeSet, bool, error) {
		held, err := set.holds(binding)
		if held || err != nil {
			return set, false, err
		}
		next := set.clone()
		next.put(binding)
		return next, true, nil
	})
}

// remove stops the binding, and answers whether it was there. [Saved.persist] saves that it did.
func (s *Saved) remove(binding Binding) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.damaged {
		return false, NewError(ClassFailed)
	}
	// It takes its place in the order though the binding is not there yet: it may be being added.
	if pair := (pairOfConnections{binding.Subject, binding.Provider}); s.adding[pair] != 0 {
		s.erasures++
		s.removedAt[pair] = s.erasures
	}
	at := slices.IndexFunc(s.set.bindings, binding.sameRoute)
	if at < 0 {
		return false, nil
	}
	next := s.set.clone()
	next.bindings = slices.Delete(next.bindings, at, at+1)
	s.set = next
	s.version++
	return true, nil
}

// prune takes out what names one datasource of the provider's connection. It answers the subjects whose bindings it took, and whether it took anything.
func (s *Saved) prune(provider access.Key, datasource string) ([]access.Key, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.damaged {
		return nil, false
	}
	var subjects []access.Key
	next := s.set.clone()
	next.bindings = slices.DeleteFunc(next.bindings, func(b Binding) bool {
		out := b.Provider == provider && b.Datasource == datasource
		if out {
			subjects = append(subjects, b.Subject)
		}
		return out
	})
	next.preferences = slices.DeleteFunc(next.preferences, func(p Preference) bool {
		return p.Source == provider && p.Datasource == datasource
	})
	if len(next.bindings) == len(s.set.bindings) && len(next.preferences) == len(s.set.preferences) {
		return nil, false
	}
	s.set = next
	s.version++
	return subjects, true
}

// prefer saves a preference, or with no source removes that of the signal.
func (s *Saved) prefer(fence uint64, preference Preference) error {
	defer s.lockWriting()()
	clearing := preference.Source == (access.Key{Plugin: "", Connection: ""})
	keys := []access.Key{preference.Subject}
	if !clearing {
		keys = append(keys, preference.Source)
	}
	return s.commit(fence, keys, nil, func(set routeSet) (routeSet, bool, error) {
		at := slices.IndexFunc(set.preferences, preference.sameSignal)
		switch {
		case clearing && at < 0, !clearing && at >= 0 && set.preferences[at] == preference:
			return set, false, nil
		case !clearing && at < 0 && len(set.preferences) >= MaxPreferences:
			return set, false, NewError(ClassTooLarge)
		}
		next := set.clone()
		switch {
		case clearing:
			next.preferences = slices.Delete(next.preferences, at, at+1)
		case at >= 0:
			next.preferences[at] = preference
		default:
			next.preferences = append(next.preferences, preference)
		}
		return next, true, nil
	})
}

// erase takes every record that names what is erased out of memory, and answers the connections that lost one. It does no I/O; [Saved.persistErasure] saves that it did.
func (s *Saved) erase(erased erasure) []access.Key {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.erasures++
	s.erasedAt[erased] = s.erasures
	next, lost := s.set.without([]erasure{erased})
	if len(lost) != 0 {
		s.set = next
		s.version++
	}
	return lost
}

// persistErasure saves an erasure. One that cannot be written at all is kept, and written at the next change or [Hub.FlushSaved].
func (s *Saved) persistErasure(erased erasure) error {
	return errors.Join(s.forgetHidden(erased), func() error {
		defer s.lockWriting()()
		s.pending = append(s.pending, erased)
		return s.flush()
	}())
}

// ErrNoSignals is a binding that could do nothing: the subject's own plugin serves no signals, and the hub reaches further sources through it.
var ErrNoSignals = errors.New("signals: the connection's plugin serves no signals")

// PreferenceSnapshots are preferences that change while the hub reads: each read takes one snapshot and asks that alone.
type PreferenceSnapshots interface {
	Snapshot() Preferences
}

// ConnectionNames are the names that a person knows a connection and its plugin by. It fails for a connection that there is not.
type ConnectionNames func(key access.Key) (plugin, connection string, err error)

// BindCall is one binding that a window asks for.
type BindCall struct {
	Binding Binding
	Names   ConnectionNames
	// Current says whether the window is still the one that called, which is asked after the person has answered.
	Current func() error
	// Front has the meaning of [ConfigCall.Front]: the form says what is shared, and its press is the yes.
	Front bool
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
		// An erasure that could not be written is tried again at each change.
		_ = h.saved.persist()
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
	// The hub's own copy, in the one order in which values are kept, shown and compared.
	binding.Values = slices.Clone(binding.Values)
	slices.SortFunc(binding.Values, func(a, b BindingValue) int { return strings.Compare(a.Name, b.Name) })
	call.Binding = binding
	// Taken before the caller is admitted: what is erased from here on is not saved.
	var fence uint64
	if h.saved != nil {
		fence = h.saved.fence()
		defer h.saved.underWay(pairOfConnections{binding.Subject, binding.Provider})()
	}
	if err := h.routesFor(caller, binding.Subject, binding.Provider); err != nil {
		return err
	}
	if !binding.valid() || holdsCredential(binding.Values) || call.Names == nil || call.Current == nil {
		return NewError(ClassInvalid)
	}
	// Nothing succeeds while the store is behind.
	if err := h.saved.persist(); err != nil {
		return err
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
	if err = h.confirm(target, question, call.Front); err != nil {
		return err
	}
	if !h.policy.Permits(caller, binding.Subject) {
		return denied()
	}
	if err = h.saved.add(fence, binding, func() error { return h.configGone(op) }); err != nil {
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
		Settings: nil, CredentialSlot: "", Origins: nil, Replaces: nil, Details: nil, Binding: nil, Subject: nil, Receiver: nil,
		PluginName: "", SignIn: nil, SendsTo: "", Shares: nil,
	}
	target := configTarget{op: op, caller: caller, current: call.Current, provider: nil, settings: nil}
	named := func(key access.Key) (NamedConnection, error) {
		plugin, connection, err := call.Names(key)
		if err != nil {
			return NamedConnection{Plugin: "", PluginName: "", Connection: "", ConnectionName: ""}, NewError(ClassNotFound)
		}
		return NamedConnection{Plugin: key.Plugin, PluginName: plugin, Connection: key.Connection, ConnectionName: connection}, nil
	}
	if _, found := h.providers.Provider(binding.Subject.Plugin); !found {
		return target, question, &Error{Class: ClassUnsupported, cause: ErrNoSignals}
	}
	about, err := named(binding.Subject)
	if err != nil {
		return target, question, err
	}
	told, err := named(binding.Provider)
	if err != nil {
		return target, question, err
	}
	set, _ := h.saved.current()
	question.Binding = &BindingQuestion{About: about, Told: told, Values: slices.Clone(binding.Values), Replaces: nil, Wide: nil, Kept: nil, Names: nil}
	question.Binding.Replaces, question.Binding.Wide, question.Binding.Kept = set.replaced(binding)
	provider, found := h.providers.Provider(binding.Provider.Plugin)
	if !found || provider == nil {
		return target, question, NewError(ClassUnavailable)
	}
	target.provider = provider
	settings, ok := provider.(signals.Configurer)
	if ok {
		target.settings = settings
		if len(question.Binding.Kept) != 0 {
			question.Binding.Names = h.datasourceNames(target)
		}
	}
	if binding.Datasource == "" {
		return target, question, nil
	}
	if !ok {
		return target, question, NewError(ClassUnsupported)
	}
	if h.unfinished(binding.Provider.Plugin, binding.Datasource) {
		return target, question, NewError(ClassNotFound)
	}
	held, _, err := h.listed(target, binding.Datasource)
	question.Datasource = held.Name
	return target, question, err
}

// datasourceNames are the names of the provider's datasources by their ids, and none when its plugin cannot list them:
// a question then says their ids alone.
func (h *Hub) datasourceNames(target configTarget) map[string]string {
	var ask signals.ConfigureRequest
	ask.List = &signals.ListDatasources{}
	response, err := h.lookUp(target, ask)
	if err != nil {
		return nil
	}
	names := make(map[string]string, len(response.List.Datasources))
	for _, datasource := range response.List.Datasources {
		names[datasource.ID] = datasource.Name
	}
	return names
}

// RemoveBinding removes a binding, which stops at once: the reads, watches and sessions of the subject's connection end. It asks no person, as it takes reach away, and
// needs the subject's connection alone, so that a binding to a connection that may no longer be read can be removed. Removing what is not there succeeds.
func (h *Hub) RemoveBinding(_ context.Context, caller invocation.Principal, binding Binding) error {
	if err := h.routesFor(caller, binding.Subject); err != nil {
		return err
	}
	if !binding.routed() {
		return NewError(ClassInvalid)
	}
	removed, err := h.saved.remove(binding)
	if err != nil {
		return err
	}
	// Before the store is written, which may be slow or fail.
	if removed {
		h.Retire(binding.Subject.Plugin, binding.Subject.Connection)
	}
	return h.saved.persist()
}

// ListBindings are the bindings of the subject's connection whose provider the caller may read.
func (h *Hub) ListBindings(caller invocation.Principal, subject access.Key) ([]Binding, error) {
	if err := h.routesFor(caller, subject); err != nil {
		return nil, err
	}
	return slices.DeleteFunc(h.saved.Bindings(subject), func(b Binding) bool { return !h.policy.Permits(caller, b.Provider) }), nil
}

// ListSaved is every binding and preference of whose two connections the caller may read both: one look at the host's own store, so that a page that shows every
// connection asks no provider and reads nothing per connection.
func (h *Hub) ListSaved(caller invocation.Principal) ([]Binding, []Preference, error) {
	if caller.Kind() != invocation.KindWindow {
		return nil, nil, denied()
	}
	if h.saved == nil {
		return nil, nil, NewError(ClassUnsupported)
	}
	held, damaged := h.saved.current()
	if damaged {
		// An erasure that could not be written is tried again at each change.
		_ = h.saved.persist()
		return nil, nil, NewError(ClassFailed)
	}
	// What is filtered is a copy: the store's own is shared by its readers.
	set := held.clone()
	permitted := func(subject, other access.Key) bool {
		return h.policy.Permits(caller, subject) && h.policy.Permits(caller, other)
	}
	bindings := slices.DeleteFunc(set.bindings, func(b Binding) bool { return !permitted(b.Subject, b.Provider) })
	for i := range bindings {
		bindings[i].Values = slices.Clone(bindings[i].Values)
	}
	preferences := slices.DeleteFunc(set.preferences, func(p Preference) bool { return !permitted(p.Subject, p.Source) })
	return bindings, preferences, nil
}

// SetPreference saves which source serves a signal of the subject's connection, or with no source removes that choice. It asks no person: it adds no reach. It takes
// effect at the next read or watch, and ends nothing that runs.
func (h *Hub) SetPreference(_ context.Context, caller invocation.Principal, preference Preference) error {
	var fence uint64
	if h.saved != nil {
		fence = h.saved.fence()
	}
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
	return h.saved.prefer(fence, preference)
}

// EraseSaved removes every saved record that names the plugin, on either side, for a plugin that is uninstalled: a new plugin under the same id inherits nothing. A
// question about it that stands ends first. An error says that the erasure is not saved, and is to be tried again.
func (h *Hub) EraseSaved(plugin string) error {
	return errors.Join(h.forget(erasure{Plugin: plugin, Connection: ""})(), h.eraseSetups(plugin))
}

// ForgetConnection takes every record that names a removed connection out of memory and ends what read through them: nothing of them is delivered once it returns. It
// does no I/O and runs no sink, so that it can be called under a caller's lock before the id of the connection can be used again. What it answers is called with no lock
// of a caller held: it tells the sinks of the sessions that ended, and then writes the store.
func (h *Hub) ForgetConnection(plugin, connection string) func() error {
	if connection == "" {
		return func() error { return nil }
	}
	return h.forget(erasure{Plugin: plugin, Connection: connection})
}

// EraseConnection is [Hub.ForgetConnection] and the write of it.
func (h *Hub) EraseConnection(plugin, connection string) error {
	return h.ForgetConnection(plugin, connection)()
}

// FlushSaved writes what the store has not caught up with, and is called when the host closes.
func (h *Hub) FlushSaved() error {
	if h.saved == nil {
		return nil
	}
	return h.saved.persist()
}

func (h *Hub) forget(erased erasure) func() error {
	nothing := func() error { return nil }
	if erased.Plugin == "" {
		return nothing
	}
	// The records go first: a read that begins from here on does not find them, and one that found them is retired below.
	var lost []access.Key
	if h.saved != nil {
		lost = h.saved.erase(erased)
	}
	ended := []func(){h.retireUntold(erased.Plugin, erased.Connection, nil, "")}
	for _, subject := range lost {
		ended = append(ended, h.retireUntold(subject.Plugin, subject.Connection, nil, ""))
	}
	// The sinks are told before the store is written, which may be slow.
	return func() error {
		for _, tell := range ended {
			tell()
		}
		if h.saved == nil {
			return nil
		}
		return h.saved.persistErasure(erased)
	}
}
