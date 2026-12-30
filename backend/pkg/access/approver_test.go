package access_test

import (
	"bytes"
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

// goldenConfirmation is the question the consent window was shown before it moved here, with every member set.
func goldenConfirmation() access.Confirmation {
	return access.Confirmation{
		ID:             "7f1c2d3e-4a5b-4c6d-8e9f-0a1b2c3d4e5f",
		MCPName:        "relay.settings.connection-access",
		PluginID:       "fixture-plugin",
		PluginName:     "Fixture <Plugin> & Co",
		ConnectionID:   "conn-1",
		ConnectionName: "Fixture connection",
		ArgumentsJSON:  `{"large":9007199254740993,"negativeZero":-0,"exponent":1e-400,"html":"<b>&</b>","quote":"\"","unicode":"é\u2028"}`,
		RequestedAt:    time.Date(2026, time.December, 15, 6, 30, 45, 123456789, time.FixedZone("", 2*60*60)),
		Kind:           "window",
		CredentialID:   "credential-1",
		SessionID:      "session-1",
		InvocationID:   "invocation-1",
		Target: invocation.Target{
			Provider: "fixture-plugin", Connection: "conn-1", ResourceType: "widgets", Object: "widget-1", Action: "restart",
			Scope: map[string]string{"namespace": "default", "cluster": "west"},
		},
		PolicyRevision:   18446744073709551615,
		CatalogRevision:  9007199254740993,
		Stage:            "exact",
		Title:            "Restart <widget-1>?",
		Message:          "This restarts the widget & its tasks.",
		Label:            "Restart",
		Effect:           "destructive",
		ProviderDeclared: true,
		DescriptorDigest: "sha256:0123456789abcdef",
		Generation:       "generation-1",
		Incarnation:      "incarnation-1",
	}
}

// TestConfirmationEncodesAsItAlwaysHas holds the question's JSON, byte for byte. The consent window decodes it strictly, member by member,
// so a member that is renamed, retyped, reordered or encoded another way is a window that refuses every question. The bytes in testdata were
// written by the type as it was before it moved from the actions package.
func TestConfirmationEncodesAsItAlwaysHas(t *testing.T) {
	golden, err := os.ReadFile("testdata/confirmation.json")
	require.NoError(t, err)
	golden = bytes.TrimSuffix(golden, []byte("\n"))

	encoded, err := json.Marshal(goldenConfirmation())
	require.NoError(t, err)
	require.Equal(t, string(golden), string(encoded))

	var decoded access.Confirmation
	decoder := json.NewDecoder(bytes.NewReader(golden))
	decoder.DisallowUnknownFields()
	require.NoError(t, decoder.Decode(&decoded))
	require.True(t, goldenConfirmation().RequestedAt.Equal(decoded.RequestedAt))
	decoded.RequestedAt = goldenConfirmation().RequestedAt
	require.Equal(t, goldenConfirmation(), decoded)
}

// TestAnAutomationsQuestionAddsItsGrantAfterEveryOtherMember holds the one member that only a question of an automation has: it is last, so that every other member
// encodes as it always has, and it is absent when it is empty, so that every other question is the bytes of the file.
func TestAnAutomationsQuestionAddsItsGrantAfterEveryOtherMember(t *testing.T) {
	golden, err := os.ReadFile("testdata/confirmation.json")
	require.NoError(t, err)
	golden = bytes.TrimSuffix(golden, []byte("\n"))

	question := goldenConfirmation()
	question.Kind, question.GrantID = "automation", "grant-0001"
	encoded, err := json.Marshal(question)
	require.NoError(t, err)

	before, after, found := strings.Cut(strings.TrimSuffix(string(golden), "}"), `"kind":"window"`)
	require.True(t, found)
	require.Equal(t, before+`"kind":"automation"`+after+`,"grantID":"grant-0001"}`, string(encoded))
}

// TestConfirmationMembersAreTheWindowsMembers pins the members that the window requires: the ones without omitempty or omitzero are exactly
// the ones the fixture sets, in the order the window was written against. A member that may be absent is added with one of the two.
func TestConfirmationMembersAreTheWindowsMembers(t *testing.T) {
	var required []string
	kind := reflect.TypeFor[access.Confirmation]()
	for i := range kind.NumField() {
		name, options, _ := strings.Cut(kind.Field(i).Tag.Get("json"), ",")
		if name == "-" {
			continue // The host's own, which no window is told.
		}
		if !strings.Contains(options, "omitempty") && !strings.Contains(options, "omitzero") {
			required = append(required, name)
		}
	}
	var golden map[string]json.RawMessage
	raw, err := os.ReadFile("testdata/confirmation.json")
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(raw, &golden))
	require.Len(t, required, len(golden))
	for _, name := range required {
		require.Contains(t, golden, name)
	}
}
