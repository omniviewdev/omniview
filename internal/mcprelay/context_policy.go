package mcprelay

import (
	"slices"
)

// This file holds the three keys of the relay's document that decide what an agent may be shown beyond its tools: how much of what
// the person has open (the context sharing level), whether the text typed into a search field is part of it, and, for each plugin, whether
// what the plugin offers agents is shown at all. A provider reads them through its [BoundRead]. Presets do not govern any of them: a
// preset names tools.

// ContextSharing is how much of what a person has open in Omniview an agent may be shown: nothing, the page, or the page and what is
// selected on it. The relay holds the level and the provider of that content answers by it ([BoundRead.Sharing]).
type ContextSharing string

// The levels of [ContextSharing], from the least that an agent is shown to the most.
const (
	SharingOff       ContextSharing = "off"
	SharingPage      ContextSharing = "page"
	SharingSelection ContextSharing = "selection"
)

// sharingOrder lists the levels from the least that an agent is shown to the most.
func sharingOrder() []ContextSharing {
	return []ContextSharing{SharingOff, SharingPage, SharingSelection}
}

func (s ContextSharing) valid() bool { return slices.Contains(sharingOrder(), s) }

// ContextPolicy is the two global keys of what an agent may be shown of what the person has open. The default is the page and no
// search text.
type ContextPolicy struct {
	Sharing ContextSharing `json:"sharing"`
	// SearchText says whether the text that the person typed into a search field may be part of what Sharing lets through.
	SearchText bool `json:"searchText"`
}

// sharingWidens says whether the level after shows an agent more than the one before.
func sharingWidens(before, after ContextSharing) bool {
	order := sharingOrder()
	return slices.Index(order, after) > slices.Index(order, before)
}

// contentWidens says whether the content of the plugin is shown to an agent in after and was not in before. A plugin that is off
// shows nothing whatever its content switch says, so turning the content of such a plugin on widens nothing; switching the plugin on
// does, and its approval says so (see [ServiceWrapper.SetPluginEnabled]).
func contentWidens(before, after *Config, plugin string) bool {
	return !before.contentOn(plugin) && after.contentOn(plugin)
}

// agentContentOn reports whether the switch of the plugin's content for agents is on (absent = on). It says nothing of the plugin's own
// switch ([Config.PluginOn]), which turns the content off as well.
func (c *Config) agentContentOn(plugin string) bool {
	on, set := c.AgentContent[plugin]
	return !set || on
}

// setAgentContent sets the switch of the plugin's content for agents. The document holds a switch only when it is off.
func (c *Config) setAgentContent(plugin string, on bool) {
	if on {
		delete(c.AgentContent, plugin)
		return
	}
	c.AgentContent[plugin] = false
}

// agentContentOff lists the plugins whose content switch is off, sorted.
func (c *Config) agentContentOff() []string {
	off := make([]string, 0, len(c.AgentContent))
	for plugin, on := range c.AgentContent {
		if !on {
			off = append(off, plugin)
		}
	}
	slices.Sort(off)
	return off
}
