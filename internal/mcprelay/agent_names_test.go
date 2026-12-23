package mcprelay

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// referringObject is an object that names secrets in each of the ways a declaration of a workload, a route and a custom resource do.
const referringObject = `{
	"apiVersion": "v1", "kind": "Item",
	"metadata": {"name": "item"},
	"spec": {
		"volumes": [
			{"name": "certs", "secret": {"secretName": "web-certs", "defaultMode": 420, "optional": false,
				"items": [{"key": "tls.crt", "path": "tls/tls.crt"}]}},
			{"name": "shared", "projected": {"sources": [{"secret": {"name": "shared-ca", "items": [{"key": "ca.crt", "path": "ca.crt"}]}}]}}
		],
		"imagePullSecrets": [{"name": "registry-login"}],
		"secrets": [{"name": "account-login"}],
		"tls": [{"hosts": ["example.test"], "secretName": "web-cert"}],
		"tokenSecretRef": {"name": "api-login", "key": "API_LOGIN"},
		"containers": [{"name": "web", "image": "web:1",
			"env": [{"name": "MODE", "value": "live"}, {"name": "DB_LOGIN", "valueFrom": {"secretKeyRef": {"name": "db-login", "key": "DB_LOGIN", "optional": true}}}],
			"envFrom": [{"secretRef": {"name": "web-env"}}]}],
		"automountServiceAccountToken": false
	}
}`

// What an agent reads of the names it can send back: a get, one changed field and an update keep every reference.
func TestAnAgentReadsTheNamesOfReferredSecretsAndSendsThemBack(t *testing.T) {
	body, err := resourcev2.JSONToValue([]byte(referringObject))
	require.NoError(t, err)
	h := newHarness(t)
	controller, source := generatedController(t)
	source.gets, source.writes = true, true
	service := &recordingService{laneService: newLaneService(t, controller), body: body, sent: make(chan resourcev2.MutationRequest, 1)}
	serveResources(h, service, service)
	for _, group := range []string{"fixture_resource_read", "fixture_resource_write"} {
		require.NoError(t, h.service.SetToolOverride(h.settingsCtx, Scope{}, group, ToolOverride{Enabled: new(true), Confirm: new(false)}))
	}
	get := findGenerated(t, laneTools(t, service, ResourceReaders{}), "route-a", opGet)
	session := h.connect(t, nil)
	call := func(tool, operation string, arguments map[string]any) *mcp.CallToolResult {
		result, callErr := session.CallTool(context.Background(), &mcp.CallToolParams{Name: tool, Arguments: map[string]any{
			"connection_id": "route-a", "operation": operation, "resource_type": get.Resource.Type, "arguments": arguments,
		}})
		require.NoError(t, callErr)
		return result
	}

	read := call("fixture_resource_read", "get", map[string]any{"reference": laneReference(get, get.Resource.Type)})
	require.False(t, read.IsError, toolTextOf(t, read))
	structured, err := json.Marshal(read.StructuredContent)
	require.NoError(t, err)
	var shown struct {
		Record struct {
			Body resourcev2.Value `json:"body"`
		} `json:"record"`
	}
	require.NoError(t, json.Unmarshal(structured, &shown), "%s", structured)
	require.NotContains(t, string(structured), "[REDACTED]")
	require.Contains(t, toolTextOf(t, read), "db-login", "the text block shows what the structured content does")

	shown.Record.Body.Map["spec"].Map["containers"].List[0].Map["image"] = resourcev2.Value{Kind: "string", String: "web:2"}
	updated := call("fixture_resource_write", "update", map[string]any{"reference": laneReference(get, get.Resource.Type), "input": shown.Record.Body})
	require.False(t, updated.IsError, toolTextOf(t, updated))
	sent := receiveRelay(t, service.sent)
	want, err := resourcev2.JSONToValue([]byte(strings.Replace(referringObject, "web:1", "web:2", 1)))
	require.NoError(t, err)
	require.Equal(t, want, sent.Input, "what is sent is what was stored, but for the change")
}

func toolTextOf(t *testing.T, result *mcp.CallToolResult) string {
	t.Helper()
	text, ok := result.Content[0].(*mcp.TextContent)
	require.True(t, ok)
	return text.Text
}

// Only a name that refers is shown: not a value beside it, not a text of another shape, nothing under metadata, and nothing
// that looks like a credential whatever its member is called.
func TestOnlyANameThatRefersIsShownUnderACredentialMember(t *testing.T) {
	hidden := map[string]string{
		"a value beside a name":             `{"secretKeyRef": {"name": "db-login", "key": "k", "value": "hidden-1"}}`,
		"a key with no name":                `{"secret": {"key": "hidden-2"}}`,
		"a text that is no name":            `{"secretName": "Hidden 3!"}`,
		"a long key of a signature":         `{"accessKeyId": "hidden-4"}`,
		"a password":                        `{"password": "hidden-5"}`,
		"a list of values":                  `{"secrets": ["hidden-6"]}`,
		"a member of a list of passwords":   `{"passwords": [{"name": "hidden-7"}]}`,
		"a token that looks like one":       `{"secretName": "ghp_hidden8abcdefghijklmnopqrstuvwxyz0123"}`,
		"a token as a key":                  `{"secretKeyRef": {"name": "db-login", "key": "ghp_hidden9abcdefghijklmnopqrstuvwxyz0123"}}`,
		"an annotation":                     `{"metadata": {"annotations": {"secretName": "hidden-10"}}}`,
		"a document in a text":              `{"copy": "{\"secretName\":\"hidden-11\",\"token\":\"hidden-12\"}", "token": {"secretName": "Hidden-13"}}`,
		"a name of no secret":               `{"credentials": {"name": "hidden-14"}}`,
		"a bare text of another credential": `{"tokenName": "hidden-17", "passwordRef": "hidden-18", "authTokenRef": "hidden-19"}`,
		"an annotation of a template":       `{"spec": {"template": {"metadata": {"annotations": {"secretName": "hidden-20"}}}}}`,
		"metadata inside a reference":       `{"secretRef": {"name": "web", "metadata": {"secretName": "hidden-21"}}}`,
		"a space with no name":              `{"secret": {"namespace": "hidden-22"}}`,
	}
	for name, document := range hidden {
		t.Run(name, func(t *testing.T) {
			reply := recordReply(t, document, false)
			require.NotContains(t, strings.ToLower(reply), "hidden-", reply)
			require.NotContains(t, reply, "ghp_", reply)
		})
	}
	t.Run("a type that is sensitive", func(t *testing.T) {
		reply := recordReply(t, `{"spec": {"secretName": "hidden-15", "secretRef": {"name": "hidden-16"}}}`, true)
		require.NotContains(t, reply, "hidden-", reply)
	})
}

// bodyShown is the body of the record that an agent gets, which must be a value of the resource model, as its JSON.
func bodyShown(t *testing.T, document string) string {
	t.Helper()
	structured, _ := recordReplyParts(t, document, false)
	var shown struct {
		Record struct {
			Body json.RawMessage `json:"body"`
		} `json:"record"`
	}
	require.NoError(t, json.Unmarshal([]byte(structured), &shown))
	var body resourcev2.Value
	require.NoError(t, json.Unmarshal(shown.Record.Body, &body), "%s", shown.Record.Body)
	return string(shown.Record.Body)
}

// Beside a name that is read, a number is hidden but for the two modes of a file.
func TestOnlyTheModesOfAReferenceAreReadAsNumbers(t *testing.T) {
	body := bodyShown(t, `{"spec": {"values": {"secret": {"name": "db-login", "password": 12345678}}},
		"volume": {"secret": {"secretName": "web", "defaultMode": 420, "size": 770077,
			"items": [{"key": "k", "path": "p", "mode": 256, "uid": 660066}]}}}`)
	for _, shown := range []string{"db-login", `"420"`, `"256"`} {
		require.Contains(t, body, shown)
	}
	for _, held := range []string{"12345678", "770077", "660066"} {
		require.NotContains(t, body, held)
	}
}

// What an agent reads can be decoded, whatever the kind of a value that is hidden in it.
func TestAHiddenNumberIsStillAValue(t *testing.T) {
	body := bodyShown(t, `{"volumes": [{"projected": {"sources": [{"serviceAccountToken": {"path": "p", "expirationSeconds": 3607}}]}}],
		"metadata": {"tokenTTL": 5503}, "password": {"rounds": 7717}}`)
	for _, held := range []string{"3607", "5503", "7717"} {
		require.NotContains(t, body, held)
	}

	answer, err := resourcev2.JSONToValue([]byte(`{"token": {"seconds": 3607}}`))
	require.NoError(t, err)
	result, err := resourceReply(sizedContext(64<<10), replyTool(opResourceAction), ResourceOperationResult{Value: &answer})
	require.NoError(t, err)
	encoded, err := json.Marshal(result.StructuredContent)
	require.NoError(t, err)
	var shown struct {
		Value resourcev2.Value `json:"value"`
	}
	require.NoError(t, json.Unmarshal(encoded, &shown), "%s", encoded)
	require.NotContains(t, string(encoded), "3607")
}

func TestAHiddenNumberInAnAnswerOfAPluginActionIsStillAValue(t *testing.T) {
	h, hub := newHubHarness(t, hubDeclared())
	enableTools(t, h, "gadgets_borrow")
	session := h.connect(t, nil)
	hub.reply = func(resourcev2.ActionRequest) resourcev2.Value {
		return resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{
			"token": {Kind: "map", Map: map[string]resourcev2.Value{"seconds": {Kind: "int64", Int: "3607"}}},
		}}
	}
	result, err := h.presenter.call(t.Context(), t, session, borrowCall("c1"), true)
	text, failed := toolText(t, result, err)
	require.False(t, failed, text)
	encoded, err := json.Marshal(result.StructuredContent)
	require.NoError(t, err)
	var shown resourcev2.Value
	require.NoError(t, json.Unmarshal(encoded, &shown), "%s", encoded)
	require.NotContains(t, string(encoded)+text, "3607")
}

// A reference says which space its object is in, and a list and a get say it alike.
func TestAReferenceKeepsTheSpaceOfWhatItNames(t *testing.T) {
	body := bodyShown(t, `{"spec": {"secretRef": {"name": "store-login", "namespace": "team-a", "key": "token"}, "note": "a<b&c"}}`)
	require.Contains(t, body, "team-a")
	require.Contains(t, body, "store-login")
}

// The exception for a name is for its place in its record: the same text elsewhere stays hidden.
func TestANameIsReadOnlyWhereItRefers(t *testing.T) {
	body := bodyShown(t, `{"metadata": {"annotations": {"secretName": "web-certs"}}, "spec": {"secretName": "web-certs"}}`)
	require.Equal(t, 1, strings.Count(body, "web-certs"), body)
}

// recordReply is the reply that an agent gets for a record with the body document, of a type that is sensitive or not.
func recordReply(t *testing.T, document string, sensitive bool) string {
	t.Helper()
	structured, text := recordReplyParts(t, document, sensitive)
	return structured + text
}

func recordReplyParts(t *testing.T, document string, sensitive bool) (string, string) {
	t.Helper()
	body, err := resourcev2.JSONToValue([]byte(document))
	require.NoError(t, err)
	record := (&recordingService{laneService: nil, body: body}).hosted()
	var descriptor resourcev2.ResourceType
	if sensitive {
		descriptor.History = &resourcev2.HistoryPolicy{Sensitive: true}
	}
	result, err := resourceReply(sizedContext(64<<10), replyTool(opGet), describeRecords(nil, descriptor, []viewdata.HostRecord{record})[0])
	require.NoError(t, err)
	require.False(t, result.IsError)
	encoded, err := json.Marshal(result.StructuredContent)
	require.NoError(t, err)
	return string(encoded), toolTextOf(t, result)
}

// A list shows the names that a get does, also when another text of the record is changed by the redaction of patterns.
func TestAListKeepsTheNamesOfARecordWithARedactedText(t *testing.T) {
	body, err := resourcev2.JSONToValue([]byte(`{"spec": {"secretName": "web-certs", "url": "https://user:hidden-30@example.test/a"}}`))
	require.NoError(t, err)
	record := (&recordingService{laneService: nil, body: body, sent: nil}).hosted()
	result, err := resourceReply(sizedContext(64<<10), replyTool("resource.Enumerate"), ResourceCollection{
		Records: describeRecords(nil, resourcev2.ResourceType{}, []viewdata.HostRecord{record}), Target: fixtureTarget(), Returned: 1,
	})
	require.NoError(t, err)
	encoded, err := json.Marshal(result.StructuredContent)
	require.NoError(t, err)
	require.Contains(t, string(encoded), "web-certs")
	require.NotContains(t, string(encoded), "hidden-30")
}

func TestAnUpdateSaysThatItReplacesTheWholeObject(t *testing.T) {
	const sentence = "An update replaces the whole object, so a field left out is removed."
	controller, source := generatedController(t)
	source.writes = true
	for _, tool := range laneTools(t, newLaneService(t, controller), ResourceReaders{}) {
		if tool.Resource.Operation != opResourceMutate {
			continue
		}
		if tool.Resource.Verb == "update" {
			require.Contains(t, tool.Description, sentence)
		} else {
			require.NotContains(t, tool.Description, sentence)
		}
	}
	for _, group := range resourceGroupTools("fixture", "Fixture") {
		if group.Group == "write" {
			require.Contains(t, group.Description, sentence)
		} else {
			require.NotContains(t, group.Description, sentence)
		}
	}
}
