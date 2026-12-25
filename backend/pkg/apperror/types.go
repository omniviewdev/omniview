package apperror

// Error type URI constants used across Go and TypeScript.
const (
	// Plugin errors.
	TypePluginNotFound                = "omniview:plugin/not-found"
	TypePluginNotLoaded               = "omniview:plugin/not-loaded"
	TypePluginAlreadyLoaded           = "omniview:plugin/already-loaded"
	TypePluginInstallFailed           = "omniview:plugin/install-failed"
	TypePluginLoadFailed              = "omniview:plugin/load-failed"
	TypePluginBuildFailed             = "omniview:plugin/build-failed"
	TypePluginCommittedCleanupPending = "omniview:plugin/committed-cleanup-pending"
	TypePluginCommitUncertain         = "omniview:plugin/commit-uncertain"
	TypePluginSelectionChanged        = "omniview:plugin/selection-changed"
	TypePluginVerificationFailed      = "omniview:plugin/verification-failed"
	TypePluginThemeConsentMismatch    = "omniview:plugin/theme-consent-mismatch"
	TypePluginOwnerUpdateNeeded       = "omniview:plugin/owner-update-needed"
	TypePluginNeedsNewerOmniview      = "omniview:plugin/needs-newer-omniview"
	TypePluginIncompatible            = "omniview:plugin/incompatible"

	// Settings errors.
	TypeSettingsMissingConfig = "omniview:settings/missing-config"
	TypeSettingsInvalidConfig = "omniview:settings/invalid-config"

	// Resource errors.
	TypeResourceNotFound            = "omniview:resource/not-found"
	TypeResourceForbidden           = "omniview:resource/forbidden"
	TypeResourceUnauthorized        = "omniview:resource/unauthorized"
	TypeResourceConflict            = "omniview:resource/conflict"
	TypeResourceTimeout             = "omniview:resource/timeout"
	TypeResourceLimit               = "omniview:resource/limit"
	TypeResourceContinuationExpired = "omniview:resource/continuation-expired"
	TypeResourceResetRequired       = "omniview:resource/reset-required"
	TypeResourcePartial             = "omniview:resource/partial"
	TypeResourceProvider            = "omniview:resource/provider-error"

	// Connection errors.
	TypeConnectionNotFound = "omniview:connection/not-found"
	TypeConnectionFailed   = "omniview:connection/failed"

	// Session errors.
	TypeSessionNotFound = "omniview:session/not-found"
	TypeSessionFailed   = "omniview:session/failed"

	// Credential errors.
	TypeCredentialStoreUnavailable = "omniview:credential/store-unavailable" //nolint:gosec // G101: the name of an error class, not a credential.

	// Action errors.
	TypeActionDeclined = "omniview:action/declined"

	// General errors.
	TypeCancelled      = "omniview:cancelled"
	TypeInternal       = "omniview:internal"
	TypeValidation     = "omniview:validation"
	TypeNotImplemented = "omniview:not-implemented"
)
