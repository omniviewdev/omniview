package mcprelay

import (
	"cmp"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
)

// What a person restricted in v0.36.0 holds here. That build reads the view of this build's policy (earlierView) and saves
// over it, keeping only what it declares. Where it changed an answer, this build's answer becomes what both allow. Nothing
// that either refuses is allowed, also for a tool that is listed only later.

// takeRestrictions adds to c what a person restricted in v0.36.0: earlier is the document that build saved, and written the
// one it was given. The server goes off and a new token is taken. Where earlier answers less than written did, c is
// narrowed to it.
func (c *Config) takeRestrictions(earlier, written *Config) {
	before := c.clone()
	c.Enabled = false
	c.Token = cmp.Or(earlier.Token, c.Token)
	c.BlockConnectionsByDefault = c.BlockConnectionsByDefault || earlier.BlockConnectionsByDefault
	for pluginID, on := range earlier.PluginEnabled {
		if !on {
			c.PluginEnabled[pluginID] = false
		}
	}
	for name, preset := range c.UserPresets {
		if there, saved := earlier.UserPresets[name]; saved {
			preset.Tools = slices.DeleteFunc(slices.Clone(preset.Tools), func(tool string) bool { return !slices.Contains(there.Tools, tool) })
			c.UserPresets[name] = preset
		}
	}
	c.takeGlobal(&before, earlier, written)
	c.takeConnections(&before, earlier, written)
	c.takeLoans(&before, earlier, written)
}

// choices is what a policy answers in one scope: the preset in force there and the choices for single tools that go before it.
type choices struct {
	of     *Config
	preset string
	tools  map[string]ToolOverride
}

// choicesOf is what cfg answers on row, or globally for a row that names nothing. A row without a preset follows the global
// policy where it makes no choice of its own; a confirmation follows it whatever the preset is.
func choicesOf(cfg *Config, row ConnectionPolicy) choices {
	out := choices{of: cfg, preset: cmp.Or(row.Preset, cfg.Global.Preset), tools: map[string]ToolOverride{}}
	for name, global := range cfg.Global.ToolOverrides {
		if row.Preset != "" {
			global.Enabled = nil
		}
		out.tools[name] = global
	}
	for name, own := range row.ToolOverrides {
		kept := out.tools[name]
		if own.Enabled != nil {
			kept.Enabled, kept.Owner = own.Enabled, own.Owner
		}
		if own.Confirm != nil {
			kept.Confirm = own.Confirm
		}
		out.tools[name] = kept
	}
	return out
}

// presetGives says whether preset of cfg holds the tool. A tool that "read-only" gives and that is not known by its name
// answers no.
func presetGives(cfg *Config, preset, name string) bool {
	switch preset {
	case actions.PresetAll:
		return true
	case actions.PresetReadOnly:
		return hostRead(name)
	case actions.PresetNone:
		return false
	}
	return slices.Contains(cfg.UserPresets[preset].Tools, name)
}

func (s choices) enabled(name string) bool {
	if on := s.tools[name].Enabled; on != nil {
		return *on
	}
	return presetGives(s.of, s.preset, name)
}

// hostRead says whether name is one of the reads that the host gives every plugin, its grouped resource reads and the list of
// its connections, which is what "read-only" gives. The catalog is not built yet when this is asked, and these names do not
// depend on it. v0.36.0 names the tool of one operation "<plugin>_resource_<sha256>" for a plugin other than Kubernetes; no
// group can be told from such a name, so a choice for it is taken over under that name, which no tool of this build has.
func hostRead(name string) bool {
	for i, r := range name {
		if r != '_' {
			continue
		}
		plugin := name[:i]
		if slices.ContainsFunc(append(resourceGroupTools(plugin, plugin), listConnectionsInfo(plugin, plugin)), func(t ToolInfo) bool {
			return t.MCPName == name && t.agentPolicy().TrustedReadOnly()
		}) {
			return true
		}
	}
	return false
}

// meetPreset is a preset that gives no tool that either does not. Where no preset says what both give, it is "none", and the
// tools that both give are turned on one by one.
func meetPreset(a, b string) string {
	switch {
	case a == actions.PresetNone || b == actions.PresetNone:
		return actions.PresetNone
	case a == b:
		return a
	case b == actions.PresetAll:
		return a
	case a == actions.PresetAll && b == actions.PresetReadOnly:
		return b
	}
	return actions.PresetNone
}

// named are the tools that either side says something of by name.
func named(a, b choices) []string {
	var out []string
	for _, side := range []choices{a, b} {
		for name := range side.tools {
			out = append(out, name)
		}
		if !isBuiltInPreset(side.preset) {
			out = append(out, side.of.UserPresets[side.preset].Tools...)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// narrowed answers the choices for single tools that give what both a and b give. row holds the choices that are there now,
// and preset is the one that the scope names: none on a row that follows the global policy, where only a choice of "off" keeps
// a tool off. grant is false where a tool turned on would undo a restriction that the row inherits.
func (c *Config) narrowed(row map[string]ToolOverride, preset string, a, b choices, grant bool) map[string]ToolOverride {
	out := cloneOverrides(row)
	inForce := cmp.Or(preset, c.Global.Preset)
	for _, name := range named(a, b) {
		choice := out[name]
		switch want := a.enabled(name) && b.enabled(name); {
		case !want:
			choice.Enabled = nil
			if preset != actions.PresetNone {
				choice.Enabled = new(false)
			}
		case presetGives(c, inForce, name):
			choice.Enabled = nil
		case grant:
			choice.Enabled = new(true)
			choice.Owner = cmp.Or(a.tools[name].Owner, a.of.UserPresets[a.preset].Owners[name])
		default:
			choice.Enabled = nil
		}
		if choice.empty() {
			delete(out, name)
		} else {
			out[name] = choice
		}
	}
	return out
}

// confirms adds to the choices the confirmations that either a or b asks for, and takes out a waiver that b does not have.
func confirms(out map[string]ToolOverride, a, b choices) {
	for _, name := range named(a, b) {
		there := b.tools[name].Confirm
		choice := out[name]
		switch {
		case there != nil && *there:
			choice.Confirm = new(true)
		case there == nil && choice.Confirm != nil && !*choice.Confirm:
			choice.Confirm = nil
		}
		if choice.empty() {
			delete(out, name)
		} else {
			out[name] = choice
		}
	}
}

// samePreset says whether the presets in force in two scopes give the same tools.
func samePreset(a, b choices) bool {
	if a.preset != b.preset {
		return false
	}
	return isBuiltInPreset(a.preset) || slices.Equal(slices.Sorted(slices.Values(a.of.UserPresets[a.preset].Tools)),
		slices.Sorted(slices.Values(b.of.UserPresets[b.preset].Tools)))
}

// turnedOff says whether there turns the tool off by its name and given did not.
func turnedOff(there, given choices, name string) bool {
	off := func(s choices) bool { on := s.tools[name].Enabled; return on != nil && !*on }
	return off(there) && !off(given)
}

// sameAnswers says whether there, what v0.36.0 saved, answers like given, what it was given, for every tool. A tool that it
// turns off by name is a change whatever this build would answer for that name, so that a name it does not know hides none.
func sameAnswers(there, given choices) bool {
	return samePreset(there, given) && !slices.ContainsFunc(named(there, given), func(name string) bool {
		return turnedOff(there, given, name) || there.enabled(name) != given.enabled(name) ||
			!sameChoice(there.tools[name].Confirm, given.tools[name].Confirm)
	})
}

func sameChoice(a, b *bool) bool { return (a == nil) == (b == nil) && (a == nil || *a == *b) }

func (c *Config) takeGlobal(before, earlier, written *Config) {
	var none ConnectionPolicy
	here, there := choicesOf(before, none), choicesOf(earlier, none)
	if sameAnswers(there, choicesOf(written, none)) {
		return
	}
	c.Global.Preset = meetPreset(here.preset, there.preset)
	c.Global.ToolOverrides = c.narrowed(c.Global.ToolOverrides, c.Global.Preset, here, there, true)
	confirms(c.Global.ToolOverrides, here, there)
}

func (c *Config) allows(access string) bool {
	return actions.AgentConnectionAllowed(access, c.BlockConnectionsByDefault)
}

// blockedThere says whether a person closed the row of the id in v0.36.0: they blocked it, or what that build was given
// reached it and what it saved does not.
func blockedThere(earlier, written *Config, pluginID, id string) bool {
	there, given := earlier.Connections[pluginID][id], written.Connections[pluginID][id]
	return (there.Access == actions.AccessBlocked && given.Access != actions.AccessBlocked) ||
		(written.allows(given.Access) && !earlier.allows(there.Access))
}

// takeConnections narrows the rows of the plugins' own connections. A connection that v0.36.0 has no row for is as its
// global policy and default say.
func (c *Config) takeConnections(before, earlier, written *Config) {
	for _, document := range []*Config{before, earlier, written} {
		for pluginID, rows := range document.Connections {
			for id := range rows {
				c.takeConnection(before, earlier, written, pluginID, id)
			}
		}
	}
}

// takeConnection narrows one row. It is the same however often it is taken.
func (c *Config) takeConnection(before, earlier, written *Config, pluginID, id string) {
	own, saved := before.Connections[pluginID][id]
	there, given := earlier.Connections[pluginID][id], written.Connections[pluginID][id]
	row := own
	if blockedThere(earlier, written, pluginID, id) && c.allows(row.Access) {
		row.Access, row.AllowedOver = actions.AccessBlocked, nil
	}
	row.ToolOverrides = cloneOverrides(row.ToolOverrides)
	if b := choicesOf(earlier, there); !sameAnswers(b, choicesOf(written, given)) {
		a := choicesOf(before, own)
		// A row that names a preset, or turns a tool on, is not asked what it inherits: where another row of the plugin
		// restricts, it gets neither.
		beside := own.Preset == "" && restrictsBeside(before.Connections[pluginID], id)
		if own.Preset != "" || there.Preset != "" {
			row.Preset = meetPreset(a.preset, b.preset)
			if beside {
				row.Preset = actions.PresetNone
			}
		}
		row.ToolOverrides = c.narrowed(row.ToolOverrides, row.Preset, a, b, !beside)
		confirms(row.ToolOverrides, a, b)
	}
	if !saved && row.Access == actions.AccessInherit && row.Preset == "" && len(row.ToolOverrides) == 0 {
		return
	}
	if c.Connections[pluginID] == nil {
		c.Connections[pluginID] = map[string]ConnectionPolicy{}
	}
	c.Connections[pluginID][id] = row
	if row.Preset != own.Preset {
		// As after any choice of a preset: a none that was lifted on another connection is a new one.
		c.forgetNoneAnswered(pluginID, id)
	}
}

func restrictsBeside(rows map[string]ConnectionPolicy, id string) bool {
	for other, row := range rows {
		if other != id && row.restricts() {
			return true
		}
	}
	return false
}

// takeLoans narrows the loans. v0.36.0 decides a borrowed connection by the borrower's row of the id, so what a person took
// away on that row is taken from every loan of the id to that borrower. What this build put there itself, which written
// holds, is not: the loan is as it was.
func (c *Config) takeLoans(before, earlier, written *Config) {
	for pluginID, owners := range before.BorrowedConnections {
		for ownerID, loans := range owners {
			for id, loan := range loans {
				c.BorrowedConnections[pluginID][ownerID][id] = c.takenLoan(before, earlier, written, pluginID, id, loan)
			}
		}
	}
}

func (c *Config) takenLoan(before, earlier, written *Config, pluginID, id string, loan ConnectionPolicy) ConnectionPolicy {
	row := loan
	if blockedThere(earlier, written, pluginID, id) {
		row.Access = actions.AccessBlocked
	}
	row.ToolOverrides = cloneOverrides(row.ToolOverrides)
	b := choicesOf(earlier, earlier.Connections[pluginID][id])
	w := choicesOf(written, written.Connections[pluginID][id])
	if sameAnswers(b, w) {
		return row
	}
	a := choicesOf(before, loan)
	// Only what v0.36.0 takes away from what it was given: a tool that the view already refused stays as the loan has it.
	taken := choices{of: b.of, preset: b.preset, tools: map[string]ToolOverride{}}
	for _, name := range slices.Concat(named(a, b), named(w, w)) {
		choice := b.tools[name]
		choice.Enabled = new(!turnedOff(b, w, name) && (b.enabled(name) || !w.enabled(name) && a.enabled(name)))
		taken.tools[name] = choice
	}
	if !samePreset(b, w) {
		row.Preset = meetPreset(a.preset, b.preset)
	}
	row.ToolOverrides = c.narrowed(row.ToolOverrides, row.Preset, a, taken, true)
	confirms(row.ToolOverrides, a, b)
	return row
}

// refuseTools takes from old the tools that it disables and the confirmations that it asks for.
func (p *ConnectionPolicy) refuseTools(old map[string]ToolOverride) {
	for name, override := range old {
		kept := p.ToolOverrides[name]
		if override.Enabled != nil && !*override.Enabled {
			kept.Enabled = new(false)
		}
		if override.Confirm != nil && *override.Confirm {
			kept.Confirm = new(true)
		}
		if !kept.empty() {
			if p.ToolOverrides == nil {
				p.ToolOverrides = map[string]ToolOverride{}
			}
			p.ToolOverrides[name] = kept
		}
	}
}

// narrow adds to p what old refuses, and nothing that old allows. inherited is the preset in force for p while it names none:
// "read-only" narrows only what has every tool.
func (p *ConnectionPolicy) narrow(old ConnectionPolicy, inherited string) {
	if old.Access == actions.AccessBlocked {
		p.Access = actions.AccessBlocked
	}
	if old.Preset == actions.PresetNone || (old.Preset == actions.PresetReadOnly && cmp.Or(p.Preset, inherited) == actions.PresetAll) {
		p.Preset = old.Preset
	}
	p.refuseTools(old.ToolOverrides)
}
