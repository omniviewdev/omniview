package mcprelay

import (
	"encoding/base64"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	"github.com/omniviewdev/omniview/backend/pkg/agentout/agentouttest"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// A Helm release that the "configmap" storage driver keeps in a ConfigMap is compressed: an agent reads its ConfigMap, and
// no part of the release, through every read and write that answers a record or a value.
func TestAHelmReleaseInAConfigMapDoesNotLeaveForAnAgent(t *testing.T) {
	blob := agentouttest.HelmRelease(`{"name":"web","manifest":"kind: Secret\ndata:\n  password: aGVsZC1wYXNzd29yZA==","config":{"size":3}}`)
	double := base64.StdEncoding.EncodeToString([]byte(blob))
	document, err := json.Marshal(map[string]any{
		"apiVersion": "v1", "kind": "ConfigMap",
		"metadata": map[string]any{"name": "sh.helm.release.v1.web.v1", "labels": map[string]any{"owner": "helm"}},
		"data": map[string]any{
			"release": blob, "again": double,
			"values": "release: |\n" + agentouttest.Wrap(blob, 40, "    ") + "\nkind: x",
			"cut":    blob[:64],
		},
		"spec": map[string]any{"secretName": "web-tls"},
	})
	require.NoError(t, err)
	body, err := resourcev2.JSONToValue(document)
	require.NoError(t, err)

	controller, source := generatedController(t)
	source.gets, source.writes, source.actions = true, true, true
	source.actionDescriptors = append(source.actionDescriptors, groupChangeDescriptor())
	service := &recordingService{laneService: newLaneService(t, controller), body: body, sent: nil}
	tools := laneTools(t, service, ResourceReaders{})
	query := map[string]any{"kind": "map", "value": map[string]any{"selector": map[string]any{"kind": "string", "value": "x"}}}
	for _, tc := range []struct {
		operation string
		record    bool
		args      func(ToolInfo) map[string]any
	}{
		{operation: opGet, record: true, args: func(tool ToolInfo) map[string]any {
			return map[string]any{"reference": laneReference(tool, tool.Resource.Type)}
		}},
		{operation: "resource.Enumerate", record: true, args: func(ToolInfo) map[string]any { return map[string]any{"limit": 1} }},
		{operation: "resource.NativeQuery", record: true, args: func(ToolInfo) map[string]any { return map[string]any{"limit": 1, "query": query} }},
		{operation: opResourceMutate, record: true, args: func(tool ToolInfo) map[string]any {
			return map[string]any{"reference": laneReference(tool, tool.Resource.Type), "input": map[string]any{"kind": "map", "value": map[string]any{}}}
		}},
		{operation: opResourceAction, record: false, args: func(ToolInfo) map[string]any {
			return map[string]any{"input": map[string]any{"kind": "map", "value": map[string]any{"label": map[string]any{"kind": "string", "value": "x"}}}}
		}},
	} {
		tool := findGenerated(t, tools, "route-a", tc.operation)
		value, callErr := laneCall(t, service, tool, tc.args(tool))
		require.NoError(t, callErr, tc.operation)
		result, replyErr := resourceReply(sizedContext(256<<10), tool, value)
		require.NoError(t, replyErr, tc.operation)
		require.False(t, result.IsError, tc.operation)
		structured, marshalErr := json.Marshal(result.StructuredContent)
		require.NoError(t, marshalErr)
		reply := string(structured) + toolTextOf(t, result)
		require.Contains(t, reply, "sh.helm.release.v1.web.v1", tc.operation)
		require.Contains(t, reply, agentout.Redacted, tc.operation)
		for _, held := range []string{blob[:40], blob[40:80], double[:40]} {
			require.NotContains(t, reply, held, tc.operation)
		}
		if tc.record {
			require.Contains(t, reply, "web-tls", "%s: a name that refers to a secret is still read beside compressed data", tc.operation)
		}
	}
}
