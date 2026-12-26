package mcprelay

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	hostlogs "github.com/omniviewdev/omniview/backend/pkg/plugin/logs"
	sdklogs "github.com/omniviewdev/plugin-sdk/pkg/v1/logs"
)

// A credential that sits in a document, under a key that names one, is hidden whatever shape its value has: a string, an array, an object, an array of objects. The text is read as a document first,
// so that the key finds its value, and as the rule says after: flat patterns run first would change the document (an array becomes unreadable) and the key could no longer find the value.
func TestNestedCredentialValuesInTextThatIsJSONAreHidden(t *testing.T) {
	ctx := sizedContext(agentout.MaxResponseBytes)
	for name, text := range map[string]string{
		"a string":                        `{"token":"opaque"}`,
		"an array":                        `{"token":["opaque"]}`,
		"an object":                       `{"token":{"inner":"opaque"}}`,
		"an array of objects":             `{"secret":[{"a":"opaque"},{"b":["opaque"]}],"step":"build"}`,
		"deeper":                          `{"outer":{"password":{"list":["opaque",{"x":"opaque"}]}},"step":"build"}`,
		"a document with a pretty layout": "{\n  \"token\": [\n    \"opaque\"\n  ],\n  \"step\": \"build\"\n}",
	} {
		logs, err := resourceReply(ctx, replyTool("logs.CreateSession"), ResourceLogsResult{Reference: fixtureReference(), Logs: &hostlogs.HeadlessResult{Lines: []sdklogs.LogLine{{Content: text}}}})
		require.NoError(t, err, name)
		require.NotContains(t, wireTextOf(t, logs), "opaque", "a log line: "+name)

		connections, err := connectionsResult(ctx, fixtureName, []connectionListing{{ID: "c", Name: text, Description: text, Labels: map[string]any{"note": text}}})
		require.NoError(t, err, name)
		require.NotContains(t, wireTextOf(t, connections), "opaque", "a connection: "+name)
		require.Contains(t, wireTextOf(t, connections), "[REDACTED]", name+": the value is replaced")
		if strings.Contains(text, "build") {
			require.Contains(t, wireTextOf(t, connections), "build", name+": what is not a credential is kept")
		}
	}
	require.NotContains(t, label(`{"token":["opaque"]}`), "opaque", "the name of a provider's entry")
	require.NotContains(t, agentout.Description(`{"token":["opaque"]}`), "opaque", "the description of a provider's entry")
}

// A name that a refusal echoes is a string of the caller's, cut to a few bytes: its credentials are removed before it is cut, so that a cut does not leave the start of one, and it is said in quotes.
func TestAnEchoedNameIsRedactedBeforeItIsCut(t *testing.T) {
	const key = "AKIAIOSFODNN7EXAMPLE"
	require.NotContains(t, echoedName("connection "+key), "FODNN7EXAMPLE")
	require.NotContains(t, echoedName("a\u202e"+key+"\x01x"), "FODNN7EXAMPLE", "a control that delimits one")
	require.NotContains(t, echoedName("AKIAIOS\u202eFODNN7EXAMPLE"), "FODNN7EXAMPLE", "a control that splits one")
	edge := strings.Repeat("a", echoBytes-10) + key
	echoed := echoedName(edge)
	require.NotContains(t, echoed, "AKIAIOSF", "a cut through a credential leaves no start of it")
	require.LessOrEqual(t, len(echoed), echoBytes+len(`""`))
	require.Contains(t, echoedName("plain-name"), `"plain-name"`)

	// A credential that ends after the point where a cut would have been made is found: the userinfo of a URL is a credential only when its end, the @, is read.
	long := "https://user:" + strings.Repeat("p", 1100) + "@host.example/path"
	require.NotContains(t, echoedName(long), "pppppppp", "a URL whose userinfo ends past byte 1024")
	require.NotContains(t, echoedName("name "+strings.Repeat("a", 2000)+" "+long), "pppppppp", "and past byte 2000")
	// A name that is a whole JSON document is read as one.
	require.NotContains(t, echoedName(`{"token":["opaque"],"step":"build"}`), "opaque", "an array under a credential key")
	require.NotContains(t, echoedName(`{"outer":{"password":{"list":["opaque"]}}}`), "opaque", "deeper")
	require.NotContains(t, unknownConnection(t.Context(), ToolInfo{PluginID: "p"}, "x"+key), "FODNN7EXAMPLE")
}

// The text of a log line and the name, description and label of a connection are shown by the one rule of every reply: redact(canonical(redact(text))). A control character that delimits a
// credential is a word boundary as it was written; once it is cleaned the credential has letters beside it, and a pattern that needs a boundary no longer finds it. Cleaning first, as these
// two producers once did, leaves such a credential in the reply.
func TestTextThatAControlDelimitsIsRedactedInLogsAndConnections(t *testing.T) {
	shapes := []struct{ name, secret, tail string }{
		{"an AWS key", "AKIAIOSFODNN7EXAMPLE", "FODNN7EXAMPLE"},
		{"a GitHub token", "ghp_0123456789abcdefghijklmnop", "0123456789abcdef"},
		{"a JWT", "eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.abcdefghijk", "abcdefghijk"},
		{"a key and a value", "password=hunter2", "hunter2"},
		{"the userinfo of a URL", "https://user:pass@host.example/path", "pass@"},
	}
	ctx := sizedContext(agentout.MaxResponseBytes)
	for _, shape := range shapes {
		for control, c := range map[string]string{"a bidirectional control": "\u202e", "a tag character": "\U000E0041", "a control": "\x01"} {
			for place, text := range map[string]string{
				"a control after":  "head " + shape.secret + c + "x tail",
				"a control before": "word" + c + shape.secret + " tail",
				"both":             "abc" + c + shape.secret + c + "xyz",
			} {
				where := shape.name + ", " + control + ", " + place
				logs, err := resourceReply(ctx, replyTool("logs.CreateSession"), ResourceLogsResult{Reference: fixtureReference(), Logs: &hostlogs.HeadlessResult{Lines: []sdklogs.LogLine{{Content: text}}}})
				require.NoError(t, err, where)
				require.NotContains(t, wireTextOf(t, logs), shape.tail, "a log line: "+where)

				connections, err := connectionsResult(ctx, fixtureName, []connectionListing{{ID: "c", Name: text, Description: text, Labels: map[string]any{"note": text}}})
				require.NoError(t, err, where)
				require.NotContains(t, wireTextOf(t, connections), shape.tail, "a connection: "+where)

				// Enough tools that the answer is cut at the least size, so that the list of types is written.
				many := someDescriptors(3000, "d")
				many[0].ResourceType = text
				catalog, err := catalogResult(sizedContext(agentout.MinPersonBytes), fixtureName, "conn-1", askCatalog("", ""), many)
				require.NoError(t, err, where)
				answer := catalogAnswerOf(t, catalog)
				require.NotNil(t, answer.Cut, "the answer is cut, so that it lists the types: "+where)
				require.NotContains(t, wireTextOf(t, catalog), shape.tail, "a resource type: "+where)
				require.Contains(t, strings.Join(answer.Types, "\n"), "[REDACTED]", "the type that the list holds is the redacted one: "+where)
			}
		}
	}
}
