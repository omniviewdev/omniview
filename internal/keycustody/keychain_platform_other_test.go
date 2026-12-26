//go:build server || ios || android || ((!darwin || !cgo) && !windows && !linux)

package keycustody

// platformCustodyKind is the kind of the custody that ForProduction returns on this platform: none. Every platform whose keystore
// this package does not drive, macOS without cgo, iOS, Android and the server build have no custody.
const platformCustodyKind = KindUnavailable
