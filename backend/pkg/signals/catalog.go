package signals

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"time"
	"unicode/utf8"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

// CatalogRequest asks what can be read for a resource, a part or a connection-wide subject.
type CatalogRequest struct {
	Subject signals.QuerySubject
	// Current has the meaning of [QueryRequest.Current].
	Current func() error
	// Rules has the meaning of [QueryRequest.Rules].
	Rules func(access.Key) bool
	// Window, when set, has each signal select the claim that a read of the window takes, which may be another than the
	// one that is selected for no window: a claim that cannot answer the window is selected only when none can.
	Window *signals.ReadWindow
	// Live has each signal select among the claims that a live session takes, as [Hub.Open] selects.
	Live bool
}

// narrow keeps of the claims of a signal those that the read that the request is for takes.
func (q CatalogRequest) narrow(options []candidate) []candidate {
	switch {
	case q.Live:
		return taking(options, streams)
	case q.Window != nil:
		return answering(options, *q.Window)
	}
	return options
}

// Catalog lists one choice per signal. Failures includes providers that could not describe even one signal.
type Catalog struct {
	Descriptors []Choice
	Failures    []CatalogFailure
	// Fills are the kinds of the signals that a further source could answer: those of the recipes of the connection's own plugin. Only
	// [Hub.ConnectionCatalog] says them.
	Fills []signals.Kind
}

// Choice keeps the other applicable claims alongside the selected one, in discovery order.
type Choice struct {
	Selected     Claim
	Alternatives []Claim
	// Cut says that there are more claims than the alternatives list.
	Cut bool
	// Refused says that a source that the call's rules refuse would be chosen, as far as the hub knows without asking it.
	// It is said only to a call that gave rules of its own ([CatalogRequest.Rules]): Selected and the alternatives are
	// claims of the sources that the call reached.
	Refused bool
}

// Claim is a validated descriptor and the connection that served it. Recipes go only to the evaluator.
// A failed refresh can describe a signal but cannot authorize a query of it.
type Claim struct {
	Descriptor signals.Descriptor
	Provider   access.Key
	Status     signals.Status
	Message    string
	// Inputs are the names of the values that a person supplies for the recipe that serves the claim.
	Inputs []string
	// By is the plugin whose definition the claim is, where it is not the subject's: one that is lent the subject's type.
	By string
}

// CatalogFailure names only a source that the caller may read. Its words come from [Table].
type CatalogFailure struct {
	Provider access.Key
	Class    Class
	Message  string
}

// Catalog joins each authorized provider's Describe and resolves the claims for this subject. Source
// settings, permissions and preferences are not cached. Discovery never changes the sample selection.
func (h *Hub) Catalog(ctx context.Context, caller invocation.Principal, request CatalogRequest) (Catalog, error) {
	ctx, end := startOp(ctx, "signals.catalog")
	r, err := h.authorize(ctx, caller, []signals.QuerySubject{request.Subject}, 0, request.Rules)
	defer end(&err)
	if err != nil {
		return Catalog{}, err
	}
	defer h.release(r)
	r.whole = true
	if err = h.discover(r); err != nil {
		return Catalog{}, err
	}
	if err = h.admitted(r, request.Current); err != nil {
		return Catalog{}, err
	}
	out, err := h.catalogFor(r, request.Subject, request.narrow)
	if err == nil {
		err = h.current(r)
	}
	if err != nil {
		return Catalog{}, err
	}
	return out, nil
}

func (h *Hub) catalogFor(r *reader, subject signals.QuerySubject, narrow func([]candidate) []candidate) (Catalog, error) {
	owner := ownerOf(subject)
	var out Catalog
	out.Failures = r.failuresOf(owner)
	published := r.publishedFor(subject)
	// The claims are authorized first, and a signal's claim is chosen and its list cut among those alone, so that a refused
	// one neither decides the choice nor is counted. Prefer is a host call: a grant that is taken away while it runs has
	// the choice made again over what is left, which only shrinks.
	for allowed := h.permissions(r); ; {
		if !allowed[owner] {
			return Catalog{}, denied()
		}
		out.Descriptors = r.choicesFor(subject, published, allowed, narrow)
		revoked := false
		for key, still := range h.permissions(r) {
			if allowed[key] && !still {
				allowed[key], revoked = false, true
			}
		}
		if !revoked {
			h.contest(r, subject, narrow, allowed, out.Descriptors)
			out.Failures = slices.Clip(slices.DeleteFunc(out.Failures, func(f CatalogFailure) bool { return !allowed[f.Provider] }))
			return out, nil
		}
	}
}

// contest marks the choices that a source that the call's rules refuse would take from those that were made. It asks
// no source: what a refused one serves is the last catalog that the hub holds for it, expired or not, which a page that
// reads it has usually put there, and for one of which it holds none, the source that the person chose for the signal.
func (h *Hub) contest(
	r *reader, subject signals.QuerySubject, narrow func([]candidate) []candidate, allowed map[access.Key]bool, choices []Choice,
) {
	owner := ownerOf(subject)
	route := r.routes[owner]
	if len(route.refused) == 0 {
		return
	}
	// The read as it would be if the refused sources had been reached.
	full := *r
	full.routes, full.catalogs = maps.Clone(r.routes), maps.Clone(r.catalogs)
	permitted := maps.Clone(allowed)
	route.sources, route.chosen = slices.Clone(route.sources), nil
	for _, held := range h.heldCatalogs(route.refused) {
		route.sources = append(route.sources, held.key)
		full.catalogs[held.key], permitted[held.key] = held, true
	}
	full.routes[owner] = route
	all := full.choicesFor(subject, full.publishedFor(subject), permitted, narrow)
	chosen, _ := r.preferences.(ChosenSources)
	for i := range choices {
		id := choices[i].Selected.Descriptor.ID
		at := slices.IndexFunc(all, func(one Choice) bool { return one.Selected.Descriptor.ID == id })
		choices[i].Refused = at >= 0 && slices.Contains(route.refused, all[at].Selected.Provider)
		if chosen == nil {
			continue
		}
		if source, named := chosen.Chosen(owner, id); named && slices.Contains(route.refused, source) && full.catalogs[source] == nil {
			choices[i].Refused = true
		}
	}
}

// heldCatalogs are the descriptions of what the hub holds of the catalogs of keys, in their order, apart from the reads
// that may be refreshing them.
func (h *Hub) heldCatalogs(keys []access.Key) []*description {
	var out []*description
	h.mu.Lock()
	for _, key := range keys {
		if d := h.catalogs[key]; d != nil && len(d.catalog.Descriptors)+len(d.catalog.Evaluators) != 0 {
			held := new(description)
			held.key, held.catalog = key, d.catalog
			out = append(out, held)
		}
	}
	h.mu.Unlock()
	for _, held := range out {
		held.index()
	}
	return out
}

// index finds the descriptors of the catalog by signal.
func (d *description) index() {
	// Use the immutable catalog storage directly. A broad query must not scan the entire catalog
	// again for every one of its subject/signal pairs.
	d.bySignal = make(map[string][]*signals.Descriptor, len(d.catalog.Descriptors))
	for i := range d.catalog.Descriptors {
		desc := &d.catalog.Descriptors[i]
		// A descriptor with a recipe is no claim of its provider, and one whose recipe the client dropped is none either:
		// the provider does not serve the signal itself, and asked without the recipe it would answer for something else, or
		// in place of a source that works.
		if desc.Recipe == nil && !desc.RecipeDropped {
			d.bySignal[desc.ID] = append(d.bySignal[desc.ID], desc)
		}
	}
	d.recipes = publishedRecipes(d.catalog.Descriptors)
}

// failuresOf says which providers of the owner's route could not be described.
func (r *reader) failuresOf(owner access.Key) []CatalogFailure {
	var out []CatalogFailure
	for _, key := range r.routes[owner].sources {
		if failure := r.catalogs[key].failure; failure != "" {
			out = append(out, CatalogFailure{Provider: key, Class: failure, Message: failure.row().Sentence})
		}
	}
	return out
}

// published are the signals that the providers of a route publish for a subject, before any is authorized.
type published struct {
	order  []string
	claims map[string][]candidate
	// unserved are what the subject's plugin only defines, or published with a recipe that nothing can evaluate.
	unserved map[string]candidate
}

func (r *reader) publishedFor(subject signals.QuerySubject) published {
	owner := ownerOf(subject)
	out := published{order: nil, claims: make(map[string][]candidate), unserved: make(map[string]candidate)}
	route := r.routes[owner]
	for _, key := range route.sources {
		d := r.catalogs[key]
		for i := range d.catalog.Descriptors {
			desc := &d.catalog.Descriptors[i]
			direct := desc.Recipe == nil && !desc.RecipeDropped
			// A recipe of another plugin than the subject's is nothing that the hub reads.
			if !desc.Applies.Covers(subject.Subject) || (!direct && key != owner) || (direct && !route.serves(key, desc.Source.DatasourceUID)) {
				continue
			}
			if _, seen := out.claims[desc.ID]; !seen {
				out.claims[desc.ID], out.order = nil, append(out.order, desc.ID)
			}
			if direct {
				out.claims[desc.ID] = append(out.claims[desc.ID], route.direct(d, desc, subject))
			} else if _, seen := out.unserved[desc.ID]; !seen {
				out.unserved[desc.ID] = candidate{provider: d, desc: desc, failed: d.failure, foreign: false, inputs: nil, why: "", by: ""}
			}
		}
	}
	// The connection's own signals keep their order and their room: another plugin's take what is left.
	r.publishLent(&out, owner, subject)
	return out
}

// choicesFor makes the choice of each signal among the claims of the providers that are allowed. A signal that none of
// them claims, and that the subject's plugin does not publish, is not listed.
func (r *reader) choicesFor(
	subject signals.QuerySubject, from published, allowed map[access.Key]bool, narrow func([]candidate) []candidate,
) []Choice {
	owner := ownerOf(subject)
	refused := func(option candidate) bool { return !allowed[option.provider.key] }
	out := make([]Choice, 0, len(from.order))
	for _, id := range from.order {
		options := append(slices.Clone(from.claims[id]), r.recipeClaims(owner, subject, id)...)
		options = narrow(slices.DeleteFunc(options, refused))
		if len(options) == 0 {
			// The signal is there, and nothing can read it.
			defined, ok := from.unserved[id]
			if !ok {
				continue
			}
			claim := defined.claim()
			if claim.Status == signals.StatusOK {
				claim.Status, claim.Message = ClassUnsupported.Status(), ClassUnsupported.row().Sentence
				if r.needsSource(owner, subject, id) {
					claim.Message = sentenceNeedsSource
				}
			}
			out = append(out, Choice{Selected: claim, Alternatives: nil, Cut: false, Refused: false})
			continue
		}
		// The claims that the grant lets be read come first, and are the ones chosen from when there are any.
		slices.SortStableFunc(options, func(a, b candidate) int { return cmp.Compare(btoi(!a.readable()), btoi(!b.readable())) })
		readable := slices.IndexFunc(options, func(option candidate) bool { return !option.readable() })
		if readable <= 0 {
			readable = len(options)
		}
		best := choose(r.preferences, owner, id, options[:readable])
		others, cut := alternatives(options, best)
		out = append(out, Choice{Selected: options[best].claim(), Alternatives: others, Cut: cut, Refused: false})
	}
	return slices.Clip(out)
}

type candidate struct {
	provider *description
	desc     *signals.Descriptor
	// failed is why the claim cannot be read now: the failure of its provider, or, for a recipe, of its owner.
	failed Class
	// foreign says that another plugin than the subject's evaluates the claim, whose word that its source is native
	// counts for nothing in a choice.
	foreign bool
	// inputs are the names of the values that a person supplies for the claim's recipe.
	inputs []string
	// why is the host's words for a claim that the grant of its provider does not let be read, and empty for any other.
	why string
	// by is the plugin that lends the definition of the claim, and empty for one of the subject's plugin or its sources.
	by string
}

func (c candidate) readable() bool { return c.why == "" }

// taking keeps the claims that take a read, when any does. It is the one rule of which claims a read is made of: what a
// read selects and what a catalog says a read selects are the same.
func taking(options []candidate, takes func(*signals.Descriptor) bool) []candidate {
	able := func(option candidate) bool { return takes(option.desc) }
	if slices.ContainsFunc(options, able) {
		return slices.DeleteFunc(options, func(option candidate) bool { return !able(option) })
	}
	return options
}

// answering is taking for the claims that answer a window.
func answering(options []candidate, window signals.ReadWindow) []candidate {
	return taking(options, func(desc *signals.Descriptor) bool {
		_, ok := frameKind(desc, window)
		return ok
	})
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}

// sentenceOneDatasource is the host's words for a claim that cannot be kept to the datasource that was shared.
const sentenceOneDatasource = "this source reads the signal from more than one datasource, not all of them shared, and a query cannot say which is meant"

// direct is a claim that a provider of the route serves itself. A query of it names no datasource, so that a provider that
// claims the signal of a datasource that was not shared, besides one that was, cannot be told which is meant, and is not
// asked.
func (r routes) direct(d *description, desc *signals.Descriptor, subject signals.QuerySubject) candidate {
	c := candidate{provider: d, desc: desc, failed: d.failure, foreign: false, inputs: nil, why: "", by: ""}
	if c.failed == "" && slices.ContainsFunc(d.bySignal[desc.ID], func(other *signals.Descriptor) bool {
		return !r.serves(d.key, other.Source.DatasourceUID) && other.Applies.Covers(subject.Subject)
	}) {
		c.failed, c.why = ClassUnsupported, sentenceOneDatasource
	}
	return c
}

func (c candidate) claim() Claim {
	desc := *c.desc
	desc.Recipe = nil
	desc.Applies.Targets = slices.Clone(desc.Applies.Targets)
	desc.Dimensions, desc.Options = slices.Clone(desc.Dimensions), slices.Clone(desc.Options)
	claim := Claim{Descriptor: desc, Provider: c.provider.key, Status: signals.StatusOK, Message: "", Inputs: slices.Clone(c.inputs), By: c.by}
	if failure := c.failed; failure != "" {
		claim.Status, claim.Message = failure.Status(), failure.row().Sentence
	}
	if !c.readable() {
		claim.Message = c.why
	}
	return claim
}

func choose(preferences Preferences, owner access.Key, id string, options []candidate) int {
	if len(options) == 1 {
		return 0
	}
	sources := make([]signals.Source, len(options))
	for i, option := range options {
		sources[i] = option.desc.Source
		sources[i].Native = sources[i].Native && !option.foreign
		// A provider may omit its own connection in frame provenance. Preferences still distinguish
		// two configured connections of that plugin. Admission uses the unmodified source.
		sources[i].ConnectionID = option.provider.key.Connection
	}
	return preferred(preferences, owner, id, sources)
}

func ownerOf(subject signals.QuerySubject) access.Key {
	return access.Key{Plugin: subject.PluginID, Connection: subject.Subject.Route.Connection}
}

func denied() *Error { return &Error{Class: ClassDenied, cause: access.ErrNotPermitted} }

type routes struct {
	sources []access.Key
	err     error
	// chosen is what the read chose where recipes of the route's owner could serve, so that it is derived once.
	chosen map[derivation]selection
	// bound are the bindings of the owner's connection as the read took them, once.
	bound []Binding
	// refused are the additional sources that the call's own rules refused.
	refused []access.Key
	// types are the types of the subjects of the owner's connection that the read is about.
	types []string
	// lenders are the other plugins whose recipes the read joined, and lent says which types each was found to be lent.
	lenders []string
	lent    map[lentType]bool
}

// A reader stays registered through projection and the last permission check, including on a cache hit.
// Retirement can therefore fence an answer even after the provider returned. The caller's goroutine waits;
// there is no hub goroutine per reader.
type reader struct {
	ctx    context.Context
	caller invocation.Principal
	share  *share
	// background is the request's (QueryRequest.Background).
	background bool
	// rules are the request's (QueryRequest.Rules).
	rules  func(access.Key) bool
	routes map[access.Key]routes
	// lending says who is lent what, and nil where nothing is.
	lending Lending
	// lent are the keys of the catalogs of the plugins that lend definitions, which no source is asked through.
	lent map[access.Key]bool
	// whole says that the read lists the signals of its subjects, and ids are those that a read of signals asks for.
	whole bool
	ids   []string
	// every says that the read is of a whole connection, and so of every type of it.
	every bool
	// alone says that the read takes nothing from lenders.
	alone bool
	// preferences are those of this read, taken once.
	preferences Preferences
	serving     map[access.Key]signals.Provider
	catalogs    map[access.Key]*description
	count       int
	pairs       []pairSlot
	missing     int
	points      int
	bytes       int
	ready       chan struct{}
	aborted     chan struct{}
	err         error
}

// cachesAsBackground says that what only this reader asked for is cached in the background share: its principal is a
// background one, or its request says so.
func (r *reader) cachesAsBackground() bool { return r.background || r.share.key.background() }

func newReader(ctx context.Context, caller invocation.Principal, count int) *reader {
	r := new(reader)
	r.ctx, r.caller, r.count = ctx, caller, count
	r.routes = make(map[access.Key]routes)
	r.serving = make(map[access.Key]signals.Provider)
	r.catalogs = make(map[access.Key]*description)
	r.aborted = make(chan struct{})
	return r
}

func (h *Hub) authorize(
	ctx context.Context, caller invocation.Principal, subjects []signals.QuerySubject, count int, rules func(access.Key) bool,
) (*reader, error) {
	r := newReader(ctx, caller, count)
	r.rules = rules
	if err := h.subjects(r, subjects); err != nil {
		h.release(r)
		return nil, err
	}
	return r, nil
}

func (h *Hub) subjects(r *reader, subjects []signals.QuerySubject) error {
	r.preferences = h.preferencesNow()
	for _, subject := range subjects {
		key := ownerOf(subject)
		if _, seen := r.routes[key]; !seen {
			provider, err := h.reach(r, key)
			if err != nil && ClassOf(err) != ClassDenied && ClassOf(err) != ClassUnavailable {
				return err
			}
			r.routes[key] = routes{sources: []access.Key{key}, err: err, chosen: nil, bound: nil, refused: nil, types: nil, lenders: nil, lent: nil}
			if err == nil {
				r.serving[key] = provider
			}
		}
		if r.routes[key].err != nil {
			continue
		}
		if resourcev2.ValidateSubject(subject.Subject) != nil {
			return NewError(ClassInvalid)
		}
		if reference := subject.Subject.Reference; reference != nil && h.lending != nil {
			if route := r.routes[key]; !slices.Contains(route.types, reference.Address.Type) {
				route.types = append(route.types, reference.Address.Type)
				r.routes[key] = route
			}
		}
	}
	if len(r.serving) == 0 {
		return r.routes[ownerOf(subjects[0])].err
	}
	return h.current(r)
}

// An automation gets a new scope for every run. Group those scopes by grant, and agent scopes by
// session, so opening another scope cannot multiply a background principal's share.
type principalKey struct {
	kind invocation.Kind
	id   string
}

func principalOf(caller invocation.Principal) principalKey {
	key := principalKey{kind: caller.Kind(), id: ""}
	switch key.kind {
	case invocation.KindHost, invocation.KindWindow, invocation.KindPlugin, invocation.KindPluginUI:
		key.id = caller.Owner()
	case invocation.KindAgent:
		key.id = caller.Session()
	case invocation.KindAutomation:
		key.id, _, _ = caller.Grant()
	}
	return key
}

func (k principalKey) background() bool {
	return k.kind == invocation.KindAgent || k.kind == invocation.KindAutomation
}

type usage struct {
	readers int
	pairs   int
}

func (u usage) full(count int) bool {
	return u.readers >= MaxPrincipalInterests || count > MaxPrincipalPairs-u.pairs
}

type share struct {
	usage
	key      principalKey
	turn     uint64
	pollTurn uint64
}

func (h *Hub) reserve(r *reader, key access.Key) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.reserveLocked(r, key)
}

func (h *Hub) reserveLocked(r *reader, key access.Key) error {
	if err := r.ctx.Err(); err != nil {
		return err
	}
	if r.err != nil {
		return r.err
	}
	if h.closed {
		return NewError(ClassUnavailable)
	}
	if err := checkKey(key); err != nil {
		return err
	}
	if len(r.catalogs) == CatalogEntries {
		return NewError(ClassTooLarge)
	}
	if !h.readers[r] {
		if len(h.readers) >= MaxInterests || r.count > MaxRequestedPairs-h.requested {
			return NewError(ClassTooLarge)
		}
		if !h.admitShareLocked(r) {
			return NewError(ClassTooLarge)
		}
		h.readers[r] = true
		h.requested += r.count
	}
	r.catalogs[key] = nil
	return nil
}

func (h *Hub) admitShareLocked(r *reader) bool {
	key := principalOf(r.caller)
	s := h.shares[key]
	var used usage
	if s != nil {
		used = s.usage
	}
	if key.background() {
		if h.background.full(r.count) || used.readers >= MaxBackgroundInterests || r.count > MaxBackgroundPairs-used.pairs {
			return false
		}
		h.background.readers++
		h.background.pairs += r.count
	} else if used.full(r.count) {
		return false
	}
	if s == nil {
		s = new(share)
		s.key, s.turn = key, h.sequenceLocked()
		s.pollTurn = s.turn
		h.shares[key] = s
	}
	s.readers++
	s.pairs += r.count
	r.share = s
	return true
}

func (h *Hub) discover(r *reader) error {
	if err := h.startDiscovery(r); err != nil {
		return err
	}
	if r.whole || r.every {
		if err := h.boundLenders(r); err != nil {
			return err
		}
	}
	return r.waitCatalogs()
}

func (h *Hub) startDiscovery(r *reader) error {
	r.lending = h.lending
	for owner, route := range r.routes {
		if route.err != nil {
			continue
		}
		if h.sources != nil {
			if err := h.resolve(r, owner, route); err != nil {
				return err
			}
			route = r.routes[owner]
		}
		if err := h.joinLenders(r, owner, route); err != nil {
			return err
		}
	}
	return h.joinCatalogs(r)
}

// A refused additional source is invisible, including to the key limit. Its existence, failure and
// descriptors never enter this reader's result. Only the provider returned by reach may serve the key.
func (h *Hub) resolve(r *reader, owner access.Key, route routes) error {
	var keys []access.Key
	// The saved bindings are taken once, and say both who is asked and, for the read, what narrows them.
	if h.bindings != nil {
		route.bound = h.bindings.Bindings(owner)
		for _, binding := range route.bound {
			keys = append(keys, binding.Provider)
		}
	} else {
		keys = h.sources(owner)
	}
	for _, key := range keys {
		if slices.Contains(route.sources, key) {
			continue
		}
		if r.serving[key] == nil {
			provider, err := h.reach(r, key)
			if err != nil {
				// What a call's own rules refuse still takes part in the choice, from what is held of it.
				if ClassOf(err) == ClassDenied && r.rules != nil && !slices.Contains(route.refused, key) {
					route.refused = append(route.refused, key)
				}
				if ClassOf(err) == ClassDenied || ClassOf(err) == ClassUnavailable {
					continue
				}
				return err
			}
			r.serving[key] = provider
		}
		route.sources = append(route.sources, key)
	}
	r.routes[owner] = route
	return nil
}

func checkKey(key access.Key) error {
	if len(key.Plugin) > signals.MaxIDBytes || len(key.Connection) > signals.MaxIDBytes {
		return NewError(ClassTooLarge)
	}
	request := signals.DescribeRequest{Connection: key.Connection}
	if key.Plugin == "" || !utf8.ValidString(key.Plugin) || request.Validate() != nil {
		return NewError(ClassInvalid)
	}
	return nil
}

func (h *Hub) permissions(r *reader) map[access.Key]bool {
	allowed := make(map[access.Key]bool, len(r.catalogs))
	for key := range r.catalogs {
		// Nothing is read through a plugin that lends definitions, so no permission on it is asked.
		if !r.lent[key] {
			allowed[key] = h.permits(r, key)
		}
	}
	return allowed
}

// description is a queued, running or completed Describe. A successful result lives until expires;
// a failure is visible only to its current readers. Only a validated catalog can supply query descriptors.
type description struct {
	key      access.Key
	provider signals.Provider
	queued   time.Time
	order    uint64
	used     uint64
	job      *job
	refs     int
	done     chan struct{}
	expires  time.Time
	catalog  signals.Catalog
	bySignal map[string][]*signals.Descriptor
	// recipes are the descriptors whose recipes another source may evaluate, by signal (publishedRecipes).
	recipes map[string][]*signals.Descriptor
	failure Class

	// Stable across refreshes of the same epoch, never reused after retirement or eviction.
	generation uint64
}

func (h *Hub) joinCatalogs(r *reader) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if err := r.ctx.Err(); err != nil {
		return err
	}
	if r.err != nil {
		return r.err
	}
	now := time.Now()
	for {
		needed := 0
		for key := range r.catalogs {
			if h.catalogs[key] == nil {
				needed++
			}
		}
		if excess := len(h.catalogs) + needed - CatalogEntries; excess <= 0 || h.pruneCatalogsLocked(r, excess) {
			break
		}
		// The connection's own sources come first: a read that does not fit goes on without what other plugins lend.
		if !r.dropLent() {
			return NewError(ClassTooLarge)
		}
	}
	// Starts are apart, in the order that they are queued in: the connection's own sources are queued before any lender.
	for _, lent := range [...]bool{false, true} {
		for key := range r.catalogs {
			if r.lent[key] != lent {
				continue
			}
			d := h.catalogs[key]
			if d == nil || (!d.expires.IsZero() && !now.Before(d.expires)) {
				fresh := new(description)
				fresh.key, fresh.queued, fresh.done = key, now, make(chan struct{})
				fresh.order, fresh.provider = h.sequenceLocked(), r.serving[key]
				fresh.generation = fresh.order
				if d != nil {
					fresh.catalog, fresh.generation = d.catalog, d.generation
				}
				d = fresh
				h.catalogs[key] = d
			}
			d.used = h.sequenceLocked()
			d.refs++
			r.catalogs[key] = d
		}
	}
	h.scheduleLocked()
	return nil
}

// Never evict a joined description, or a hit needed by the reader itself. A full cache is not a
// full queue: only live readers can keep an idle catalog from making room for a new connection.
func (h *Hub) pruneCatalogsLocked(r *reader, excess int) bool {
	var candidates [CatalogEntries]*description
	idle := candidates[:0]
	for key, d := range h.catalogs {
		if _, needed := r.catalogs[key]; !needed && d.refs == 0 {
			idle = append(idle, d)
		}
	}
	if len(idle) < excess {
		return false
	}
	slices.SortFunc(idle, func(a, b *description) int { return cmp.Compare(a.used, b.used) })
	for _, d := range idle[:excess] {
		h.cache.invalidate(d.key)
		delete(h.catalogs, d.key)
	}
	return true
}

func (r *reader) waitCatalogs() error {
	for key, d := range r.catalogs {
		select {
		case <-r.ctx.Done():
			return r.ctx.Err()
		case <-r.aborted:
			return r.err
		case <-d.done:
			// What a lender says of itself too largely is its own loss.
			if d.failure == ClassTooLarge && !r.lent[key] {
				return NewError(ClassTooLarge)
			}
		}
	}
	return r.ctx.Err()
}

// The SDK's size is the cache charge. Check each descriptor explicitly before it can ever reach Ask.
// Neither a source plugin nor an explicit connection may disagree with the provider the host asked.
func validateCatalog(key access.Key, catalog signals.Catalog) Class {
	if len(catalog.Descriptors) > signals.MaxDescriptors || catalog.Size() > CatalogEntryBytes {
		return ClassTooLarge
	}
	for i := range catalog.Descriptors {
		d := &catalog.Descriptors[i]
		if d.Validate() != nil || d.Source.PluginID != key.Plugin || (d.Source.ConnectionID != "" && d.Source.ConnectionID != key.Connection) {
			return ClassInvalid
		}
	}
	if catalog.Validate() != nil {
		return ClassInvalid
	}
	for i := range catalog.Evaluators {
		source := &catalog.Evaluators[i].Source
		if source.PluginID != key.Plugin || (source.ConnectionID != "" && source.ConnectionID != key.Connection) {
			return ClassInvalid
		}
	}
	return ""
}

func (d *description) describe(ctx context.Context, provider signals.Provider) (signals.Catalog, Class) {
	catalog, err := provider.Describe(ctx, signals.DescribeRequest{Connection: d.key.Connection})
	if failure := validateCatalog(d.key, catalog); failure != "" {
		return signals.Catalog{Descriptors: nil, Epoch: "", Evaluators: nil, Configure: false}, failure
	}
	catalog.Descriptors = slices.Clone(catalog.Descriptors)
	catalog.Evaluators = slices.Clone(catalog.Evaluators)
	for i := range catalog.Descriptors {
		desc := &catalog.Descriptors[i]
		desc.Applies.Targets = slices.Clone(desc.Applies.Targets)
		desc.Dimensions, desc.Options = slices.Clone(desc.Dimensions), slices.Clone(desc.Options)
		if desc.Recipe != nil {
			recipe := cloneRecipe(*desc.Recipe)
			desc.Recipe = &recipe
		}
	}
	if err != nil {
		return catalog, ProviderClassOf(err)
	}
	return catalog, ""
}

func cloneRecipe(recipe signals.Recipe) signals.Recipe {
	recipe.Params = slices.Clone(recipe.Params)
	return recipe
}

func (h *Hub) describedLocked(d *description, catalog signals.Catalog, failure Class) {
	if h.catalogs[d.key] != d {
		return
	}
	if failure == "" {
		if catalog.Epoch != d.catalog.Epoch {
			d.generation = d.order
			h.invalidateLocked(d.key, d)
		}
		d.catalog = catalog
		d.expires = time.Now().Add(CatalogTTL)
	} else {
		// On a failed refresh retain only enough information to report a status. Never query from it.
		if len(catalog.Descriptors) != 0 || len(catalog.Evaluators) != 0 {
			d.catalog = catalog
		}
		d.failure = failure
		d.expires = time.Now()
		// A lender that failed is not asked again before its description would have been.
		if d.key.Connection == LentConnection {
			d.expires = d.expires.Add(CatalogTTL)
		}
	}
	d.index()
	d.job, d.provider = nil, nil
	close(d.done)
}

func (h *Hub) current(r *reader) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if err := r.ctx.Err(); err != nil {
		return err
	}
	return r.err
}

func (h *Hub) release(r *reader) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.readers[r] {
		h.detachLocked(r)
		h.scheduleLocked()
	}
}

func (h *Hub) abortLocked(r *reader, err error) {
	if !h.readers[r] {
		return
	}
	r.err = err
	if p := h.pollers[r]; p != nil {
		p.interest.err = err
		if p.interest.cause == "" {
			p.interest.cause = readCause(err)
		}
	}
	close(r.aborted)
	h.detachLocked(r)
}

func (h *Hub) detachLocked(r *reader) {
	if !h.readers[r] {
		return
	}
	delete(h.readers, r)
	if p := h.pollers[r]; p != nil {
		delete(h.pollers, r)
		p.interest.r = nil
		p.cancel()
	}
	h.requested -= r.count
	s := r.share
	s.readers--
	s.pairs -= r.count
	if s.key.background() {
		h.background.readers--
		h.background.pairs -= r.count
	}
	if s.readers == 0 {
		delete(h.shares, s.key)
	}
	h.leaveCatalogsLocked(r)
	for i := range r.pairs {
		for p := range r.pairs[i].demands {
			h.dropLocked(r, p)
		}
	}
}

func (h *Hub) leaveCatalogsLocked(r *reader) {
	for key, d := range r.catalogs {
		if d != nil { // Nil while sources are resolved.
			h.leaveLocked(key, d)
		}
	}
}

// leaveLocked gives up one reader's hold of a description.
func (h *Hub) leaveLocked(key access.Key, d *description) {
	d.refs--
	if d.refs != 0 || h.catalogs[key] != d || !d.expires.IsZero() {
		return
	}
	if d.job != nil {
		// What a lender has been asked and has not said yet is heard out, so that the next read has it.
		if key.Connection == LentConnection {
			return
		}
		d.job.retire()
	}
	// One that has not started goes with its last reader: only a reader's can be started.
	delete(h.catalogs, key)
}
