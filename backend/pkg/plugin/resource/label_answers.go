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
)

// labelAsk is what one window asked about one resource, kept so that a change can be told.
type labelAsk struct {
	change  LabelsChange
	tests   []LabelTest
	history *resourcev2.HistoryPolicy
	typ     string
	last    []LabelAnswer
	window  application.Window
	release func()
}

// labelAsks are the asks of the windows, by owner and resource.
type labelAsks struct {
	mu     sync.Mutex
	owners map[string]map[string]*labelAsk
}

func errLabelLimit() error {
	return resourcev2.NewError("RESOURCE_LIMIT", "Too many label tests were asked at once.")
}

// labelAnswers answers each test from what the host holds of the resource now.
func (c *controller) labelAnswers(key, typ string, history *resourcev2.HistoryPolicy, tests []LabelTest) []LabelAnswer {
	answers := make([]LabelAnswer, len(tests))
	_, held, labels, known := c.visuals.Labels(key)
	for i, test := range tests {
		switch value, has := labels[test.Label]; {
		case !known || held != typ:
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
func (c *controller) labelAnswersFor(
	ctx context.Context, pluginID, connection, key string, tests []LabelTest,
) ([]LabelAnswer, error) {
	if len(tests) == 0 || len(tests) > maxLabelTests || key == "" || len(key) > maxLabelKeyBytes {
		return nil, errLabelLimit()
	}
	ctx, err := c.admit(ctx, "resource.LabelAnswers", invocation.Target{Provider: pluginID, Connection: connection, ResourceType: "", Object: "", Action: "", Scope: nil})
	if err != nil {
		return nil, err
	}
	request, _ := invocation.FromContext(ctx)
	owner := request.Principal().Owner()
	window, _ := ctx.Value(application.WindowKey).(application.Window)
	if c.visuals == nil || window == nil || request.Principal().Kind() != invocation.KindWindow {
		return nil, resourcev2.NewError("UNSUPPORTED", "Labels are answered to a window of the host.")
	}
	// The type says what of a label may be answered. While the resource or its type is not held, nothing is known.
	_, typ, _, _ := c.visuals.Labels(key)
	var history *resourcev2.HistoryPolicy
	catalog, err := c.Catalog(ctx, pluginID, resourcev2.CatalogRequest{Route: resourcev2.AccessRoute{Connection: connection}, Refresh: false})
	if err != nil {
		return nil, err
	}
	ask := &labelAsk{
		change: LabelsChange{PluginID: pluginID, ConnectionID: connection, Key: key}, tests: slices.Clone(tests),
		history: nil, typ: "", last: nil, window: window, release: nil,
	}
	c.labelAsks.mu.Lock()
	defer c.labelAsks.mu.Unlock()
	if c.sources.delivery.Retired(owner) {
		return nil, resourcev2.NewError("RESET_REQUIRED", "The window is gone.")
	}
	asks := c.labelAsks.owners[owner]
	previous := asks[key]
	if previous == nil && len(asks) >= maxLabelResources {
		return nil, errLabelLimit()
	}
	if previous != nil {
		previous.release()
	}
	if at := typeIndex(&catalog, typ); at >= 0 {
		history, ask.typ = catalog.Types[at].History, typ
	}
	ask.history = history
	ask.release = c.visuals.WatchLabels(key, func() { c.labelsChanged(owner, pluginID, connection, key) })
	if asks == nil {
		asks = map[string]*labelAsk{}
		if c.labelAsks.owners == nil {
			c.labelAsks.owners = map[string]map[string]*labelAsk{}
		}
		c.labelAsks.owners[owner] = asks
	}
	asks[key] = ask
	ask.last = c.labelAnswers(key, ask.typ, ask.history, ask.tests)
	return ask.last, nil
}

// labelsChanged tells a window whose answers about a resource are no longer what it was given. While the type of the
// resource was not held when it asked, any change of it is told, so that the window asks with the type known.
func (c *controller) labelsChanged(owner, pluginID, connection, key string) {
	c.labelAsks.mu.Lock()
	ask := c.labelAsks.owners[owner][key]
	if ask == nil || ask.change.PluginID != pluginID || ask.change.ConnectionID != connection {
		c.labelAsks.mu.Unlock()
		return
	}
	if ask.typ != "" && slices.Equal(ask.last, c.labelAnswers(key, ask.typ, ask.history, ask.tests)) {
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

// releaseLabels ends what a window asked about one resource, or with no key all that it asked.
func (c *controller) releaseLabels(owner, key string) {
	c.labelAsks.mu.Lock()
	defer c.labelAsks.mu.Unlock()
	asks := c.labelAsks.owners[owner]
	for _, at := range slices.Collect(maps.Keys(asks)) {
		if key == "" || at == key {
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
func (s *ServiceWrapper) LabelAnswers(ctx context.Context, pluginID, connectionID, key string, tests []LabelTest) ([]LabelAnswer, error) {
	ctx = s.realmContext(ctx)
	ctrl, ok := s.Ctrl.(*controller)
	if !ok {
		return nil, resourcev2.NewError("UNSUPPORTED", "Labels are not answered here.")
	}
	return ctrl.labelAnswersFor(ctx, pluginID, connectionID, key, tests)
}

// LabelRelease ends what the window asked about a resource.
func (s *ServiceWrapper) LabelRelease(ctx context.Context, key string) error {
	ctx = s.realmContext(ctx)
	ctrl, ok := s.Ctrl.(*controller)
	// A release admits nothing: it ends only what the caller itself asked.
	principal, known := invocation.PrincipalOf(ctx)
	if ok && known && key != "" {
		ctrl.releaseLabels(principal.Owner(), key)
	}
	return nil
}
