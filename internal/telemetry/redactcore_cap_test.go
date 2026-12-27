package telemetry

import (
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
)

// A string or an error of any length is read by the goroutine that logs: only its beginning is, cut where no credential is
// parted from what it is told by.
func TestALongTextOfALogEntryIsCutBeforeItsEnd(t *testing.T) {
	const early, atTheCut = "password=opaque1early", "Bearer opaque2atthecut"
	long := early + " " + strings.Repeat("word ", (maxRedactText-len(early)-10)/5) + atTheCut + strings.Repeat(" more", 1000)
	core, logs := observer.New(zapcore.DebugLevel)

	zap.New(NewRedactingCore(core)).Info(long, zap.String("body", long), zap.Error(errors.New(long)),
		zap.String("unbroken", strings.Repeat("x", maxRedactText+1)))

	entry := logs.All()[0]
	context := entry.ContextMap()
	for name, text := range map[string]any{"message": entry.Message, "body": context["body"], "error": context["error"]} {
		said, ok := text.(string)
		require.True(t, ok, name)
		require.LessOrEqual(t, len(said), maxRedactText+len(cutMark), name)
		require.True(t, strings.HasPrefix(said, "password=[REDACTED] word"), name)
		require.True(t, strings.HasSuffix(said, cutMark), name)
		require.NotContains(t, said, "opaque", name)
	}
	require.Equal(t, redactedTooLarge, context["unbroken"])
}

// A document that is cut is no document: what a name of a credential held would be read as text, and stay.
func TestALongTextThatOpensADocumentIsNotWritten(t *testing.T) {
	core, logs := observer.New(zapcore.DebugLevel)
	long := `{"token":["abc123opaque",` + strings.Repeat(`"word", `, maxRedactText/8+1) + `"end"]}`

	zap.New(NewRedactingCore(core)).Info("sent", zap.String("body", long), zap.String("list", " \n["+long))

	context := logs.All()[0].ContextMap()
	require.Equal(t, redactedTooLarge, context["body"])
	require.Equal(t, redactedTooLarge, context["list"])
}
