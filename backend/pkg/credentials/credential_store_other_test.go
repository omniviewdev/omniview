//go:build server || ios || android || ((!darwin || !cgo) && !windows && !linux)

package credentials

import "github.com/omniviewdev/omniview/internal/keycustody"

const (
	// productionCustodyKind is the kind of the custody that a production instance gets in this build: none. Only the desktop
	// builds of macOS (with cgo), Windows and Linux have a keystore.
	productionCustodyKind = keycustody.KindUnavailable
	// developmentStoreInProduction is the state of a store file that a development instance keyed, in a production instance of
	// this build: there is no custody to open it.
	developmentStoreInProduction = "locked-no-custody"
)
