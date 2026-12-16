package resource

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphextract"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/links"
	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/pkg/link"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// A window that follows the links of a resource is told when the host's live key index changes: the ingest hands the index's handler of changes to the registry of the hub, and the registry
// tells the windows whose reach reads the connection and that follow a rule over the kind.

func linksWatchOf(connection, id, load string) GraphWatchRequest {
	root := graphquery.Target{
		PluginID: "p1", Route: resourcev2.AccessRoute{Connection: connection},
		Reference: &resourcev2.ResourceReference{
			Address: resourcev2.ResourceAddress{Provider: "p1", Authority: "authority", Type: "pods", Scope: nil, ID: id}, Incarnation: nil,
		},
	}
	return GraphWatchRequest{
		Changes: &graphquery.WatchChanges{Connections: nil, Root: &graphquery.WatchRoot{Target: root, Up: 1, Down: 1, Relationships: nil, Links: true}},
		Load:    load, Replaces: "", Cursor: "",
	}
}

func TestGraphWatchTheLiveKeyIndexNudgesTheWindowsThatFollowLinksAndReadTheConnectionAndNoOther(t *testing.T) {
	rig := newWatchHostRig(t)
	index := links.New(links.DefaultLimits())
	t.Cleanup(index.Close)
	rig.ingest.SetLinks(index)
	if rig.ingest.ruleSet == nil {
		rig.ingest.ruleSet = newGraphKeyCatalog(nil, logging.NewNop())
	}
	rig.ingest.ruleSet.set(ingestConnectionKey{pluginID: "p1", connection: "busy"}, &keyContribution{
		plugin: "p1", kinds: []keyKind{{name: link.KindAWSVPCID, cardinality: link.Exclusive, strength: link.Strong}},
		references: []keyReference{{kind: link.KindAWSVPCID, relationship: "uses"}}, holders: nil,
	})

	reads, err := rig.a.service.Watch(rig.a.ctx, linksWatchOf("busy", "pod-busy", "load-a"))
	require.NoError(t, err)
	refused, err := rig.b.service.Watch(rig.b.ctx, linksWatchOf("quiet", "pod-quiet", "load-b"))
	require.NoError(t, err)
	require.Empty(t, rig.a.window.nudges(), "a watch is told of what changes after it was taken")

	source := graphextract.KeySource{Plugin: "p1", Connection: "busy", Type: "pods", Session: 1, Polled: false}
	index.Follow(source)
	index.Begin(source, "")
	index.Part(source, "", []graphextract.KeyMember{{Scope: "", Name: "pod-busy", Keys: []graphhistory.Key{{Kind: link.KindAWSVPCID, Value: "sg-1", Relationship: "uses"}}}})
	index.End(source, "", true, time.Unix(1, 0))

	told := rig.a.told(t, 1)
	assert.Equal(t, []graphquery.Nudge{{Token: reads.Token, Data: true, Recording: false, Record: false, Ended: ""}}, told[:1], "the window that reads the connection is told, and the nudge says nothing but that")

	delta, err := rig.a.service.WatchNext(rig.a.ctx, reads.Token, reads.Cursor)
	require.NoError(t, err)
	require.NotNil(t, delta.Reset, "what the index says is no delta of the history: the window reads again what it follows")
	assert.Equal(t, graphquery.ResetLinks, delta.Reset.Cause)

	other, err := rig.b.service.WatchNext(rig.b.ctx, refused.Token, refused.Cursor)
	require.NoError(t, err)
	assert.Nil(t, other.Reset, "the window that the boundary refuses the connection is told nothing of its keys: its reach does not read it")
}
