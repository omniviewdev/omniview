package telemetry

import (
	"testing"

	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
)

// The JSON of a typed field holds a control as an escape. The line that is written holds no token.
func TestATypedFieldWithAControlInACredentialIsRedacted(t *testing.T) {
	const secret = "s3cr3tvalue0123"
	type request struct{ Header string }
	for _, header := range []string{"Bea\x00rer " + secret, "Bea\x1b[31mrer " + secret, "Bea\frer " + secret} {
		core, logs := observer.New(zapcore.DebugLevel)
		zap.New(NewRedactingCore(core)).Info("sent", zap.Any("request", request{Header: header}))
		entries := logs.All()
		require.Len(t, entries, 1)
		line, err := zapcore.NewJSONEncoder(zap.NewProductionEncoderConfig()).EncodeEntry(entries[0].Entry, entries[0].Context)
		require.NoError(t, err)
		require.NotContains(t, line.String(), secret, "%q", header)
		require.Contains(t, line.String(), "[REDACTED]", "%q", header)
	}
}
