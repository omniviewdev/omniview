package resource

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The linker reads in no window's call, and the hub reads for no caller that was not admitted.
func TestTheHostReadsWhatAResourceIsLinkedTo(t *testing.T) {
	set := liveTestSources(t, false)
	set.list(t, "owners", 2)
	set.list(t, "children", 2)
	admission := NewGraphHistoryAdmission(set.ctrl.validateBoundReference, nil, set.boundary, &historySettings{inactive: true}, nil, nil)
	host := NewGraphCauses(set.boundary, set.live, NewGraphReadPool(admission))

	answer, err := host.Linked(t.Context(), graphquery.LinkedRequest{ //nolint:exhaustruct // Now, strong links.
		Target: set.connection, Types: []string{"owners"}, Links: graphquery.LinksOff, Relationships: []string{string(resourcev2.RelOwns)},
		Roots: []resourcev2.ResourceReference{*set.target(set.workers, "member-00001").Reference},
	})

	require.NoError(t, err)
	require.Len(t, answer.Roots, 1)
	require.Len(t, answer.Roots[0].Nodes, 1)
	assert.Equal(t, graphquery.Count{N: 1, AtLeast: false}, answer.Roots[0].Count, "all that is linked was listed")
	assert.Equal(t, "member-00001", answer.Roots[0].Nodes[0].Resource.Reference.Address.ID)
}

// A live walk lists what it walks once for all its roots, and so the host names all of a round at once.
func TestTheHostWalksALiveConnectionOnceForManyRoots(t *testing.T) {
	set := liveTestSources(t, false)
	set.list(t, "owners", 2)
	set.list(t, "children", 120)
	admission := NewGraphHistoryAdmission(set.ctrl.validateBoundReference, nil, set.boundary, &historySettings{inactive: true}, nil, nil)
	host := NewGraphCauses(set.boundary, set.live, NewGraphReadPool(admission))
	request := graphquery.LinkedRequest{ //nolint:exhaustruct // Now.
		Target: set.connection, Types: []string{"owners"}, Relationships: []string{string(resourcev2.RelOwns)}, Links: graphquery.LinksOff,
	}
	for i := range 120 {
		request.Roots = append(request.Roots, *set.target(set.workers, fmt.Sprintf("member-%05d", i)).Reference)
	}

	answer, err := host.Linked(t.Context(), request)

	require.NoError(t, err)
	require.Len(t, answer.Roots, 120)
	require.Len(t, answer.Roots[119].Nodes, 1)
}
