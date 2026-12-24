package resource

import (
	"context"
	"maps"
	"slices"
	"sync"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The `label` tests of the offers at the resource a window shows. The host answers yes, no or not known and never the
// value: a page need not hold the labels of what it shows, and the rule of what may be said of one is the SDK's
// ([resourcev2.HistoryPolicy.LabelDisposition]), which checks read by too. The host reads what it holds already and
// opens no source for it.

// EventLabelsChanged tells a window that an answer it was given about a resource changed: it asks again. It goes to the
// window that asked and names what it asked about; a page of a browser is told no names.
const EventLabelsChanged = "resource/labels/changed"

// LabelsChange is the payload of EventLabelsChanged.
type LabelsChange struct {
	PluginID     string `json:"pluginId"`
	ConnectionID string `json:"connectionId"`
	Key          string `json:"key"`
}

//nolint:gochecknoinits // Wails discovers event types only from direct RegisterEvent calls, which it asks to be made in init functions.
func init() {
	application.RegisterEvent[LabelsChange](EventLabelsChanged)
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

const (
	// maxLabelTests is how many tests one call asks of a resource, and maxLabelResources how many resources a window is
	// told about at once. The window asks for what it draws: more is a fault of the host, not of a plugin.
	maxLabelTests     = 64
	maxLabelResources = 256
	maxLabelKeyBytes  = 4096
	maxLabelPageBytes = 64
	// A manifest bounds a label test to 317 characters and its value to 256, counted as UTF-16 units, and a unit is at most
	// three bytes: what a manifest may hold is never refused here, and what is longer is refused before it is copied.
	maxLabelNameBytes  = 3 * 317
	maxLabelValueBytes = 3 * 256
)

// labelAsk is what one window asked about one resource, kept so that a change can be told.
type labelAsk struct {
	change LabelsChange
	tests  []LabelTest
	// number is the count of the ask in the page life that sent it, which page names: a release ends the ask of both and no other,
	// and an ask of a lower number of the same page never replaces one of a higher.
	page   string
	number int
	// The provider, the type and what may be said of its labels are of the catalog of the admitted connection, and
	// authorities says which cluster that connection is: nothing is answered of a resource of another.
	provider    string
	history     *resourcev2.HistoryPolicy
	typ         string
	authorities *AuthorityResolver
	last        []LabelAnswer
	window      application.Window
	release     func()
}

// labelAsks are the asks of the windows, by owner and by what each asks about.
type labelAsks struct {
	mu     sync.Mutex
	owners map[string]map[LabelsChange]*labelAsk
}

func errLabelLimit() error {
	return resourcev2.NewError("RESOURCE_LIMIT", "Too many label tests were asked at once.")
}

// labelAnswers answers each test from what the host holds of the resource now.
func (c *controller) labelAnswers(ask *labelAsk) []LabelAnswer {
	answers := make([]LabelAnswer, len(ask.tests))
	held, known := c.visuals.Labels(ask.change.Key)
	if known {
		known = held.Type == ask.typ && held.Provider == ask.provider
	}
	if known {
		authority, bound := ask.authorities.Bound(ask.change.PluginID, ask.change.ConnectionID, held.Provider, held.Type)
		known = bound && authority == held.Authority
	}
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
	return answers
}

// labelAnswersFor answers the tests of the window that ctx is of, and remembers them so that it is told of a change.
//
//nolint:nonamedreturns // Deferred finishResource classifies the returned error.
func (c *controller) labelAnswersFor(
	ctx context.Context, pluginID, connection, key, page string, number int, tests []LabelTest,
) (_ []LabelAnswer, retErr error) {
	if len(tests) == 0 || len(tests) > maxLabelTests || key == "" || len(key) > maxLabelKeyBytes || len(page) > maxLabelPageBytes {
		return nil, errLabelLimit()
	}
	for _, test := range tests {
		if len(test.Label) > maxLabelNameBytes || test.Equals != nil && len(*test.Equals) > maxLabelValueBytes {
			return nil, errLabelLimit()
		}
	}
	ctx, err := c.admit(ctx, "resource.LabelAnswers", invocation.Target{Provider: pluginID, Connection: connection, ResourceType: "", Object: "", Action: "", Scope: nil})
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
	catalog, err := c.Catalog(ctx, pluginID, resourcev2.CatalogRequest{Route: resourcev2.AccessRoute{Connection: connection}, Refresh: false})
	if err != nil {
		return nil, err
	}
	ask := &labelAsk{
		change: LabelsChange{PluginID: pluginID, ConnectionID: connection, Key: key}, tests: slices.Clone(tests), page: page, number: number,
		provider: catalog.Provider, history: nil, typ: "", authorities: nil, last: nil, window: window, release: nil,
	}
	c.finite.mu.Lock()
	ask.authorities = c.catalogAuthorityResolverLocked(pluginID)
	c.finite.mu.Unlock()
	return c.keepLabelAsk(owner, ask, &catalog)
}

// keepLabelAsk answers an ask and keeps it for its owner, so that the window is told of a change.
func (c *controller) keepLabelAsk(owner string, ask *labelAsk, catalog *resourcev2.Catalog) ([]LabelAnswer, error) {
	c.labelAsks.mu.Lock()
	defer c.labelAsks.mu.Unlock()
	if c.sources.delivery.Retired(owner) {
		return nil, resourcev2.NewError("RESET_REQUIRED", "The window is gone.")
	}
	asks := c.labelAsks.owners[owner]
	change := ask.change
	previous := asks[change]
	if previous == nil && len(asks) >= maxLabelResources {
		return nil, errLabelLimit()
	}
	// An ask that a later one of the same page overtook is answered and not kept: the later one is what is told of changes.
	late := previous != nil && previous.page == ask.page && ask.number < previous.number
	if !late {
		if previous != nil {
			previous.release()
		}
		ask.release = c.visuals.WatchLabels(change.Key, func() { c.labelsChanged(owner, change) })
	}
	// The type says what of a label may be answered. It is looked up once the watch stands: a resource that comes before is seen here,
	// and one that comes after is told.
	held, _ := c.visuals.Labels(change.Key)
	if at := typeIndex(catalog, held.Type); at >= 0 {
		ask.history, ask.typ = catalog.Types[at].History, held.Type
	}
	ask.last = c.labelAnswers(ask)
	if late {
		return ask.last, nil
	}
	if asks == nil {
		asks = map[LabelsChange]*labelAsk{}
		if c.labelAsks.owners == nil {
			c.labelAsks.owners = map[string]map[LabelsChange]*labelAsk{}
		}
		c.labelAsks.owners[owner] = asks
	}
	asks[change] = ask
	return ask.last, nil
}

// labelsChanged tells a window whose answers about a resource are no longer what it was given. While the type of the
// resource was not held when it asked, any change of it is told, so that the window asks with the type known.
func (c *controller) labelsChanged(owner string, asked LabelsChange) {
	c.labelAsks.mu.Lock()
	ask := c.labelAsks.owners[owner][asked]
	if ask == nil {
		c.labelAsks.mu.Unlock()
		return
	}
	if ask.typ != "" && slices.Equal(ask.last, c.labelAnswers(ask)) {
		c.labelAsks.mu.Unlock()
		return
	}
	window, change := ask.window, ask.change
	c.labelAsks.mu.Unlock()
	if invocation.IsBrowserPage(window) {
		change = LabelsChange{PluginID: "", ConnectionID: "", Key: ""}
	}
	emitTo(window, EventLabelsChanged, change)
}

// releaseLabels ends the ask of a window that matches, or with no match all that it asked.
func (c *controller) releaseLabels(owner string, match func(*labelAsk) bool) {
	c.labelAsks.mu.Lock()
	defer c.labelAsks.mu.Unlock()
	asks := c.labelAsks.owners[owner]
	for _, at := range slices.Collect(maps.Keys(asks)) {
		if match == nil || match(asks[at]) {
			asks[at].release()
			delete(asks, at)
		}
	}
	if len(asks) == 0 {
		delete(c.labelAsks.owners, owner)
	}
}

// LabelAnswers says of each test whether the resource a window shows has the label: yes, no, or not known. The window is
// told when an answer changes (EventLabelsChanged), until it releases the resource or goes.
func (s *ServiceWrapper) LabelAnswers(
	ctx context.Context, pluginID, connectionID, key, page string, number int, tests []LabelTest,
) ([]LabelAnswer, error) {
	ctx = s.realmContext(ctx)
	ctrl, ok := s.Ctrl.(*controller)
	if !ok {
		return nil, resourcev2.NewError("UNSUPPORTED", "Labels are not answered here.")
	}
	return ctrl.labelAnswersFor(ctx, pluginID, connectionID, key, page, number, tests)
}

// LabelRelease ends the ask of that number of a page about a resource; a later ask of it stands.
func (s *ServiceWrapper) LabelRelease(ctx context.Context, pluginID, connectionID, key, page string, number int) error {
	ctx = s.realmContext(ctx)
	ctrl, ok := s.Ctrl.(*controller)
	// A release admits nothing: it ends only what the caller itself asked.
	principal, known := invocation.PrincipalOf(ctx)
	if ok && known {
		asked := LabelsChange{PluginID: pluginID, ConnectionID: connectionID, Key: key}
		ctrl.releaseLabels(principal.Owner(), func(ask *labelAsk) bool { return ask.change == asked && ask.page == page && ask.number == number })
	}
	return nil
}
