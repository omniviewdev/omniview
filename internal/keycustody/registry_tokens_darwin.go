//go:build darwin && !ios && cgo && !server

package keycustody

// NewRegistryTokenStore uses the user's login keychain, not application state.
func NewRegistryTokenStore() RegistryTokenStore {
	return newRegistryTokens(macKeystore, systemKeychain{path: "", ui: nil, lock: nil})
}
