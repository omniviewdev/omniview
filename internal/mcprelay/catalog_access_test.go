package mcprelay

import (
	"context"
	"maps"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/toolcatalog"
	logging "github.com/omniviewdev/plugin-sdk/log"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	"github.com/omniviewdev/plugin-sdk/pkg/ident"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
)

const (
	accessPlugin = "fixture-plugin"
	accessOwner  = "lender-plugin"
	// hiddenID is a connection whose id cannot be shown as it is.
	hiddenID = "c3\u200b"
)

// accessRig is a relay whose published tools are of every lane, over two connections of its own, one that cannot be shown and
// two that another plugin lends it, and the entries of the catalog that those tools run.
type accessRig struct {
	relay   *Relay
	entries []*toolcatalog.Entry
	// subjects is the published tool of each entry, by name, said here apart from the rule under test.
	subjects map[string]string
}

func newAccessRig(t *testing.T) *accessRig {
	t.Helper()
	declared := []sdkaction.Descriptor{
		pluginAction("ping", sdkaction.ScopeConnection, ""),
		pluginAction("borrow", sdkaction.ScopeConnection, accessOwner),
		pluginAction("probe", sdkaction.ScopePlugin, ""),
	}
	families := []toolcatalog.Family{{ID: ident.HostPlugin, Name: "Omniview", Tools: []toolcatalog.HostTool{
		hostToolOf("omniview/dev.status.v1", sdkaction.EffectRead),
		hostToolOf("omniview/graph.status.v1", sdkaction.EffectRead),
	}}}
	host, _ := hostCatalog(families)
	actionTools := agentActionTools(accessPlugin, "Fixture", declared)
	catalog := withListConnections(append(resourceGroupTools(accessPlugin, "Fixture"), actionTools...))
	catalog = append(catalog, host...)
	finalizeCatalog(catalog)

	own := []sdktypes.Connection{{ID: "c1", Name: "One"}, {ID: "c2", Name: "Two"}, {ID: hiddenID, Name: "Hidden"}}
	lent := []sdktypes.Connection{{ID: "l1", Name: "Lent one"}, {ID: "l2", Name: "Lent two"}}
	service := &fakeConnections{plugins: []string{accessPlugin, accessOwner}, connections: map[string][]sdktypes.Connection{accessPlugin: own, accessOwner: lent}}
	relay := New(Options{Log: logging.NewNop(), Store: &memoryStore{}, Connections: service, Version: "test"})
	t.Cleanup(func() { require.NoError(t, relay.ServiceShutdown()) })
	require.NoError(t, relay.loadConfig())
	relay.borrowedConnections = func(context.Context, string, string, bool) ([]sdktypes.Connection, error) { return lent, nil }
	relay.mu.Lock()
	relay.catalog = catalog
	ids := []string{"c1", "c2", hiddenID}
	relay.configuredConnections = map[string][]string{accessPlugin: ids}
	relay.discoveredConnections = map[string][]string{accessPlugin: ids}
	relay.discoveredBorrowed = map[string][]string{lentKey(accessPlugin, accessOwner): {"l1", "l2"}}
	relay.mu.Unlock()

	rig := &accessRig{relay: relay, entries: nil, subjects: map[string]string{}}
	add := func(subject string, entry *toolcatalog.Entry) {
		rig.entries = append(rig.entries, entry)
		rig.subjects[entry.ID] = subject
	}
	for operation, group := range map[string]string{
		"get": "read", "enumerate": "read", "query.cel": "read", "scope_values": "discover",
		"create": "write", "update": "write", "delete": "write",
		"events": "telemetry", "health": "telemetry", "metrics": "telemetry", "logs": "telemetry",
	} {
		add(ident.MCPName(accessPlugin, "resource_"+group), &toolcatalog.Entry{
			ID: accessPlugin + "/op/widgets/" + operation, Plugin: accessPlugin, Lane: toolcatalog.LaneOp, Name: operation,
			Connections: ids,
		})
	}
	add(ident.MCPName(accessPlugin, "resource_action"), &toolcatalog.Entry{
		ID: accessPlugin + "/action/widgets/check", Plugin: accessPlugin, Lane: toolcatalog.LaneAction, Name: "check", Connections: ids,
	})
	for _, descriptor := range declared {
		digest, err := sdkaction.DescriptorDigest(descriptor)
		require.NoError(t, err)
		entry := &toolcatalog.Entry{
			ID: accessPlugin + "/" + descriptor.ID, Plugin: accessPlugin, Lane: toolcatalog.LaneConnectionAction, Name: descriptor.ID,
			Owner: descriptor.ConnectionOwner, Digest: digest, Connections: ids,
		}
		switch {
		case descriptor.Scope == sdkaction.ScopePlugin:
			entry.Lane, entry.Connections = toolcatalog.LanePluginAction, nil
		case descriptor.ConnectionOwner != "":
			entry.Connections = []string{"l1", "l2"}
		}
		add(ident.MCPName(accessPlugin, descriptor.ID), entry)
	}
	for _, tool := range host {
		require.Equal(t, StatusOK, tool.Status)
		add(tool.MCPName, &toolcatalog.Entry{
			ID: tool.Name, Plugin: ident.HostPlugin, Lane: toolcatalog.LaneHost, Name: tool.Name, Digest: tool.descriptorDigest,
		})
	}
	return rig
}

// publish puts cfg in force and projects the tools under it, as an edit of the settings does.
func (rig *accessRig) publish(cfg Config) {
	rig.relay.mu.Lock()
	defer rig.relay.mu.Unlock()
	rig.relay.adoptPolicyLocked(cfg)
	rig.relay.projectPolicyLocked(rig.relay.configRevision, true)
}

// admitted says whether a call of the published tool named subject on connection, or on none, is admitted today.
func (rig *accessRig) admitted(t *testing.T, subject, connection string) bool {
	t.Helper()
	rig.relay.mu.Lock()
	tool, published := rig.relay.published[subject]
	rig.relay.mu.Unlock()
	if !published {
		return false
	}
	args := map[string]any{}
	if connection != "" {
		args[actions.MCPConnectionID] = connection
	}
	_, _, refusal := rig.relay.selectToolConnection(t.Context(), tool, args, calledAs{name: tool.MCPName, connections: "", digest: "", entry: "", title: ""})
	return refusal == ""
}

func accessConfig(edit func(*Config)) Config {
	cfg := DefaultConfig("token")
	cfg.Enabled, cfg.GraphReads, cfg.Global.Preset = true, true, actions.PresetAll
	for _, id := range []string{"l1", "l2"} {
		if err := cfg.SetConnectionAccess(Scope{PluginID: accessPlugin, OwnerID: accessOwner, ConnectionID: id}, actions.AccessAllowed); err != nil {
			panic(err)
		}
	}
	if edit != nil {
		edit(&cfg)
	}
	return cfg
}

func accessRows(t *testing.T) map[string]Config {
	t.Helper()
	set := func(cfg *Config, scope Scope, access string) {
		require.NoError(t, cfg.SetConnectionAccess(scope, access))
	}
	mine := func(connection string) Scope { return Scope{PluginID: accessPlugin, ConnectionID: connection} }
	borrowed := func(connection string) Scope {
		return Scope{PluginID: accessPlugin, OwnerID: accessOwner, ConnectionID: connection}
	}
	row := func(cfg *Config, connection string, policy Policy) {
		cfg.Connections[accessPlugin] = map[string]ConnectionPolicy{connection: {Access: actions.AccessInherit, Policy: policy}}
	}
	off := map[string]ToolOverride{}
	for _, name := range []string{"resource_write", "resource_read", "resource_action", "ping"} {
		off[ident.MCPName(accessPlugin, name)] = ToolOverride{Enabled: new(false)}
	}
	rows := map[string]Config{
		"all":        accessConfig(nil),
		"read-only":  accessConfig(func(c *Config) { c.Global.Preset = actions.PresetReadOnly }),
		"none":       accessConfig(func(c *Config) { c.Global.Preset = actions.PresetNone }),
		"plugin off": accessConfig(func(c *Config) { c.PluginEnabled[accessPlugin] = false }),
		"a user preset": accessConfig(func(c *Config) {
			c.UserPresets["few"] = UserPreset{Tools: []string{ident.MCPName(accessPlugin, "resource_read"), ident.MCPName(accessPlugin, "ping")}}
			c.Global.Preset = "few"
		}),
		"graph reads off": accessConfig(func(c *Config) { c.GraphReads = false }),
		"blocked by default": accessConfig(func(c *Config) {
			c.BlockConnectionsByDefault = true
			set(c, mine("c2"), actions.AccessAllowed)
		}),
		"one blocked":          accessConfig(func(c *Config) { set(c, mine("c1"), actions.AccessBlocked) }),
		"writes off on one":    accessConfig(func(c *Config) { row(c, "c2", Policy{Preset: actions.PresetReadOnly}) }),
		"tools off on one":     accessConfig(func(c *Config) { row(c, "c1", Policy{ToolOverrides: off}) }),
		"tools off everywhere": accessConfig(func(c *Config) { c.Global.ToolOverrides = off }),
		"discover off": accessConfig(func(c *Config) {
			c.Global.ToolOverrides = map[string]ToolOverride{ident.MCPName(accessPlugin, "resource_discover"): {Enabled: new(false)}}
		}),
		"discover off on one": accessConfig(func(c *Config) {
			row(c, "c1", Policy{ToolOverrides: map[string]ToolOverride{ident.MCPName(accessPlugin, "resource_discover"): {Enabled: new(false)}}})
		}),
		"list off": accessConfig(func(c *Config) {
			c.Global.ToolOverrides = map[string]ToolOverride{ident.MCPName(accessPlugin, listConnectionsTool): {Enabled: new(false)}}
		}),
		"one not lent":              accessConfig(func(c *Config) { set(c, borrowed("l2"), actions.AccessBlocked) }),
		"the owner blocks its lent": accessConfig(func(c *Config) { set(c, Scope{PluginID: accessOwner, ConnectionID: "l1"}, actions.AccessBlocked) }),
		"nothing but a row on a lent": accessConfig(func(c *Config) {
			c.Global.Preset = actions.PresetNone
			c.BorrowedConnections[accessPlugin][accessOwner]["l1"] = ConnectionPolicy{Access: actions.AccessAllowed, Policy: Policy{Preset: actions.PresetAll}}
		}),
	}
	maps.Copy(rows, reachRows(t))
	return rows
}

// reachRows are the one choice of a person: for a connection, and for the tools of a plugin that run on none.
func reachRows(t *testing.T) map[string]Config {
	t.Helper()
	mine := func(connection string) Scope { return Scope{PluginID: accessPlugin, ConnectionID: connection} }
	chosen := func(scope Scope, word Reach, edit func(*Config)) Config {
		return accessConfig(func(c *Config) {
			if edit != nil {
				edit(c)
			}
			require.NoError(t, c.setReach(scope, word))
		})
	}
	none := func(c *Config) { c.Global.Preset = actions.PresetNone }
	wide := func(word Reach, edit func(*Config)) Config {
		return accessConfig(func(c *Config) {
			if edit != nil {
				edit(c)
			}
			c.PluginReach = map[string]Reach{accessPlugin: word}
		})
	}
	return map[string]Config{
		"one connection at never":        chosen(mine("c1"), ReachNever, nil),
		"one connection at read":         chosen(mine("c1"), ReachRead, nil),
		"change on one of none":          chosen(mine("c2"), ReachChange, none),
		"a lent one at change":           chosen(Scope{PluginID: accessPlugin, OwnerID: accessOwner, ConnectionID: "l1"}, ReachChange, none),
		"plugin tools at never":          wide(ReachNever, nil),
		"plugin tools at read":           wide(ReachRead, nil),
		"plugin tools at change of none": wide(ReachChange, none),
	}
}

// callable says whether entry may be found under the policy published, and on which of its connections, as the calls of the
// published tools say it.
func (rig *accessRig) callable(t *testing.T, entry *toolcatalog.Entry) (bool, []string) {
	t.Helper()
	subject := rig.subjects[entry.ID]
	// The types of a plugin and the actions of them are learned by its discover tool: without it they are not told.
	discover := ""
	if entry.Lane == toolcatalog.LaneOp || entry.Lane == toolcatalog.LaneAction {
		discover = ident.MCPName(accessPlugin, "resource_discover")
	}
	var on []string
	for _, connection := range entry.Connections {
		if rig.admitted(t, subject, connection) && (discover == "" || rig.admitted(t, discover, connection)) {
			on = append(on, connection)
		}
	}
	seen := len(on) > 0
	if entry.Lane == toolcatalog.LanePluginAction || entry.Lane == toolcatalog.LaneHost {
		seen = rig.admitted(t, subject, "")
	}
	// A connection is named only where list_connections says it.
	if !rig.admitted(t, ident.MCPName(accessPlugin, listConnectionsTool), "") {
		on = nil
	}
	return seen, on
}

// The catalog is never wider than the calls of the published tools, and no narrower but for what a switched-off discover
// tool or list_connections showed: under every policy an entry is found where a call of its subject is admitted.
func TestTheCatalogRuleIsThatOfTheCalls(t *testing.T) {
	rig := newAccessRig(t)
	snapshot := toolcatalog.Snapshot{Entries: rig.entries}
	everFound := map[string]bool{}
	for name, cfg := range accessRows(t) {
		rig.publish(cfg)
		access := rig.relay.catalogAccess().access()
		for _, entry := range rig.entries {
			seen, want := rig.callable(t, entry)
			found, ok := toolcatalog.Find(snapshot, access, entry.ID)
			assert.Equal(t, seen, ok, "%s: %s", name, entry.ID)
			assert.ElementsMatch(t, want, found.Connections, "%s: %s", name, entry.ID)
			everFound[entry.ID] = everFound[entry.ID] || ok
		}
	}
	for _, entry := range rig.entries {
		assert.True(t, everFound[entry.ID], "no policy of the table shows %s", entry.ID)
	}
}

func TestEachEntryHasItsSubject(t *testing.T) {
	rig := newAccessRig(t)
	rig.publish(accessConfig(nil))
	access := rig.relay.catalogAccess()
	for _, entry := range rig.entries {
		tool := access.subject(entry)
		require.NotNil(t, tool, entry.ID)
		assert.Equal(t, rig.subjects[entry.ID], tool.MCPName, entry.ID)
	}
	for _, entry := range rig.entries {
		if entry.Digest == "" {
			continue
		}
		moved := *entry
		moved.Digest = "another"
		assert.Nil(t, access.subject(&moved), "%s of another descriptor", entry.ID)
	}
	for name, entry := range map[string]toolcatalog.Entry{
		"an operation of no group":     {Plugin: accessPlugin, Lane: toolcatalog.LaneOp, Name: "catalog-of-nothing"},
		"a plugin with no tools":       {Plugin: accessOwner, Lane: toolcatalog.LaneOp, Name: "get"},
		"an action that is not there":  {Plugin: accessPlugin, Lane: toolcatalog.LanePluginAction, Name: "absent"},
		"a lane that is not known":     {Plugin: accessPlugin, Lane: "other", Name: "get"},
		"a host tool that is not here": {Plugin: ident.HostPlugin, Lane: toolcatalog.LaneHost, ID: "omniview/dev.other.v1"},
	} {
		assert.Nil(t, access.subject(&entry), name)
	}
}

// A plugin's own action that is named as a grouped tool is no subject of the operations: it has no group.
func TestAPluginsOwnActionIsNoGroupedTool(t *testing.T) {
	rig := newAccessRig(t)
	rig.publish(accessConfig(nil))
	name := ident.MCPName(accessPlugin, "resource_read")
	rig.relay.mu.Lock()
	own := agentActionTools(accessPlugin, "Fixture", []sdkaction.Descriptor{pluginAction("resource_read", sdkaction.ScopeConnection, "")})[0]
	require.Equal(t, name, own.MCPName)
	rig.relay.published[name] = own
	rig.relay.mu.Unlock()
	access := rig.relay.catalogAccess()
	assert.Nil(t, access.subject(&toolcatalog.Entry{Plugin: accessPlugin, Lane: toolcatalog.LaneOp, Name: "get"}))
}

// Gaps are said of the connections that a person lets an agent be told of.
func TestAConnectionIsToldOfOnlyWhereThePolicyAllowsIt(t *testing.T) {
	rig := newAccessRig(t)
	rows := accessRows(t)
	for name, one := range map[string]struct {
		policy, owner, connection string
		want                      bool
	}{
		"allowed":                {"all", "", "c1", true},
		"writes off":             {"writes off on one", "", "c2", true},
		"tools off":              {"tools off everywhere", "", "c1", true},
		"blocked":                {"one blocked", "", "c1", false},
		"the plugin is off":      {"plugin off", "", "c1", false},
		"blocked by default":     {"blocked by default", "", "c1", false},
		"cannot be shown":        {"all", "", hiddenID, false},
		"lent and allowed":       {"all", accessOwner, "l1", true},
		"lent and not allowed":   {"one not lent", accessOwner, "l2", false},
		"blocked by its owner":   {"the owner blocks its lent", accessOwner, "l1", false},
		"lent without allowance": {"all", accessOwner, "l9", false},
	} {
		rig.publish(rows[one.policy])
		access := rig.relay.catalogAccess().access()
		assert.Equal(t, one.want, access.Connection(accessPlugin, one.owner, one.connection), name)
	}
}

// One answer is made under one policy: a change of it moves the next.
func TestAnAnswerKeepsItsPolicy(t *testing.T) {
	rig := newAccessRig(t)
	rig.publish(accessConfig(nil))
	before := rig.relay.catalogAccess().access()
	rig.publish(accessConfig(func(c *Config) { c.Global.Preset = actions.PresetNone }))
	entry := rig.entries[0]
	assert.True(t, before.Runs(entry, "c1"))
	assert.False(t, rig.relay.catalogAccess().access().Runs(entry, "c1"))
}

// A choice for the tools of a plugin that run on no connection is obeyed before they are published anew.
func TestThePluginsChoiceIsObeyedBeforeThePublish(t *testing.T) {
	rig := newAccessRig(t)
	rig.publish(accessConfig(nil))
	rig.relay.mu.Lock()
	rig.relay.cfg = reachRows(t)["plugin tools at never"]
	rig.relay.mu.Unlock()
	access := rig.relay.catalogAccess().access()
	for _, entry := range rig.entries {
		if entry.Lane == toolcatalog.LanePluginAction {
			assert.False(t, access.Entry(entry), entry.ID)
		}
	}
}

// A tool of no connection that the policy took since it was published is not told of.
func TestAToolThatIsStillPublishedIsJudgedByThePolicyNow(t *testing.T) {
	rig := newAccessRig(t)
	rig.publish(accessConfig(nil))
	rig.relay.mu.Lock()
	rig.relay.cfg = accessConfig(func(c *Config) { c.Global.Preset = actions.PresetNone })
	rig.relay.mu.Unlock()
	access := rig.relay.catalogAccess().access()
	for _, entry := range rig.entries {
		_, ok := toolcatalog.Find(toolcatalog.Snapshot{Entries: rig.entries}, access, entry.ID)
		assert.False(t, ok, entry.ID)
	}
}
