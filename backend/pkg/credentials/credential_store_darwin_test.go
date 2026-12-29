//go:build darwin && !ios && cgo && !server

package credentials

import "github.com/omniviewdev/omniview/internal/keycustody"

const (
	// productionCustodyKind is the kind of the custody that a production instance gets in this build: the login keychain.
	productionCustodyKind = keycustody.KindMacOSKeychain
	// developmentStoreInProduction is the state of a store file that a development instance keyed, in a production instance of
	// this build: the keychain's kind is not the file's.
	developmentStoreInProduction = "locked-kind-mismatch"
)
