package resource

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"sync"
	"unicode/utf16"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/derived"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// What the host says of a resource a window shows, to the offers that stand at it: its own reading of the record it
// holds at the key (the address, the incarnation, the name, the scope, the representation and the facts that the offers
// name of those the type declares), and the `label` tests of those offers. A page states the key and nothing else of it is taken from the page. A label is answered yes, no or not
// known and never with its value: the rule of what may be said of one is the SDK's
// ([resourcev2.HistoryPolicy.LabelDisposition]), which checks read by too. The host reads what it holds already and
// opens no source for it.

// EventShownChanged tells a window that an answer it was given about a resource changed: it asks again. It goes to the
// window that asked and names what it asked about; a page of a browser is told no names.
const EventShownChanged = "resource/shown/changed"

// ShownChange is the payload of EventShownChanged.
type ShownChange struct {
	PluginID     string `json:"pluginId"`
	ConnectionID string `json:"connectionId"`
	Key          string `json:"key"`
}

//nolint:gochecknoinits // Wails discovers event types only from direct RegisterEvent calls, which it asks to be made in init functions.
func init() {
	application.RegisterEvent[ShownChange](EventShownChanged)
}

// LabelTest asks whether a resource has a label, or has it with a value.
type LabelTest struct {
	Label  string  `json:"label"`
	Equals *string `json:"equals,omitempty"`
}

// LabelAnswer is one of the three answers.
type LabelAnswer string

const (
	LabelYes     LabelAnswer = "yes"
	LabelNo      LabelAnswer = "no"
	LabelUnknown LabelAnswer = "unknown"
)

// ShownResource is the host's reading of a resource it holds.
type ShownResource struct {
	// Reference is the address and the incarnation the host holds at the key.
	Reference resourcev2.ResourceReference `json:"reference"`
	// Name is what the host calls the object: the plugin's name for it where that may be told, else its id. It is absent
	// where it is longer than a fact may be.
	Name string `json:"name,omitempty"`
	// Scope is "<dimension>=<value>" in the order of the type's identity dimensions, and nil where a fact could not carry it.
	Scope []string `json:"scope"`
	// Version is the representation the object was served in.
	Version string `json:"version,omitempty"`
	// Facts are those of the named facts that the object has: a text, a number or a list of texts. None is told of a type
	// that is sensitive or hidden from agents.
	Facts map[string]any `json:"facts,omitempty"`
}

// ShownAnswers are the answers about one resource: one for each label test, and the host's reading of the resource, which
// is nil while the host holds none of it in the asking connection.
type ShownAnswers struct {
	Labels   []LabelAnswer  `json:"labels"`
	Resource *ShownResource `json:"resource"`
}

const (
	// maxLabelTests is how many tests one call asks of a resource, and maxShownResources how many resources a window is
	// told about at once. The window asks for what it draws: more is a fault of the host, not of a plugin.
	maxLabelTests     = 64
	maxShownResources = 256
	maxShownKeyBytes  = 4096
	maxShownPageBytes = 64
	// maxShownFacts is how many facts one ask names: no more than a type declares.
	maxShownFacts     = resourcev2.MaxFactFields
	maxShownFactBytes = resourcev2.MaxFactNameBytes
	// A manifest bounds a label test to 317 characters and its value to 256, counted as UTF-16 units, and a unit is at most
	// three bytes: what a manifest may hold is never refused here, and what is longer is refused before it is copied.
	maxLabelNameBytes  = 3 * 317
	maxLabelValueBytes = 3 * 256
)

// shownAsk is what one window asked about one resource, kept so that a change can be told.
type shownAsk struct {
	change ShownChange
	tests  []LabelTest
	facts  []string
	// number is the count of the ask in the page life that sent it, which page names: a release ends the ask of both and no other,
	// and an ask of a lower number of the same page never replaces one of a higher.
	page   string
	number int
	// The provider, the type and what may be said of its labels are of the catalog of the admitted connection, and
	// authorities are that connection's own, also where another connection reaches the same cluster: nothing is answered of
	// a resource that was read under another's.
	provider   string
	history    *resourcev2.HistoryPolicy
	dimensions []resourcev2.Dimension
	typ        string
	// withheld says that no fact of the type is told: it is sensitive or hidden from agents.
	withheld    bool
	authorities *AuthorityResolver
	last        ShownAnswers
	window      application.Window
	release     func()
}

// shownAsks are the asks of the windows, by owner and by what each asks about.
type shownAsks struct {
	mu     sync.Mutex
	owners map[string]map[ShownChange]*shownAsk
}

func errShownLimit() error {
	return resourcev2.NewError("RESOURCE_LIMIT", "Too many label tests were asked at once.")
}

// ShownAsk is one resource a window asks about: the count of the ask in the life of its page, the label tests and the
// names of the facts to tell with the reading.
type ShownAsk struct {
	Key    string      `json:"key"`
	Number int         `json:"number"`
	Tests  []LabelTest `json:"tests"`
	Facts  []string    `json:"facts"`
}

// labelAnswers answers each test from what the host holds of the resource now.
func (c *controller) shownAnswers(ask *shownAsk) ShownAnswers {
	answers := make([]LabelAnswer, len(ask.tests))
	held, holding := c.visuals.Held(ask.change.Key)
	known := holding && held.Type == ask.typ && held.Provider == ask.provider
	if known {
		authority, bound := ask.authorities.Bound(ask.change.PluginID, ask.change.ConnectionID, held.Provider, held.Type)
		known = bound && authority == held.Authority
	}
	var shown *ShownResource
	if known && held.Incarnation != "" {
		shown = readingOf(ask.change.Key, &held, ask.dimensions)
		if !ask.withheld {
			shown.Facts = shownFacts(held.Facts, ask.facts)
		}
	}
	known = known && held.HasLabels
	history := ask.history
	for i, test := range ask.tests {
		switch value, has := held.Labels[test.Label]; {
		case !known:
			answers[i] = LabelUnknown
		case has && history.LabelDisposition(test.Label, value) == resourcev2.LabelRecord && (history == nil || !history.Sensitive) &&
			(test.Equals == nil || *test.Equals == value):
			answers[i] = LabelYes
		default:
			answers[i] = LabelNo
		}
	}
	return ShownAnswers{Labels: answers, Resource: shown}
}

// shownFor answers what the window that ctx is of asks of the resources of one connection, and remembers each ask so that
// the window is told of a change. The resources are answered from the catalog the host holds of the connection: the
// plugin is asked for it only where none is held. A resource past what the window may ask about is answered with nil.
//
//nolint:nonamedreturns // Deferred finishResource classifies the returned error.
func (c *controller) shownFor(
	ctx context.Context, pluginID, connection, page string, asks []ShownAsk,
) (_ []*ShownAnswers, retErr error) {
	if len(page) > maxShownPageBytes || len(asks) > maxShownResources ||
		slices.ContainsFunc(asks, func(ask ShownAsk) bool { return !shownBounds(ask.Key, ask.Tests, ask.Facts) }) {
		return nil, errShownLimit()
	}
	ctx, err := c.admitShown(ctx, pluginID, connection)
	if err != nil {
		return nil, err
	}
	defer finishResource(ctx, &retErr)
	request, _ := invocation.FromContext(ctx)
	owner := request.Principal().Owner()
	window, _ := ctx.Value(application.WindowKey).(application.Window)
	if c.visuals == nil || window == nil || request.Principal().Kind() != invocation.KindWindow {
		return nil, resourcev2.NewError("UNSUPPORTED", "Labels are answered to a window of the host.")
	}
	catalog, held := c.heldCatalog(pluginID, connection)
	if !held {
		if catalog, err = c.shownCatalog(ctx, pluginID, connection); err != nil {
			return nil, err
		}
	}
	authorities := c.shownAuthorities(pluginID)
	answers := make([]*ShownAnswers, len(asks))
	for i, asked := range asks {
		ask := newShownAsk(pluginID, connection, asked.Key, asked.Tests, asked.Facts, &catalog, authorities)
		ask.page, ask.number, ask.window = page, asked.Number, window
		kept, keepErr := c.keepShownAsk(owner, ask, &catalog)
		switch {
		case keepErr == nil:
			answers[i] = &kept
		case resourcev2.ErrorCode(keepErr) != scopeCodeResourceLimit:
			return nil, keepErr
		}
	}
	return answers, nil
}

// ReadShown answers as ShownResource does for the host's own checks, and keeps nothing: what a command of a resource's
// menu is asked for is held to it.
//
//nolint:nonamedreturns // Deferred finishResource classifies the returned error.
func (c *controller) ReadShown(ctx context.Context, pluginID, connection, key string, tests []LabelTest, facts []string) (_ ShownAnswers, retErr error) {
	var none ShownAnswers
	if !shownBounds(key, tests, facts) {
		return none, errShownLimit()
	}
	ctx, err := c.admitShown(ctx, pluginID, connection)
	if err != nil {
		return none, err
	}
	defer finishResource(ctx, &retErr)
	if c.visuals == nil {
		return none, resourcev2.NewError("UNSUPPORTED", "Labels are not answered here.")
	}
	catalog, err := c.shownCatalog(ctx, pluginID, connection)
	if err != nil {
		return none, err
	}
	ask := newShownAsk(pluginID, connection, key, tests, facts, &catalog, c.shownAuthorities(pluginID))
	held, _ := c.visuals.Held(key)
	ask.typed(&catalog, held.Type)
	return c.shownAnswers(ask), nil
}

// HeldIncarnation is the incarnation of the resource at key as the host itself holds it on connection of pluginID now, and
// false where it holds none that was read under that connection's authority. It asks no plugin.
func (c *controller) HeldIncarnation(pluginID, connection, key string) (string, bool) {
	if c.visuals == nil {
		return "", false
	}
	held, holding := c.visuals.Held(key)
	if !holding {
		return "", false
	}
	c.finite.mu.Lock()
	authorities := c.catalogAuthorityResolverLocked(pluginID)
	c.finite.mu.Unlock()
	authority, bound := authorities.Bound(pluginID, connection, held.Provider, held.Type)
	return held.Incarnation, bound && authority == held.Authority && held.Incarnation != ""
}

// shownBounds says whether a resource may be asked about with these tests and facts, before anything of them is copied.
func shownBounds(key string, tests []LabelTest, facts []string) bool {
	if len(tests) > maxLabelTests || key == "" || len(key) > maxShownKeyBytes || len(facts) > maxShownFacts ||
		slices.ContainsFunc(facts, func(name string) bool { return len(name) > maxShownFactBytes }) {
		return false
	}
	for _, test := range tests {
		if len(test.Label) > maxLabelNameBytes || test.Equals != nil && len(*test.Equals) > maxLabelValueBytes {
			return false
		}
	}
	return true
}

func (c *controller) admitShown(ctx context.Context, pluginID, connection string) (context.Context, error) {
	return c.admit(ctx, "resource.ShownResource", invocation.Target{
		Provider: pluginID, Connection: connection, ResourceType: "", Object: "", Action: "", Scope: nil,
	})
}

// shownCatalog asks the plugin for the catalog of the admitted connection.
func (c *controller) shownCatalog(ctx context.Context, pluginID, connection string) (resourcev2.Catalog, error) {
	return c.Catalog(ctx, pluginID, resourcev2.CatalogRequest{Route: resourcev2.AccessRoute{Connection: connection}, Refresh: false})
}

func (c *controller) shownAuthorities(pluginID string) *AuthorityResolver {
	c.finite.mu.Lock()
	defer c.finite.mu.Unlock()
	return c.catalogAuthorityResolverLocked(pluginID)
}

// newShownAsk makes an ask of a resource with what it is answered from: the catalog of its connection and the
// authorities of its types.
func newShownAsk(pluginID, connection, key string, tests []LabelTest, facts []string, catalog *resourcev2.Catalog, authorities *AuthorityResolver) *shownAsk {
	return &shownAsk{
		change: ShownChange{PluginID: pluginID, ConnectionID: connection, Key: key}, tests: slices.Clone(tests), facts: slices.Clone(facts), page: "", number: 0,
		provider: catalog.Provider, history: nil, dimensions: nil, typ: "", withheld: false, authorities: authorities, last: ShownAnswers{Labels: nil, Resource: nil}, window: nil, release: nil,
	}
}

// typed gives an ask what the catalog says of the type of the held resource: the type says what of a label may be
// answered and in which order its scope reads.
func (a *shownAsk) typed(catalog *resourcev2.Catalog, held string) {
	if at := typeIndex(catalog, held); at >= 0 {
		declared := &catalog.Types[at]
		a.history, a.typ, a.dimensions = declared.History, held, declared.IdentityDimensions
		a.withheld = declared.HiddenFromAgents() || declared.History != nil && declared.History.Sensitive
	}
}

// keepShownAsk answers an ask and keeps it for its owner, so that the window is told of a change.
func (c *controller) keepShownAsk(owner string, ask *shownAsk, catalog *resourcev2.Catalog) (ShownAnswers, error) {
	var none ShownAnswers
	c.shownAsks.mu.Lock()
	defer c.shownAsks.mu.Unlock()
	if c.sources.delivery.Retired(owner) {
		return none, resourcev2.NewError("RESET_REQUIRED", "The window is gone.")
	}
	asks := c.shownAsks.owners[owner]
	change := ask.change
	previous := asks[change]
	if previous == nil && len(asks) >= maxShownResources {
		return none, errShownLimit()
	}
	// An ask that a later one of the same page overtook is answered and not kept: the later one is what is told of changes.
	late := previous != nil && previous.page == ask.page && ask.number < previous.number
	if !late {
		if previous != nil {
			previous.release()
		}
		ask.release = c.visuals.Watch(change.Key, func() { c.shownChanged(owner, change) })
	}
	// The type says what of a label may be answered. It is looked up once the watch stands: a resource that comes before is seen here,
	// and one that comes after is told.
	held, _ := c.visuals.Held(change.Key)
	ask.typed(catalog, held.Type)
	ask.last = c.shownAnswers(ask)
	if late {
		return ask.last, nil
	}
	if asks == nil {
		asks = map[ShownChange]*shownAsk{}
		if c.shownAsks.owners == nil {
			c.shownAsks.owners = map[string]map[ShownChange]*shownAsk{}
		}
		c.shownAsks.owners[owner] = asks
	}
	asks[change] = ask
	return ask.last, nil
}

// shownChanged tells a window whose answers about a resource are no longer what it was given. While the type of the
// resource was not held when it asked, any change of it is told, so that the window asks with the type known.
func (c *controller) shownChanged(owner string, asked ShownChange) {
	c.shownAsks.mu.Lock()
	ask := c.shownAsks.owners[owner][asked]
	if ask == nil {
		c.shownAsks.mu.Unlock()
		return
	}
	if ask.typ != "" && ask.last.same(c.shownAnswers(ask)) {
		c.shownAsks.mu.Unlock()
		return
	}
	window, change := ask.window, ask.change
	c.shownAsks.mu.Unlock()
	if invocation.IsBrowserPage(window) {
		change = ShownChange{PluginID: "", ConnectionID: "", Key: ""}
	}
	emitTo(window, EventShownChanged, change)
}

// releaseShown ends the ask of a window that matches, or with no match all that it asked.
func (c *controller) releaseShown(owner string, match func(*shownAsk) bool) {
	c.shownAsks.mu.Lock()
	defer c.shownAsks.mu.Unlock()
	asks := c.shownAsks.owners[owner]
	for _, at := range slices.Collect(maps.Keys(asks)) {
		if match == nil || match(asks[at]) {
			asks[at].release()
			delete(asks, at)
		}
	}
	if len(asks) == 0 {
		delete(c.shownAsks.owners, owner)
	}
}

// ShownResource answers about resources a window shows, one answer for each ask and in their order: its own reading of
// the resource, and of each test whether the resource has the label: yes, no, or not known. An answer is nil where the
// window already asks about as many resources as it may. The window is told when an answer changes
// (EventShownChanged), until it releases the resource or goes.
func (s *ServiceWrapper) ShownResource(
	ctx context.Context, pluginID, connectionID, page string, asks []ShownAsk,
) ([]*ShownAnswers, error) {
	ctx = s.realmContext(ctx)
	ctrl, ok := s.Ctrl.(*controller)
	if !ok {
		return nil, resourcev2.NewError("UNSUPPORTED", "Labels are not answered here.")
	}
	return ctrl.shownFor(ctx, pluginID, connectionID, page, asks)
}

// ShownRelease ends the asks of those numbers of a page about resources of a connection; a later ask of one stands.
func (s *ServiceWrapper) ShownRelease(ctx context.Context, pluginID, connectionID, page string, asks []ShownAsk) error {
	ctx = s.realmContext(ctx)
	ctrl, ok := s.Ctrl.(*controller)
	// A release admits nothing: it ends only what the caller itself asked.
	principal, known := invocation.PrincipalOf(ctx)
	if ok && known {
		ended := make(map[string]int, len(asks))
		for _, asked := range asks {
			ended[asked.Key] = asked.Number
		}
		ctrl.releaseShown(principal.Owner(), func(ask *shownAsk) bool {
			number, listed := ended[ask.change.Key]
			return listed && ask.number == number && ask.page == page && ask.change.PluginID == pluginID && ask.change.ConnectionID == connectionID
		})
	}
	return nil
}

// same reports whether two answers say the same, so that a window is told only of a change.
func (a ShownAnswers) same(b ShownAnswers) bool {
	if !slices.Equal(a.Labels, b.Labels) || (a.Resource == nil) != (b.Resource == nil) {
		return false
	}
	if a.Resource == nil {
		return true
	}
	x, y := a.Resource, b.Resource
	return x.Name == y.Name && x.Version == y.Version && slices.Equal(x.Scope, y.Scope) && maps.EqualFunc(x.Facts, y.Facts, sameShownFact) &&
		*x.Reference.Incarnation == *y.Reference.Incarnation
}

// The bounds of a fact that is text, and of one that is a list: what a command takes of each (extension_command.go).
const (
	maxShownTextBytes  = 4096
	maxShownScopeItems = 64
	maxShownScopeUnits = 256
)

// shownFacts are those of the named facts that the object has and a condition can test: a text, a number or a list of
// texts.
func shownFacts(held *derived.FactSet, names []string) map[string]any {
	var told map[string]any
	for _, name := range names {
		value, has := held.Lookup(name)
		if !has {
			continue
		}
		if plain, testable := value.Plain(); testable {
			if told == nil {
				told = make(map[string]any, len(names))
			}
			told[name] = plain
		}
	}
	return told
}

func sameShownFact(a, b any) bool {
	if list, ok := a.([]any); ok {
		other, same := b.([]any)
		return same && slices.Equal(list, other)
	}
	_, list := b.([]any)
	return !list && a == b
}

// readingOf is the reading of a held resource. The id is read from the key, which is the host's own encoding of the address
// and was found as it is.
func readingOf(key string, held *derived.Held, dimensions []resourcev2.Dimension) *ShownResource {
	// [version, provider, authority, type, scope, id]
	var parts []any
	if json.Unmarshal([]byte(key), &parts) != nil || len(parts) == 0 {
		return nil
	}
	id, ok := parts[len(parts)-1].(string)
	if !ok {
		return nil
	}
	incarnation := held.Incarnation
	name := held.Name
	if len(name) > maxShownTextBytes {
		name = ""
	}
	return &ShownResource{
		Reference: resourcev2.ResourceReference{
			Address: resourcev2.ResourceAddress{
				Provider: held.Provider, Authority: held.Authority, Type: held.Type, Scope: slices.Clone(held.Scope), ID: id,
			},
			Incarnation: &incarnation,
		},
		Name: name, Scope: shownScope(dimensions, held.Scope), Version: held.Version, Facts: nil,
	}
}

// shownScope is the scope of a resource as a fact: "<dimension>=<value>" in the order of the type's identity dimensions,
// and nil where a fact could not carry it.
func shownScope(dimensions []resourcev2.Dimension, held []resourcev2.ScopeEntry) []string {
	scope := make([]string, 0, min(len(dimensions), maxShownScopeItems))
	for _, dimension := range dimensions {
		at := slices.IndexFunc(held, func(entry resourcev2.ScopeEntry) bool { return entry.Dimension == dimension.Name })
		if at < 0 {
			continue
		}
		item := dimension.Name + "=" + held[at].Value
		if len(scope) == maxShownScopeItems || utf16Len(item) > maxShownScopeUnits {
			return nil
		}
		scope = append(scope, item)
	}
	return scope
}

func utf16Len(text string) int {
	n := 0
	for _, r := range text {
		n += utf16.RuneLen(r)
	}
	return n
}
