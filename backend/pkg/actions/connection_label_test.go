package actions

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

// A question leaves the id of a connection out only where its name, as the window draws it, is no other connection's.
func TestAConnectionIsNamedWithoutItsIDOnlyWhereTheNameSaysWhichItIs(t *testing.T) {
	label, needsID := ConnectionLabel("c1", map[string]string{"c1": "prod", "c2": "dev"})
	assert.Equal(t, "prod", label)
	assert.False(t, needsID)

	for _, other := range []string{
		"prod", "PROD", "prod\u200b", "prod ", " prod", "pr\u202eod", "prod\n", "prod\u00a0", "\u3000prod", "prod\u2800", "\u3164prod",
	} {
		names := map[string]string{"c1": "prod", "c2": other}
		for id := range names {
			_, needsID = ConnectionLabel(id, names)
			assert.True(t, needsID, "%q beside prod", other)
		}
	}
	for _, pair := range [][2]string{{"prod east", "prod  east "}, {"prod east", "prod\u00a0east"}, {"prod east", "prod\u2800east"}, {"caf\u00e9", "cafe\u0301"}} {
		_, needsID = ConnectionLabel("c1", map[string]string{"c1": pair[0], "c2": pair[1]})
		assert.True(t, needsID, "%q", pair)
	}

	// Letters that a face draws alike, in either connection's name.
	for _, pair := range [][2]string{{"prod-I", "prod-l"}, {"prod-1", "prod-l"}, {"prod-|", "prod-I"}, {"prod-0", "prod-O"}, {"PROD-0", "prod-o"}} {
		names := map[string]string{"c1": pair[0], "c2": pair[1]}
		for id := range names {
			_, needsID = ConnectionLabel(id, names)
			assert.True(t, needsID, "%q", pair)
		}
	}
	_, needsID = ConnectionLabel("c1", map[string]string{"c1": "prod-1", "c2": "prod-2"})
	assert.False(t, needsID)

	// A connection with no name that may be shown is called by its id, which another one can have for its name.
	_, needsID = ConnectionLabel("c1", map[string]string{"c1": "c2", "c2": ""})
	assert.True(t, needsID)
}

func TestTheIDOfAConnectionStandsWhereTheListDoesNotSayItsName(t *testing.T) {
	for name, names := range map[string]map[string]string{
		"the list could not be read": nil, "another connection is listed": {"c2": "prod"}, "the name is blank": {"c1": " \u200b"},
	} {
		label, needsID := ConnectionLabel("c1", names)
		assert.Equal(t, "c1", label, name)
		assert.True(t, needsID, name)
	}

	// A letter of another alphabet can be drawn as one of ASCII, whoever else is listed.
	for _, name := range []string{"pr\u043ed", "\uff50\uff52\uff4f\uff44", "caf\u00e9"} {
		label, needsID := ConnectionLabel("c1", map[string]string{"c1": name})
		assert.Equal(t, name, label)
		assert.True(t, needsID, name)
	}

	// The window clips a long name, and two that differ after that would read alike.
	label, needsID := ConnectionLabel("c1", map[string]string{"c1": strings.Repeat("n ", 20) + "n"})
	assert.Equal(t, strings.Repeat("n ", 20)+"n", label)
	assert.True(t, needsID)
}
