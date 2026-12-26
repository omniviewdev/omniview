//go:build !server

package keycustody

// platformCustodyKind is the kind of the custody that ForProduction returns on this platform: Credential Manager.
const platformCustodyKind = KindWindowsCredentialManager
