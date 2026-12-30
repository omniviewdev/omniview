package mcprelay

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
)

const (
	DefaultPort = 9590
	minPort     = 1024
	maxPort     = 65535

	opResourceMutate = "resource.Mutate"
)

var userPresetNamePattern = regexp.MustCompile(`^[A-Za-z0-9 _-]{1,64}$`)

// ToolOverride pins the enabled and/or confirm state of one tool in a scope.
// A nil field means "no override".
type ToolOverride struct {
	Enabled *bool `json:"enabled,omitempty"`
	Confirm *bool `json:"confirm,omitempty"`
	// Owner is the plugin that owned the tool when the override was saved. A global override is keyed by a tool name, <plugin>_<tool>, and an override saved before plugin ids were held to
	// ident.CheckPluginID has no owner: if its name could have been a plugin's that the rule now refuses, it is quarantined (see Config.quarantine).
	Owner string `json:"owner,omitempty"`
}

func (o ToolOverride) empty() bool { return o.Enabled == nil && o.Confirm == nil }

// Policy is the preset plus per-tool overrides for one scope.
type Policy struct {
	Preset        string                  `json:"preset"`
	ToolOverrides map[string]ToolOverride `json:"toolOverrides"` // keyed by MCP tool name
}

// ConnectionPolicy is the policy of one plugin connection. Access "" inherits
// BlockConnectionsByDefault; Preset "" inherits the global effective state.
type ConnectionPolicy struct {
	Access string `json:"access"`
	Policy
	// AllowedOver are the former ids of the connection whose rows were blocked when the person allowed it (idView). A block of
	// a former id that is not among them wins over the allowance until the person chooses again.
	AllowedOver []string `json:"allowedOver,omitempty"`
	// NoneAnswered are the former ids of the connection whose preset none the person lifted here (idView). A None set on one
	// of them after it stopped being None counts again.
	NoneAnswered []string `json:"noneAnswered,omitempty"`
	// BlockedFrom and NoneFrom are the ids whose rules made the app write a block, and the preset none, on this row
	// (closedRows), so that the person can be told later, also when no connection claims the id any more. The person's own
	// choice of the access clears the one, and of the preset the other.
	BlockedFrom string `json:"blockedFrom,omitempty"`
	NoneFrom    string `json:"noneFrom,omitempty"`
}

// UserPreset is a user-saved set of enabled MCP tool names.
type UserPreset struct {
	Tools []string `json:"tools"`
	// Owners is the plugin that owned each tool of Tools when the preset was saved. A tool without an entry was saved before ids were held to the rule; see ToolOverride.Owner.
	Owners map[string]string `json:"owners,omitempty"`
}

// The kinds of saved grant that a refused plugin can leave behind.
const (
	// GrantOverride is a global override of one tool.
	GrantOverride = "override"
	// GrantPresetTool is one tool of a saved preset.
	GrantPresetTool = "preset-tool"
)

// quarantineSentence is what the settings page is told of a grant that is kept and not applied.
const quarantineSentence = "Saved for a plugin that can no longer be loaded."

// QuarantinedGrant is a saved grant that is kept in the document and applies to nothing: it names a tool, <plugin>_<tool>, that a plugin whose id the host now refuses could have owned, so it must not
// pass to the tool of another plugin that has the name today. It waits for the person to review it.
type QuarantinedGrant struct {
	Kind     string       `json:"kind"`
	Tool     string       `json:"tool"`
	Preset   string       `json:"preset,omitempty"`
	Override ToolOverride `json:"override,omitzero"`
}

// QuarantinedGrantView is one quarantined grant as the settings page lists it.
type QuarantinedGrantView struct {
	Kind     string `json:"kind"`
	Tool     string `json:"tool"`
	Preset   string `json:"preset"`
	Sentence string `json:"sentence"`
}

// Config is the persisted relay document.
type Config struct {
	Enabled                   bool                                   `json:"enabled"`
	GraphReads                bool                                   `json:"graphReads"`
	Port                      int                                    `json:"port"`
	Token                     string                                 `json:"token"`
	BlockConnectionsByDefault bool                                   `json:"blockConnectionsByDefault"`
	Global                    Policy                                 `json:"global"`
	PluginEnabled             map[string]bool                        `json:"pluginEnabled"` // absent = true
	UserPresets               map[string]UserPreset                  `json:"userPresets"`
	Connections               map[string]map[string]ConnectionPolicy `json:"connections"` // pluginID -> connectionID, the plugin's own connections
	// BorrowedConnections are the policies of the connections that a plugin borrows: consumer -> owner -> connection ID. A connection
	// of another plugin is decided for its owner, apart from the borrower's own connections and from another owner's of the same id.
	BorrowedConnections map[string]map[string]map[string]ConnectionPolicy `json:"borrowedConnections"`
	// LegacyConnections are the rows of Connections as a document saved before borrowed connections were decided for their owner
	// held them, when they could stand for a connection that a plugin borrows: pluginID -> connectionID. They are read only to carry
	// their restrictions to a loan of that id the first time the inventory sees it (carriedPolicy). A row saved since is never carried.
	LegacyConnections map[string]map[string]ConnectionPolicy `json:"legacyConnections,omitempty"`
	Context           ContextPolicy                          `json:"context"`
	Response          ResponsePolicy                         `json:"response"`
	// PluginReach is the person's choice for the tools of a plugin that run on no connection. A plugin without one follows the default.
	PluginReach  map[string]Reach `json:"pluginReach,omitempty"`
	AgentContent map[string]bool  `json:"agentContent"` // a plugin's content is on unless its entry says off; only those are held
	// Quarantine holds the saved grants that are kept and not applied (QuarantinedGrant).
	Quarantine []QuarantinedGrant `json:"quarantine,omitempty"`
	// fromEarlier says that this start took over what a person changed in v0.36.0, which turned the server off or restricted
	// something: the window says so once. Never saved.
	fromEarlier bool
	// ids are the connections that the plugins list, as the relay last read them (id_view.go). Never saved.
	ids idView
	// refused are the ids of the installed plugins that the host refuses for their id, as the relay last heard them. Never saved. A grant with no owner that one of them could have owned applies to nothing.
	refused []string
	// refusedUnknown says that the application could not say which ids it refuses. Never saved. No grant without an owner applies then: any of them could have been a refused id's.
	refusedUnknown bool
}

// DefaultConfig returns the initial document: server off, read-only preset.
func DefaultConfig(token string) Config {
	return Config{
		Enabled:       false,
		GraphReads:    false,
		Port:          DefaultPort,
		Token:         token,
		Global:        Policy{Preset: actions.PresetReadOnly, ToolOverrides: map[string]ToolOverride{}},
		PluginEnabled: map[string]bool{},
		UserPresets:   map[string]UserPreset{},
		Connections:   map[string]map[string]ConnectionPolicy{},
		Context:       defaultContext(),
		// A connection that a plugin borrows has no policy until the person decides it for its owner.
		BorrowedConnections: map[string]map[string]map[string]ConnectionPolicy{},
		Response:            defaultResponse(),
		AgentContent:        map[string]bool{},
	}
}

// configBase is the Config that a saved document is decoded over. A key that the document does not have keeps the default that is
// here, and one that it has says what it says: normalize makes no level, so an empty one is refused by Validate and is not read as the
// default, which would show an agent what the document may have meant to keep from it.
func configBase() Config {
	var base Config
	base.Context = defaultContext()
	base.Response = defaultResponse()
	return base
}

// jsonNull is the value that a document gives a key to say that it has none.
const jsonNull = "null"

// UnmarshalJSON decodes a saved document over c, as json.Unmarshal decodes into any struct: a key that the document does not have keeps
// what c holds of it, which for a Config that [configBase] made is its default. What it adds is that a key that has a default, and that
// the document has with a null, is refused. The decoder skips such a null as if the key were not there, which would give the key its
// default; only a key that is not there takes it, and a null says nothing that a default could stand for.
func (c *Config) UnmarshalJSON(data []byte) error {
	type document Config // The same fields without this method, so that decoding it does not come back here.
	if err := json.Unmarshal(data, (*document)(c)); err != nil {
		return err
	}
	var keys struct {
		Context             json.RawMessage `json:"context"`
		Response            json.RawMessage `json:"response"`
		GraphReads          json.RawMessage `json:"graphReads"`
		AgentContent        json.RawMessage `json:"agentContent"`
		BorrowedConnections json.RawMessage `json:"borrowedConnections"`
	}
	if err := json.Unmarshal(data, &keys); err != nil {
		return err
	}
	if len(keys.BorrowedConnections) == 0 && len(c.Connections) > 0 {
		// A document from before borrowed connections were decided for their owner: its rows by plugin and id are what may be carried.
		c.LegacyConnections = make(map[string]map[string]ConnectionPolicy, len(c.Connections))
		for pluginID, policies := range c.Connections {
			c.LegacyConnections[pluginID] = cloneConnectionPolicies(policies)
		}
	}
	var policy struct {
		Sharing    json.RawMessage `json:"sharing"`
		SearchText json.RawMessage `json:"searchText"`
		Seen       json.RawMessage `json:"seen"`
	}
	if len(keys.Context) > 0 && string(keys.Context) != jsonNull {
		if err := json.Unmarshal(keys.Context, &policy); err != nil {
			return err
		}
	}
	var response struct {
		Bytes json.RawMessage `json:"bytes"`
	}
	if len(keys.Response) > 0 && string(keys.Response) != jsonNull {
		if err := json.Unmarshal(keys.Response, &response); err != nil {
			return err
		}
	}
	for _, key := range []struct {
		name  string
		value json.RawMessage
	}{
		{"context", keys.Context}, {"context.sharing", policy.Sharing}, {"context.searchText", policy.SearchText}, {"context.seen", policy.Seen}, {"agentContent", keys.AgentContent},
		{"graphReads", keys.GraphReads}, {"response", keys.Response}, {"response.bytes", response.Bytes},
	} {
		if string(key.value) == jsonNull {
			return fmt.Errorf("%s is null: a key has a value or is not there", key.name)
		}
	}
	return nil
}

// normalize replaces nil maps so that mutators never touch a nil map.
func (c *Config) normalize() {
	if c.Global.ToolOverrides == nil {
		c.Global.ToolOverrides = map[string]ToolOverride{}
	}
	if c.PluginEnabled == nil {
		c.PluginEnabled = map[string]bool{}
	}
	if c.UserPresets == nil {
		c.UserPresets = map[string]UserPreset{}
	}
	if c.Connections == nil {
		c.Connections = map[string]map[string]ConnectionPolicy{}
	}
	if c.BorrowedConnections == nil {
		c.BorrowedConnections = map[string]map[string]map[string]ConnectionPolicy{}
	}
	if c.AgentContent == nil {
		c.AgentContent = map[string]bool{}
	}
	for plugin, on := range c.AgentContent { // A plugin's content is on unless its entry says off: an entry that says on is no entry.
		if on {
			delete(c.AgentContent, plugin)
		}
	}
	for pluginID, policies := range c.Connections {
		for connectionID, policy := range policies {
			if policy.ToolOverrides == nil {
				policy.ToolOverrides = map[string]ToolOverride{}
				policies[connectionID] = policy
			}
		}
		c.Connections[pluginID] = policies
	}
	for _, owners := range c.BorrowedConnections {
		for _, policies := range owners {
			for connectionID, policy := range policies {
				if policy.ToolOverrides == nil {
					policy.ToolOverrides = map[string]ToolOverride{}
					policies[connectionID] = policy
				}
			}
		}
	}
}

// eachConnectionPolicy calls visit with every connection policy of the document and the scope it is kept under.
func (c *Config) eachConnectionPolicy(visit func(Scope, ConnectionPolicy) error) error {
	for pluginID, policies := range c.Connections {
		for connectionID, policy := range policies {
			if err := visit(Scope{PluginID: pluginID, OwnerID: "", ConnectionID: connectionID}, policy); err != nil {
				return err
			}
		}
	}
	for pluginID, owners := range c.BorrowedConnections {
		for ownerID, policies := range owners {
			for connectionID, policy := range policies {
				if err := visit(Scope{PluginID: pluginID, OwnerID: ownerID, ConnectionID: connectionID}, policy); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func cloneConnectionPolicies(source map[string]ConnectionPolicy) map[string]ConnectionPolicy {
	copied := make(map[string]ConnectionPolicy, len(source))
	for connectionID, policy := range source {
		policy.ToolOverrides = cloneOverrides(policy.ToolOverrides)
		copied[connectionID] = policy
	}
	return copied
}

// clone deep-copies the document so that a failed mutation leaves the
// current config untouched.
func (c Config) clone() Config {
	out := c
	out.Global.ToolOverrides = cloneOverrides(c.Global.ToolOverrides)
	out.PluginEnabled = maps.Clone(c.PluginEnabled)
	out.AgentContent = maps.Clone(c.AgentContent)
	out.PluginReach = maps.Clone(c.PluginReach)
	out.UserPresets = make(map[string]UserPreset, len(c.UserPresets))
	for name, preset := range c.UserPresets {
		out.UserPresets[name] = UserPreset{Tools: slices.Clone(preset.Tools), Owners: maps.Clone(preset.Owners)}
	}
	out.Quarantine = make([]QuarantinedGrant, len(c.Quarantine))
	for i, grant := range c.Quarantine {
		out.Quarantine[i] = grant
		out.Quarantine[i].Override = cloneOverrides(map[string]ToolOverride{"": grant.Override})[""]
	}
	if len(out.Quarantine) == 0 {
		out.Quarantine = nil
	}
	out.Connections = make(map[string]map[string]ConnectionPolicy, len(c.Connections))
	for pluginID, policies := range c.Connections {
		out.Connections[pluginID] = cloneConnectionPolicies(policies)
	}
	if c.LegacyConnections != nil {
		out.LegacyConnections = make(map[string]map[string]ConnectionPolicy, len(c.LegacyConnections))
		for pluginID, policies := range c.LegacyConnections {
			out.LegacyConnections[pluginID] = cloneConnectionPolicies(policies)
		}
	}
	out.BorrowedConnections = make(map[string]map[string]map[string]ConnectionPolicy, len(c.BorrowedConnections))
	for pluginID, owners := range c.BorrowedConnections {
		copied := make(map[string]map[string]ConnectionPolicy, len(owners))
		for ownerID, policies := range owners {
			copied[ownerID] = cloneConnectionPolicies(policies)
		}
		out.BorrowedConnections[pluginID] = copied
	}
	out.normalize()
	return out
}

func cloneOverrides(source map[string]ToolOverride) map[string]ToolOverride {
	result := make(map[string]ToolOverride, len(source))
	for name, override := range source {
		if override.Enabled != nil {
			override.Enabled = new(*override.Enabled)
		}
		if override.Confirm != nil {
			override.Confirm = new(*override.Confirm)
		}
		result[name] = override
	}
	return result
}

// quarantine moves the saved grants that could have belonged to a plugin the host now refuses out of the active document, and answers whether it moved any. A grant is keyed by the tool's name, <plugin>_<tool>, and
// a grant saved before ids were held to the rule has no owner. Before, <plugin>_<tool> could be read as the tool of a plugin whose id had an underscore; once that plugin is refused, the same name is the tool of
// another plugin, and the grant would apply to it. So a grant without an owner whose name starts with a refused id and an underscore is kept in Quarantine and applies to nothing. A grant with an owner was saved
// under the rule, where a name has one owner, and is not touched. Connection grants are keyed by their plugin and are not touched.
func (c *Config) quarantine(refused []string) bool {
	if len(refused) == 0 {
		return false
	}
	moved := c.quarantineOverrides(refused)
	if c.quarantinePresets(refused) {
		moved = true
	}
	slices.SortFunc(c.Quarantine, func(a, b QuarantinedGrant) int {
		return cmp.Or(strings.Compare(a.Kind, b.Kind), strings.Compare(a.Preset, b.Preset), strings.Compare(a.Tool, b.Tool))
	})
	return moved
}

// splitGrant separates what an override allows (an allow, a skipped confirmation) from what it holds back (a denial, a required confirmation): only the first is ever taken out of use, so that the quarantine can only narrow.
func splitGrant(override ToolOverride) (ToolOverride, ToolOverride) {
	var grant, kept ToolOverride
	if override.Enabled != nil && *override.Enabled {
		grant.Enabled = override.Enabled
	} else {
		kept.Enabled = override.Enabled
	}
	if override.Confirm != nil && !*override.Confirm {
		grant.Confirm = override.Confirm
	} else {
		kept.Confirm = override.Confirm
	}
	return grant, kept
}

func (c *Config) quarantineOverrides(refused []string) bool {
	moved := false
	for name, override := range c.Global.ToolOverrides {
		if override.Owner != "" || !couldBelongToRefused(name, refused) {
			continue
		}
		grant, kept := splitGrant(override)
		if grant.empty() {
			continue
		}
		c.Quarantine = append(c.Quarantine, QuarantinedGrant{Kind: GrantOverride, Tool: name, Preset: "", Override: grant})
		if kept.empty() {
			delete(c.Global.ToolOverrides, name)
		} else {
			c.Global.ToolOverrides[name] = kept
		}
		moved = true
	}
	return moved
}

func (c *Config) quarantinePresets(refused []string) bool {
	moved := false
	for presetName, preset := range c.UserPresets {
		kept := make([]string, 0, len(preset.Tools))
		for _, tool := range preset.Tools {
			if preset.Owners[tool] == "" && couldBelongToRefused(tool, refused) {
				c.Quarantine = append(c.Quarantine, QuarantinedGrant{Kind: GrantPresetTool, Tool: tool, Preset: presetName, Override: ToolOverride{Enabled: nil, Confirm: nil, Owner: ""}})
				moved = true
				continue
			}
			kept = append(kept, tool)
		}
		if len(kept) != len(preset.Tools) {
			preset.Tools = kept
			c.UserPresets[presetName] = preset
		}
	}
	return moved
}

// grantApplies says whether a grant (an allow, a skipped confirmation, a preset's membership) saved under name applies to the tool that owns the name now. A grant with an owner applies to that owner's tool only. A
// grant with none was saved before ids were held to the rule, and applies by name unless a refused id could have owned the name, or the refused ids are unknown, when any of them could have.
func (c *Config) grantApplies(name, owner, toolOwner string) bool {
	if owner != "" {
		return owner == toolOwner
	}
	return !c.refusedUnknown && !couldBelongToRefused(name, c.refused)
}

// globalScope is the global preset and enabled override for the tool. A denial applies to any tool of the name; an allow only where grantApplies.
func (c *Config) globalScope(t ToolInfo) actions.AgentPolicyScope {
	override := c.Global.ToolOverrides[t.MCPName]
	scope := actions.AgentPolicyScope{Preset: c.Global.Preset, EnabledOverride: nil}
	if override.Enabled != nil && (!*override.Enabled || c.grantApplies(t.MCPName, override.Owner, t.PluginID)) {
		scope.EnabledOverride = override.Enabled
	}
	return scope
}

// presetToolsOf answers the tools of a saved preset for t: its own name only where the membership was recorded for its owner.
func (c *Config) presetToolsOf(t ToolInfo) func(string) []string {
	return func(preset string) []string {
		saved := c.UserPresets[preset]
		if !slices.Contains(saved.Tools, t.MCPName) || c.grantApplies(t.MCPName, saved.Owners[t.MCPName], t.PluginID) {
			return saved.Tools
		}
		return slices.DeleteFunc(slices.Clone(saved.Tools), func(name string) bool { return name == t.MCPName })
	}
}

// grantsInForce is c without the grants that apply to nothing: an allow, a skipped confirmation or a preset's membership that has no owner and that a refused id could have owned, or any of them while the
// refused ids are unknown. Whether an edit asks the person compares what is in force before and after it, so that a grant that applied to nothing and is made to apply (saved again, now with its owner) is asked
// for as a new grant.
func (c *Config) grantsInForce() *Config {
	if !c.refusedUnknown && len(c.refused) == 0 {
		return c
	}
	out := c.clone()
	for name, override := range out.Global.ToolOverrides {
		if override.Owner != "" || out.grantApplies(name, "", "") {
			continue
		}
		if _, kept := splitGrant(override); kept.empty() {
			delete(out.Global.ToolOverrides, name)
		} else {
			out.Global.ToolOverrides[name] = kept
		}
	}
	for name, preset := range out.UserPresets {
		preset.Tools = slices.DeleteFunc(preset.Tools, func(tool string) bool { return preset.Owners[tool] == "" && !out.grantApplies(tool, "", "") })
		out.UserPresets[name] = preset
	}
	return &out
}

func couldBelongToRefused(name string, refused []string) bool {
	return slices.ContainsFunc(refused, func(id string) bool { return strings.HasPrefix(name, id+"_") })
}

// quarantinedViews are the quarantined grants as the settings page lists them.
func (c *Config) quarantinedViews() []QuarantinedGrantView {
	views := make([]QuarantinedGrantView, len(c.Quarantine))
	for i, grant := range c.Quarantine {
		views[i] = QuarantinedGrantView{Kind: grant.Kind, Tool: grant.Tool, Preset: grant.Preset, Sentence: quarantineSentence}
	}
	return views
}

// SetPresetOwners records which plugin owned each tool of a saved preset.
func (c *Config) SetPresetOwners(name string, owners map[string]string) {
	preset := c.UserPresets[name]
	preset.Owners = maps.Clone(owners)
	c.UserPresets[name] = preset
}

func isBuiltInPreset(name string) bool {
	return name == actions.PresetAll || name == actions.PresetReadOnly || name == actions.PresetNone
}

func (c *Config) presetExists(name string) bool {
	if isBuiltInPreset(name) {
		return true
	}
	_, ok := c.UserPresets[name]
	return ok
}

// Validate checks every field that a mutation can set.
func (c *Config) Validate() error {
	if c.Port < minPort || c.Port > maxPort {
		return fmt.Errorf("port must be between %d and %d", minPort, maxPort)
	}
	if c.Token == "" {
		return errors.New("token is empty")
	}
	for name := range c.UserPresets {
		if !userPresetNamePattern.MatchString(name) {
			return fmt.Errorf("preset name %q must match %s", name, userPresetNamePattern)
		}
		if isBuiltInPreset(name) {
			return fmt.Errorf("preset name %q is reserved", name)
		}
	}
	if !c.presetExists(c.Global.Preset) {
		return fmt.Errorf("unknown global preset %q", c.Global.Preset)
	}
	if !c.Context.Sharing.Valid() {
		return fmt.Errorf("context sharing %q is not one of off, page, selection", c.Context.Sharing)
	}
	if err := c.Response.validate(); err != nil {
		return err
	}
	return c.eachConnectionPolicy(func(scope Scope, policy ConnectionPolicy) error {
		if err := scope.validate(); err != nil {
			return fmt.Errorf("connection %s: %w", scope, err)
		}
		switch policy.Access {
		case actions.AccessInherit, actions.AccessAllowed, actions.AccessBlocked:
		default:
			return fmt.Errorf("connection %s: access %q is not one of allowed, blocked", scope, policy.Access)
		}
		if policy.Preset != "" && !c.presetExists(policy.Preset) {
			return fmt.Errorf("connection %s: unknown preset %q", scope, policy.Preset)
		}
		return nil
	})
}

// ---- evaluation ----

func (t ToolInfo) agentClass() actions.AgentToolClass {
	switch {
	case t.isResourceAction():
		return actions.AgentResourceAction
	case t.hostAuthority():
		return actions.AgentHostTool
	default:
		return actions.AgentCustomTool
	}
}

func (t ToolInfo) agentPolicy() actions.AgentToolPolicy {
	return actions.AgentToolPolicy{Name: t.MCPName, Class: t.agentClass(), ReadOnlyHint: t.ReadOnly}
}

func (t ToolInfo) operationPolicy() actions.AgentOperationPolicy {
	var facts actions.AgentOperationFacts
	facts.Class = t.agentClass()
	facts.GroupPreflight = t.Group != ""
	facts.Destructive = t.Destructive
	facts.ExplicitConfirmation = t.explicitConfirmation
	if binding := t.Resource; binding != nil {
		facts.RawMutation = binding.Operation == opResourceMutate
		facts.MutationVerb = binding.Verb
		facts.Descriptor = binding.ActionDescriptor
	}
	return facts.Policy()
}

func (p Policy) toolScope(name string) actions.AgentPolicyScope {
	return actions.AgentPolicyScope{Preset: p.Preset, EnabledOverride: p.ToolOverrides[name].Enabled}
}

func (c *Config) presetTools(name string) []string {
	return c.UserPresets[name].Tools
}

// PluginOn reports whether the plugin switch is on (absent = on).
func (c *Config) PluginOn(pluginID string) bool {
	return actions.AgentPluginAllowed(c.PluginEnabled, pluginID)
}

func (t ToolInfo) graphTool() bool {
	return t.Host && strings.HasPrefix(t.Name, "omniview/graph.")
}

func (c *Config) toolAllowed(t ToolInfo) bool {
	return c.PluginOn(t.PluginID) && (!t.graphTool() || c.GraphReads)
}

// GlobalEnabled is the effective global state of a tool.
func (c *Config) GlobalEnabled(t ToolInfo) bool {
	var connection actions.AgentPolicyScope
	return c.toolAllowed(t) && t.agentPolicy().Enabled(c.globalScope(t), connection, c.presetToolsOf(t))
}

func (c *Config) effectivePreset(scope Scope) string {
	if !scope.global() {
		if preset := c.scopedPolicy(scope).Preset; preset != "" {
			return preset
		}
		if c.anyInherited(scope, func(row ConnectionPolicy) bool { return row.Preset == actions.PresetNone }) {
			return actions.PresetNone
		}
	}
	return c.Global.Preset
}

// scopedPolicy is the policy of one connection: the plugin's own when the scope names no owner, else the one the plugin borrows
// from that owner. A policy saved for a plugin's own connection never stands for a connection that it borrows.
// A borrowed connection with no row of its own has the restrictions carried from the old row (carriedPolicy) until the person decides it.
func (c *Config) scopedPolicy(scope Scope) ConnectionPolicy {
	if scope.OwnerID != "" {
		if policy, ok := c.BorrowedConnections[scope.PluginID][scope.OwnerID][scope.ConnectionID]; ok {
			return policy
		}
		carried, _ := c.carriedPolicy(scope)
		return carried
	}
	return c.Connections[scope.PluginID][scope.ConnectionID]
}

// ConnectionAccess reports whether the relay may target a plugin's own connection at all.
func (c *Config) ConnectionAccess(pluginID, connectionID string) bool {
	return c.scopeAccess(Scope{PluginID: pluginID, OwnerID: "", ConnectionID: connectionID})
}

// scopeAccess is the person's access decision of one connection. A connection that a plugin borrows is reached only on the person's
// explicit allowance under its owner: no default, and no row saved before borrowed connections were decided for their owner, stands
// for it. A plugin's own connection is as its row says; where that says nothing, a block that it inherits comes before the default,
// and an allowance does not stand against a former id blocked since it was given.
func (c *Config) scopeAccess(scope Scope) bool {
	policy := c.scopedPolicy(scope)
	if scope.OwnerID != "" {
		return policy.Access == actions.AccessAllowed
	}
	if policy.Access == actions.AccessInherit &&
		c.anyInherited(scope, func(row ConnectionPolicy) bool { return row.Access == actions.AccessBlocked }) {
		return false
	}
	if policy.Access == actions.AccessAllowed && c.blockedSince(scope, policy.AllowedOver) {
		return false
	}
	return actions.AgentConnectionAllowed(policy.Access, c.BlockConnectionsByDefault)
}

// earlierView is the document as v0.36.0 is to read it. That build serves agents by its own, wider rules and holds none
// of what was decided here since, so the server is off in it until a person turns it on there. It decides a borrowed
// connection by the borrower's row of the id, so that row also takes what restricts the loan and the owner's connection.
func (c *Config) earlierView() Config {
	view := c.clone()
	view.Enabled = false
	for pluginID, owners := range view.BorrowedConnections {
		for ownerID, loans := range owners {
			for id, loan := range loans {
				row := view.Connections[pluginID][id]
				if row.ToolOverrides == nil {
					row.ToolOverrides = map[string]ToolOverride{}
				}
				row.narrow(c.Connections[ownerID][id], view.Global.Preset)
				row.narrow(loan, view.Global.Preset)
				if !c.PluginOn(ownerID) {
					row.Access = actions.AccessBlocked
				}
				if loan.Preset == actions.PresetReadOnly && cmp.Or(row.Preset, view.Global.Preset) != actions.PresetNone {
					row.Preset = actions.PresetReadOnly
				}
				if view.Connections[pluginID] == nil {
					view.Connections[pluginID] = map[string]ConnectionPolicy{}
				}
				view.Connections[pluginID][id] = row
			}
		}
	}
	return view
}

// carriedPolicy is the first owner-scoped row of a borrowed connection: the restrictions of the row that a document saved before
// borrowed connections were decided for their owner, under the borrower and the connection id alone. A block, the preset "none" or
// "read-only", a disabled tool and a required confirmation are carried; an allowance, the preset "all", a preset of the person's,
// an enabled tool and a waived confirmation are not. A preset is carried only when it restricts whatever the global policy is or
// becomes: a preset of the person's may hold writes that the global policy does not enable, and "all" restricts nothing. The old
// row is the one under the connection's id, and those under the former ids that its owner claims for it (idView). It answers
// false when there is nothing to carry.
func (c *Config) carriedPolicy(scope Scope) (ConnectionPolicy, bool) {
	var nothing ConnectionPolicy
	saved := c.LegacyConnections[scope.PluginID]
	if scope.OwnerID == "" || len(saved) == 0 {
		return nothing, false
	}
	carried := ConnectionPolicy{Access: actions.AccessInherit, Policy: Policy{Preset: "", ToolOverrides: map[string]ToolOverride{}}}
	carried.restrictAs(saved[scope.ConnectionID])
	for _, old := range c.ids[scope.OwnerID][scope.ConnectionID].former {
		carried.restrictAs(saved[old])
	}
	if carried.Access == actions.AccessInherit && carried.Preset == "" && len(carried.ToolOverrides) == 0 {
		return nothing, false
	}
	return carried, true
}

// forgetAllowedOver takes id, whose row stops being blocked, out of what every connection of the plugin was allowed over: an
// allowance is over a block, and a new one under the id wins over it.
func (c *Config) forgetAllowedOver(pluginID, id string) {
	rows := c.Connections[pluginID]
	for connection, row := range rows {
		if i := slices.Index(row.AllowedOver, id); i >= 0 {
			row.AllowedOver = slices.Delete(slices.Clone(row.AllowedOver), i, i+1)
			rows[connection] = row
		}
	}
}

// restrictAs adds to p what a row of old carries to a loan (carriedPolicy).
func (p *ConnectionPolicy) restrictAs(old ConnectionPolicy) {
	if old.Access == actions.AccessBlocked {
		p.Access = actions.AccessBlocked
	}
	if old.Preset == actions.PresetNone || (old.Preset == actions.PresetReadOnly && p.Preset == "") {
		p.Preset = old.Preset
	}
	p.refuseTools(old.ToolOverrides)
}

// connectionRow is the row that an edit of a scope starts from: the scope's own, else, for a borrowed connection, what is carried
// to it, else an empty row.
func (c *Config) connectionRow(scope Scope) ConnectionPolicy {
	if policy, ok := c.connectionPolicies(scope)[scope.ConnectionID]; ok {
		return policy
	}
	if carried, ok := c.carriedPolicy(scope); ok {
		return carried
	}
	return ConnectionPolicy{Access: actions.AccessInherit, Policy: Policy{Preset: "", ToolOverrides: map[string]ToolOverride{}}}
}

// hasRow says that the scope has a row of its own.
func (c *Config) hasRow(scope Scope) bool {
	if scope.OwnerID != "" {
		_, ok := c.BorrowedConnections[scope.PluginID][scope.OwnerID][scope.ConnectionID]
		return ok
	}
	_, ok := c.Connections[scope.PluginID][scope.ConnectionID]
	return ok
}

// BorrowAllowed reports whether an agent may use connection id of owner through consumer, a plugin that borrows it. The person
// must expose the connection for the consumer under that owner, and agents must not be kept out of it on the owner
// (ownerClosed): that wins over anything set for the borrower. The manifest grant and the person's sharing grant, which
// BorrowedConnections answers, come before this.
func (c *Config) BorrowAllowed(consumer, owner, id string) bool {
	scope := Scope{PluginID: consumer, OwnerID: owner, ConnectionID: id}
	return c.scopeAccess(scope) && !c.ownerClosed(scope)
}

// ownerClosed says that the scope is a loan of a connection that agents are kept out of on the plugin that lends it: the
// connection is closed to them there, or that plugin is off for agents.
func (c *Config) ownerClosed(scope Scope) bool {
	return scope.OwnerID != "" && (!c.PluginOn(scope.OwnerID) || !c.ConnectionAccess(scope.OwnerID, scope.ConnectionID))
}

// connectionAllowed is the access of a connection in a scope, with the owner's own block for a borrowed one.
func (c *Config) connectionAllowed(scope Scope) bool {
	if scope.OwnerID != "" {
		return c.BorrowAllowed(scope.PluginID, scope.OwnerID, scope.ConnectionID)
	}
	return c.scopeAccess(scope)
}

// ConnectionEnabled is the effective state of a tool on one connection of its plugin, or one that it borrows when the tool names
// an owner.
func (c *Config) ConnectionEnabled(pluginID, connectionID string, t ToolInfo) bool {
	scope := Scope{PluginID: pluginID, OwnerID: t.ConnectionOwner, ConnectionID: connectionID}
	if !c.toolAllowed(t) || !c.connectionAllowed(scope) {
		return false
	}
	return c.enabledIn(scope, t.agentPolicy(), c.globalScope(t), c.presetToolsOf(t), true)
}

// enabledIn is the preset and override rule for a tool on the connection of a scope. What the person set on the connection itself,
// a preset or an override of the tool, decides. Where it set neither, the global rule and every row that the connection inherits
// must each enable the tool: an inherited row can only take away. overrides is false for the tool that stands for every tool that
// no override names (settings_policy.go).
func (c *Config) enabledIn(
	scope Scope, tool actions.AgentToolPolicy, global actions.AgentPolicyScope, custom func(string) []string, overrides bool,
) bool {
	of := func(row ConnectionPolicy) actions.AgentPolicyScope {
		out := row.toolScope(tool.Name)
		if !overrides {
			out.EnabledOverride = nil
		}
		return out
	}
	own := of(c.scopedPolicy(scope))
	if !tool.Enabled(global, own, custom) {
		return false
	}
	return own.EnabledOverride != nil || own.Preset != "" ||
		!c.anyInherited(scope, func(row ConnectionPolicy) bool { return !tool.Enabled(global, of(row), custom) })
}

// Confirm reports whether a call must be confirmed by the user. connectionID
// is empty for plugin-scoped tools.
func (c *Config) Confirm(pluginID, connectionID string, t ToolInfo) bool {
	return c.confirmOperation(pluginID, connectionID, t, t)
}

func (c *Config) confirmOperation(pluginID, connectionID string, policyTool, operation ToolInfo) bool {
	var connectionOverride *bool
	if connectionID != "" {
		scope := Scope{PluginID: pluginID, OwnerID: policyTool.ConnectionOwner, ConnectionID: connectionID}
		connectionOverride = c.scopedPolicy(scope).ToolOverrides[policyTool.MCPName].Confirm
		if connectionOverride == nil && c.anyInherited(scope, func(row ConnectionPolicy) bool {
			confirm := row.ToolOverrides[policyTool.MCPName].Confirm
			return confirm != nil && *confirm
		}) {
			connectionOverride = new(true)
		}
	}
	var globalOverride *bool
	if override := c.Global.ToolOverrides[policyTool.MCPName]; override.Confirm != nil && (*override.Confirm || c.grantApplies(policyTool.MCPName, override.Owner, policyTool.PluginID)) {
		globalOverride = override.Confirm
	}
	return policyTool.agentPolicy().Confirm(operation.operationPolicy(), globalOverride, connectionOverride)
}

// Listed reports whether the tool is offered to MCP clients at all:
// tools that run on no connection follow the person's choice for them (offered); connection-scoped tools are
// listed when any accessible connection enables them.
func (c *Config) Listed(t ToolInfo, allowedConnections []string) bool {
	if t.Scope != ScopeConnection {
		return c.offered(t)
	}
	for _, connectionID := range allowedConnections {
		if t.Resource != nil && t.Resource.Route.Connection != connectionID {
			continue
		}
		if c.ConnectionEnabled(t.PluginID, connectionID, t) {
			return true
		}
	}
	return false
}

// ---- mutators ----

// Scope selects the global policy (zero value) or one connection policy. OwnerID names the plugin that owns a connection that
// PluginID borrows; it is empty for a connection of PluginID's own.
type Scope struct {
	PluginID     string `json:"pluginID"`
	OwnerID      string `json:"ownerID"`
	ConnectionID string `json:"connectionID"`
}

func globalPolicyScope() Scope {
	var scope Scope
	return scope
}

func (s Scope) global() bool { return s.PluginID == "" && s.OwnerID == "" && s.ConnectionID == "" }

func (s Scope) String() string {
	if s.global() {
		return "global"
	}
	if s.OwnerID != "" {
		return s.PluginID + " via " + s.OwnerID + "/" + s.ConnectionID
	}
	return s.PluginID + "/" + s.ConnectionID
}

func (s Scope) validate() error {
	if s.global() {
		return nil
	}
	if s.PluginID == "" || s.ConnectionID == "" {
		return errors.New("scope needs both pluginID and connectionID")
	}
	if s.OwnerID == s.PluginID {
		return errors.New("a plugin does not borrow its own connection")
	}
	return nil
}

// connectionPolicies is the map that keeps the policies of the scope's plugin and owner, made when it is not there.
func (c *Config) connectionPolicies(scope Scope) map[string]ConnectionPolicy {
	if scope.OwnerID == "" {
		policies, ok := c.Connections[scope.PluginID]
		if !ok {
			policies = map[string]ConnectionPolicy{}
			c.Connections[scope.PluginID] = policies
		}
		return policies
	}
	owners, ok := c.BorrowedConnections[scope.PluginID]
	if !ok {
		owners = map[string]map[string]ConnectionPolicy{}
		c.BorrowedConnections[scope.PluginID] = owners
	}
	policies, ok := owners[scope.OwnerID]
	if !ok {
		policies = map[string]ConnectionPolicy{}
		owners[scope.OwnerID] = policies
	}
	return policies
}

func (c *Config) withPolicy(scope Scope, mutate func(*Policy)) error {
	if err := scope.validate(); err != nil {
		return err
	}
	if scope.global() {
		mutate(&c.Global)
		return nil
	}
	policy := c.connectionRow(scope)
	mutate(&policy.Policy)
	c.connectionPolicies(scope)[scope.ConnectionID] = policy
	return nil
}

// ApplyPreset sets the scope's preset and clears its Enabled overrides;
// Confirm overrides stay. Name "" on a connection scope means "inherit".
func (c *Config) ApplyPreset(scope Scope, name string) error {
	if scope.global() && name == "" {
		return errors.New("the global scope needs a preset")
	}
	if name != "" && !c.presetExists(name) {
		return fmt.Errorf("unknown preset %q", name)
	}
	// No built-in preset carries permission to read the graph. A connection
	// preset changes only that connection's resource access, not the host switch.
	if scope.global() && isBuiltInPreset(name) {
		c.GraphReads = false
	}
	err := c.withPolicy(scope, func(p *Policy) {
		p.Preset = name
		p.dropEnabled(func(bool) bool { return true })
	})
	if err != nil || scope.global() {
		return err
	}
	// The preset is the person's own now.
	row := c.connectionPolicies(scope)[scope.ConnectionID]
	row.NoneFrom = ""
	if name != "" {
		row.NoneAnswered = nil
	}
	c.connectionPolicies(scope)[scope.ConnectionID] = row
	if scope.OwnerID != "" {
		return nil
	}
	// What the person chooses on a row ends the answers given to the none it had: a none chosen now is a new one, also where
	// the app had already written one there.
	c.forgetNoneAnswered(scope.PluginID, scope.ConnectionID)
	if name != actions.PresetNone {
		return nil
	}
	// The preset none that the person chooses is written under the former ids too (closedRows), and the earlier release reads
	// a tool turned on there over it.
	for _, old := range c.ids.writable(scope.PluginID, scope.ConnectionID) {
		// The row's overrides are changed in place: nothing is chosen on the row itself, which keeps what it says of itself.
		former := c.Connections[scope.PluginID][old]
		former.dropEnabled(func(enabled bool) bool { return enabled })
	}
	return nil
}

// AnswerInheritedNone lifts the preset none that a plugin's own connection inherits, and nothing else: the connection keeps,
// or gets back, the empty preset, so that the global policy and everything else of the earlier rows hold as before, and it
// remembers whose none was answered (NoneAnswered).
func (c *Config) AnswerInheritedNone(pluginID, connectionID string) error {
	scope := Scope{PluginID: pluginID, OwnerID: "", ConnectionID: connectionID}
	if err := scope.validate(); err != nil {
		return err
	}
	row := c.connectionRow(scope)
	// The app wrote this none, under the id that it names.
	written := row.Preset == actions.PresetNone && row.NoneFrom != ""
	if row.Preset != "" && !written {
		return errNoInheritedNone
	}
	answered := slices.Clone(row.NoneAnswered)
	if written {
		// The app's mark outlives a none that the earlier row no longer has: nothing of that one is answered.
		if c.Connections[pluginID][row.NoneFrom].Preset == actions.PresetNone {
			answered = append(answered, row.NoneFrom)
		}
		row.Preset, row.NoneFrom = "", ""
	}
	for id, other := range c.Connections[pluginID] {
		if other.Preset == actions.PresetNone && c.ids.standsFor(pluginID, id, connectionID) {
			answered = append(answered, id)
		}
	}
	slices.Sort(answered)
	answered = slices.Compact(answered)
	if !written && len(answered) == len(row.NoneAnswered) {
		return errNoInheritedNone
	}
	row.NoneAnswered = answered
	c.connectionPolicies(scope)[connectionID] = row
	if written {
		// This row stops being none.
		c.forgetNoneAnswered(pluginID, connectionID)
	}
	return nil
}

var errNoInheritedNone = errors.New("this connection inherits no preset None")

// forgetNoneAnswered takes id, whose row stops being none, out of what every connection of the plugin has answered: a new
// none under the id counts.
func (c *Config) forgetNoneAnswered(pluginID, id string) {
	rows := c.Connections[pluginID]
	for connection, row := range rows {
		if i := slices.Index(row.NoneAnswered, id); i >= 0 {
			row.NoneAnswered = slices.Delete(slices.Clone(row.NoneAnswered), i, i+1)
			rows[connection] = row
		}
	}
}

// answeredFor is row, saved under id, without the preset none that the person lifted on the connection of p.
func (p ConnectionPolicy) answeredFor(id string, row ConnectionPolicy) ConnectionPolicy {
	if row.Preset == actions.PresetNone && slices.Contains(p.NoneAnswered, id) {
		row.Preset = ""
	}
	return row
}

// resetChange is what a reset of the agent tools changes.
type resetChange struct {
	// Choices are the choices for single tools that it removes, Connections the connections whose policy it changes, and Wider
	// those of them that have a preset of their own that gives more than read-only.
	Choices, Connections, Wider int
	// Own says that a preset of the person's becomes none, on the global policy or on a connection.
	Own bool
}

// resetToReadOnly leaves agents nothing that they may change, and opens nothing that was refused, except the read tools where
// the global preset was none with no tool turned on. The global preset becomes read-only, as does a preset "all" of a connection;
// "none", blocks, disabled tools and required confirmations stay; enabled tools and waived confirmations go. reads are the
// listed tools that read-only gives. A preset of the person's, the global one or one of a connection that gives more, becomes
// none with the reads that it gave turned on: read-only would open to it the tools of a plugin that is listed only later.
// Under none the reads that are turned on stay.
func (c *Config) resetToReadOnly(reads []ToolInfo) resetChange {
	var change resetChange
	preset := c.Global.Preset
	switch {
	case preset == actions.PresetAll:
		c.Global.Preset = actions.PresetReadOnly
	case !isBuiltInPreset(preset):
		c.Global.ToolOverrides = c.turnOn(c.Global.ToolOverrides, preset, reads)
		c.Global.Preset, change.Own = actions.PresetNone, true
	}
	c.GraphReads = false
	c.Global.ToolOverrides, change.Choices = c.restrictOverrides(c.Global.ToolOverrides, c.Global.Preset, reads)
	// A none that the person had, with nothing turned on, is the one that opens the reads.
	if preset == actions.PresetNone && !turnsOn(c.Global.ToolOverrides) {
		c.Global.Preset = actions.PresetReadOnly
	}
	for plugin := range c.Connections {
		for _, id := range c.restrictRows(plugin, c.Connections[plugin], reads, &change) {
			// The none is a new one, also for a connection on which the person lifted an earlier one of this id.
			c.forgetNoneAnswered(plugin, id)
		}
	}
	for plugin, owners := range c.BorrowedConnections {
		for _, rows := range owners {
			c.restrictRows(plugin, rows, reads, &change)
		}
	}
	for plugin, reach := range c.PluginReach {
		if reach == ReachChange {
			c.PluginReach[plugin] = ReachRead
			change.Wider++
			change.Connections++
		}
	}
	// The rows that a loan is still to carry carry no preset that gives more than read-only, only the choices go.
	for _, rows := range c.LegacyConnections {
		for id, row := range rows {
			var removed int
			row.ToolOverrides, removed = c.restrictOverrides(row.ToolOverrides, "", reads)
			change.Choices += removed
			rows[id] = row
		}
	}
	return change
}

// endGrants takes from the rules of one connection of pluginID, its own and every borrower's, what they give beyond what a connection nothing
// was said of has: an allowance, a wider preset, a tool turned on and a confirmation waived. What refuses stays, also what a preset of the
// person's left out: nothing is given that the rule did not give before. reads are the listed tools that read-only gives. It says whether
// anything changed.
func (c *Config) endGrants(pluginID, connectionID string, reads []ToolInfo) bool {
	return c.endRows(pluginID, connectionID, reads, false)
}

// endRows is endGrants, gone saying that the plugin is uninstalled.
func (c *Config) endRows(pluginID, connectionID string, reads []ToolInfo, gone bool) bool {
	// A row of a connection decides the tools of the plugin that runs them on a connection.
	changed := c.endRow(pluginID, c.Connections[pluginID], connectionID, reads, gone)
	changed = c.endRow(pluginID, c.LegacyConnections[pluginID], connectionID, reads, gone) || changed
	for consumer, owners := range c.BorrowedConnections {
		changed = c.endRow(consumer, owners[pluginID], connectionID, reads, gone) || changed
	}
	return changed
}

// endRow is endRows for the one row of rows, which decides tools of plugin.
func (c *Config) endRow(plugin string, rows map[string]ConnectionPolicy, connectionID string, reads []ToolInfo, gone bool) bool {
	row, ok := rows[connectionID]
	if !ok {
		return false
	}
	before := row
	if row.Access == actions.AccessAllowed {
		row.Access, row.AllowedOver = actions.AccessInherit, nil
	}
	overrides, removed := restrictingOnly(row.ToolOverrides)
	row.ToolOverrides, row.NoneAnswered = overrides, nil
	switch global := c.Global.Preset; {
	case row.Preset == "" || row.Preset == actions.PresetNone:
		// It refuses, or says nothing.
	case row.Preset == actions.PresetAll || row.Preset == global || global == actions.PresetNone || gone && global != actions.PresetAll:
		// It is no less than the default, or would outlive it: the connection follows the default. Of a plugin that is gone only
		// what is narrower than a default of all can be told, its tools being gone.
		row.Preset = ""
	case global == actions.PresetAll:
		// Less than the default: it stays for what it refuses.
	case global == actions.PresetReadOnly && !c.widerThanReadOnly(row.Preset, reads):
	default:
		// Neither holds the other: what both give stays, of which only the reads can be told.
		both := slices.DeleteFunc(slices.Clone(reads), func(t ToolInfo) bool {
			return t.PluginID != plugin || t.Scope != ScopeConnection || global != actions.PresetReadOnly && !slices.Contains(c.presetToolsOf(t)(global), t.MCPName)
		})
		row.ToolOverrides = c.turnOn(row.ToolOverrides, row.Preset, both)
		row.Preset, row.NoneFrom = actions.PresetNone, ""
	}
	if !removed && len(before.NoneAnswered) == 0 && row.Access == before.Access && row.Preset == before.Preset {
		return false
	}
	rows[connectionID] = row
	return true
}

// restrictingOnly is the choices for single tools without those that turn one on or waive its confirmation, and whether there were any.
func restrictingOnly(choices map[string]ToolOverride) (map[string]ToolOverride, bool) {
	kept, removed := make(map[string]ToolOverride, len(choices)), false
	for name, choice := range choices {
		if choice.Enabled != nil && *choice.Enabled {
			choice.Enabled, removed = nil, true
		}
		if choice.Confirm != nil && !*choice.Confirm {
			choice.Confirm, removed = nil, true
		}
		if !choice.empty() {
			kept[name] = choice
		}
	}
	return kept, removed
}

// restrictRows is the reset of the connections of one plugin, or of those it borrows from one owner, counted into change. It
// answers the connections whose preset it made none.
func (c *Config) restrictRows(plugin string, rows map[string]ConnectionPolicy, reads []ToolInfo, change *resetChange) []string {
	var closed []string
	// A row of a connection decides only the tools of its plugin that run on a connection.
	own := slices.DeleteFunc(slices.Clone(reads), func(t ToolInfo) bool { return t.PluginID != plugin || t.Scope != ScopeConnection })
	for id, row := range rows {
		wider := c.widerThanReadOnly(row.Preset, reads)
		switch {
		case !wider:
		case row.Preset == actions.PresetAll:
			row.Preset = actions.PresetReadOnly
		default:
			row.ToolOverrides = c.turnOn(row.ToolOverrides, row.Preset, own)
			row.Preset, row.NoneFrom, change.Own = actions.PresetNone, "", true
			closed = append(closed, id)
		}
		if wider {
			change.Wider++
		}
		var removed int
		row.ToolOverrides, removed = c.restrictOverrides(row.ToolOverrides, row.Preset, reads)
		change.Choices += removed
		if wider || removed > 0 {
			change.Connections++
			rows[id] = row
		}
	}
	return closed
}

// widerThanReadOnly says that the preset of a connection gives a tool that read-only does not.
func (c *Config) widerThanReadOnly(preset string, reads []ToolInfo) bool {
	switch preset {
	case "", actions.PresetReadOnly, actions.PresetNone:
		return false
	case actions.PresetAll:
		return true
	}
	return slices.ContainsFunc(c.UserPresets[preset].Tools, func(name string) bool {
		return !slices.ContainsFunc(reads, func(t ToolInfo) bool { return t.MCPName == name })
	})
}

// turnOn adds to the choices of a scope each read tool that the preset of the person's gives, unless a choice refuses the tool.
func (c *Config) turnOn(choices map[string]ToolOverride, preset string, reads []ToolInfo) map[string]ToolOverride {
	out := cloneOverrides(choices)
	for _, tool := range reads {
		choice := out[tool.MCPName]
		if (choice.Enabled == nil || *choice.Enabled) && slices.Contains(c.presetToolsOf(tool)(preset), tool.MCPName) {
			choice.Enabled, choice.Owner = new(true), tool.PluginID
			out[tool.MCPName] = choice
		}
	}
	return out
}

// turnsOn says whether a choice turns a tool on.
func turnsOn(choices map[string]ToolOverride) bool {
	for _, choice := range choices {
		if choice.Enabled != nil && *choice.Enabled {
			return true
		}
	}
	return false
}

// restrictOverrides is the choices with only what gives no more than the preset of their scope is to, and how many of them gave
// more. Under none a read tool may stay turned on, for the plugin that it was turned on for.
func (c *Config) restrictOverrides(choices map[string]ToolOverride, preset string, reads []ToolInfo) (map[string]ToolOverride, int) {
	kept, removed := make(map[string]ToolOverride, len(choices)), 0
	for name, choice := range choices {
		restricting := choice
		if choice.Enabled != nil && *choice.Enabled && (preset != actions.PresetNone ||
			!slices.ContainsFunc(reads, func(t ToolInfo) bool { return t.MCPName == name && c.grantApplies(name, choice.Owner, t.PluginID) })) {
			restricting.Enabled = nil
		}
		if choice.Confirm != nil && !*choice.Confirm {
			restricting.Confirm = nil
		}
		if restricting != choice {
			removed++
		}
		if !restricting.empty() {
			kept[name] = restricting
		}
	}
	return kept, removed
}

// toolChoices is how many choices for single tools are saved, on the global policy, on connections and on the rows that a loan
// is still to carry.
func (c *Config) toolChoices() int {
	count := len(c.Global.ToolOverrides)
	for _, rows := range c.LegacyConnections {
		for _, row := range rows {
			count += len(row.ToolOverrides)
		}
	}
	for _, rows := range c.Connections {
		for _, row := range rows {
			count += len(row.ToolOverrides)
		}
	}
	for _, owners := range c.BorrowedConnections {
		for _, rows := range owners {
			for _, row := range rows {
				count += len(row.ToolOverrides)
			}
		}
	}
	return count
}

// dropEnabled clears the enable overrides of p whose value drop says.
func (p *Policy) dropEnabled(drop func(enabled bool) bool) {
	for mcpName, override := range p.ToolOverrides {
		if override.Enabled == nil || !drop(*override.Enabled) {
			continue
		}
		override.Enabled = nil
		if override.empty() {
			delete(p.ToolOverrides, mcpName)
		} else {
			p.ToolOverrides[mcpName] = override
		}
	}
}

// SetToolOverride replaces the override of one tool in the scope; an empty
// override removes it.
func (c *Config) SetToolOverride(scope Scope, mcpName string, override ToolOverride) error {
	return c.withPolicy(scope, func(p *Policy) {
		if override.empty() {
			delete(p.ToolOverrides, mcpName)
			return
		}
		p.ToolOverrides[mcpName] = override
	})
}

// SaveUserPreset stores the tool set, applies it globally and clears global
// Enabled overrides.
func (c *Config) SaveUserPreset(name string, enabledTools []string) error {
	if !userPresetNamePattern.MatchString(name) {
		return fmt.Errorf("preset name must match %s", userPresetNamePattern)
	}
	if isBuiltInPreset(name) {
		return fmt.Errorf("preset name %q is reserved", name)
	}
	tools := slices.Clone(enabledTools)
	slices.Sort(tools)
	c.UserPresets[name] = UserPreset{Tools: slices.Compact(tools)}
	return c.ApplyPreset(globalPolicyScope(), name)
}

// DeleteUserPreset removes a user preset that no scope references.
func (c *Config) DeleteUserPreset(name string) error {
	if _, ok := c.UserPresets[name]; !ok {
		return fmt.Errorf("unknown preset %q", name)
	}
	if c.Global.Preset == name {
		return fmt.Errorf("preset %q is in use by global", name)
	}
	if err := c.eachConnectionPolicy(func(scope Scope, policy ConnectionPolicy) error {
		if policy.Preset == name {
			return fmt.Errorf("preset %q is in use by %s", name, scope)
		}
		return nil
	}); err != nil {
		return err
	}
	delete(c.UserPresets, name)
	return nil
}

// SetConnectionAccess sets the access of one connection: a plugin's own when the scope names no owner, else one it borrows from
// the owner.
func (c *Config) SetConnectionAccess(scope Scope, access string) error {
	switch access {
	case actions.AccessInherit, actions.AccessAllowed, actions.AccessBlocked:
	default:
		return fmt.Errorf("access %q is not one of allowed, blocked", access)
	}
	if err := scope.validate(); err != nil {
		return err
	}
	if scope.global() {
		return errors.New("scope needs both pluginID and connectionID")
	}
	policy := c.connectionRow(scope)
	if scope.OwnerID == "" && policy.Access == actions.AccessBlocked && access != actions.AccessBlocked {
		c.forgetAllowedOver(scope.PluginID, scope.ConnectionID)
	}
	policy.Access, policy.AllowedOver, policy.BlockedFrom = access, nil, ""
	if access == actions.AccessAllowed && scope.OwnerID == "" {
		for _, old := range c.ids[scope.PluginID][scope.ConnectionID].former {
			if c.blockedBy(scope.PluginID, old, scope.ConnectionID) {
				policy.AllowedOver = append(policy.AllowedOver, old)
			}
		}
	}
	c.connectionPolicies(scope)[scope.ConnectionID] = policy
	return nil
}
