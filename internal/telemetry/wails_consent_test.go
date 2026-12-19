package telemetry

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/telemetry/hub/identity"
)

func TestConsentSheetReadsThePolicy(t *testing.T) {
	for name, tc := range map[string]struct {
		policy  string
		allowed bool
		locked  bool
	}{
		"no policy":           {"", true, false},
		"field absent":        {`{"telemetryLevel":"error"}`, true, false},
		"prompt on":           {`{"consentPrompt":true}`, true, false},
		"prompt off":          {`{"consentPrompt":false}`, false, false},
		"locked level":        {`{"telemetryLevel":"crash","lockLevel":true}`, true, true},
		"invalid file":        {`not json`, true, false},
		"invalid prompt type": {`{"consentPrompt":"no"}`, true, false},
	} {
		t.Run(name, func(t *testing.T) {
			cfg := DefaultConfig(false)
			if tc.policy != "" {
				p, err := ParsePolicy([]byte(tc.policy))
				if err == nil {
					cfg = cfg.WithInputs(LevelInputs{Policy: p})
				}
			}
			svc := New(cfg, "t", "c", "d", false, t.TempDir())
			got := consentSheetState(identity.Consent{}, svc.Config().Level(), svc.Policy().ConsentPrompt)
			assert.Equal(t, tc.allowed, got.PromptAllowed)
			assert.Equal(t, tc.locked, got.Locked)
		})
	}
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
