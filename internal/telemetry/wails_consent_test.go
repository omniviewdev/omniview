package telemetry

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/telemetry/hub/identity"
)

func TestConsentPromptAllowedByPolicy(t *testing.T) {
	dir := t.TempDir()
	write := func(body string) string {
		p := filepath.Join(dir, "policy.json")
		require.NoError(t, os.WriteFile(p, []byte(body), 0o600))
		return p
	}
	assert.True(t, consentPromptAllowedByPolicy(""), "no policy path")
	assert.True(t, consentPromptAllowedByPolicy(filepath.Join(dir, "missing.json")), "no policy file")
	assert.True(t, consentPromptAllowedByPolicy(write(`{"telemetryLevel":"error"}`)), "policy without the field")
	assert.True(t, consentPromptAllowedByPolicy(write(`{"consentPrompt":true}`)))
	assert.False(t, consentPromptAllowedByPolicy(write(`{"consentPrompt":false}`)))
	assert.True(t, consentPromptAllowedByPolicy(write(`not json`)), "an invalid policy is ignored, as the level policy is")
}

func TestConsentSheetState(t *testing.T) {
	prompted := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	got := consentSheetState(
		identity.Consent{Version: 0, PromptedAt: prompted, PromptCount: 1},
		LevelState{Level: "local", Locked: false, Source: LevelSourceSettings},
		true,
	)
	assert.Equal(t, ConsentSheetState{
		Level: "local", Locked: false, PromptAllowed: true,
		AnsweredVersion: 0, CurrentVersion: ConsentVersion, Changed: "",
		PromptedAt: prompted.UnixMilli(), PromptCount: 1,
	}, got)

	fresh := consentSheetState(identity.Consent{}, LevelState{Level: "local"}, false)
	assert.Zero(t, fresh.PromptedAt, "never prompted")
	assert.False(t, fresh.PromptAllowed)
}

func TestConsentChangesCoverEveryVersion(t *testing.T) {
	for v := 2; v <= ConsentVersion; v++ {
		assert.NotEmpty(t, consentChanges()[v], "consent version %d needs a line that says what changed", v)
	}
}
