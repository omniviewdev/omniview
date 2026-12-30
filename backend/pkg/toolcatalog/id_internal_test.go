package toolcatalog

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
)

func TestAnIDSaysItsLaneTypeAndName(t *testing.T) {
	assert.Equal(t, "fixture-plugin/op/core:v1/widgets/get", resourceID(fixturePlugin, LaneOp, "core:v1/widgets", "get"))
	assert.Equal(t, "fixture-plugin/action/widgets/scale", resourceID(fixturePlugin, LaneAction, "widgets", "scale"))
	assert.Equal(t, "fixture-plugin/op/scope_values", resourceID(fixturePlugin, LaneOp, "", opScopeValues))
	assert.Equal(t, "fixture-plugin/connection-action/drain", toolID(fixturePlugin, LaneConnectionAction, "drain"))
	assert.Equal(t, "fixture-plugin/plugin-action/check", toolID(fixturePlugin, LanePluginAction, "check"))
}

func TestAnIDEncodesWhatCouldForgeOrHideIt(t *testing.T) {
	for _, c := range []struct{ typ, name, want string }{
		{"a/b", "c", "p/action/a/b/c"},
		{"a", "b/c", "p/action/a/b%2Fc"},
		{"t%", "n%2F", "p/action/t%25/n%252F"},
		{"t@1", "n@2", "p/action/t%401/n%402"},
		{"t~", "n~", "p/action/t%7E/n%7E"},
		{"a b", "c\td", "p/action/a%20b/c%09d"},
		{"a\u202eb", "n\u200f", "p/action/a%E2%80%AEb/n%E2%80%8F"},
		{"a\x00", "n\u00a0", "p/action/a%00/n%C2%A0"},
		{"a\xff", "n\xfe", "p/action/a%FF/n%FE"},
		{"\ufffd", "é", "p/action/\ufffd/é"},
	} {
		assert.Equal(t, c.want, resourceID("p", LaneAction, c.typ, c.name), "%q %q", c.typ, c.name)
	}
}

// Two inputs that a naive join, or an unencoded separator, would merge stay two ids.
func TestTwoInputsNeverGiveOneID(t *testing.T) {
	long := strings.Repeat("t", 600)
	seen := map[string][2]string{}
	for _, in := range [][2]string{
		{"a/b", "c"}, {"a", "b/c"}, {"a", "b%2Fc"}, {"a@0", "b"}, {"a%400", "b"}, {"a\xff", "b"}, {"a\ufffd", "b"}, {"a%FF", "b"},
		{long, "x"}, {long, "y"}, {long + "u", "x"},
	} {
		id := resourceID("p", LaneAction, in[0], in[1])
		previous, merged := seen[id]
		require.False(t, merged, "%q and %q give %q", previous, in, id)
		seen[id] = in
	}
}

func TestALongIDIsCutAtARuneAndEndsInItsHash(t *testing.T) {
	// The prefix leaves an odd number of bytes for two-byte runes, so that the cut falls inside one.
	typ := "t" + strings.Repeat("é", 300)
	whole := "p/action/" + typ + "/n"
	sum := sha256.Sum256([]byte(whole))
	id := resourceID("p", LaneAction, typ, "n")
	require.LessOrEqual(t, len(id), 256)
	require.GreaterOrEqual(t, len(id), 253)
	require.True(t, utf8.ValidString(id))
	require.True(t, strings.HasSuffix(id, "~"+hex.EncodeToString(sum[:8])), id)

	edge := strings.Repeat("t", 256-len("p/action//n"))
	require.Equal(t, "p/action/"+edge+"/n", resourceID("p", LaneAction, edge, "n"), "an id of 256 bytes is whole")
	require.NotEqual(t, "p/action/"+edge+"t/n", resourceID("p", LaneAction, edge+"t", "n"))
	require.Len(t, resourceID("p", LaneAction, edge+"t", "n"), 256)
}

func TestVariantSuffixesAppearOnlyWithTwoVariants(t *testing.T) {
	entry := func(id, digest string, connections ...string) candidate {
		return candidate{id: id, entry: &Entry{Digest: digest, Effect: sdkaction.EffectRead}, connections: connections}
	}
	digestA, digestB := strings.Repeat("a", 64), strings.Repeat("b", 64)

	one := merge([]candidate{entry("p/action/t/n", digestA, "c2"), entry("p/action/t/n", digestA, "c1", "c2")}, nil, 10, 1)
	require.Len(t, one, 1)
	require.Equal(t, "p/action/t/n", one[0].ID)
	require.Equal(t, []string{"c1", "c2"}, one[0].Connections)

	forward := []candidate{entry("p/action/t/n", digestA, "c1"), entry("p/action/t/n", digestB, "c2"), entry("p/action/t/n", digestA, "c3")}
	backward := []candidate{entry("p/action/t/n", digestA, "c3"), entry("p/action/t/n", digestB, "c2"), entry("p/action/t/n", digestA, "c1")}
	two := merge(forward, nil, 10, 1)
	require.Equal(t, two, merge(backward, nil, 10, 1), "the order of the connections does not matter")
	require.Equal(t, []string{"p/action/t/n@aaaaaaaaaaaa", "p/action/t/n@bbbbbbbbbbbb"}, ids(two))
	require.Equal(t, []string{"c1", "c3"}, two[0].Connections)
	require.Equal(t, []string{"c2"}, two[1].Connections)

	same := merge(forward, two, 10, 2)
	require.Same(t, two[0], same[0])
	require.Same(t, two[1], same[1])

	alone := merge(forward[:1], two, 10, 2)
	require.Equal(t, []string{"p/action/t/n"}, ids(alone))
}
