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
	PresetAll      = actions.PresetAll
	PresetReadOnly = actions.PresetReadOnly
	PresetNone     = actions.PresetNone

	AccessInherit = actions.AccessInherit
	AccessAllowed = actions.AccessAllowed
	AccessBlocked = actions.AccessBlocked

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
	Connections               map[string]map[string]ConnectionPolicy `json:"connections"` // pluginID -> connectionID
	Context                   ContextPolicy                          `json:"context"`
	Response                  ResponsePolicy                         `json:"response"`
	AgentContent              map[string]bool                        `json:"agentContent"` // a plugin's content is on unless its entry says off; only those are held
	// Quarantine holds the saved grants that are kept and not applied (QuarantinedGrant).
	Quarantine []QuarantinedGrant `json:"quarantine,omitempty"`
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
		Global:        Policy{Preset: PresetReadOnly, ToolOverrides: map[string]ToolOverride{}},
		PluginEnabled: map[string]bool{},
		UserPresets:   map[string]UserPreset{},
		Connections:   map[string]map[string]ConnectionPolicy{},
		Context:       defaultContext(),
		Response:      defaultResponse(),
		AgentContent:  map[string]bool{},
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
		Context      json.RawMessage `json:"context"`
		Response     json.RawMessage `json:"response"`
		GraphReads   json.RawMessage `json:"graphReads"`
		AgentContent json.RawMessage `json:"agentContent"`
	}
	if err := json.Unmarshal(data, &keys); err != nil {
		return err
	}
	var policy struct {
		Sharing    json.RawMessage `json:"sharing"`
		SearchText json.RawMessage `json:"searchText"`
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
		{"context", keys.Context}, {"context.sharing", policy.Sharing}, {"context.searchText", policy.SearchText}, {"agentContent", keys.AgentContent},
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
}

// clone deep-copies the document so that a failed mutation leaves the
// current config untouched.
func (c Config) clone() Config {
	out := c
	out.Global.ToolOverrides = cloneOverrides(c.Global.ToolOverrides)
	out.PluginEnabled = maps.Clone(c.PluginEnabled)
	out.AgentContent = maps.Clone(c.AgentContent)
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
		copied := make(map[string]ConnectionPolicy, len(policies))
		for connectionID, policy := range policies {
			policy.ToolOverrides = cloneOverrides(policy.ToolOverrides)
			copied[connectionID] = policy
		}
		out.Connections[pluginID] = copied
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
	return name == PresetAll || name == PresetReadOnly || name == PresetNone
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
	if !c.Context.Sharing.valid() {
		return fmt.Errorf("context sharing %q is not one of off, page, selection", c.Context.Sharing)
	}
	if err := c.Response.validate(); err != nil {
		return err
	}
	for pluginID, policies := range c.Connections {
		for connectionID, policy := range policies {
			switch policy.Access {
			case AccessInherit, AccessAllowed, AccessBlocked:
			default:
				return fmt.Errorf("connection %s/%s: access %q is not one of allowed, blocked", pluginID, connectionID, policy.Access)
			}
			if policy.Preset != "" && !c.presetExists(policy.Preset) {
				return fmt.Errorf("connection %s/%s: unknown preset %q", pluginID, connectionID, policy.Preset)
			}
		}
	}
	return nil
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
		if preset := c.connectionPolicy(scope.PluginID, scope.ConnectionID).Preset; preset != "" {
			return preset
		}
	}
	return c.Global.Preset
}

func (c *Config) connectionPolicy(pluginID, connectionID string) ConnectionPolicy {
	return c.Connections[pluginID][connectionID]
}

// ConnectionAccess reports whether the relay may target the connection at all.
func (c *Config) ConnectionAccess(pluginID, connectionID string) bool {
	policy := c.connectionPolicy(pluginID, connectionID)
	return actions.AgentConnectionAllowed(policy.Access, c.BlockConnectionsByDefault)
}

// BorrowAllowed reports whether an agent may use connection id of owner through consumer, a plugin that borrows it. The person
// must expose the connection for the consumer, and must not have blocked it under its owner: the owner's block wins over anything
// set for the borrower. The manifest grant and the person's sharing grant, which BorrowedConnections answers, come before this.
func (c *Config) BorrowAllowed(consumer, owner, id string) bool {
	return c.ConnectionAccess(consumer, id) && c.ConnectionAccess(owner, id)
}

// ConnectionEnabled is the effective state of a tool on one connection.
func (c *Config) ConnectionEnabled(pluginID, connectionID string, t ToolInfo) bool {
	if !c.toolAllowed(t) {
		return false
	}
	if t.ConnectionOwner != "" && !c.BorrowAllowed(pluginID, t.ConnectionOwner, connectionID) {
		return false
	}
	connection := c.connectionPolicy(pluginID, connectionID)
	return actions.AgentConnectionAllowed(connection.Access, c.BlockConnectionsByDefault) &&
		t.agentPolicy().Enabled(c.globalScope(t), connection.toolScope(t.MCPName), c.presetToolsOf(t))
}

// Confirm reports whether a call must be confirmed by the user. connectionID
// is empty for plugin-scoped tools.
func (c *Config) Confirm(pluginID, connectionID string, t ToolInfo) bool {
	return c.confirmOperation(pluginID, connectionID, t, t)
}

func (c *Config) confirmOperation(pluginID, connectionID string, policyTool, operation ToolInfo) bool {
	var connectionOverride *bool
	if connectionID != "" {
		connectionOverride = c.connectionPolicy(pluginID, connectionID).ToolOverrides[policyTool.MCPName].Confirm
	}
	var globalOverride *bool
	if override := c.Global.ToolOverrides[policyTool.MCPName]; override.Confirm != nil && (*override.Confirm || c.grantApplies(policyTool.MCPName, override.Owner, policyTool.PluginID)) {
		globalOverride = override.Confirm
	}
	return policyTool.agentPolicy().Confirm(operation.operationPolicy(), globalOverride, connectionOverride)
}

// Listed reports whether the tool is offered to MCP clients at all:
// plugin-scoped tools follow the global state; connection-scoped tools are
// listed when any accessible connection enables them.
func (c *Config) Listed(t ToolInfo, allowedConnections []string) bool {
	if t.Scope != ScopeConnection {
		return c.GlobalEnabled(t)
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

// Scope selects the global policy (zero value) or one connection policy.
type Scope struct {
	PluginID     string `json:"pluginID"`
	ConnectionID string `json:"connectionID"`
}

func globalPolicyScope() Scope {
	var scope Scope
	return scope
}

func (s Scope) global() bool { return s.PluginID == "" && s.ConnectionID == "" }

func (s Scope) String() string {
	if s.global() {
		return "global"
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
	return nil
}

func (c *Config) withPolicy(scope Scope, mutate func(*Policy)) error {
	if err := scope.validate(); err != nil {
		return err
	}
	if scope.global() {
		mutate(&c.Global)
		return nil
	}
	policies, ok := c.Connections[scope.PluginID]
	if !ok {
		policies = map[string]ConnectionPolicy{}
		c.Connections[scope.PluginID] = policies
	}
	policy, ok := policies[scope.ConnectionID]
	if !ok {
		policy = ConnectionPolicy{Policy: Policy{ToolOverrides: map[string]ToolOverride{}}}
	}
	mutate(&policy.Policy)
	policies[scope.ConnectionID] = policy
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
	return c.withPolicy(scope, func(p *Policy) {
		p.Preset = name
		for mcpName, override := range p.ToolOverrides {
			override.Enabled = nil
			if override.empty() {
				delete(p.ToolOverrides, mcpName)
			} else {
				p.ToolOverrides[mcpName] = override
			}
		}
	})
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
	for pluginID, policies := range c.Connections {
		for connectionID, policy := range policies {
			if policy.Preset == name {
				return fmt.Errorf("preset %q is in use by %s/%s", name, pluginID, connectionID)
			}
		}
	}
	delete(c.UserPresets, name)
	return nil
}

// SetConnectionAccess sets the access of one connection.
func (c *Config) SetConnectionAccess(pluginID, connectionID, access string) error {
	switch access {
	case AccessInherit, AccessAllowed, AccessBlocked:
	default:
		return fmt.Errorf("access %q is not one of allowed, blocked", access)
	}
	scope := Scope{PluginID: pluginID, ConnectionID: connectionID}
	if err := scope.validate(); err != nil {
		return err
	}
	policies, ok := c.Connections[pluginID]
	if !ok {
		policies = map[string]ConnectionPolicy{}
		c.Connections[pluginID] = policies
	}
	policy, ok := policies[connectionID]
	if !ok {
		policy = ConnectionPolicy{Policy: Policy{ToolOverrides: map[string]ToolOverride{}}}
	}
	policy.Access = access
	policies[connectionID] = policy
	return nil
}
