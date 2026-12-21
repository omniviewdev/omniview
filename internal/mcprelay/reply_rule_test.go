package mcprelay

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	hostlogs "github.com/omniviewdev/omniview/backend/pkg/plugin/logs"
	sdklogs "github.com/omniviewdev/plugin-sdk/pkg/v1/logs"
)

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

				catalog, err := catalogResult(ctx, fixtureName, "conn-1", askCatalog("", ""), []resourceGroupDescriptor{{Name: "n", Title: "t", ResourceType: text, Operation: "resource.Get"}})
				require.NoError(t, err, where)
				require.NotContains(t, wireTextOf(t, catalog), shape.tail, "a resource type: "+where)
			}
		}
	}
}
