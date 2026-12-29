package signalshost

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"slices"
	"sync"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/lifecycle"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
)

// autoApprover answers every question with a yes, without asking: the approver of a development instance, which a developer runs from a
// workspace, with credentials that are the developer's own and a key in a file beside them (keycustody.DevelopmentFile), and which the
// development CLI drives with no person at the window. No other instance has one.
type autoApprover struct{}

func (autoApprover) ApproveGrant(context.Context, plugin.GrantRequest) error { return nil }

// CredentialApprover selects who answers the question whether a plugin may read a credential. development is true only for an instance that
// has the development custody of keys, which the host decides from the instance's descriptor (credentials.DevelopmentInstance), and it gets the
// autoApprover. Every other instance, a production one and one that is neither, gets a person, in the consent window (GrantApprover).
func CredentialApprover(
	development bool, window *actions.Broker, asker func(context.Context) (invocation.Principal, error),
) plugin.GrantApprover {
	if development {
		return autoApprover{}
	}
	return newGrantApprover(window, asker)
}

// GrantApprover puts the question whether a plugin may read a credential in the host's consent window, under the rules of a questionGate. The question is withdrawn
// when the window that asked closes, when the plugin stops running and when the connection that the binding is for is closed: a withdrawal is no refusal.
type GrantApprover struct {
	questionGate
	// asker is the window that a call came from.
	asker func(context.Context) (invocation.Principal, error)
	// watch has gone called when the plugin ends or the connection is closed, and answers what ends the watch.
	watch func(pluginID, connectionID string, gone func()) (stop func())
	// about fills what the host knows of where the credential would be used, and fails when that cannot be told: nothing is asked then.
	about func(context.Context, *plugin.GrantRequest) error
	wired bool
}

func newGrantApprover(window *actions.Broker, asker func(context.Context) (invocation.Principal, error)) *GrantApprover {
	return &GrantApprover{
		questionGate: newQuestionGate(window), asker: asker,
		watch: func(string, string, func()) func() { return func() {} },
		about: func(context.Context, *plugin.GrantRequest) error { return plugin.ErrCredentialGrantTargetUnread },
		wired: false,
	}
}

// Wire gives the approver what the host knows of where a credential would be used, and what tells it that the plugin or the connection
// went. The host calls it once, before a plugin can ask.
func (a *GrantApprover) Wire(
	about func(context.Context, *plugin.GrantRequest) error,
	watch func(pluginID, connectionID string, gone func()) (stop func()),
) {
	if a.wired {
		panic("the grant approver is wired twice")
	}
	a.about, a.watch, a.wired = about, watch, true
}

// ApproveGrant answers nil only when a person pressed the button that allows the question as it was shown, in time.
func (a *GrantApprover) ApproveGrant(ctx context.Context, request plugin.GrantRequest) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	principal, err := a.asker(ctx)
	if err != nil {
		return plugin.ErrCredentialGrantNoWindow
	}
	asked := request
	if err = a.about(ctx, &request); err != nil || request.Covered {
		return err
	}
	standing, gone := context.WithCancel(ctx)
	defer gone()
	defer context.AfterFunc(principal.WindowLifetime(), gone)()
	defer a.watch(request.Plugin, request.ConnectionID, gone)()
	question, err := grantConfirmation(request, principal.Owner())
	if err != nil {
		return err
	}
	pair := sha256.Sum256([]byte(request.Plugin + "\x00" + string(request.Credential)))
	switch a.put(standing, func() bool { return ctx.Err() != nil }, request.Plugin, pair, question, nil) {
	case answeredYes:
		return a.stands(ctx, asked, request)
	case answeredNo:
		return plugin.ErrCredentialGrantDenied
	case notAnswered:
		return plugin.ErrCredentialGrantUnanswered
	case withdrawn:
		return cmp.Or(ctx.Err(), context.Canceled)
	case anotherStands:
		return plugin.ErrCredentialGrantBusy
	case heldBack:
		return plugin.ErrCredentialGrantRefusedRecently
	case nobodyToAsk:
	}
	return plugin.ErrCredentialGrantNoWindow
}

// stands reads again what the question showed: a yes is to that, and an address that is another by now is not allowed by it.
func (a *GrantApprover) stands(ctx context.Context, asked, shown plugin.GrantRequest) error {
	if err := a.about(ctx, &asked); err != nil {
		return err
	}
	if asked.ConnectionName != shown.ConnectionName || !slices.Equal(asked.SendsTo, shown.SendsTo) || !slices.Equal(asked.MayName, shown.MayName) {
		return plugin.ErrCredentialGrantTargetChanged
	}
	return nil
}

// grantConfirmation is the question as the consent window shows it: the request's words, and in the details the ids.
func grantConfirmation(request plugin.GrantRequest, session string) (access.Confirmation, error) {
	var out access.Confirmation
	details, err := json.Marshal(struct {
		Plugin     string `json:"plugin"`
		Connection string `json:"connection,omitempty"`
		Credential string `json:"credential"`
		Type       string `json:"type"`
	}{request.Plugin, request.ConnectionID, string(request.Credential), request.Type})
	if err != nil {
		return out, err
	}
	out.Kind, out.SessionID, out.Stage = string(invocation.KindWindow), session, "settings"
	var reach string
	out.TitleParts, out.Facts, reach = request.Rows()
	out.Title = titleText(out.TitleParts)
	out.Message = reach
	_, out.Detail = request.Prompt()
	out.Label, out.Effect, out.ArgumentsJSON = "Allow", string(sdkaction.EffectWrite), string(details)
	out.PluginID, out.PluginName, out.ConnectionID, out.ConnectionName = request.Plugin, request.PluginName, request.ConnectionID, request.ConnectionName
	out.CredentialID = string(request.Credential)
	out.Target.Provider, out.Target.Connection, out.Target.Action = request.Plugin, request.ConnectionID, "credentials.grant"
	return out, nil
}

// Closings tells the questions that stand of the connections and plugins that go.
type Closings struct {
	mu       sync.Mutex
	watching map[*closingWatch]struct{}
}

type closingWatch struct {
	plugin, connection string
	gone               func()
}

func NewClosings() *Closings {
	return &Closings{mu: sync.Mutex{}, watching: map[*closingWatch]struct{}{}}
}

func (c *Closings) Watch(pluginID, connectionID string, gone func()) func() {
	watch := &closingWatch{plugin: pluginID, connection: connectionID, gone: gone}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.watching[watch] = struct{}{}
	return func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		delete(c.watching, watch)
	}
}

// Closed tells of a connection, of every connection of a plugin when it names none, and of everything when it names no plugin. It does not wait for anything.
func (c *Closings) Closed(pluginID, connectionID string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for watch := range c.watching {
		if pluginID == "" || watch.plugin == pluginID && (connectionID == "" || watch.connection == connectionID) {
			watch.gone()
		}
	}
}

// PluginPhases is what the plugin manager says of whether a plugin runs.
type PluginPhases interface {
	OnPluginPhaseChange(changed func()) (stop func())
	GetPlugin(id string) (plugintypes.PluginInfo, error)
}

// PluginEnds watches for the plugin of a question to stop running. A built-in has no record, and no phase to leave.
func PluginEnds(plugins PluginPhases) func(pluginID, connectionID string, gone func()) func() {
	return func(pluginID, _ string, gone func()) func() {
		running := func() bool {
			info, err := plugins.GetPlugin(pluginID)
			return err == nil && info.Phase == string(lifecycle.PhaseRunning)
		}
		if !running() {
			return func() {}
		}
		check := func() {
			if !running() {
				gone()
			}
		}
		// The call is made from an observer of the plugin's state, where the phase must not be read.
		stop := plugins.OnPluginPhaseChange(func() { go check() })
		// One that stopped before the watch began is not told of again.
		go check()
		return stop
	}
}
