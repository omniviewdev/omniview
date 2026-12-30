package mcprelay

import (
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/agentcontext"
)

// This file holds the three keys of the relay's document that decide what an agent may be shown beyond its tools: how much of what
// the person has open (the context sharing level), whether the text typed into a search field is part of it, and, for each plugin, whether
// what the plugin offers agents is shown at all. A provider reads them through its [BoundRead]. Presets do not govern any of them: a
// preset names tools.

// ContextSharing is how much of what a person has open in Omniview an agent may be shown. The relay holds the level and
// the provider of that content answers by it ([BoundRead.Sharing]).
type ContextSharing = agentcontext.Sharing

// The levels of [ContextSharing], from the least that an agent is shown to the most.
const (
	SharingOff       = agentcontext.SharingOff
	SharingPage      = agentcontext.SharingPage
	SharingSelection = agentcontext.SharingSelection
)

// sharingOrder lists the levels from the least that an agent is shown to the most.
func sharingOrder() []ContextSharing {
	return []ContextSharing{SharingOff, SharingPage, SharingSelection}
}

// ContextPolicy is the two global keys of what an agent may be shown of what the person has open. The default is the page and no
// search text.
type ContextPolicy struct {
	Sharing ContextSharing `json:"sharing"`
	// SearchText says whether the text that the person typed into a search field may be part of what Sharing lets through.
	SearchText bool `json:"searchText"`
	// Seen says that the person was shown what sharing shows: they were asked it when they switched the server on, or they
	// chose a level. A document from before the key does not have it.
	Seen bool `json:"seen"`
}

// defaultContext is what a document says of the two global keys until a person changes them: the page is shared, and the text of a
// search is not. A document that does not have the keys takes it (see [configBase]).
func defaultContext() ContextPolicy {
	return ContextPolicy{Sharing: SharingPage, SearchText: false, Seen: false}
}

// unanswered says that the server was switched on before the person was shown what sharing shows, and that the saved level
// would show something: nothing is shared until they choose (see [Config.sharing]).
func (c *Config) unanswered() bool {
	return c.Enabled && !c.Context.Seen && c.Context.Sharing != SharingOff
}

// sharing is the level in force: the saved one, and off while it waits for the person's answer.
func (c *Config) sharing() ContextSharing {
	if c.unanswered() {
		return SharingOff
	}
	return c.Context.Sharing
}

// sentence says what a client may be shown of what the person has open under the two keys. It is part of the question that the person
// is asked when they switch the relay on, which is where they learn what the default shares.
func (c ContextPolicy) sentence() string {
	if c.Sharing == SharingOff {
		return "Context sharing is off: they are shown nothing of what you have open."
	}
	shown := "the page you have open"
	if c.Sharing == SharingSelection {
		shown += " and what you have selected on it"
	}
	text := ", without the text you type into search fields."
	if c.SearchText {
		text = ", with the text you type into search fields."
	}
	return "Context sharing is set to " + string(c.Sharing) + ": they may be shown " + shown + text +
		" This includes check results, current values and recent events of the resource on that page."
}

// What a question and a record call the two states of a switch.
const (
	switchOn  = "on"
	switchOff = "off"
)

// onOff says a switch as a question and a record say it.
func onOff(on bool) string {
	if on {
		return switchOn
	}
	return switchOff
}

// sharingWidens says whether the level after shows an agent more than the one before.
func sharingWidens(before, after ContextSharing) bool {
	order := sharingOrder()
	return slices.Index(order, after) > slices.Index(order, before)
}

// contentWidens says whether the change takes a denial off the content of the plugin: the stored switch goes from off to on. It
// compares the stored switches, and not what an agent is shown, which also depends on the plugin's own switch: a plugin that is off
// shows nothing, but the person may switch it on, and what they denied would come with it. A denial that is stored therefore comes off
// only with their approval, whatever the plugin's own switch says. (Switching the plugin on is a question of its own, see
// [ServiceWrapper.SetPluginEnabled].)
func contentWidens(before, after *Config, plugin string) bool {
	return !before.agentContentOn(plugin) && after.agentContentOn(plugin)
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
