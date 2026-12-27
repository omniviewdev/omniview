package mcprelay

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	hostlogs "github.com/omniviewdev/omniview/backend/pkg/plugin/logs"
	sdklogs "github.com/omniviewdev/plugin-sdk/pkg/v1/logs"
)

// A line says what the next one of its source holds: the word "Bearer", the name of a credential, the start of a private
// key. The lines of one source are read together, though the lines of another stand between them.
func TestALogLineIsReadAfterTheLinesOfItsSource(t *testing.T) {
	const token, password, key = "s3cr3tTOKENvalue", "pr1vatePASSWORD", "MIIEvQIBADANBgkqhkiG9w0BAQ"
	line := func(source, content string) sdklogs.LogLine {
		return sdklogs.LogLine{SourceID: source, Content: content}
	}
	lines := []sdklogs.LogLine{
		line("api", "Bearer"),
		line("db", "password:"),
		line("web", "-----BEGIN PRIVATE KEY-----"),
		line("api", token),
		line("db", "  "+password),
		line("web", key),
		line("web", key),
		line("other", "ready in 12ms"),
	}
	logs, err := resourceReply(sizedContext(agentout.MaxResponseBytes), replyTool("logs.CreateSession"),
		ResourceLogsResult{Reference: fixtureReference(), Logs: &hostlogs.HeadlessResult{Lines: lines}})
	require.NoError(t, err)
	said := wireTextOf(t, logs)
	for _, secret := range []string{token, password, key} {
		require.NotContains(t, said, secret)
	}
	require.Contains(t, said, "ready in 12ms")
	require.Equal(t, token, lines[3].Content, "the lines of the read are not changed")
}
