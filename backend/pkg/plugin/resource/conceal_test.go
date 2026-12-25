package resource

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/resourcecatalog"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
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
	c.walk(body, places.Paths, 0, places.Everything, false)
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

func TestAnEntryNamedForASecretCoversItsValueAndAReferenceKeepsItsNames(t *testing.T) {
	body := coveredObject(map[string]resourcev2.Value{"spec": coveredObject(map[string]resourcev2.Value{
		"env":                 coveredList(coveredObject(map[string]resourcev2.Value{"name": coveredText("DB_PASSWORD"), "value": coveredText("hunter2")}), coveredObject(map[string]resourcev2.Value{"name": coveredText("MODE"), "value": coveredText("fast")})),
		"args":                coveredList(coveredText("--token"), coveredText("x-1"), coveredText("--mode"), coveredText("fast")),
		"dsn":                 coveredText("app:hunter2@tcp(db:3306)/shop"),
		"secretName":          coveredText("web-tls"),
		"tlsSecretName":       coveredText("Not A Name"),
		"privateKeySecretRef": coveredObject(map[string]resourcev2.Value{"name": coveredText("acme-key"), "key": coveredText("tls.key"), "value": coveredText("hunter2")}),
		"secretKeyRef":        coveredObject(map[string]resourcev2.Value{"name": coveredText("a b")}),
		"secrets":             coveredObject(map[string]resourcev2.Value{"clientSecretRef": coveredObject(map[string]resourcev2.Value{"name": coveredText("oidc")})}),
	})})
	want := []string{
		"spec/args/1", "spec/dsn", "spec/env/0/value", "spec/privateKeySecretRef/value", "spec/secretKeyRef/name",
		"spec/secrets/clientSecretRef/name", "spec/tlsSecretName",
	}
	if got := concealedOf(body, resourcecatalog.WriteOnly{}); !slices.Equal(got, want) {
		t.Fatalf("concealed %q, want %q", got, want)
	}
}

func TestPairsOfOtherShapesAreCoveredAndPlainLinksAreNot(t *testing.T) {
	body := coveredObject(map[string]resourcev2.Value{"spec": coveredObject(map[string]resourcev2.Value{
		"parameters":       coveredList(coveredObject(map[string]resourcev2.Value{"name": coveredText("db.password"), "value": coveredText("hunter2")})),
		"imagePullSecrets": coveredList(coveredObject(map[string]resourcev2.Value{"name": coveredText("regcred")})),
		"otherSecrets":     coveredList(coveredObject(map[string]resourcev2.Value{"name": coveredText("a"), "data": coveredText("x")})),
		"page":             coveredText("https://example.com/orders?tab=orders"),
		"split":            coveredText("https://example.com/?a=1;token=abc"),
		"broken":           coveredText("https://example.com/?token=50%zz"),
		"hook":             coveredText("https://example.com/hook?token=abc"),
		"signed":           coveredText("https://example.com/o?X-Amz-Signature=abc"),
		"login":            coveredText("https://app:hunter2@example.com/"),
		"args":             coveredList(coveredText("--password"), coveredText("hunter2")),
	})})
	want := []string{
		"spec/args/1", "spec/broken", "spec/hook", "spec/login", "spec/otherSecrets/0/data", "spec/otherSecrets/0/name", "spec/parameters/0/value", "spec/signed", "spec/split",
	}
	if got := concealedOf(body, resourcecatalog.WriteOnly{}); !slices.Equal(got, want) {
		t.Fatalf("concealed %q, want %q", got, want)
	}
}

func TestShapesAreReadWherePasswordsAndNumbersHideThem(t *testing.T) {
	body := coveredObject(map[string]resourcev2.Value{"spec": coveredObject(map[string]resourcev2.Value{
		"at":    coveredText("app:hunter@two@tcp(db:3306)/shop"),
		"words": coveredText("app:two words@tcp(db:3306)/shop"),
		"next":  coveredText("https://example.com/?next=app%3Ahunter2%40tcp%28db%3A3306%29%2Fshop"),
		"pem":   coveredText("https://example.com/?k=-----BEGIN+PRIVATE+KEY-----"),
		"doc":   coveredText(`{"admin":"hunter2","metric":1e400}`),
		"page":  coveredText("https://example.com/?tab=orders"),
		"log":   coveredText("dial failed: no route to host@tcp(db)"),
	})})
	want := []string{"spec/at", "spec/doc", "spec/next", "spec/pem", "spec/words"}
	if got := concealedOf(body, resourcecatalog.WriteOnly{}); !slices.Equal(got, want) {
		t.Fatalf("concealed %q, want %q", got, want)
	}
}

// A page words the names a schema declares, and draws every other name, a key of a value, as it is written.
func TestDeclaredNamesAreTheSchemasOwnAndNoKeyOfAValue(t *testing.T) {
	_, schema := identitySchema(t, "p1", "c1", "instance", "native", "", `{"type":"object","properties":{`+
		`"spec":{"type":"object","properties":{"dnsNames":{"type":"array"},"values":{"type":"object","additionalProperties":{"type":"object","properties":{"repoUrl":{"type":"string"}}}},`+
		`"sources":{"type":"array","items":{"type":"object","properties":{"targetRevision":{"type":"string"}}}}}},`+
		`"data":{"type":"object","additionalProperties":{"type":"string"}},"free":{"type":"object"}}}`)
	body := coveredObject(map[string]resourcev2.Value{
		"spec": coveredObject(map[string]resourcev2.Value{
			"dnsNames": coveredList(coveredText("a")),
			"values":   coveredObject(map[string]resourcev2.Value{"camelKey": coveredObject(map[string]resourcev2.Value{"repoUrl": coveredText("u")})}),
			"sources":  coveredList(coveredObject(map[string]resourcev2.Value{"targetRevision": coveredText("HEAD")})),
		}),
		"data":         coveredObject(map[string]resourcev2.Value{"fooBar": coveredText("1")}),
		"free":         coveredObject(map[string]resourcev2.Value{"ownKey": coveredObject(map[string]resourcev2.Value{"deepKey": coveredText("2")})}),
		"unknownField": coveredText("3"),
	})
	privacy := resourcecatalog.NewPointerPrivacy(context.Background(), schema, resourcecatalog.DefaultPolicy())
	var got []string
	for _, path := range declaredNames(privacy, privacy.Root(), body, nil, nil) {
		got = append(got, strings.Join(path, "/"))
	}
	slices.Sort(got)
	want := []string{"data", "free", "spec", "spec/dnsNames", "spec/sources", "spec/sources/0/targetRevision", "spec/values", "spec/values/camelKey/repoUrl"}
	if !slices.Equal(got, want) {
		t.Fatalf("declared %q, want %q", got, want)
	}
}

// What a list draws of a custom type is covered by the same rule as its page.
func TestACredentialInAListColumnIsCovered(t *testing.T) {
	row := coveredObject(map[string]resourcev2.Value{"spec": coveredObject(map[string]resourcev2.Value{
		"connection": coveredText("postgres://admin:hunter2@db/x"), "options": coveredText("password=hunter2"), "size": coveredText("small"),
	})})
	got, err := coveredOf(row, resourcecatalog.WriteOnly{})
	require.NoError(t, err)
	var paths []string
	for _, path := range got {
		paths = append(paths, strings.Join(path, "/"))
	}
	slices.Sort(paths)
	if want := []string{"spec/connection", "spec/options"}; !slices.Equal(paths, want) {
		t.Fatalf("covered %q, want %q", paths, want)
	}
}
