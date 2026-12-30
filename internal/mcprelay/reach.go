package mcprelay

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

// What agents may do on a connection, in the one word that the person reads and chooses: the access and the preset of the connection
// are changed as one.

// Reach is how much agents may do.
type Reach string

const (
	ReachNever  Reach = "never"
	ReachRead   Reach = "read"
	ReachChange Reach = "change"
	// ReachDefault takes the connection's own choice away. It is chosen and never told.
	ReachDefault Reach = "default"
)

// ReachTool is one tool on a connection, and what agents may do with it there.
type ReachTool struct {
	Name  string `json:"name"`
	Title string `json:"title"`
	Reach Reach  `json:"reach"`
	// Asks says that the person is asked before each call.
	Asks bool `json:"asks"`
}

// reachDefaultName is what a question calls the connections with no choice of their own.
const reachDefaultName = "All connections without a choice of their own"

// reachNameLength is how much of a connection's name the title of a question holds.
const reachNameLength = 60

var (
	errNoReach      = errors.New("what agents may do is one of never, read, change or default")
	errNotListed    = errors.New("the connection is not listed any more")
	errDefaultReach = errors.New("the default is one of never or read")
	errOwnerClosed  = errors.New("agents are kept out of this connection on the plugin that lends it: allow it there first")
	// errOwnerOff is errOwnerClosed where the switch of the lending plugin closes the loan; the person reads which plugin (ownerOffError).
	errOwnerOff = errors.New("the plugin that lends the connection is off for agents")
)

// ownerOffError is errOwnerOff with the name of the plugin, as the person reads it.
type ownerOffError struct{ name string }

func (e ownerOffError) Error() string { return e.name + " is off for agents" }

func (ownerOffError) Is(target error) bool { return target == errOwnerOff }

// loanRefusal is why the connection of scope cannot be lent now; nil where it can, and for what is no loan.
func (c *Config) loanRefusal(scope Scope) error {
	switch {
	case !c.ownerClosed(scope):
		return nil
	case !c.PluginOn(scope.OwnerID):
		return errOwnerOff
	default:
		return errOwnerClosed
	}
}

// namedRefusal is err with the lending plugin of scope named.
func (r *Relay) namedRefusal(err error, scope Scope) error {
	if !errors.Is(err, errOwnerOff) {
		return err
	}
	return ownerOffError{name: apperror.CleanDisplayText(r.shownPluginName(scope.OwnerID))}
}

// withLoanRecheck has a change that lends the connection of scope check again, under the lock and after the person's yes,
// that it can be lent: a new list of the connections can close it while they decide.
func (r *Relay) withLoanRecheck(ctx context.Context, scope Scope) context.Context {
	if scope.OwnerID == "" {
		return ctx
	}
	return context.WithValue(ctx, settingsLockedRecheckKey{}, func() error { return r.cfg.loanRefusal(scope) })
}

// ownScopes are the connections that pluginID lists itself.
func (r *Relay) ownScopes(ctx context.Context, pluginID string) []Scope {
	listed, err := r.connections.ListConnections(invocation.HostContext(ctx), pluginID)
	if err != nil {
		return nil
	}
	out := make([]Scope, len(listed))
	for i, connection := range listed {
		out[i] = Scope{PluginID: pluginID, OwnerID: "", ConnectionID: connection.ID}
	}
	return out
}

// withOwnReach adds to message how many of own agents may change and read under c, and what its tools that run on no
// connection are to them.
func (c *Config) withOwnReach(message, pluginID string, own []Scope, catalog []ToolInfo) string {
	change, read, lines := 0, 0, ""
	if len(own) == 0 && len(c.Connections[pluginID]) > 0 {
		lines = "\nIts connections are not listed now: your saved choices apply to them."
	}
	for _, scope := range own {
		switch reach, changing := c.reachOf(scope, catalog); {
		case reach == ReachChange || changing > 0:
			change++
		case reach == ReachRead:
			read++
		}
	}
	if change > 0 {
		lines += fmt.Sprintf("\nAgents may change %d of its connections.", change)
	}
	if read > 0 {
		lines += fmt.Sprintf("\nAgents may read %d of its connections.", read)
	}
	if slices.Contains(pluginWideScopes(catalog), Scope{PluginID: pluginID, OwnerID: "", ConnectionID: ""}) {
		if reach, changing := c.reachOf(Scope{PluginID: pluginID, OwnerID: "", ConnectionID: ""}, catalog); reach != ReachNever {
			lines += "\nIts tools without a connection: " + reachText(reach, changing) + "."
		}
	}
	return withOpenLines(message, lines)
}

// opensLent is how many of lent, the loans that the host makes now, agents can use under next and could not under c.
func (c *Config) opensLent(next *Config, lent []Scope, catalog []ToolInfo) int {
	count := 0
	for _, loan := range lent {
		if c.connectionAllowed(loan) && c.PluginOn(loan.PluginID) || !next.connectionAllowed(loan) || !next.PluginOn(loan.PluginID) {
			continue
		}
		if reach, _ := next.reachOf(loan, catalog); reach != ReachNever {
			count++
		}
	}
	return count
}

// withOpenedLoans adds to a question of the host's, in the open, how many lent connections open again with its yes.
func withOpenedLoans(message string, count int) string {
	if count == 0 {
		return message
	}
	line := "\n1 lent connection opens again."
	if count > 1 {
		line = fmt.Sprintf("\n%d lent connections open again.", count)
	}
	return withOpenLines(message, line)
}

// withOpenLines adds lines, each begun with a newline, to what the question keeps in the open: ahead of what explains.
func withOpenLines(message, lines string) string {
	open, why, explained := strings.Cut(message, explains)
	if !explained {
		return open + lines
	}
	return open + lines + explains + why
}

// lentScopes are the connections that the host lends now.
func (r *Relay) lentScopes(ctx context.Context) []Scope {
	var out []Scope
	for _, loan := range r.grantInventory(invocation.HostContext(ctx)) {
		out = append(out, Scope{PluginID: loan.consumer, OwnerID: loan.owner, ConnectionID: loan.connection.ID})
	}
	return out
}

// canChange says whether a tool can do more than read. Only what the host itself knows to read does no more: the word of a plugin
// for its own action is no proof.
func (t ToolInfo) canChange() bool { return !t.agentPolicy().TrustedReadOnly() }

// onScope says whether the tool runs on the connections of the scope.
func (t ToolInfo) onScope(scope Scope) bool {
	if scope.pluginWide() {
		return t.Status == StatusOK && t.PluginID == scope.PluginID && t.pluginWide()
	}
	return t.Status == StatusOK && t.PluginID == scope.PluginID && t.Scope == ScopeConnection && t.ConnectionOwner == scope.OwnerID &&
		(t.Resource == nil || t.Resource.Route.Connection == scope.ConnectionID)
}

// reachOf is what agents may do in a scope now, and, where that is reading, how many tools there may change something all the same.
// A tool that is turned on and that no plugin lists now counts as one that does.
func (c *Config) reachOf(scope Scope, catalog []ToolInfo) (Reach, int) {
	if scope.pluginWide() {
		return c.pluginReachOf(scope.PluginID, catalog)
	}
	if scope.global() && c.BlockConnectionsByDefault || !scope.global() && !c.connectionAllowed(scope) {
		return ReachNever, 0
	}
	policy := toolPolicyForSettings(c, scope)
	if policy.enables("", true, false) {
		return ReachChange, 0
	}
	reads, changing := c.toolsOn(scope, catalog)
	named := map[string]struct{}{}
	policy.specialNames(named)
	for name := range named {
		listed := slices.ContainsFunc(catalog, func(t ToolInfo) bool { return t.MCPName == name && (t.Status == StatusOK || !scope.global()) })
		if !listed && c.namedFor(scope, name) && policy.enables(name, false, false) {
			changing++
		}
	}
	if !reads && changing == 0 && !policy.enables("", true, true) {
		return ReachNever, 0
	}
	return ReachRead, changing
}

// toolsOn says whether a tool of the scope that only reads is on, and how many are that may change something.
func (c *Config) toolsOn(scope Scope, catalog []ToolInfo) (bool, int) {
	reads, changing := false, 0
	for i := range catalog {
		tool := catalog[i]
		if scope.global() {
			// A plugin with a choice of its own for its tools without a connection does not follow the default for them.
			if _, chosen := c.PluginReach[tool.PluginID]; tool.Status != StatusOK || chosen && tool.pluginWide() {
				continue
			}
		} else if !tool.onScope(scope) {
			continue
		}
		switch {
		case !c.toolAllowed(tool) || !c.enabledIn(scope, tool.agentPolicy(), c.globalScope(tool), c.presetToolsOf(tool), true):
		case tool.canChange():
			changing++
		default:
			reads = true
		}
	}
	return reads, changing
}

// namedFor says whether a saved choice for a tool that no plugin lists now is one of the scope's plugin.
func (c *Config) namedFor(scope Scope, name string) bool {
	if scope.global() || c.scopedPolicy(scope).ToolOverrides[name].Enabled != nil {
		return true
	}
	if override, saved := c.Global.ToolOverrides[name]; saved &&
		(override.Owner == scope.PluginID || override.Owner == "" && strings.HasPrefix(name, scope.PluginID+"_")) {
		return true
	}
	for _, preset := range []string{c.Global.Preset, c.scopedPolicy(scope).Preset} {
		saved := c.UserPresets[preset]
		// One saved before the owner was kept is told by its name.
		if owner := saved.Owners[name]; slices.Contains(saved.Tools, name) && (owner == scope.PluginID || owner == "" && strings.HasPrefix(name, scope.PluginID+"_")) {
			return true
		}
	}
	return false
}

// savedChanging is how many tools the saved row of a connection turns on that may change something.
func (c *Config) savedChanging(scope Scope, catalog []ToolInfo) int {
	count := 0
	for name, override := range c.scopedPolicy(scope).ToolOverrides {
		reads := slices.ContainsFunc(catalog, func(t ToolInfo) bool { return t.Status == StatusOK && t.MCPName == name && !t.canChange() })
		if override.Enabled != nil && *override.Enabled && !reads {
			count++
		}
	}
	return count
}

// reachTools are the tools that run on a connection, by title.
func (c *Config) reachTools(scope Scope, catalog []ToolInfo) []ReachTool {
	out := []ReachTool{}
	for i := range catalog {
		tool := catalog[i]
		if !tool.onScope(scope) {
			continue
		}
		reach := ReachNever
		if scope.pluginWide() && c.offered(tool) || !scope.pluginWide() && c.ConnectionEnabled(scope.PluginID, scope.ConnectionID, tool) {
			reach = ReachRead
			if tool.canChange() {
				reach = ReachChange
			}
		}
		out = append(out, ReachTool{Name: tool.MCPName, Title: tool.Title, Reach: reach, Asks: c.Confirm(scope.PluginID, scope.ConnectionID, tool)})
	}
	slices.SortStableFunc(out, func(a, b ReachTool) int {
		if a.Title != b.Title {
			if a.Title < b.Title {
				return -1
			}
			return 1
		}
		return 0
	})
	return out
}

// setReach makes the scope's own choice. Reading and changing give what the preset of that name does and take away the tools that
// were turned on one by one; a tool that was turned off stays off, also where another rule had turned it off for the connection.
func (c *Config) setReach(scope Scope, reach Reach) error {
	if scope.global() {
		return c.setDefaultReach(reach)
	}
	if scope.pluginWide() {
		return c.setPluginReach(scope.PluginID, reach)
	}
	preset := actions.PresetReadOnly
	switch reach {
	case ReachNever:
		return c.SetConnectionAccess(scope, actions.AccessBlocked)
	case ReachDefault:
		if err := c.SetConnectionAccess(scope, actions.AccessInherit); err != nil {
			return err
		}
		return c.usePreset(scope, "", offIn(c.scopedPolicy(scope).Policy))
	case ReachRead:
	case ReachChange:
		preset = actions.PresetAll
	default:
		return errNoReach
	}
	// With its access: the choice is the connection's own, whatever the default is or becomes.
	if err := c.SetConnectionAccess(scope, actions.AccessAllowed); err != nil {
		return err
	}
	return c.usePreset(scope, preset, c.turnedOff(scope))
}

// usePreset applies the preset and keeps the tools in off turned off.
func (c *Config) usePreset(scope Scope, preset string, off map[string]struct{}) error {
	if err := c.ApplyPreset(scope, preset); err != nil {
		return err
	}
	return c.withPolicy(scope, func(p *Policy) { p.ToolOverrides = withTurnedOff(p.ToolOverrides, off) })
}

func (c *Config) setDefaultReach(reach Reach) error {
	switch reach {
	case ReachNever:
		c.BlockConnectionsByDefault = true
	case ReachRead:
		c.BlockConnectionsByDefault = false
		c.Global.Preset = actions.PresetReadOnly
		c.Global.dropEnabled(func(enabled bool) bool { return enabled })
	case ReachChange, ReachDefault:
		return errDefaultReach
	default:
		return errNoReach
	}
	return nil
}

// offIn are the names of the tools that a policy turns off one by one.
func offIn(policy Policy) map[string]struct{} {
	off := map[string]struct{}{}
	for name, override := range policy.ToolOverrides {
		if override.Enabled != nil && !*override.Enabled {
			off[name] = struct{}{}
		}
	}
	return off
}

// turnedOff are the names of the tools that a choice for the one tool turns off on a connection now, the connection's own or another.
func (c *Config) turnedOff(scope Scope) map[string]struct{} {
	own := c.scopedPolicy(scope)
	off := offIn(own.Policy)
	if own.Preset != "" {
		return off
	}
	add := func(policy Policy) {
		for name := range offIn(policy) {
			if enabled := own.ToolOverrides[name].Enabled; enabled == nil || !*enabled {
				off[name] = struct{}{}
			}
		}
	}
	add(c.Global)
	c.anyInherited(scope, func(row ConnectionPolicy) bool {
		add(row.Policy)
		return false
	})
	return off
}

func withTurnedOff(overrides map[string]ToolOverride, off map[string]struct{}) map[string]ToolOverride {
	out := maps.Clone(overrides)
	if out == nil {
		out = map[string]ToolOverride{}
	}
	for name := range off {
		override := out[name]
		override.Enabled = new(false)
		out[name] = override
	}
	return out
}

// holdBack closes what a choice for scope would open beside it to more than word: a rule that says what agents may do and not that they
// may, or a loan of a connection that opens. It stays closed until the person opens it itself. It answers how many stay closed by that.
func (c *Config) holdBack(before *Config, scope Scope, word Reach, catalog []ToolInfo) (int, error) {
	if word == ReachChange {
		return 0, nil
	}
	held := 0
	// The connections before their loans, which are closed with them.
	for _, loans := range []bool{false, true} {
		for _, other := range c.opensOver(before, scope, loans, catalog) {
			if _, listed := c.ids[other.PluginID][other.ConnectionID]; !loans && !listed && len(c.ids[other.PluginID]) > 0 {
				// A block of an id that its plugin does not list would close other connections.
				if err := c.withPolicy(other, func(p *Policy) { p.narrowToRead(c.presetTools(p.Preset), catalog) }); err != nil {
					return 0, err
				}
				continue
			}
			if err := c.SetConnectionAccess(other, actions.AccessBlocked); err != nil {
				return 0, err
			}
			held++
		}
	}
	return held, nil
}

// opensOver are the scopes with a row, the loans or the others, that c opens beside scope to more than reading.
func (c *Config) opensOver(before *Config, scope Scope, loans bool, catalog []ToolInfo) []Scope {
	var over []Scope
	_ = c.eachConnectionPolicy(func(other Scope, _ ConnectionPolicy) error {
		if (other.OwnerID != "") != loans || other == scope || before.connectionAllowed(other) || !c.connectionAllowed(other) {
			return nil
		}
		if reach, changing := c.reachOf(other, catalog); reach == ReachChange || changing > 0 {
			over = append(over, other)
		}
		return nil
	})
	return over
}

// narrowToRead takes from a policy what is more than reading, and loosens nothing: the row may restrict other connections too. tools
// are those of its preset, when that is the person's.
func (p *Policy) narrowToRead(tools []string, catalog []ToolInfo) {
	p.dropEnabled(func(enabled bool) bool { return enabled })
	if p.Preset == actions.PresetAll {
		p.Preset = ""
	}
	off := map[string]struct{}{}
	for _, name := range tools {
		if !slices.ContainsFunc(catalog, func(t ToolInfo) bool { return t.Status == StatusOK && t.MCPName == name && !t.canChange() }) {
			off[name] = struct{}{}
		}
	}
	p.ToolOverrides = withTurnedOff(p.ToolOverrides, off)
}

// reachUnchanged says whether a choice left the scope as it was.
func reachUnchanged(before, next *Config, scope Scope) bool {
	if scope.global() {
		return before.BlockConnectionsByDefault == next.BlockConnectionsByDefault && reflect.DeepEqual(before.Global, next.Global)
	}
	if scope.pluginWide() {
		return maps.Equal(before.PluginReach, next.PluginReach)
	}
	return reflect.DeepEqual(before.scopedPolicy(scope), next.scopedPolicy(scope))
}

// reachOpens says whether a choice gives agents more now.
func reachOpens(before, next *Config, scope Scope, catalog []ToolInfo) bool {
	if scope.pluginWide() {
		return pluginReachOpens(before, next, scope.PluginID, catalog)
	}
	if presetWidens(before.grantsInForce(), next.grantsInForce(), scope) {
		return true
	}
	if scope.global() {
		return before.BlockConnectionsByDefault && !next.BlockConnectionsByDefault
	}
	return !before.scopeAccess(scope) && next.scopeAccess(scope)
}

// reachWidens says whether a choice gives agents more, now or by a later change of what the scope follows.
func reachWidens(before, next *Config, scope Scope, reach Reach, catalog []ToolInfo) bool {
	if scope.OwnerID != "" && reach == ReachDefault {
		return false // a loan with no choice of its own lends nothing
	}
	if reachOpens(before, next, scope, catalog) {
		return true
	}
	if scope.pluginWide() {
		return reach == ReachDefault && before.PluginReach[scope.PluginID] != ReachChange
	}
	own := before.scopedPolicy(scope)
	return reach == ReachDefault && (own.Access == actions.AccessBlocked || own.Preset != "" && own.Preset != actions.PresetAll)
}

// defaultKeeps answers why the default would leave a connection closed by a saved rule: the control would seem to do nothing.
func defaultKeeps(before, next *Config, scope Scope) error {
	if !before.scopeAccess(scope) && next.anyInherited(scope, func(row ConnectionPolicy) bool { return row.Access == actions.AccessBlocked }) {
		return errDefaultKeepsBlock
	}
	if before.effectivePreset(scope) == actions.PresetNone &&
		next.anyInherited(scope, func(row ConnectionPolicy) bool { return row.Preset == actions.PresetNone }) {
		return errDefaultKeepsNone
	}
	return nil
}

// reachText is a scope's reach as a question says it.
func reachText(reach Reach, changing int) string {
	word := "Never"
	switch reach {
	case ReachRead:
		word = "Read"
	case ReachChange:
		word = "Change"
	case ReachNever, ReachDefault:
	}
	switch {
	case changing == 1:
		return word + ", 1 tool changes"
	case changing > 1:
		return fmt.Sprintf("%s, %d tools change", word, changing)
	default:
		return word
	}
}

// reachQuestion is what the person is asked before agents get more in a scope: named is the connection, label the connection with its
// plugin, and held how many other connections stay closed.
func reachQuestion(before, next *Config, scope Scope, named, label string, held int, catalog []ToolInfo) access.Confirmation {
	was, changed := before.reachOf(scope, catalog)
	reach, changing := next.reachOf(scope, catalog)
	title, button := "Agents may read "+named, "Allow reading"
	switch {
	case reach == ReachNever || !reachOpens(before, next, scope, catalog):
		title, button = "Use the default on "+named, "Use the default"
	case reach == ReachChange || changing > 0:
		title, button = "Agents may change "+named, "Allow changes"
	}
	old, now := reachText(was, changed), reachText(reach, changing)
	message := label + ": " + old + " → " + now + "."
	switch {
	case held == 1:
		message += "\n1 connection that may change stays at Never."
	case held > 1:
		message += fmt.Sprintf("\n%d connections that may change stay at Never.", held)
	}
	return settingsConfirmation("agent-reach", title, message+explains+"This includes tools that are added later.", button, scope,
		map[string]string{settingsScopeKey: label, settingsBeforeKey: old, settingsAfterKey: now})
}

// chooseReach makes a choice in next, and answers the question to put to the person where it gives agents more.
func chooseReach(before, next *Config, scope Scope, reach Reach, named, label string, catalog []ToolInfo) (access.Confirmation, error) {
	if scope.pluginWide() && !slices.Contains(pluginWideScopes(catalog), scope) {
		return settingsWithoutConfirmation(errNoPluginTools)
	}
	if _, listed := before.ids[scope.PluginID][scope.ConnectionID]; !listed && scope.ConnectionID != "" && scope.OwnerID == "" {
		// A row of an id that is not listed stands for other connections, which no question here would name.
		return settingsWithoutConfirmation(errNotListed)
	}
	if reach == ReachRead || reach == ReachChange {
		// On a loan of a closed connection the choice would open nothing now, and the loan at a later yes for the owner.
		if err := before.loanRefusal(scope); err != nil {
			return settingsWithoutConfirmation(err)
		}
	}
	if err := next.setReach(scope, reach); err != nil {
		return settingsWithoutConfirmation(err)
	}
	word, _ := next.reachOf(scope, catalog)
	held, err := next.holdBack(before, scope, word, catalog)
	if err != nil {
		return settingsWithoutConfirmation(err)
	}
	if reach == ReachDefault && !scope.pluginWide() {
		if err = defaultKeeps(before, next, scope); err != nil {
			return settingsWithoutConfirmation(err)
		}
	}
	if reachUnchanged(before, next, scope) {
		return settingsWithoutConfirmation(errSettingsUnchanged)
	}
	if !reachWidens(before, next, scope, reach, catalog) {
		return settingsWithoutConfirmation(nil)
	}
	return reachQuestion(before, next, scope, named, label, held, catalog), nil
}

// SetAgentReach sets what agents may do on one connection, or on every connection that has no choice of its own when scope is empty, as
// one change: the person is asked once, in the host's own window, where it gives agents more, and it is in force at once where it does not.
// It is admitted from the person's own native window alone.
func (s *ServiceWrapper) SetAgentReach(ctx context.Context, scope Scope, reach Reach) error {
	ctx, label, err := s.admitConnectionEdit(ctx, "agent-reach", scope)
	if err != nil {
		return err
	}
	named := label
	switch {
	case scope.global():
		named, label = "connections by default", reachDefaultName
	case scope.pluginWide():
		named = s.Relay.shownPluginName(scope.PluginID)
		label = named + " · No connection"
	case scope.OwnerID == "":
		named = s.Relay.questionName(ctx, scope.PluginID, scope.ConnectionID)
	}
	named = shortName(apperror.CleanDisplayText(named))
	label = apperror.CleanDisplayText(label)
	var lent []Scope
	if scope.OwnerID == "" && reach != ReachNever {
		lent = s.Relay.lentScopes(ctx)
	} else if reach != ReachNever && reach != ReachDefault {
		ctx = s.Relay.withLoanRecheck(ctx, scope)
	}
	err = s.updateSettings(revoking(ctx, true), func(before, next *Config) (access.Confirmation, error) {
		request, chosen := chooseReach(before, next, scope, reach, named, label, s.Relay.catalog)
		if chosen == nil && request.MCPName != "" {
			request.Message = withOpenedLoans(request.Message, before.opensLent(next, lent, s.Relay.catalog))
		}
		return request, chosen
	})
	err = s.Relay.namedRefusal(err, scope)
	if errors.Is(err, errSettingsUnchanged) {
		return nil
	}
	if err == nil || errors.Is(err, errNotSaved) {
		s.Relay.builder.Request() // what a plugin that borrows a connection lists depends on the access of the connections
	}
	return err
}

func shortName(name string) string {
	runes := []rune(name)
	if len(runes) <= reachNameLength {
		return name
	}
	return string(runes[:reachNameLength-1]) + "…"
}
