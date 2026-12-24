package graphquery

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/plugin-sdk/pkg/link"
	"github.com/omniviewdev/plugin-sdk/pkg/link/linktest"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// `linked` from the subject of a page, as a view of a contributor asks it: answered by the contribution's join, which reads the contributor's own resources alone from the start.

// randomLinked is the answer to the read over a world drawn from a seed, with or without the resources of other plugins, and with no handle: those are sealed anew each time.
func randomLinked(t *testing.T, seed uint64, others bool) string {
	t.Helper()
	draw := rand.New(rand.NewPCG(seed, seed))
	const values = 3
	held := func(plugin, typ, name string, relationship string, value int) linktest.Resource {
		return linktest.Resource{
			ID: plugin + "/" + typ + "/" + name, Plugin: plugin, Environment: plugin + "-env", Type: typ, Scope: "", Name: name,
			Keys: []linktest.Key{{Key: link.Key{Kind: "arn", Value: strconv.Itoa(value), Relationship: relationship}, From: 0, Until: 0}},
			Live: plugin != "kubernetes", RecordedFrom: 0, Outside: false,
		}
	}
	subject := held("kubernetes", "ingresses", "web", "uses", draw.IntN(values))
	subject.Keys = append(subject.Keys, linktest.Key{Key: link.Key{Kind: "arn", Value: strconv.Itoa(draw.IntN(values)), Relationship: "uses"}, From: 0, Until: 0})
	resources := []linktest.Resource{subject}
	for i := range 1 + draw.IntN(24) {
		resources = append(resources, held("aws", "certificates", fmt.Sprintf("own%02d", i), "", draw.IntN(values+2)))
	}
	// What is drawn for the others is drawn whether or not they are there, so that the rest of the world is the same.
	for i := range draw.IntN(40) {
		value := draw.IntN(values)
		other := held("acme", "things", fmt.Sprintf("a%02d", i), "", value)
		switch i % 3 {
		case 0:
			other = held("kubernetes", "ingresses", fmt.Sprintf("other%02d", i), "uses", value)
		case 1:
			// Another plugin's type of the same name.
			other = held("acme", "certificates", fmt.Sprintf("a%02d", i), "", value)
		}
		if others {
			resources = append(resources, other)
		}
	}
	rules := []linktest.Rule{{Name: "uses-arn", Join: linktest.RuleReference, Kind: "arn", With: "", Agree: nil, Relationship: "uses", Sense: linktest.SenseForward, Strength: link.Strong}}
	w := newHubWorld(t, rules, nil, resources, 0)
	w.wholly()
	perRoot := draw.IntN(14)
	request := LinkedRequest{Target: w.target(w.byID(subject.ID)), Types: []string{"certificates"}, PerRoot: perRoot}
	asked, err := ContributionOfLinked(&request)
	require.NoError(t, err)
	window := invocation.ForWindow(nil, "", nil)
	principal, ctx := w.callerFor(OperationLinked, window, w.byID(subject.ID))
	contribution, err := w.hub.Contributed(ctx, principal, invocation.ForPluginUI("aws", principal).Principal(), request.Target, asked)
	require.NoError(t, err)
	answer, err := contribution.Linked(perRoot)
	require.NoError(t, err)
	require.Len(t, answer.Roots, 1)
	for i := range answer.Roots[0].Nodes {
		require.NotEmpty(t, answer.Roots[0].Nodes[i].Resource.Handle)
		answer.Roots[0].Nodes[i].Resource.Handle = ""
	}
	text, err := json.Marshal(answer)
	require.NoError(t, err)
	return string(text)
}

func TestLinkedFromTheSubjectIsTheSameWithAndWithoutTheResourcesOfOtherPlugins(t *testing.T) {
	linkedSome := false
	for seed := range uint64(24) {
		alone := randomLinked(t, seed, false)
		assert.Equal(t, alone, randomLinked(t, seed, true), "seed %d", seed)
		linkedSome = linkedSome || !assert.ObjectsAreEqual(alone, "") && json.Valid([]byte(alone)) && len(alone) > 200
	}
	assert.True(t, linkedSome, "the worlds hold links to read")
}

func TestLinkedFromTheSubjectSaysThatItsListWasCutAndRefusesATypeThatIsNotThePlugins(t *testing.T) {
	var w *hubWorld
	linked := func(t *testing.T, perRoot int, types ...string) (Linked, error) {
		contribution := w.asked(t, "aws", "kubernetes/ingresses/web", LinkedAsk{ID: "linked", Kinds: types})
		return contribution.Linked(perRoot)
	}

	// Five hold the value: the list of three is cut here, and the count is of them all.
	w = shared(t, 5, 0, false)
	cut, err := linked(t, 3, "certificates")
	require.NoError(t, err)
	assert.Len(t, cut.Roots[0].Nodes, 3)
	assert.Len(t, cut.Roots[0].Edges, 3)
	assert.Equal(t, Truncation{Truncated: true, Causes: []Cause{CauseRows}}, cut.Truncation)
	assert.Equal(t, Count{N: 5, AtLeast: false}, cut.Roots[0].Count)

	// Fourteen hold it: ten are read, and the count is at least those.
	w = shared(t, 14, 0, false)
	cut, err = linked(t, 0, "certificates")
	require.NoError(t, err)
	assert.Equal(t, Truncation{Truncated: true, Causes: []Cause{CauseRows}}, cut.Truncation)
	assert.Equal(t, Count{N: 10, AtLeast: true}, cut.Roots[0].Count)

	_, err = linked(t, 0, "things")
	require.Error(t, err)
	assert.Equal(t, "INVALID_REQUEST", codeOf(err))

	for name, request := range map[string]LinkedRequest{
		"a batch of roots": {Types: []string{"certificates"}, Roots: []resourcev2.ResourceReference{{}}},
		"an instant":       {Types: []string{"certificates"}, At: "1"},
		"recorded facts":   {Types: []string{"certificates"}, Attributes: []string{"x"}},
		"no key links":     {Types: []string{"certificates"}, Links: LinksOff},
		"a list too long":  {Types: []string{"certificates"}, PerRoot: MaxLinkedPerRoot + 1},
	} {
		_, err = ContributionOfLinked(&request)
		assert.Equal(t, "INVALID_REQUEST", codeOf(err), name)
	}
}
