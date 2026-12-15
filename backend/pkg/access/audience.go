package access

import (
	"strconv"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

// AudienceClass says what an [Audience] is made of: a person, the callers of one plugin, one agent session or one grant of an automation.
type AudienceClass string

const (
	// NoAudience is the class of the audience of a caller that the rules do not know: it shares with nobody, and nothing is read for it.
	NoAudience AudienceClass = ""
	// ClassPerson is the audience of the person at the host: the host itself and every window of it.
	ClassPerson AudienceClass = "person"
	// ClassPlugin is the audience of one plugin: the UI of the plugin and its backend, in any window.
	ClassPlugin AudienceClass = "plugin"
	// ClassAgent is the audience of one agent session.
	ClassAgent AudienceClass = "agent"
	// ClassAutomation is the audience of one grant: every scope that the runs of a standing grant are issued.
	ClassAutomation AudienceClass = "automation"
)

// Audience is the set of callers that anything read for one of them may be shared with. Two callers are in one audience when the rules of this package say the
// same of them for every connection, and when nothing the host keeps for the one is kept apart from what it keeps for the other: two windows are one audience, a
// window and an agent are two, and so are two agents, and so are the UI of one plugin and the UI of another. A value is comparable, and so is a key of a map; its
// zero value is [NoAudience].
//
// It is the one place that says who shares. A watch of the graph, a source session of the resource service and anything the host adds that holds one read for
// several callers key it by the audience of the caller, so that when the rules change there is one definition to change with them.
type Audience struct {
	class AudienceClass
	// plugin is the plugin of a plugin audience, and the plugin of the connection that a grant names.
	plugin string
	// session is the session of an agent audience, and the id of a grant.
	session string
	// connection is the connection that a grant names.
	connection string
}

// AudienceOf returns the audience of a caller. It reads only the facts that the rules of [Policy] read of a caller (its kind, and the plugin, the session and the
// grant that its kind has) and never the owner, the window or the generation of a principal, so that two windows are one audience however many of them are open.
//
//	host, window         one audience, the person's
//	plugin-ui, plugin    one audience for each plugin: the UI of a plugin and its backend read what the plugin reads
//	agent                one audience for each session: two agents never share, whatever the policy for agents allows both
//	automation           one audience for each grant, with the plugin and the connection it names
//
// A caller whose facts do not name its audience gets [NoAudience]: a kind that no rule knows, a plugin that names none, a session that has no name. It shares with
// nobody, and a service that keys by audience refuses it.
func AudienceOf(caller invocation.Principal) Audience {
	switch caller.Kind() {
	case invocation.KindHost, invocation.KindWindow:
		return audienceOf(ClassPerson, "", "", "")
	case invocation.KindPluginUI, invocation.KindPlugin:
		if plugin := caller.Plugin(); plugin != "" {
			return audienceOf(ClassPlugin, plugin, "", "")
		}
	case invocation.KindAgent:
		if session := caller.Session(); session != "" {
			return audienceOf(ClassAgent, "", session, "")
		}
	case invocation.KindAutomation:
		if id, plugin, connection := caller.Grant(); id != "" && plugin != "" && connection != "" {
			return audienceOf(ClassAutomation, plugin, id, connection)
		}
	}
	return audienceOf(NoAudience, "", "", "")
}

func audienceOf(class AudienceClass, plugin, session, connection string) Audience {
	return Audience{class: class, plugin: plugin, session: session, connection: connection}
}

// Class says what the audience is made of.
func (a Audience) Class() AudienceClass { return a.class }

// None says that the audience is [NoAudience]: nobody, so that nothing is shared with it and nothing is read for it.
func (a Audience) None() bool { return a.class == NoAudience }

// String is the audience written as text that no two audiences write alike: its class and each fact of it, quoted. It is the text a key that holds the audience
// writes, and it is empty for [NoAudience].
func (a Audience) String() string {
	switch a.class {
	case ClassPerson:
		return string(ClassPerson)
	case ClassPlugin:
		return string(ClassPlugin) + ":" + strconv.Quote(a.plugin)
	case ClassAgent:
		return string(ClassAgent) + ":" + strconv.Quote(a.session)
	case ClassAutomation:
		return string(ClassAutomation) + ":" + strconv.Quote(a.session) + "," + strconv.Quote(a.plugin) + "," + strconv.Quote(a.connection)
	case NoAudience:
	}
	return ""
}
