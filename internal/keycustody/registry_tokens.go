package keycustody

import "context"

const (
	// MaxRegistryTokenSize fits the Windows Credential Manager's generic item.
	MaxRegistryTokenSize = 2048
	registryTokenService = "dev.omniview.registry-token.v1"
	registryTokenLabel   = "Omniview plugin registry token"
)

// RegistryTokenStore keeps bearer tokens directly in the system keychain.
// Accounts are opaque and bound to a configured registry by the caller.
type RegistryTokenStore interface {
	Available() bool
	Get(context.Context, string) (string, error)
	Set(context.Context, string, string) error
	Delete(context.Context, string) error
}

