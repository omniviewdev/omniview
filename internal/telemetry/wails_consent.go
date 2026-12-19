package telemetry

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sync"

	"github.com/omniviewdev/omniview/internal/telemetry/hub/identity"
	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/privacy"
)

// The first-run consent sheet (plan 01 §2.2): what the page needs to decide whether to show it, and the two ways it ends. The page
// owns the timing (10 s interactive, no other modal); the host owns what is stored, in the identity state (plan 01 §2.4).

// ConsentVersion is the consent_version of this build's catalogue. Raise it when the catalogue changes materially (a new data class,
// a new purpose, a new kind of upload) and add the line that says what changed to consentChanges.
const ConsentVersion = 1

// consentChanges says, for each consent_version above 1, what changed in that version: the one line the sheet shows to people above
// `local` who answered an older version. Version 1 is the first, so it has no line.
func consentChanges() map[int]string { return map[int]string{} }

// ConsentSheetState is what the page reads to decide whether the first-run consent sheet is due.
type ConsentSheetState struct {
	// Level is the effective level; Locked says the machine policy fixes it.
	Level  string `json:"level"`
	Locked bool   `json:"locked"`
	// PromptAllowed is false when the machine policy turns the sheet off (consentPrompt: false).
	PromptAllowed bool `json:"promptAllowed"`
	// AnsweredVersion is the consent_version the person last answered; 0 means never.
	AnsweredVersion int `json:"answeredVersion"`
	// CurrentVersion is the consent_version of this build.
	CurrentVersion int `json:"currentVersion"`
	// Changed is the one line that says what changed since AnsweredVersion; empty when there is none.
	Changed string `json:"changed"`
	// PromptedAt is when the sheet was last dismissed with "Not now", in milliseconds since the epoch; 0 means never.
	PromptedAt int64 `json:"promptedAt"`
	// PromptCount is how many times the sheet was dismissed with "Not now".
	PromptCount int `json:"promptCount"`
}

var errNoConsentStore = errors.New("this Omniview keeps no consent record")

// consentStore opens the identity store of the telemetry root once.
type consentStore struct {
	mu    sync.Mutex
	store *identity.Store
}

func (c *consentStore) get(dir string) (*identity.Store, error) {
	if dir == "" {
		return nil, errNoConsentStore
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.store != nil {
		return c.store, nil
	}
	s, err := identity.Open(dir, identity.Options{Now: nil})
	if err != nil {
		return nil, fmt.Errorf("the consent record could not be opened: %w", err)
	}
	c.store = s
	return s, nil
}

// consentPromptAllowedByPolicy reports whether the machine policy at path leaves the first-run sheet on. A missing, unreadable or
// invalid file leaves it on.
//
// Hook: the machine policy change (PR #1375) gives the policy a ConsentPrompt field; when it lands, read the field from the loaded
// policy and delete this function.
func consentPromptAllowedByPolicy(path string) bool {
	if path == "" {
		return true
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return true
	}
	var f struct {
		ConsentPrompt *bool `json:"consentPrompt"`
	}
	if json.Unmarshal(raw, &f) != nil || f.ConsentPrompt == nil {
		return true
	}
	return *f.ConsentPrompt
}

// consentSheetState builds the page's view from the recorded answer and the effective level.
func consentSheetState(c identity.Consent, level LevelState, promptAllowed bool) ConsentSheetState {
	changed := ""
	if c.Version < ConsentVersion {
		changed = consentChanges()[ConsentVersion]
	}
	var promptedAt int64
	if !c.PromptedAt.IsZero() {
		promptedAt = c.PromptedAt.UnixMilli()
	}
	return ConsentSheetState{
		Level:           level.Level,
		Locked:          level.Locked,
		PromptAllowed:   promptAllowed,
		AnsweredVersion: c.Version,
		CurrentVersion:  ConsentVersion,
		Changed:         changed,
		PromptedAt:      promptedAt,
		PromptCount:     c.PromptCount,
	}
}

// ConsentSheet returns what the page needs to decide whether to show the first-run consent sheet.
func (b *TelemetryBinding) ConsentSheet() (ConsentSheetState, error) {
	store, err := b.consent.get(b.svc.HubDir())
	if err != nil {
		return ConsentSheetState{}, err
	}
	return consentSheetState(store.Consent(), b.svc.Config().Level(), consentPromptAllowedByPolicy(privacy.MachinePolicyPath())), nil
}

// AnswerConsent records the answer given on the consent sheet. The page has already saved level as the telemetry.level setting, so
// the effective level is what the setting, the environment and the policy now decide; the record keeps that level and what decided it.
func (b *TelemetryBinding) AnswerConsent(level string) error {
	chosen := privacy.Level(level)
	if !chosen.Valid() {
		return fmt.Errorf("unknown level %q", level)
	}
	store, err := b.consent.get(b.svc.HubDir())
	if err != nil {
		return err
	}
	state := b.svc.Config().Level()
	choice := identity.Choice{Level: privacy.Level(state.Level), Source: identity.SourceUser, Version: ConsentVersion}
	switch state.Source {
	case LevelSourcePolicy:
		choice.Source = identity.SourcePolicy
	case LevelSourceEnv:
		choice.Source = identity.SourceEnv
	default:
		// The setting is the level: use the choice, not a level the host has not applied yet.
		choice.Level = chosen
	}
	_, err = store.SetConsent(choice)
	return err
}

// DismissConsent records "Not now": the sheet was shown and closed without an answer.
func (b *TelemetryBinding) DismissConsent() error {
	store, err := b.consent.get(b.svc.HubDir())
	if err != nil {
		return err
	}
	return store.MarkPrompted()
}
