package viewdata

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const unionHead = `{"binding":"omniview.binding/v1","source":"union"`

func TestAUnionBindingNamesConnectionsOrAFolder(t *testing.T) {
	chosen := mustDecode(t, unionHead+`,"plugin":"k","type":"Pod","connections":["b","a"],"scope":[{"dimension":"namespace","match":"oneOf","values":["web"]}]}`)
	union, ok := chosen.(UnionBinding)
	require.True(t, ok)
	assert.Equal(t, []string{"b", "a"}, union.Connections, "in the order in which they were chosen: the last ones give way")
	encoded, err := json.Marshal(chosen)
	require.NoError(t, err)
	assert.Equal(t, chosen, mustDecode(t, string(encoded)))
	folder := mustDecode(t, unionHead+`,"plugin":"k","type":"Pod","folder":"k/f"}`)
	assert.Equal(t, UnionBinding{Plugin: "k", Type: "Pod", Folder: "k/f"}, folder)

	other := union
	other.Connections = []string{"c"}
	assert.True(t, union.SameRows(other), "other connections of the same list")
	other.Scope = nil
	assert.False(t, union.SameRows(other))
}

func TestAUnionBindingIsRefusedWithoutItsValues(t *testing.T) {
	many := make([]string, MaxUnionConnections+1)
	for i := range many {
		many[i] = strconv.Quote("SENTINEL" + strconv.Itoa(i))
	}
	for members, field := range map[string]string{
		`,"type":"Pod","connections":["a"]`:                                          "plugin",
		`,"plugin":"k","connections":["a"]`:                                          "type",
		`,"plugin":"k","type":"Pod"`:                                                 "connections",
		`,"plugin":"k","type":"Pod","connections":["a"],"folder":"f"`:                "connections",
		`,"plugin":"k","type":"Pod","connections":["SENTINEL",""]`:                   "connections",
		`,"plugin":"k","type":"Pod","connections":["SENTINEL","SENTINEL"]`:           "connections",
		`,"plugin":"k","type":"Pod","connections":[` + strings.Join(many, ",") + `]`: "connections",
		`,"plugin":"k","type":"Pod","connection":"SENTINEL","folder":"f"`:            "connection",
	} {
		_, err := Decode([]byte(unionHead + members + `}`))
		require.Error(t, err, members)
		code, sentence := refusal(t, err)
		assert.Equal(t, "INVALID_REQUEST", code)
		assert.Contains(t, sentence, field)
		assert.NotContains(t, sentence, "SENTINEL")
	}
}

func TestTheStateOfAUnionIsWholeOnlyWhenEachConnectionGaveAll(t *testing.T) {
	key := keyOf(t, windowAudience(), UnionBinding{Plugin: "k", Type: "Pod", Connections: []string{"a"}})
	ready := UnionMember{State: UnionReady, Complete: true}
	for _, c := range []struct {
		members  []UnionMember
		phase    Phase
		fresh    Freshness
		coverage Coverage
	}{
		{nil, PhaseReady, FreshnessLive, CoverageComplete},
		{[]UnionMember{{State: UnionReading}, {State: UnionNotConnected}}, PhaseLoading, FreshnessStale, CoverageUnknown},
		{[]UnionMember{{State: UnionNotConnected}, {State: UnionDenied}}, PhaseReady, FreshnessLive, CoveragePartial},
		{[]UnionMember{ready, {State: UnionReading}}, PhaseReady, FreshnessLive, CoveragePartial},
		{[]UnionMember{ready, {State: UnionReady}}, PhaseReady, FreshnessLive, CoveragePartial},
		{[]UnionMember{ready, {State: UnionStale, Complete: true}}, PhaseReady, FreshnessStale, CoveragePartial},
	} {
		state := StateOfUnion(key, &UnionPayload{Members: c.members})
		assert.Equal(t, []any{c.phase, c.fresh, c.coverage}, []any{state.Phase, state.Freshness, state.Coverage}, c.members)
	}
	assert.Equal(t, CoveragePartial, StateOfUnion(key, &UnionPayload{Members: []UnionMember{ready}, Unnamed: 1}).Coverage, "nobody can say yet which one it is")
}
