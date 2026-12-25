package resource

import (
	"slices"
	"strings"
	"testing"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"

	"github.com/omniviewdev/omniview/backend/pkg/resourcecatalog"
)

func coveredText(s string) resourcev2.Value { return resourcev2.Value{Kind: "string", String: s} }
func coveredObject(m map[string]resourcev2.Value) resourcev2.Value {
	return resourcev2.Value{Kind: "map", Map: m}
}
func coveredList(items ...resourcev2.Value) resourcev2.Value {
	return resourcev2.Value{Kind: "list", List: items}
}

func concealedOf(body resourcev2.Value, places resourcecatalog.WriteOnly) []string {
	c := concealer{found: [][]string{}, path: nil}
	c.walk(body, places.Paths, 0, places.Everything)
	out := []string{}
	for _, path := range c.found {
		out = append(out, strings.Join(path, "/"))
	}
	slices.Sort(out)
	return out
}

func TestAValueThatMayBeSecretIsCovered(t *testing.T) {
	body := coveredObject(map[string]resourcev2.Value{
		"metadata": coveredObject(map[string]resourcev2.Value{
			"name":        coveredText("orders"),
			"uid":         coveredText("f1d2d2f9-24e9-86ac-b86f-d9b3a2c1e111"),
			"annotations": coveredObject(map[string]resourcev2.Value{"example.io/applied": coveredText(`{"kind":"Database","spec":{"admin":"hunter2"}}`), "example.io/owners": coveredText(`["a","b"]`), "note": coveredText("{not JSON")}),
		}),
		"spec": coveredObject(map[string]resourcev2.Value{
			"admin":     coveredText("hunter2-marked"),
			"replicas":  {Kind: "int64", Int: "3"},
			"image":     coveredText("nginx@sha256:9f1c3a0b7e2d4c5f8a9b0c1d2e3f4a5b6c7d8e9f0a1b2c3d4e5f6a7b8c9d0e1f"),
			"apiToken":  coveredText("tok-1"),
			"usePasswd": {Kind: "bool", Bool: true},
			"tokens":    coveredList(coveredText("tok-2"), coveredText(""), resourcev2.Value{Kind: "null"}),
			"dsn":       coveredText("postgres://app:hunter2@db:5432/x"),
			"message":   coveredText(`secret "db" not found`),
			"users":     coveredList(coveredObject(map[string]resourcev2.Value{"name": coveredText("app"), "key": coveredText("k-1")})),
			"manifest":  coveredObject(map[string]resourcev2.Value{"data": coveredObject(map[string]resourcev2.Value{"tls.crt": coveredText("LS0t")})}),
			"data":      coveredList(coveredObject(map[string]resourcev2.Value{"remote": coveredText("vault/db")})),
		}),
		"data": coveredObject(map[string]resourcev2.Value{"tls.key": coveredText("LS0tLS1")}),
	})
	places := resourcecatalog.WriteOnly{Paths: [][]resourcecatalog.WriteOnlyStep{
		{{Kind: resourcecatalog.SegmentField, Name: "spec"}, {Kind: resourcecatalog.SegmentField, Name: "admin"}},
		{{Kind: resourcecatalog.SegmentField, Name: "spec"}, {Kind: resourcecatalog.SegmentField, Name: "users"}, {Kind: resourcecatalog.SegmentItem}, {Kind: resourcecatalog.SegmentField, Name: "key"}},
	}}
	want := []string{
		"data/tls.key", "metadata/annotations/example.io/applied", "spec/admin", "spec/apiToken", "spec/dsn",
		"spec/manifest/data/tls.crt", "spec/tokens/0", "spec/users/0/key",
	}
	if got := concealedOf(body, places); !slices.Equal(got, want) {
		t.Fatalf("concealed %q, want %q", got, want)
	}
}

func TestEveryValueIsCoveredWhereThePlacesCannotBeListed(t *testing.T) {
	body := coveredObject(map[string]resourcev2.Value{"spec": coveredObject(map[string]resourcev2.Value{"host": coveredText("db"), "tls": {Kind: "bool", Bool: true}})})
	if got := concealedOf(body, resourcecatalog.WriteOnly{Everything: true}); !slices.Equal(got, []string{"spec/host"}) {
		t.Fatalf("concealed %q", got)
	}
}
