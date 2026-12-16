package access

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

func audienceWindow() invocation.Principal { return invocation.ForWindow(nil, "", nil).Principal() }

func audienceHost() invocation.Principal { return invocation.NewScope(invocation.KindHost).Principal() }

func audiencePluginUI(plugin string) invocation.Principal {
	return invocation.ForPluginUI(plugin, audienceWindow()).Principal()
}

func audiencePlugin(plugin string) invocation.Principal {
	return invocation.ForPlugin(plugin).Principal()
}

func audienceAgent(session string) invocation.Principal {
	return invocation.ForAgent(session).Principal()
}

func audienceGrant(id, plugin, connection string) invocation.Principal {
	return invocation.ForAutomation(invocation.NewGrantHandle(id, plugin, connection)).Principal()
}

// Two callers are in one audience when the rules do not tell them apart and the host keeps nothing apart for them. The table is the decision of the audiences:
// windows share, and so do the host and its windows; a plugin's UI and its backend share, and one plugin never shares with another; an agent shares only with
// the calls of its own session; a grant shares only with its own runs.
func TestAudiencesAreSharedBetweenTheCallersTheRulesTreatAsOne(t *testing.T) {
	cases := []struct {
		name   string
		a, b   invocation.Principal
		shared bool
	}{
		{"two windows", audienceWindow(), audienceWindow(), true},
		{"a window and itself", audienceWindow(), audienceWindow(), true},
		{"the host and a window", audienceHost(), audienceWindow(), true},
		{"two hosts", audienceHost(), audienceHost(), true},
		{"a window and an agent", audienceWindow(), audienceAgent("s1"), false},
		{"a window and a plugin", audienceWindow(), audiencePlugin("p1"), false},
		{"a window and the UI of a plugin", audienceWindow(), audiencePluginUI("p1"), false},
		{"a window and an automation", audienceWindow(), audienceGrant("grant-0001", "p1", "a"), false},
		{"two agents", audienceAgent("s1"), audienceAgent("s2"), false},
		{"two calls of one agent session", audienceAgent("s1"), audienceAgent("s1"), true},
		{"an agent and a plugin", audienceAgent("p1"), audiencePlugin("p1"), false},
		{"the UI of plugin A and the UI of plugin B", audiencePluginUI("a"), audiencePluginUI("b"), false},
		{"the UI of a plugin in two windows", audiencePluginUI("a"), audiencePluginUI("a"), true},
		{"the UI of a plugin and its backend", audiencePluginUI("a"), audiencePlugin("a"), true},
		{"the backend of plugin A and the backend of plugin B", audiencePlugin("a"), audiencePlugin("b"), false},
		{"the UI of a plugin and the backend of another", audiencePluginUI("a"), audiencePlugin("b"), false},
		{"two scopes of one grant", audienceGrant("grant-0001", "p1", "a"), audienceGrant("grant-0001", "p1", "a"), true},
		{"two grants for one connection", audienceGrant("grant-0001", "p1", "a"), audienceGrant("grant-0002", "p1", "a"), false},
		{"one grant id for two connections", audienceGrant("grant-0001", "p1", "a"), audienceGrant("grant-0001", "p1", "b"), false},
		{"an automation and an agent", audienceGrant("grant-0001", "p1", "a"), audienceAgent("grant-0001"), false},
		{"an automation and the backend of its plugin", audienceGrant("grant-0001", "p1", "a"), audiencePlugin("p1"), false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			require.False(t, AudienceOf(c.a).None())
			require.False(t, AudienceOf(c.b).None())
			require.Equal(t, c.shared, AudienceOf(c.a) == AudienceOf(c.b))
			require.Equal(t, c.shared, AudienceOf(c.a).String() == AudienceOf(c.b).String(), "the text of an audience says the same of two callers as the audience does")
			require.Equal(t, AudienceOf(c.a) == AudienceOf(c.b), AudienceOf(c.b) == AudienceOf(c.a))
		})
	}
}

// What an audience shares must be what the rules read the same for every caller in it: if two callers of one audience could read different connections, the one
// that reads less would be handed what the other read. The universe holds every kind with facts that make rules differ, and the rules are asked of each pair
// that the audience puts together.
func TestAnAudienceNeverHoldsTwoCallersWhoseRulesDiffer(t *testing.T) {
	policies := []AgentPolicy{nil, allowOnly{"s1": {{"p1", "a"}: true, {"p2", "c"}: true}, "s2": {{"p1", "b"}: true}}}
	universe := []invocation.Principal{
		audienceHost(), audienceHost(), audienceWindow(), audienceWindow(),
		audiencePluginUI("p1"), audiencePluginUI("p1"), audiencePluginUI("p2"), audiencePlugin("p1"), audiencePlugin("p2"), audiencePlugin("p3"),
		audienceAgent("s1"), audienceAgent("s1"), audienceAgent("s2"),
		audienceGrant("grant-0001", "p1", "a"), audienceGrant("grant-0001", "p1", "a"), audienceGrant("grant-0002", "p1", "b"), audienceGrant("grant-0003", "p2", "c"),
	}
	together := 0
	for _, policy := range policies {
		for i, a := range universe {
			for _, b := range universe[i:] {
				if AudienceOf(a) != AudienceOf(b) {
					continue
				}
				together++
				ruleA, errA := ruleOf(a, policy)
				ruleB, errB := ruleOf(b, policy)
				require.Equal(t, errA, errB, "%s and %s are one audience and the rules refuse the one and not the other", a.Kind(), b.Kind())
				if errA == nil {
					require.Equal(t, permitted(ruleA), permitted(ruleB), "%s and %s are one audience and read other connections", a.Kind(), b.Kind())
				}
			}
		}
	}
	require.Greater(t, together, len(universe), "the universe puts callers of every class together")
}

// A kind of caller that the invocation package adds gets no audience until it has a row here. Nothing is a default that a new kind falls into by being absent,
// the way no rule is for the reach.
func TestEveryCallerKindHasAnAudienceOfItsOwnClass(t *testing.T) {
	classes := map[invocation.Kind]AudienceClass{
		invocation.KindHost:       ClassPerson,
		invocation.KindWindow:     ClassPerson,
		invocation.KindPluginUI:   ClassPlugin,
		invocation.KindPlugin:     ClassPlugin,
		invocation.KindAgent:      ClassAgent,
		invocation.KindAutomation: ClassAutomation,
	}
	for _, kind := range kindsOf(t) {
		class, known := classes[kind]
		require.True(t, known, "kind %q has no audience: add its row here and its case to AudienceOf", kind)
		audience := AudienceOf(callerOfKind(t, kind))
		require.Equal(t, class, audience.Class(), kind)
		require.False(t, audience.None(), kind)
		require.NotEmpty(t, audience.String(), kind)
	}
	require.Len(t, kindsOf(t), len(classes), "a row of this table names a kind the invocation package does not declare")
}

// A caller that names nothing its audience is made of shares with nobody. A plugin that has no name is not the audience of the plugin that has none, as it reads
// no connection in the rules; a session with no name is not the session of every other caller that has none.
func TestACallerWhoseFactsNameNoAudienceHasNone(t *testing.T) {
	for name, caller := range map[string]invocation.Principal{
		"the zero principal":        {},
		"a plugin that names none":  audiencePlugin(""),
		"a UI that names no plugin": audiencePluginUI(""),
		"an agent with no session":  audienceAgent(""),
	} {
		t.Run(name, func(t *testing.T) {
			audience := AudienceOf(caller)
			require.True(t, audience.None())
			require.Equal(t, NoAudience, audience.Class())
			require.Empty(t, audience.String())
			require.Equal(t, Audience{}, audience)
		})
	}
	require.NotEqual(t, Audience{}, AudienceOf(audienceWindow()), "a person is somebody")
}

// A key of a map that holds the text of an audience must not hold two audiences under one key, whatever the names in them are made of.
func TestTheTextOfAnAudienceNamesOneAudienceAndNoOther(t *testing.T) {
	names := []string{"a", "b", "a\",\"b", "a\",", "\"", ",", "plugin:\"a\"", "person", "x\\", "x\\\""}
	var audiences []Audience
	audiences = append(audiences, AudienceOf(audienceWindow()), AudienceOf(audienceHost()))
	for _, name := range names {
		audiences = append(audiences, AudienceOf(audiencePlugin(name)), AudienceOf(audienceAgent(name)))
		for _, plugin := range names {
			for _, connection := range names {
				audiences = append(audiences, AudienceOf(audienceGrant("grant-00"+name, plugin, connection)))
			}
		}
	}
	seen := map[string]Audience{}
	for _, audience := range audiences {
		require.False(t, audience.None())
		text := audience.String()
		if previous, exists := seen[text]; exists {
			require.Equal(t, previous, audience, "two audiences are written as %s", text)
		}
		seen[text] = audience
	}
}
