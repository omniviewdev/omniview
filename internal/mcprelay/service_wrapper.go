package mcprelay

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/internal/devsession"
)

const (
	settingsBeforeKey     = "before"
	settingsAfterKey      = "after"
	settingsScopeKey      = "scope"
	settingsPresetKey     = "preset"
	confirmSourceRequired = "required"
	// sourceSavedRule is what a tool's state and its confirmation say when a saved rule of another id decides them.
	sourceSavedRule = "saved-rule"
)

// ServiceWrapper exposes the relay to the frontend through Wails bindings.
type ServiceWrapper struct {
	Relay    *Relay
	Windows  invocation.AuthenticatedWindows
	stopping atomic.Bool
	// stopped is the result of the shutdown of the relay once it has ended.
	stopped atomic.Pointer[error]
}

func (s *ServiceWrapper) ServiceStartup(ctx context.Context, _ application.ServiceOptions) error {
	return s.Relay.Start(ctx)
}

// wailsNotifier is the Notifier of the desktop application. It asks the application on every use, so it can be
// built before the application exists; until then it does what the headless notifier does.
type wailsNotifier struct{}

// NewWailsNotifier is the Notifier of the Wails application the relay runs in. It registers the relay's events with
// Wails, so build it before the application starts.
func NewWailsNotifier() Notifier {
	application.RegisterEvent[Status](EventStatus)
	application.RegisterEvent[string](EventConfigChanged)
	application.RegisterEvent[string](EventToolsChanged)
	return wailsNotifier{}
}

func (wailsNotifier) Emit(name string, payload any) {
	if app := application.Get(); app != nil {
		app.Event.Emit(name, payload)
	}
}

func (wailsNotifier) ClearCopied(text string) {
	if app := application.Get(); app != nil {
		if held, ok := app.Clipboard.Text(); ok && held == text {
			app.Clipboard.SetText("")
		}
	}
}

func (wailsNotifier) CopyText(text string) bool {
	app := application.Get()
	if app == nil {
		return false
	}
	return app.Clipboard.SetText(text)
}

// NativeWindowCall is true for a call from a native window. A browser caller is identified by its document, not
// its Wails window: it is refused, including when Wails selected a native fallback window.
func (wailsNotifier) NativeWindowCall(ctx context.Context) bool {
	window, _ := ctx.Value(application.WindowKey).(application.Window)
	return window != nil && invocation.CallerOf(ctx, window) == invocation.IdentityOf(window)
}

func (s *ServiceWrapper) ServiceShutdown() error {
	// A desktop quit drains the relay off the main thread before Wails makes its own pass.
	if s.stopping.CompareAndSwap(false, true) {
		err := s.Relay.ServiceShutdown()
		s.stopped.Store(&err)
		return err
	}
	if err := s.stopped.Load(); err != nil {
		return *err
	}
	// A logout or a restart makes that pass while the drain still runs, on the main thread, which the drain needs for the
	// clipboard: this pass takes the copied credential off itself and does not wait.
	s.Relay.clearCopied()
	return nil
}

// ConfigView is the server part of the settings page. It carries no
// credential: the bearer token never reaches the page, which shows a mask and
// asks CopyClientSetup to put it on the clipboard.
type ConfigView struct {
	Enabled                   bool   `json:"enabled"`
	GraphReads                bool   `json:"graphReads"`
	Port                      int    `json:"port"`
	Endpoint                  string `json:"endpoint"`
	BlockConnectionsByDefault bool   `json:"blockConnectionsByDefault"`
	GlobalPreset              string `json:"globalPreset"`
	// DefaultReach is what agents may do on a connection with no choice of its own, and DefaultChangingTools how many tools may
	// change something there where it is reading.
	DefaultReach         Reach    `json:"defaultReach"`
	DefaultChangingTools int      `json:"defaultChangingTools"`
	UserPresets          []string `json:"userPresets"`
	// ContextSharing and ContextSearchText are the two global keys of what an agent may be shown of what the person has open.
	ContextSharing    ContextSharing `json:"contextSharing"`
	ContextSearchText bool           `json:"contextSearchText"`
	// ContextSharingUnanswered says that the server was on before the person was shown what sharing shows, and that nothing is
	// shared until they choose a level.
	ContextSharingUnanswered bool `json:"contextSharingUnanswered"`
	// ResponseBytes is the size of one reply to an agent, in bytes of text: the person's setting.
	ResponseBytes int `json:"responseBytes"`
	// SavedToolChoices is how many choices for single tools are saved, on the global policy and on connections.
	SavedToolChoices int `json:"savedToolChoices"`
	// WiderConnections are the connections with a preset of their own that gives more than read-only, and LooserToolChoices the
	// saved choices for single tools that give more. Both are what a reset removes.
	WiderConnections  int `json:"widerConnections"`
	LooserToolChoices int `json:"looserToolChoices"`
	// ResetChangesPreset says that a reset would give the global policy another preset.
	ResetChangesPreset bool `json:"resetChangesPreset"`
	// AgentContentOff are the plugins whose content switch for agents is off, sorted. It is the key as stored: a plugin whose own
	// switch is off shows no content to agents whatever it says.
	AgentContentOff []string `json:"agentContentOff"`
	// Quarantined are the saved grants that are kept and applied to nothing, because they could have belonged to a plugin that can no longer be loaded. They wait for the person to review them.
	Quarantined []QuarantinedGrantView `json:"quarantined"`
	// RefusedIDsUnknown says that the application cannot read its list of refused plugin ids, so that no saved grant without an owner is applied until it can.
	RefusedIDsUnknown bool `json:"refusedIdsUnknown"`
}

// ToolView is one catalog row with its effective state in a scope.
type ToolView struct {
	MCPName      string `json:"mcpName"`
	PluginID     string `json:"pluginID"`
	ConnectionID string `json:"connectionID"`
	PluginName   string `json:"pluginName"`
	Name         string `json:"name"`
	Title        string `json:"title"`
	Description  string `json:"description"`
	Scope        string `json:"scope"`
	Status       string `json:"status"`
	BuiltIn      bool   `json:"builtIn"`
	ReadOnly     bool   `json:"readOnly"`
	Listed       bool   `json:"listed"`
	Ready        bool   `json:"ready"`
	Destructive  bool   `json:"destructive"`
	Enabled      bool   `json:"enabled"`
	// EnabledSource is override | preset | inherited | plugin-disabled | graph-reads-off | connection-blocked | connection-not-allowed:
	// the last is a lent connection that the person has not allowed for agents under its owner, which no default opens.
	EnabledSource   string `json:"enabledSource"`
	Confirm         bool   `json:"confirm"`
	ConfirmSource   string `json:"confirmSource"` // required | override | global-override | saved-rule | default
	OverrideEnabled *bool  `json:"overrideEnabled"`
	OverrideConfirm *bool  `json:"overrideConfirm"`
}

// PresetView is one selectable preset.
type PresetView struct {
	Name      string `json:"name"`
	BuiltIn   bool   `json:"builtIn"`
	ToolCount int    `json:"toolCount"`
}

// ConnectionPolicyView is one connection row with its policy. A connection that the plugin borrows names its owner: the policy of
// that row is kept for the plugin and that owner, apart from the plugin's own connection of the same id.
type ConnectionPolicyView struct {
	PluginID        string `json:"pluginID"`
	PluginName      string `json:"pluginName"`
	OwnerID         string `json:"ownerID"`
	OwnerName       string `json:"ownerName"`
	ConnectionID    string `json:"connectionID"`
	ConnectionName  string `json:"connectionName"`
	Access          string `json:"access"`
	EffectiveAccess bool   `json:"effectiveAccess"`
	Preset          string `json:"preset"`
	EffectivePreset string `json:"effectivePreset"`
	// Reach is what agents may do on the connection now, whatever saved rule or choice says so, and ChangingTools how many tools
	// may change something where it is reading. Tools are those that run on it, for the person's window alone.
	Reach         Reach       `json:"reach"`
	ChangingTools int         `json:"changingTools"`
	Tools         []ReachTool `json:"tools"`
	// InheritedFrom are the ids whose saved rules restrict the connection beside its own row, each cut for display, and
	// InheritedReason says why they do: inheritedFormer or inheritedUnmatched, or "" with none. They are for the person's
	// window alone: no agent is told a former id.
	InheritedFrom   []string `json:"inheritedFrom"`
	InheritedReason string   `json:"inheritedReason"`
	// BlockAlsoBlocks are the former ids that a block of this connection is saved under too, each cut for display.
	BlockAlsoBlocks []string `json:"blockAlsoBlocks"`
	// BlockedFrom and NoneFrom are the ids, cut for display, whose rules made the app block this row and set it to the preset
	// none; each is empty once the person has chosen it.
	BlockedFrom string `json:"blockedFrom"`
	NoneFrom    string `json:"noneFrom"`
	// BlockedFromClaimed and NoneFromClaimed say that the connection claims that id itself: it had it before. Otherwise the
	// two only share an earlier id, or nothing claims either any more.
	BlockedFromClaimed bool `json:"blockedFromClaimed"`
	NoneFromClaimed    bool `json:"noneFromClaimed"`
	// ReasonsTold says that this caller is told the reasons at all; without it an empty one means nothing.
	ReasonsTold bool `json:"reasonsTold"`
	// InheritedNone says that a saved rule of another id keeps the connection at the preset None, and AnyTool that agents
	// get some tool on it all the same.
	InheritedNone bool `json:"inheritedNone"`
	AnyTool       bool `json:"anyTool"`
	// ServerOff and PluginOff say that no agent reaches any connection now: the server is off, or the plugin for agents.
	ServerOff bool `json:"serverOff"`
	PluginOff bool `json:"pluginOff"`
	// OwnerOff says that the plugin that lends the connection is off for agents, which closes the loan.
	OwnerOff bool `json:"ownerOff"`
	// TakenFromEarlier says that this start took over a change that a person made in v0.36.0, which turned the server off or
	// restricted something.
	TakenFromEarlier bool `json:"takenFromEarlier"`
	// InheritedBlockedBy are those of InheritedFrom whose rules keep agents out, and InheritedUnmatched those that match no
	// listed connection.
	InheritedBlockedBy []string `json:"inheritedBlockedBy"`
	InheritedUnmatched []string `json:"inheritedUnmatched"`
	// BlockSavedFor and NoneSavedFor are the ids under which the person's own block, and preset none, of this connection are
	// saved too.
	BlockSavedFor []string `json:"blockSavedFor"`
	NoneSavedFor  []string `json:"noneSavedFor"`
	// Gone says that no listed connection has the id or claims it: the row is a saved rule alone, which the person can remove.
	Gone bool `json:"gone"`
}

// GetStatus says whether the server listens, to the person's own window.
func (s *ServiceWrapper) GetStatus(ctx context.Context) (Status, error) {
	if err := s.admitRead(ctx); err != nil {
		return Status{}, err
	}
	return s.statusView(), nil
}

func (s *ServiceWrapper) statusView() Status {
	r := s.Relay
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.statusLocked()
}

// GetConfig is the settings of the server, to the person's own window.
func (s *ServiceWrapper) GetConfig(ctx context.Context) (ConfigView, error) {
	if err := s.admitRead(ctx); err != nil {
		return ConfigView{}, err
	}
	return s.configView(), nil
}

func (s *ServiceWrapper) configView() ConfigView {
	r := s.Relay
	r.mu.Lock()
	defer r.mu.Unlock()
	presets := make([]string, 0, len(r.cfg.UserPresets))
	for name := range r.cfg.UserPresets {
		presets = append(presets, name)
	}
	sort.Strings(presets)
	// What a reset would remove, from the reset itself run on a copy.
	copied := r.cfg.clone()
	reset := copied.resetToReadOnly(r.readTools())
	reach, changing := r.cfg.reachOf(globalPolicyScope(), r.catalog)
	if !r.inventoryReady {
		// No plugin's tools are listed yet, so every saved choice would count as one for a tool that none lists.
		changing = 0
	}
	return ConfigView{
		Enabled:                   r.cfg.Enabled,
		GraphReads:                r.cfg.GraphReads,
		Port:                      r.cfg.Port,
		Endpoint:                  r.endpointLocked(),
		BlockConnectionsByDefault: r.cfg.BlockConnectionsByDefault,
		GlobalPreset:              r.cfg.Global.Preset,
		DefaultReach:              reach,
		DefaultChangingTools:      changing,
		UserPresets:               presets,
		ContextSharing:            r.cfg.sharing(),
		ContextSharingUnanswered:  r.cfg.unanswered(),
		ContextSearchText:         r.cfg.Context.SearchText,
		ResponseBytes:             r.cfg.Response.Bytes,
		SavedToolChoices:          r.cfg.toolChoices(),
		WiderConnections:          reset.Wider,
		LooserToolChoices:         reset.Choices,
		ResetChangesPreset:        copied.Global.Preset != r.cfg.Global.Preset,
		AgentContentOff:           r.cfg.agentContentOff(),
		Quarantined:               r.cfg.quarantinedViews(),
		RefusedIDsUnknown:         r.cfg.refusedUnknown,
	}
}

// The setups CopyClientSetup can put on the clipboard.
const (
	// ClientSetupToken is the bare bearer token.
	ClientSetupToken = "token"
	// ClientSetupClaude is the `claude mcp add` command for this endpoint and token.
	ClientSetupClaude = "claude"
	// ClientSetupJSON is an `mcpServers` document for this endpoint and token.
	ClientSetupJSON = "json"
)

// CopyClientSetup puts the bearer token, or a client setup that embeds it, on
// the system clipboard. The text is built and copied here and nothing is
// returned: no bound method hands the token to JavaScript, so the settings
// page offers Copy without ever holding it.
func (s *ServiceWrapper) CopyClientSetup(ctx context.Context, kind string) error {
	r := s.Relay
	endpoint, token, err := s.admitCredentialCopy(ctx, kind)
	if err != nil {
		return err
	}

	var text string
	switch kind {
	case ClientSetupToken:
		text = token
	case ClientSetupClaude:
		text = fmt.Sprintf(`claude mcp add --transport http omniview %s --header "Authorization: Bearer %s"`, endpoint, token)
	case ClientSetupJSON:
		if text, err = clientSetupJSON(endpoint, token); err != nil {
			return err
		}
	}
	if !r.notifier.CopyText(text) {
		return errors.New("could not write to the system clipboard")
	}
	r.holdCopied(text)
	return nil
}

// clipboardHold is how long a copied credential stays on the clipboard.
const clipboardHold = time.Minute

// holdCopied takes text off the clipboard after a while, or when the relay shuts down, if it is still there. A later copy
// replaces the clipboard and the wait.
func (r *Relay) holdCopied(text string) {
	// The removal is claimed, not waited for: it needs the main thread, which is where the application quits.
	var claimed atomic.Bool
	remove := func() {
		if claimed.CompareAndSwap(false, true) {
			r.notifier.ClearCopied(text)
		}
	}
	r.mu.Lock()
	r.copied = text
	if r.stopped {
		r.mu.Unlock()
		remove()
		return
	}
	defer r.mu.Unlock()
	if r.stopCopied != nil {
		r.stopCopied()
	}
	r.stopCopied, r.removeCopied = r.after(clipboardHold, remove), remove
}

// clearCopied takes the last copied credential off the clipboard now, also where its removal is under way: for the main
// thread, which that removal waits for.
func (r *Relay) clearCopied() {
	r.mu.Lock()
	text := r.copied
	r.mu.Unlock()
	if text != "" {
		r.notifier.ClearCopied(text)
	}
}

func (s *ServiceWrapper) admitCredentialCopy(ctx context.Context, kind string) (string, string, error) {
	r := s.Relay
	var format string
	switch kind {
	case ClientSetupToken:
		format = "Bearer token"
	case ClientSetupClaude:
		format = "Claude CLI command"
	case ClientSetupJSON:
		format = "MCP client configuration (JSON)"
	default:
		return "", "", fmt.Errorf("unknown client setup %q", kind)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.loaded {
		return "", "", errSettingsNotLoaded
	}
	endpoint := r.endpointLocked()
	request := settingsConfirmation("copy-credential", "Copy agent server credential",
		"Anyone with the copied credential can use the agent server as its policy allows."+explains+
			"The clipboard will contain it. It is taken off the clipboard after a minute, if it is still there.",
		"Copy credential", globalPolicyScope(), map[string]string{"endpoint": endpoint, "format": format})
	request.Stage = "credential"
	if err := s.approveSettingsLocked(ctx, request); err != nil {
		return "", "", err
	}
	if r.endpointLocked() != endpoint {
		return "", "", errSettingsStale
	}
	return endpoint, r.cfg.Token, nil
}

// clientSetupJSON is the `mcpServers` document clients such as Claude Desktop read.
func clientSetupJSON(endpoint, token string) (string, error) {
	type server struct {
		Type    string            `json:"type"`
		URL     string            `json:"url"`
		Headers map[string]string `json:"headers"`
	}
	document := struct {
		MCPServers map[string]server `json:"mcpServers"`
	}{MCPServers: map[string]server{"omniview": {
		Type:    "http",
		URL:     endpoint,
		Headers: map[string]string{"Authorization": "Bearer " + token},
	}}}
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(document); err != nil {
		return "", fmt.Errorf("encode client setup: %w", err)
	}
	return strings.TrimSuffix(out.String(), "\n"), nil
}

func (s *ServiceWrapper) SetEnabled(ctx context.Context, enabled bool) error {
	if err := s.admitPerson(ctx, "enable", ""); err != nil {
		return err
	}
	err := s.updateSettings(revoking(ctx, !enabled), func(before, next *Config) (access.Confirmation, error) {
		if before.Enabled == enabled {
			return settingsWithoutConfirmation(errSettingsUnchanged)
		}
		next.Enabled = enabled
		if !enabled {
			return settingsWithoutConfirmation(nil)
		}
		// The question says what sharing shows.
		next.Context.Seen = true
		defaultAccess := actions.AccessAllowed
		if next.BlockConnectionsByDefault {
			defaultAccess = actions.AccessBlocked
		}
		return settingsConfirmation("enable", "Enable agent server",
			"Clients with the agent server credential can use the tools and connections permitted by your policy.\n"+next.Context.sentence(),
			"Enable server", globalPolicyScope(), map[string]string{
				"port": strconv.Itoa(next.Port), "global preset": next.Global.Preset,
				"connection default": defaultAccess,
				"context sharing":    string(next.Context.Sharing), "search text": onOff(next.Context.SearchText),
			}), nil
	})
	switch {
	case errors.Is(err, errSettingsUnchanged):
		s.listenAgain()
		return nil
	case err != nil && !errors.Is(err, errNotSaved):
		return err
	}
	s.Relay.restartListener()
	return err
}

// listenAgain tries the port again where the server is on and does not listen.
func (s *ServiceWrapper) listenAgain() {
	if status := s.statusView(); status.Enabled && !status.Running {
		s.Relay.restartListener()
	}
}

// SetPort moves the server to another port, once the person agrees: a client that still calls the old one sends its token
// to whatever listens there. The same port changes nothing, but tries the port again where the server could not take it.
func (s *ServiceWrapper) SetPort(ctx context.Context, port int) error {
	if err := s.admitPerson(ctx, "port", ""); err != nil {
		return err
	}
	err := s.updateSettings(ctx, func(before, next *Config) (access.Confirmation, error) {
		if before.Port == port {
			return settingsWithoutConfirmation(errSettingsUnchanged)
		}
		next.Port = port
		return settingsConfirmation("port", "Change the agent server port",
			"Every client is cut off.\nClients that still use the old port send their token there, to whatever program listens on it."+explains+
				"Every client must be set up with the new port. Rotate the token afterwards if that matters.",
			"Change port", globalPolicyScope(), map[string]string{
				settingsBeforeKey: strconv.Itoa(before.Port), settingsAfterKey: strconv.Itoa(port),
			}), nil
	})
	switch {
	case errors.Is(err, errSettingsUnchanged):
		s.listenAgain()
		return nil
	case err != nil:
		return err
	}
	s.Relay.restartListener()
	return nil
}

// readTools are the listed tools that the preset read-only gives. Only the host's own tools are among them.
func (r *Relay) readTools() []ToolInfo {
	var reads []ToolInfo
	for _, tool := range r.catalog {
		if tool.agentPolicy().TrustedReadOnly() {
			reads = append(reads, tool)
		}
	}
	return reads
}

// ResetAgentTools leaves agents nothing that they may change (resetToReadOnly). Where the global preset was none it opens the
// read tools, so the person is asked.
func (s *ServiceWrapper) ResetAgentTools(ctx context.Context) error {
	if err := s.admitPerson(ctx, "reset-tools", ""); err != nil {
		return err
	}
	err := s.updateSettings(ctx, func(before, next *Config) (access.Confirmation, error) {
		change := next.resetToReadOnly(s.Relay.readTools())
		if change.Choices == 0 && change.Connections == 0 && before.Global.Preset == next.Global.Preset && !before.GraphReads {
			return settingsWithoutConfirmation(errSettingsUnchanged)
		}
		// What opens and what is lost is a line each, in the open.
		var message string
		if before.Global.Preset == actions.PresetNone && next.Global.Preset == actions.PresetReadOnly {
			message = "Your preset was None, so the read tools open.\n"
		}
		message += "Wider presets and tool choices are removed."
		if change.Own {
			message += "\nA preset of your own becomes None with its read tools on."
		}
		if before.GraphReads {
			message += "\nGraph reads are turned off."
		}
		message += explains + "Agents can change nothing afterwards. Blocks, tools you turned off and confirmations stay."
		return settingsConfirmation("reset-tools", "Reset agent tools to read-only", message,
			"Reset tools", globalPolicyScope(), map[string]string{
				"connections that change": strconv.Itoa(change.Connections), "tool choices removed": strconv.Itoa(change.Choices),
				settingsBeforeKey: before.Global.Preset, settingsAfterKey: next.Global.Preset,
			}), nil
	})
	if errors.Is(err, errSettingsUnchanged) {
		return nil
	}
	return err
}

// RotateToken replaces the server's token, once the person agrees: every client must be set up again.
func (s *ServiceWrapper) RotateToken(ctx context.Context) error {
	if err := s.admitPerson(ctx, "rotate-token", ""); err != nil {
		return err
	}
	token, err := devsession.GenerateToken()
	if err != nil {
		return fmt.Errorf("generate token: %w", err)
	}
	err = s.updateSettings(ctx, func(_ *Config, next *Config) (access.Confirmation, error) {
		next.Token = string(token)
		return settingsConfirmation("rotate-token", "Rotate the agent server token",
			"Every client is cut off and must be set up again with the new token.",
			"Rotate token", globalPolicyScope(), map[string]string{}), nil
	})
	if err != nil {
		return err
	}
	s.Relay.restartListener()
	return nil
}

// SetGraphReads controls graph access independently of the relay's general read tools.
func (s *ServiceWrapper) SetGraphReads(ctx context.Context, enabled bool) error {
	return s.updateKey(revoking(ctx, !enabled), keyChange{
		operation: "graph-reads", plugin: "",
		value: func(c *Config) string { return onOff(c.GraphReads) },
		edit: func(before, next *Config) (access.Confirmation, error) {
			next.GraphReads = enabled
			if !enabled || before.GraphReads {
				return settingsWithoutConfirmation(nil)
			}
			return settingsConfirmation("graph-reads", "Allow graph reads by agents",
				"Clients with the agent server credential may use the enabled graph tools.",
				"Allow graph reads", globalPolicyScope(), map[string]string{
					settingsScopeKey: "Graph reads", settingsBeforeKey: switchOff, settingsAfterKey: switchOn,
				}), nil
		},
	})
}

func (s *ServiceWrapper) SetBlockConnectionsByDefault(ctx context.Context, block bool) error {
	if err := s.admitPerson(ctx, "connection-default", ""); err != nil {
		return err
	}
	var lent []Scope
	if !block {
		lent = s.Relay.lentScopes(ctx)
	}
	err := s.updateSettings(revoking(ctx, block), func(before, next *Config) (access.Confirmation, error) {
		if before.BlockConnectionsByDefault == block {
			return settingsWithoutConfirmation(errSettingsUnchanged)
		}
		next.BlockConnectionsByDefault = block
		if block {
			return settingsWithoutConfirmation(nil)
		}
		return settingsConfirmation("connection-default", "Allow connections by default",
			withOpenedLoans("Clients may use current and future connections that inherit the default."+explains+"Explicitly blocked connections stay blocked.",
				before.opensLent(next, lent, s.Relay.catalog)),
			"Allow by default", globalPolicyScope(), map[string]string{
				settingsScopeKey: "All connections that inherit access", settingsBeforeKey: actions.AccessBlocked, settingsAfterKey: actions.AccessAllowed,
			}), nil
	})
	if errors.Is(err, errSettingsUnchanged) {
		return nil
	}
	if err == nil || errors.Is(err, errNotSaved) {
		s.Relay.builder.Request() // what a plugin that borrows a connection lists depends on the access of the connections
	}
	return err
}

func (s *ServiceWrapper) SetPluginEnabled(ctx context.Context, pluginID string, enabled bool) error {
	if err := s.admitPerson(ctx, "plugin", pluginID); err != nil {
		return err
	}
	if pluginID == "" {
		return errors.New("pluginID is required")
	}
	var lent []Scope
	var own []Scope
	if enabled {
		lent, own = s.Relay.lentScopes(ctx), s.Relay.ownScopes(ctx, pluginID)
	}
	err := s.updateSettings(revoking(ctx, !enabled), func(before, next *Config) (access.Confirmation, error) {
		if before.PluginOn(pluginID) == enabled {
			return settingsWithoutConfirmation(errSettingsUnchanged)
		}
		if !enabled {
			next.PluginEnabled[pluginID] = false
			return settingsWithoutConfirmation(nil)
		}
		delete(next.PluginEnabled, pluginID)
		// One approval lets the plugin's tools through, and its agent content too if that switch is on: the question says which.
		content := before.agentContentOn(pluginID)
		title, label := "Enable plugin tools for MCP", "Enable plugin tools"
		message := "Clients may use this plugin's tools as allowed by your policy." + explains + "Its agent content stays off."
		if content {
			title, label = "Enable plugin tools and agent content for MCP", "Enable tools and content"
			message = "Clients may use this plugin's tools and agent content as allowed by your policy."
		}
		// The page showed Never while it was off: what comes back is said here.
		message = next.withOwnReach(message, pluginID, own, s.Relay.catalog)
		// What it lends opens with it, which the line about its own tools does not say.
		message = withOpenedLoans(message, before.opensLent(next, lent, s.Relay.catalog))
		return settingsConfirmation("plugin", title, message, label, Scope{PluginID: pluginID, ConnectionID: ""},
			map[string]string{"agent content": onOff(content)}), nil
	})
	if errors.Is(err, errSettingsUnchanged) {
		return nil
	}
	// A plugin that borrows from it has the tools of a loan read only while the loan is allowed: what opens again is read anew.
	if err == nil && slices.ContainsFunc(lent, func(loan Scope) bool { return loan.OwnerID == pluginID }) {
		s.Relay.builder.Request()
	}
	return err
}

// SetContextSharing sets how much of what the person has open an agent may be shown. Raising the level asks in the native window;
// lowering it applies at once, also when it cannot be saved.
func (s *ServiceWrapper) SetContextSharing(ctx context.Context, level ContextSharing) error {
	return s.updateKey(revoking(ctx, true), keyChange{
		operation: "context-sharing", plugin: "",
		value: func(c *Config) string {
			if c.unanswered() {
				return "unanswered" // so that keeping it off is a change, which is saved
			}
			return string(c.Context.Sharing)
		},
		edit: func(before, next *Config) (access.Confirmation, error) {
			next.Context.Sharing, next.Context.Seen = level, true
			if !sharingWidens(before.sharing(), level) {
				return settingsWithoutConfirmation(nil)
			}
			return settingsConfirmation("context-sharing", "Share more of what is open with agents",
				"Clients with the agent server credential may be shown more of what you have open in Omniview.\n"+next.Context.sentence(),
				"Share more", globalPolicyScope(), map[string]string{
					settingsScopeKey: "Context sharing level", settingsBeforeKey: string(before.sharing()), settingsAfterKey: string(level),
				}), nil
		},
	})
}

// SetResponseBytes sets how large one reply to an agent may be, in bytes of text, between [agentout.MinPersonBytes] and
// [agentout.MaxResponseBytes]. Raising it asks in the native window, because it lets more of what an agent may already read leave the
// machine in one call; lowering it applies at once.
func (s *ServiceWrapper) SetResponseBytes(ctx context.Context, bytes int) error {
	return s.updateKey(ctx, keyChange{
		operation: "response-bytes", plugin: "",
		value: func(c *Config) string { return strconv.Itoa(c.Response.Bytes) },
		edit: func(before, next *Config) (access.Confirmation, error) {
			next.Response.Bytes = bytes
			if !responseWidens(before.Response.Bytes, bytes) {
				return settingsWithoutConfirmation(nil)
			}
			return settingsConfirmation("response-bytes", "Send agents larger replies",
				"Replies to AI tools go from "+sizeText(before.Response.Bytes)+" to "+sizeText(bytes)+"."+explains+
					"Clients with the agent server credential may be sent larger replies of what they are already allowed to read.",
				"Allow larger replies", globalPolicyScope(), map[string]string{
					settingsScopeKey: "Reply size in bytes", settingsBeforeKey: strconv.Itoa(before.Response.Bytes), settingsAfterKey: strconv.Itoa(bytes),
				}), nil
		},
	})
}

// SetContextSearchText sets whether the text typed into a search field is part of what an agent may be shown of what the person has
// open. Turning it on asks in the native window; turning it off applies at once.
func (s *ServiceWrapper) SetContextSearchText(ctx context.Context, include bool) error {
	return s.updateKey(ctx, keyChange{
		operation: "context-search-text", plugin: "",
		value: func(c *Config) string { return onOff(c.Context.SearchText) },
		edit: func(before, next *Config) (access.Confirmation, error) {
			next.Context.SearchText = include
			if !include || before.Context.SearchText {
				return settingsWithoutConfirmation(nil)
			}
			return settingsConfirmation("context-search-text", "Include search text in what agents are shown",
				"Clients with the agent server credential may be shown the text you type into search fields, as part of what they are shown of what you have open.",
				"Include search text", globalPolicyScope(), map[string]string{
					settingsScopeKey: "Include search text", settingsBeforeKey: switchOff, settingsAfterKey: switchOn,
				}), nil
		},
	})
}

// SetAgentContent sets whether what a plugin offers agents is shown to them. Turning it on asks in the native window, whether the plugin
// is on or off: it takes away a denial that the person stored, and the plugin's own switch does not undo that. Turning it off applies at
// once.
func (s *ServiceWrapper) SetAgentContent(ctx context.Context, pluginID string, enabled bool) error {
	return s.updateKey(ctx, keyChange{
		operation: "agent-content", plugin: pluginID,
		value: func(c *Config) string { return onOff(c.agentContentOn(pluginID)) },
		edit: func(before, next *Config) (access.Confirmation, error) {
			if pluginID == "" {
				return settingsWithoutConfirmation(errors.New("pluginID is required"))
			}
			next.setAgentContent(pluginID, enabled)
			if !contentWidens(before, next, pluginID) {
				return settingsWithoutConfirmation(nil)
			}
			message := "Clients may be shown what this plugin offers agents, as allowed by your policy."
			if !before.PluginOn(pluginID) {
				message += explains + "Nothing is shown while the plugin is switched off."
			}
			return settingsConfirmation("agent-content", "Show plugin content to agents", message,
				"Show plugin content", Scope{PluginID: pluginID, ConnectionID: ""}, map[string]string{
					settingsScopeKey: "Agent content of the plugin", settingsBeforeKey: switchOff, settingsAfterKey: switchOn,
				}), nil
		},
	})
}

func (s *ServiceWrapper) SetToolOverride(ctx context.Context, scope Scope, mcpName string, override ToolOverride) error {
	if mcpName == "" {
		return errors.New("mcpName is required")
	}
	// Do not retain caller-owned pointers in the staged policy.
	if override.Enabled != nil {
		override.Enabled = new(*override.Enabled)
	}
	if override.Confirm != nil {
		override.Confirm = new(*override.Confirm)
	}
	ctx, label, err := s.admitConnectionEdit(ctx, "tool-override", scope)
	if err != nil {
		return err
	}
	return s.Relay.namedRefusal(s.updateSettings(ctx, func(before, next *Config) (access.Confirmation, error) {
		// A global override is keyed by the tool's name alone: it records which plugin owns that name now, so that no other plugin can inherit it.
		if scope.global() {
			if override.Enabled != nil && *override.Enabled && before.keepsOff(mcpName, s.Relay.catalog) {
				return settingsWithoutConfirmation(errKeptOff)
			}
			override.Owner = s.Relay.ownerOfLocked(mcpName)
		}
		if err := next.SetToolOverride(scope, mcpName, override); err != nil {
			return settingsWithoutConfirmation(err)
		}
		old := scopedToolOverride(before.grantsInForce(), scope, mcpName)
		if !overrideWidens(old.Enabled, override.Enabled, true) && !overrideWidens(old.Confirm, override.Confirm, false) {
			return settingsWithoutConfirmation(nil)
		}
		// A question about a closed loan would ask for what does not open. What only takes away goes through.
		if refused := before.loanRefusal(scope); refused != nil {
			return settingsWithoutConfirmation(refused)
		}
		details := map[string]string{
			settingsScopeKey: label, "tool": mcpName,
			"enabled before":      overrideSetting(old.Enabled, "enabled", "disabled"),
			"enabled after":       overrideSetting(override.Enabled, "enabled", "disabled"),
			"confirmation before": overrideSetting(old.Confirm, "ask", "do not ask"),
			"confirmation after":  overrideSetting(override.Confirm, "ask", "do not ask"),
		}
		// What the override takes from the person's say is a line each, with the tool's name.
		// And where. A choice for every connection does not reach the same connections in each half: a confirmation is kept only by a connection's own confirmation choice for the tool
		// (`confirmOperation`), while its own preset keeps what is enabled too (`AgentToolPolicy.Enabled`). A tool that runs on no connection has only the one place.
		var asksWhere, enabledWhere string
		switch {
		case !scope.global():
			asksWhere = " on " + apperror.CleanDisplayText(label)
			enabledWhere = asksWhere
		case s.Relay.runsOnNoConnectionLocked(mcpName):
			asksWhere, enabledWhere = " everywhere", " everywhere"
		default:
			asksWhere = " on every connection without its own confirmation choice for this tool"
			enabledWhere = " on every connection without its own preset or choice for this tool"
		}

		tool := apperror.CleanDisplayText(mcpName)
		var takes []string
		if overrideWidens(old.Confirm, override.Confirm, false) {
			takes = append(takes, tool+asksWhere+": "+overrideSetting(old.Confirm, "asks", "does not ask")+" → "+overrideSetting(override.Confirm, "asks", "does not ask")+".")
		}
		if overrideWidens(old.Enabled, override.Enabled, true) {
			takes = append(takes, tool+enabledWhere+": "+overrideSetting(old.Enabled, "enabled", "disabled")+" → "+overrideSetting(override.Enabled, "enabled", "disabled")+".")
		}
		return settingsConfirmation("tool-override", "Change agent tool permissions",
			strings.Join(takes, "\n")+explains+"Mandatory confirmations still apply.",
			"Allow override", scope, details), nil
	}), scope)
}

// ClearQuarantine deletes the saved grants that are kept and applied to nothing (ConfigView.Quarantined). It deletes nothing that is in force: a denial or a required confirmation that was saved for the same tool stays.
// It changes the person's agent policy for good, and every page of a window can call it, a plugin's included, so it is admitted as a change that asks is: from the person's own native window, once the person
// agrees there.
func (s *ServiceWrapper) ClearQuarantine(ctx context.Context) error {
	return s.updateSettings(ctx, func(before *Config, next *Config) (access.Confirmation, error) {
		next.Quarantine = nil
		return settingsConfirmation("clear-quarantine", "Remove saved tool choices that are not applied",
			"Removing them cannot be undone."+explains+"These saved tool choices belong to a plugin id that is no longer allowed.",
			"Remove", Scope{PluginID: "", ConnectionID: ""}, map[string]string{"saved tool choices": strconv.Itoa(len(before.Quarantine))}), nil
	})
}

func (s *ServiceWrapper) ApplyPreset(ctx context.Context, scope Scope, name string) error {
	ctx, label, err := s.admitConnectionEdit(ctx, "apply-preset", scope)
	if err != nil {
		return err
	}
	return s.Relay.namedRefusal(s.updateSettings(ctx, func(before, next *Config) (access.Confirmation, error) {
		if err := next.ApplyPreset(scope, name); err != nil {
			return settingsWithoutConfirmation(err)
		}
		none := func(row ConnectionPolicy) bool { return row.Preset == actions.PresetNone }
		if name == "" && before.effectivePreset(scope) == actions.PresetNone && next.anyInherited(scope, none) {
			return settingsWithoutConfirmation(errDefaultKeepsNone)
		}
		if !presetWidens(before.grantsInForce(), next.grantsInForce(), scope) && !inheritanceRemovesRestriction(before, scope, name) {
			return settingsWithoutConfirmation(nil)
		}
		if refused := before.loanRefusal(scope); refused != nil {
			return settingsWithoutConfirmation(refused)
		}
		details := map[string]string{
			settingsScopeKey: label, settingsBeforeKey: currentPreset(before, scope), settingsAfterKey: currentPreset(next, scope),
		}
		if preset, ok := next.UserPresets[name]; ok {
			details["enabled tools"] = strings.Join(preset.Tools, ", ")
		}
		return settingsConfirmation("apply-preset", "Change agent tool preset",
			"This preset can allow more tools now or through later global changes. Applying it clears enabled and disabled overrides in this scope.",
			"Apply preset", scope, details), nil
	}), scope)
}

// LiftInheritedNone takes away the preset none that a connection inherits from an earlier id, or that the app saved on it
// for one, and leaves everything else as it is (AnswerInheritedNone). It can give agents more, so the person is asked.
func (s *ServiceWrapper) LiftInheritedNone(ctx context.Context, pluginID, connectionID string) error {
	scope := Scope{PluginID: pluginID, OwnerID: "", ConnectionID: connectionID}
	ctx, label, err := s.admitConnectionEdit(ctx, "connection-none-lift", scope)
	if err != nil {
		return err
	}
	return s.updateSettings(ctx, func(before, next *Config) (access.Confirmation, error) {
		if liftErr := next.AnswerInheritedNone(pluginID, connectionID); liftErr != nil {
			return settingsWithoutConfirmation(liftErr)
		}
		return settingsConfirmation("connection-none-lift", "Use the default preset again",
			"Agents may then use the tools of the default preset on this connection, also when it changes."+explains+
				"Lifts the preset None that it has from an earlier id. What the earlier rule and your tool choices turn off stays off.",
			"Use the default", scope, map[string]string{
				settingsScopeKey: label, settingsBeforeKey: currentPreset(before, scope), settingsAfterKey: currentPreset(next, scope),
			}), nil
	})
}

// SaveUserPreset stores the tools that are enabled in the global scope right
// now under name and applies it.
func (s *ServiceWrapper) SaveUserPreset(ctx context.Context, name string) error {
	if err := s.admitPerson(ctx, "save-preset", ""); err != nil {
		return err
	}
	return s.updateSettings(ctx, func(before, next *Config) (access.Confirmation, error) {
		enabled := make([]string, 0, len(s.Relay.catalog))
		owners := map[string]string{}
		for _, tool := range s.Relay.catalog {
			if tool.Status == StatusOK && before.GlobalEnabled(tool) && !slices.Contains(enabled, tool.MCPName) {
				owners[tool.MCPName] = tool.PluginID
				enabled = append(enabled, tool.MCPName)
			}
		}
		if err := next.SaveUserPreset(name, enabled); err != nil {
			return settingsWithoutConfirmation(err)
		}
		next.SetPresetOwners(name, owners)
		if !savedPresetWidens(before.grantsInForce(), next.grantsInForce(), name) {
			return settingsWithoutConfirmation(nil)
		}
		details := map[string]string{
			settingsPresetKey: name, "previous global preset": before.Global.Preset, "enabled tools": strings.Join(next.UserPresets[name].Tools, ", "),
		}
		if connections := presetConnections(before, name); len(connections) > 0 {
			details["connections already using this preset"] = strings.Join(connections, ", ")
		}
		return settingsConfirmation("save-preset", "Save and apply agent tool preset",
			"The listed tools can be enabled globally and on any connection already using this saved preset.",
			"Save and apply", globalPolicyScope(), details), nil
	})
}

func (s *ServiceWrapper) DeleteUserPreset(ctx context.Context, name string) error {
	if err := s.admitPerson(ctx, "delete-preset", ""); err != nil {
		return err
	}
	return s.updateSettings(ctx, func(_ *Config, next *Config) (access.Confirmation, error) {
		return settingsWithoutConfirmation(next.DeleteUserPreset(name))
	})
}

// errNotLent refuses an edit of a borrowed connection that its owner does not lend the plugin.
var errNotLent = errors.New("the connection is not lent to the plugin")

// admitConnectionEdit admits an edit of one scope's policy: from the person's own native window, whatever the edit does, and, for a
// borrowed connection, of a connection that its owner lends the plugin now, and again once the person approved it, before it is
// saved (the context it answers carries that check). It answers the scope as the person's question names it: "<plugin> ·
// <connection> (lent by <owner>)" for a borrowed one, from the names the host holds.
func (s *ServiceWrapper) admitConnectionEdit(ctx context.Context, operation string, scope Scope) (context.Context, string, error) {
	var target invocation.Target
	target.Provider, target.Connection, target.Action = scope.PluginID, scope.ConnectionID, settingsConfirmationPrefix+operation
	if _, err := s.admitSettings(ctx, settingsConfirmationPrefix+operation, target); err != nil {
		return ctx, "", err
	}
	label, err := s.borrowedScopeLabel(ctx, scope)
	if err != nil || scope.OwnerID == "" {
		return ctx, label, err
	}
	recheck := func() error {
		_, lent := s.borrowedScopeLabel(ctx, scope)
		return lent
	}
	return context.WithValue(ctx, settingsRecheckKey{}, recheck), label, nil
}

// admitPerson admits a call from the person's own native window, and no other.
func (s *ServiceWrapper) admitPerson(ctx context.Context, operation, plugin string) error {
	var target invocation.Target
	target.Provider, target.Action = plugin, settingsConfirmationPrefix+operation
	_, err := s.admitSettings(ctx, target.Action, target)
	return err
}

// admitRead admits a read of the relay's settings.
func (s *ServiceWrapper) admitRead(ctx context.Context) error { return s.admitPerson(ctx, "read", "") }

// personWindow says that the call comes from the person's own window, which alone is told of former ids: a page of a plugin
// is not.
func (s *ServiceWrapper) personWindow(ctx context.Context) bool {
	var target invocation.Target
	_, err := s.admitSettings(ctx, settingsConfirmationPrefix+"connection-list", target)
	return err == nil
}

// questionName is what a question calls a connection of a plugin: its name, with its id beside it where the name does not say which one
// it is ([actions.ConnectionLabel]), or its id when none is listed. It is read from what the host holds of every plugin, so that no plugin
// is asked for it.
func (r *Relay) questionName(ctx context.Context, owner, id string) string {
	names := map[string]string{}
	if r.connections != nil {
		all, err := r.connections.ListAllConnections(invocation.HostContext(ctx))
		if err == nil {
			for _, connection := range all[owner] {
				names[connection.ID] = connection.Name
			}
		}
	}
	name, needsID := actions.ConnectionLabel(id, names)
	if !needsID || name == id {
		return name
	}
	return fmt.Sprintf("%s (%s)", shortName(name), id)
}

// borrowedScopeLabel answers the label of a scope as a question names it, and refuses a borrowed scope that the host does
// not lend.
func (s *ServiceWrapper) borrowedScopeLabel(ctx context.Context, scope Scope) (string, error) {
	r := s.Relay
	if scope.global() {
		return scope.String(), nil
	}
	if scope.OwnerID == "" {
		return r.shownPluginName(scope.PluginID) + " · " + r.questionName(ctx, scope.PluginID, scope.ConnectionID), nil
	}
	if r.borrowedConnections == nil {
		return "", errNotLent
	}
	host := invocation.HostContext(ctx)
	loans := r.lentBy(host, scope.PluginID, scope.OwnerID)
	if !slices.ContainsFunc(loans, func(loan lentConnection) bool { return loan.connection.ID == scope.ConnectionID }) {
		return "", errNotLent
	}
	return fmt.Sprintf("%s · %s (lent by %s)", r.shownPluginName(scope.PluginID), r.questionName(host, scope.OwnerID, scope.ConnectionID), r.shownPluginName(scope.OwnerID)), nil
}

// errDefaultKeepsBlock refuses the default on a connection that stays blocked under it, and errDefaultKeepsNone the default
// preset on one that stays at None.
var (
	errDefaultKeepsBlock = errors.New("a saved rule keeps it closed: choose Read")
	errDefaultKeepsNone  = errors.New("a saved rule keeps its tools off: choose Read")
)

// SetConnectionAccess sets the access of one connection of pluginID: its own when ownerID is empty, else the connection that it
// borrows from ownerID. Every edit comes from the person's own native window, and a borrowed connection must be lent. The change
// discovers the plugins' tools again: what a borrowing plugin lists follows the access.
func (s *ServiceWrapper) SetConnectionAccess(ctx context.Context, pluginID, ownerID, connectionID, level string) error {
	scope := Scope{PluginID: pluginID, OwnerID: ownerID, ConnectionID: connectionID}
	ctx, label, err := s.admitConnectionEdit(ctx, "connection-access", scope)
	if err != nil {
		return err
	}
	if level == actions.AccessAllowed {
		ctx = s.Relay.withLoanRecheck(ctx, scope)
	}
	var lent []Scope
	if level != actions.AccessBlocked && ownerID == "" {
		lent = s.Relay.lentScopes(ctx)
	}
	err = s.updateSettings(revoking(ctx, level == actions.AccessBlocked), func(before, next *Config) (access.Confirmation, error) {
		if level == actions.AccessAllowed {
			if refused := before.loanRefusal(scope); refused != nil {
				return settingsWithoutConfirmation(refused)
			}
		}
		if setErr := next.SetConnectionAccess(scope, level); setErr != nil {
			return settingsWithoutConfirmation(setErr)
		}
		old := before.scopedPolicy(scope).Access
		grant := level == actions.AccessAllowed && old != actions.AccessAllowed
		blocked := func(row ConnectionPolicy) bool { return row.Access == actions.AccessBlocked }
		if level == actions.AccessInherit && !before.scopeAccess(scope) && next.anyInherited(scope, blocked) {
			// Saved, it would change no answer, and the control would seem to do nothing.
			return settingsWithoutConfirmation(errDefaultKeepsBlock)
		}
		// A loan with no choice of its own lends nothing: taking its choice away only takes away.
		unblock := scope.OwnerID == "" && old == actions.AccessBlocked && level == actions.AccessInherit ||
			!before.scopeAccess(scope) && next.scopeAccess(scope)
		if !grant && !unblock {
			return settingsWithoutConfirmation(nil)
		}
		details := map[string]string{
			settingsBeforeKey: describeAccess(before, scope), settingsAfterKey: describeAccess(next, scope), settingsScopeKey: label,
		}
		return settingsConfirmation("connection-access", "Allow agent connection access",
			withOpenedLoans("Clients may use tools permitted by your policy on this connection.", before.opensLent(next, lent, s.Relay.catalog)),
			"Allow access", scope, details), nil
	})
	if err == nil || errors.Is(err, errNotSaved) {
		s.Relay.builder.Request()
	}
	return s.Relay.namedRefusal(err, scope)
}

// ListPresets is the presets, to the person's own window.
func (s *ServiceWrapper) ListPresets(ctx context.Context) ([]PresetView, error) {
	if err := s.admitRead(ctx); err != nil {
		return nil, err
	}
	return s.presetViews(), nil
}

func (s *ServiceWrapper) presetViews() []PresetView {
	r := s.Relay
	r.mu.Lock()
	defer r.mu.Unlock()
	okTools := 0
	readOnly := 0
	for _, t := range r.catalog {
		if t.Status != StatusOK || t.graphTool() {
			continue
		}
		okTools++
		if t.agentPolicy().TrustedReadOnly() {
			readOnly++
		}
	}
	out := []PresetView{
		{Name: actions.PresetAll, BuiltIn: true, ToolCount: okTools},
		{Name: actions.PresetReadOnly, BuiltIn: true, ToolCount: readOnly},
		{Name: actions.PresetNone, BuiltIn: true, ToolCount: 0},
	}
	names := make([]string, 0, len(r.cfg.UserPresets))
	for name := range r.cfg.UserPresets {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		out = append(out, PresetView{Name: name, ToolCount: len(r.cfg.UserPresets[name].Tools)})
	}
	return out
}

// ListTools returns the catalog with the effective state in scope. A
// connection scope lists only that plugin's connection-scoped tools.
func (s *ServiceWrapper) ListTools(ctx context.Context, scope Scope) ([]ToolView, error) {
	if err := s.admitRead(ctx); err != nil {
		return nil, err
	}
	return s.toolViews(scope)
}

func (s *ServiceWrapper) toolViews(scope Scope) ([]ToolView, error) { //nolint:gocognit,gocyclo,cyclop,funlen // the listing as it was, without the admission of its caller
	if err := scope.validate(); err != nil {
		return nil, err
	}
	r := s.Relay
	r.mu.Lock()
	cfg := r.cfg.clone()
	catalog := append([]ToolInfo(nil), r.catalog...)
	listed := make(map[string]bool, len(r.registered))
	for name, registered := range r.registered {
		listed[name] = registered && !r.stopped && r.cfg.Enabled && r.listener != nil
	}
	r.mu.Unlock()
	unavailableOwners := map[string]bool{}
	configuredBorrowed := map[string][]sdktypes.Connection{}
	if r.borrowedConnections != nil {
		for _, tool := range catalog {
			if tool.ConnectionOwner == "" {
				continue
			}
			key := tool.PluginID + "\x00" + tool.ConnectionOwner
			if _, seen := configuredBorrowed[key]; seen {
				continue
			}
			connections, err := r.borrowedConnections(context.Background(), tool.PluginID, tool.ConnectionOwner, false)
			configuredBorrowed[key] = connections
			if err != nil {
				unavailableOwners[tool.ConnectionOwner] = true
			}
		}
	}
	needsLocalInventory := scope.global()
	if !needsLocalInventory {
		for _, tool := range catalog {
			if tool.PluginID == scope.PluginID && tool.Scope == ScopeConnection && tool.ConnectionOwner == "" {
				needsLocalInventory = true
				break
			}
		}
	}
	ready := map[string]map[string]bool{}
	if needsLocalInventory && r.connections != nil {
		ctx, cancel := context.WithTimeout(invocation.HostContext(context.Background()), 10*time.Second)
		defer cancel()
		states, err := r.connectionStates(ctx, scope.PluginID)
		if err != nil && len(unavailableOwners) == 0 {
			return nil, err
		}
		for pluginID, connections := range states {
			ready[pluginID] = map[string]bool{}
			for _, state := range connections {
				if unavailableOwners[pluginID] {
					continue
				}
				if state.ReadinessError != nil {
					return nil, fmt.Errorf("connection readiness unavailable for plugin %s connection %s", pluginID, state.Connection.ID)
				}
				ready[pluginID][state.Connection.ID] = state.Readiness == sdktypes.ConnectionStatusConnected
			}
		}
	}
	borrowedReady := map[string]map[string]bool{}
	if r.borrowedConnections != nil {
		for _, tool := range catalog {
			if tool.ConnectionOwner == "" {
				continue
			}
			key := tool.PluginID + "\x00" + tool.ConnectionOwner
			if _, seen := borrowedReady[key]; seen {
				continue
			}
			configured := configuredBorrowed[key]
			if unavailableOwners[tool.ConnectionOwner] {
				borrowedReady[key] = map[string]bool{}
				continue
			}
			started, err := r.borrowedConnections(context.Background(), tool.PluginID, tool.ConnectionOwner, true)
			if err != nil {
				borrowedReady[key] = map[string]bool{}
				continue
			}
			borrowedReady[key] = map[string]bool{}
			for _, connection := range configured {
				borrowedReady[key][connection.ID] = false
			}
			for _, connection := range started {
				borrowedReady[key][connection.ID] = true
			}
		}
	}
	out := make([]ToolView, 0, len(catalog))
	for _, t := range catalog {
		toolReady := ready[t.PluginID]
		if t.ConnectionOwner != "" {
			toolReady = borrowedReady[t.PluginID+"\x00"+t.ConnectionOwner]
		}
		if !scope.global() && (t.PluginID != scope.PluginID || t.Scope != ScopeConnection || t.ConnectionOwner != scope.OwnerID) {
			continue
		}
		if !scope.global() && t.Resource != nil && t.Resource.Route.Connection != scope.ConnectionID {
			continue
		}
		effectiveScope := scope
		if !scope.global() && t.Resource != nil {
			effectiveScope = Scope{PluginID: t.PluginID, ConnectionID: t.Resource.Route.Connection}
		}
		view := toolView(&cfg, effectiveScope, t)
		view.Listed = t.Status == StatusOK && listed[t.MCPName]
		view.Ready = t.Status == StatusOK
		if t.Scope == ScopeConnection {
			view.ConnectionID = scope.ConnectionID
			if t.Resource != nil {
				view.ConnectionID = t.Resource.Route.Connection
			}
			view.Ready = false
			if view.ConnectionID != "" {
				view.Ready = toolReady[view.ConnectionID]
			} else {
				for _, connected := range toolReady {
					view.Ready = view.Ready || connected
				}
			}
			view.Ready = view.Ready && t.Status == StatusOK
			if !scope.global() && !view.Ready && t.ConnectionOwner == "" && t.Group == "" {
				view.Listed = false
			}
			if !scope.global() && view.ConnectionID != "" {
				if t.ConnectionOwner != "" || t.Group != "" {
					_, configured := toolReady[view.ConnectionID]
					view.Listed = view.Listed && configured
				}
				view.Listed = view.Listed && cfg.ConnectionEnabled(t.PluginID, view.ConnectionID, t)
			}
		}
		out = append(out, view)
	}
	return out, nil
}

func toolView(cfg *Config, scope Scope, t ToolInfo) ToolView {
	view := ToolView{
		MCPName:     t.MCPName,
		PluginID:    t.PluginID,
		PluginName:  t.PluginName,
		Name:        t.Name,
		Title:       t.Title,
		Description: t.Description,
		Scope:       t.Scope,
		Status:      t.Status,
		BuiltIn:     t.BuiltIn,
		ReadOnly:    t.ReadOnly,
		Destructive: t.Destructive,
	}
	// A refused row may share its name with a listed tool. The settings
	// belong to that tool, not to the refused declaration.
	if t.Status != StatusOK {
		return view
	}

	var policy Policy
	if scope.global() {
		policy = cfg.Global
	} else {
		policy = cfg.scopedPolicy(scope).Policy
	}
	if override, ok := policy.ToolOverrides[t.MCPName]; ok {
		view.OverrideEnabled = override.Enabled
		view.OverrideConfirm = override.Confirm
	}

	switch {
	case !cfg.PluginOn(t.PluginID):
		view.EnabledSource = "plugin-disabled"
	case t.graphTool() && !cfg.GraphReads:
		view.EnabledSource = "graph-reads-off"
	case !scope.global() && !cfg.connectionAllowed(scope):
		view.EnabledSource = "connection-blocked"
		if scope.OwnerID != "" && cfg.scopedPolicy(scope).Access == actions.AccessInherit && !cfg.ownerClosed(scope) {
			view.EnabledSource = "connection-not-allowed"
		}
	case view.OverrideEnabled != nil:
		view.EnabledSource = "override"
	case scope.global() || policy.Preset != "":
		view.EnabledSource = "preset"
	default:
		view.EnabledSource = "inherited"
	}
	if scope.global() {
		view.Enabled = cfg.GlobalEnabled(t)
		if t.Scope != ScopeConnection {
			view.Enabled = cfg.offered(t)
		}
		view.Confirm = cfg.Confirm(t.PluginID, "", t)
	} else {
		view.Enabled = cfg.ConnectionEnabled(scope.PluginID, scope.ConnectionID, t)
		view.Confirm = cfg.Confirm(t.PluginID, scope.ConnectionID, t)
		// What the global policy turns on and the connection does not set is off only by a saved rule that it inherits.
		if view.EnabledSource == "inherited" && !view.Enabled && cfg.GlobalEnabled(t) {
			view.EnabledSource = sourceSavedRule
		}
	}
	confirmed := func(row ConnectionPolicy) bool {
		confirm := row.ToolOverrides[t.MCPName].Confirm
		return confirm != nil && *confirm
	}

	switch {
	case t.agentPolicy().RequiresConfirmation(t.operationPolicy()):
		view.ConfirmSource = confirmSourceRequired
	case view.OverrideConfirm != nil:
		view.ConfirmSource = "override"
	case !scope.global() && cfg.anyInherited(scope, confirmed):
		view.ConfirmSource = sourceSavedRule
	case !scope.global() && cfg.Global.ToolOverrides[t.MCPName].Confirm != nil:
		view.ConfirmSource = "global-override"
	default:
		view.ConfirmSource = "default"
	}
	return view
}

// inForceWhileOff says of the row of a plugin that is off for agents what holds now: nothing is on. What was chosen for it
// stays on the row and holds again when the plugin is turned on.
func (v *ConnectionPolicyView) inForceWhileOff() {
	v.Reach, v.ChangingTools, v.EffectiveAccess = ReachNever, 0, false
	for i := range v.Tools {
		v.Tools[i].Reach = ReachNever
	}
}

// ListConnectionPolicies joins every known connection with its policy: the plugins' own connections, and every connection that a
// plugin may be granted of another plugin's (the host's one inventory of loans), whether or not a tool of the plugin can run on it
// yet, so that a person can make the first grant. A borrowed row names its owner and is decided for it.
func (s *ServiceWrapper) ListConnectionPolicies(ctx context.Context) ([]ConnectionPolicyView, error) {
	r := s.Relay
	host := invocation.HostContext(context.Background())
	all, err := r.connections.ListAllConnections(host)
	if err != nil {
		return nil, err
	}
	r.mu.Lock()
	cfg := r.cfg.clone()
	catalog := slices.Clone(r.catalog)
	ready := r.inventoryReady
	r.mu.Unlock()
	person := s.personWindow(ctx)
	name := r.shownPluginName
	out := []ConnectionPolicyView{}
	seen := map[Scope]bool{}
	add := func(scope Scope, connectionName string, gone bool) {
		if seen[scope] {
			return
		}
		seen[scope] = true
		view := cfg.connectionView(scope, connectionName, name)
		view.Gone, view.ReasonsTold = gone, person
		view.Reach, view.ChangingTools = cfg.reachOf(scope, catalog)
		if person {
			view.AnyTool = cfg.anyTool(scope, catalog)
			view.Tools = cfg.reachTools(scope, catalog)
			if gone {
				view.ChangingTools = cfg.savedChanging(scope, catalog)
			}
			if scope.OwnerID == "" {
				cfg.tellSavedRules(&view, scope)
			}
		}
		out = append(out, view)
	}
	for pluginID, connections := range all {
		for _, connection := range connections {
			// A connection that the policy has not read yet inherits every saved row under the view of before: it is listed
			// once the view holds it (takeView tells the windows).
			if cfg.unread(pluginID, connection.ID) {
				continue
			}
			add(Scope{PluginID: pluginID, OwnerID: "", ConnectionID: connection.ID}, connection.Name, false)
		}
	}
	if person {
		for _, scope := range cfg.goneRules(r.isInstalled) {
			if !scope.pluginWide() {
				add(scope, boundedID(scope.ConnectionID), true)
				continue
			}
			seen[scope] = true
			view := cfg.pluginWideView(scope, name)
			view.Gone, view.ReasonsTold = true, true
			view.Reach, view.ChangingTools = cfg.reachOf(scope, nil)
			if !cfg.PluginOn(scope.PluginID) {
				view.Access, view.Reach = actions.AccessBlocked, ReachNever
			}
			out = append(out, view)
		}
		for _, scope := range pluginWideScopes(catalog) {
			if seen[scope] {
				continue
			}
			view := cfg.pluginWideView(scope, name)
			view.ReasonsTold = true
			view.Reach, view.ChangingTools = cfg.reachOf(scope, catalog)
			view.EffectiveAccess, view.Tools = view.Reach != ReachNever, cfg.reachTools(scope, catalog)
			out = append(out, view)
		}
	}
	for _, loan := range r.grantInventory(host) {
		// The row of another plugin's connection says the name a person gave it, as the owner's own row does.
		shown := loan.connection.Name
		if i := slices.IndexFunc(all[loan.owner], func(owned sdktypes.Connection) bool { return owned.ID == loan.connection.ID }); i >= 0 {
			shown = all[loan.owner][i].Name
		}
		add(Scope{PluginID: loan.consumer, OwnerID: loan.owner, ConnectionID: loan.connection.ID}, shown, false)
	}
	for i := range out {
		if out[i].PluginOff && !out[i].Gone {
			out[i].inForceWhileOff()
		}
		if !ready {
			out[i].ChangingTools = 0 // as for the default (configView)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].PluginID != out[j].PluginID {
			return out[i].PluginID < out[j].PluginID
		}
		if out[i].ConnectionName != out[j].ConnectionName {
			return out[i].ConnectionName < out[j].ConnectionName
		}
		return out[i].OwnerID < out[j].OwnerID
	})
	return out, nil
}
