//go:build darwin && !ios && cgo && !server

package keycustody

// platformCustodyKind is the kind of the custody that ForProduction returns on this platform: in a build that has cgo and is not
// the server build, macOS has the login keychain.
const platformCustodyKind = KindMacOSKeychain
