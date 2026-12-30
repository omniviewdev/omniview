//go:build !server && !android

package credentials

import "github.com/omniviewdev/omniview/internal/keycustody"

const (
	// productionCustodyKind is the kind of the custody that a production instance gets in this build.
	productionCustodyKind = keycustody.KindLinuxSecretService
	// developmentStoreInProduction is the state of a store file that a development instance keyed, in a production instance of
	// this build: a keystore never opens a store of the development custody.
	developmentStoreInProduction = "locked-kind-mismatch"
)
