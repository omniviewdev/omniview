//go:build !server && !android

package keycustody

// platformCustodyKind is the kind of the custody that ForProduction returns on this platform: the Secret Service.
const platformCustodyKind = KindLinuxSecretService
