package resource

import (
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
)

// What a view of a contributor reads from the subject of its page: `linked` alone, answered as its contribution is.

func TestPluginGraphReadsOnlyWhatIsLinkedFromTheSubjectOfThePage(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig, own, reads := pluginGraphRig(t)
		subject := reads.busy
		caller := PluginGraphCaller{Plugin: "p2", Subject: &subject}

		var request graphquery.NeighbourhoodRequest
		request.Target, request.Up, request.Down = subject, 1, 1
		_, err := reads.service.Neighbourhood(own.ctx, caller, request)
		assert.Equal(t, "INVALID_REQUEST", classOf(err), "no walk from the subject: %v", err)
		_, err = reads.service.Explain(own.ctx, caller, graphquery.ExplainRequest{From: subject, To: subject})
		assert.Equal(t, "INVALID_REQUEST", classOf(err), "no chain from the subject: %v", err)

		linked, err := reads.service.Linked(own.ctx, caller, graphquery.LinkedRequest{Target: subject, Types: []string{"pods"}})
		require.NoError(t, err)
		require.Len(t, linked.Roots, 1)
		assert.True(t, linked.Roots[0].Found)
		assert.Empty(t, linked.Roots[0].Nodes, "the contributor has nothing that a key links")

		// Another resource of the owner is no subject.
		other := subject
		reference := *subject.Reference
		reference.Address.ID = "pod-other"
		other.Reference = &reference
		_, err = reads.service.Linked(own.ctx, caller, graphquery.LinkedRequest{Target: other, Types: []string{"pods"}})
		assert.Equal(t, "INVALID_REQUEST", classOf(err), "not the subject: %v", err)
		_, err = reads.service.Linked(rig.reader(11).ctx, caller, graphquery.LinkedRequest{Target: subject, Types: []string{"pods"}})
		assert.Equal(t, "FORBIDDEN", classOf(err), "not the person's own window: %v", err)
	})
}
