package checks

import (
	"context"
	"encoding/json"
	"strconv"
	"testing"

	"github.com/omniviewdev/omniview/backend/pkg/resourcecatalog"
	"github.com/omniviewdev/omniview/backend/pkg/resourcecatalog/celtypes"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// podSchema is the schema of the body of a pod-like object: closed objects, a list
// of containers, and a list of container statuses.
const podSchema = `{
  "type": "object",
  "additionalProperties": false,
  "properties": {
    "metadata": {"type": "object", "additionalProperties": false, "properties": {"name": {"type": "string"}}},
    "spec": {
      "type": "object",
      "additionalProperties": false,
      "properties": {
        "replicas": {"type": "integer", "format": "int64"},
        "nodeName": {"type": "string"},
        "containers": {"type": "array", "items": {"$ref": "#/$defs/container"}}
      }
    },
    "status": {
      "type": "object",
      "additionalProperties": false,
      "properties": {
        "phase": {"type": "string"},
        "containerStatuses": {"type": "array", "items": {"$ref": "#/$defs/containerStatus"}}
      }
    }
  },
  "$defs": {
    "container": {
      "type": "object",
      "additionalProperties": false,
      "required": ["name"],
      "properties": {"name": {"type": "string"}, "image": {"type": "string"}}
    },
    "containerStatus": {
      "type": "object",
      "additionalProperties": false,
      "properties": {
        "name": {"type": "string"},
        "restartCount": {"type": "integer", "format": "int64"},
        "lastState": {
          "type": "object",
          "additionalProperties": false,
          "properties": {
            "terminated": {
              "type": "object",
              "additionalProperties": false,
              "properties": {"reason": {"type": "string"}}
            }
          }
        }
      }
    }
  }
}`

// schemaEnvironment resolves a JSON schema document through the catalog, as the
// host does, and returns the CEL environment of the type it describes.
func schemaEnvironment(t *testing.T, schemaRevision, document string) *celtypes.Environment {
	t.Helper()
	representation := resourcev2.Representation{ID: "r", Revision: "rep/1"}
	binding := resourcev2.SchemaBinding{
		State: "available", Revision: &schemaRevision, Dialect: resourcev2.DialectJSONSchema202012,
		Document: json.RawMessage(document),
	}
	resolve := func(context.Context, resourcev2.SchemaRequest) (resourcev2.SchemaBinding, error) { return binding, nil }
	catalog := resourcecatalog.NewCatalog(resourcecatalog.DefaultPolicy())
	snapshot := catalog.Observe(
		resourcecatalog.ConnectionKey{PluginID: "p", Generation: "g", Connection: "conn", Epoch: 1},
		resourcev2.Catalog{Provider: testPlugin, Revision: "c1", Types: []resourcev2.ResourceType{{
			Type: "pod", DisplayName: "pod", DefaultRepresentation: "r",
			Representations: []resourcev2.Representation{representation},
		}}},
	)
	entry, err := snapshot.Entry("pod", "r")
	if err != nil {
		t.Fatal(err)
	}
	resolution, err := entry.Resolve(context.Background(), resolve, nil)
	if err != nil {
		t.Fatal(err)
	}
	environment, err := celtypes.NewEnvironment(snapshot.Revision(), entry, resolution.Schema)
	if err != nil {
		t.Fatal(err)
	}
	return environment
}

func vString(s string) resourcev2.Value { return resourcev2.Value{Kind: "string", String: s} }
func vInt(n int) resourcev2.Value {
	return resourcev2.Value{Kind: "int64", Int: strconv.Itoa(n)}
}
func vList(v ...resourcev2.Value) resourcev2.Value { return resourcev2.Value{Kind: "list", List: v} }
func vObject(members map[string]resourcev2.Value) resourcev2.Value {
	return resourcev2.Value{Kind: "map", Map: members}
}

// podBody is the body of a pod with two containers, one of which has restarted.
func podBody(restarts int) resourcev2.Value {
	return vObject(map[string]resourcev2.Value{
		"metadata": vObject(map[string]resourcev2.Value{"name": vString("web-1")}),
		"spec": vObject(map[string]resourcev2.Value{
			"containers": vList(
				vObject(map[string]resourcev2.Value{"name": vString("app"), "image": vString("nginx")}),
				vObject(map[string]resourcev2.Value{"name": vString("sidecar")}),
			),
		}),
		"status": vObject(map[string]resourcev2.Value{
			"phase": vString("Running"),
			"containerStatuses": vList(
				vObject(map[string]resourcev2.Value{
					"name": vString("app"), "restartCount": vInt(restarts),
					"lastState": vObject(map[string]resourcev2.Value{
						"terminated": vObject(map[string]resourcev2.Value{"reason": vString("OOMKilled")}),
					}),
				}),
				vObject(map[string]resourcev2.Value{"name": vString("sidecar"), "restartCount": vInt(0)}),
			),
		}),
	})
}

// withBody gives a subject a body that always reads as value.
func withBody(subject Subject, value resourcev2.Value) Subject {
	subject.Body = func(context.Context) (resourcev2.Value, error) { return value, nil }
	return subject
}
