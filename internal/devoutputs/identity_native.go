//go:build !darwin

package devoutputs

import "fmt"

const journalVersion = 1

func observeVolumes() func() { return func() {} }

func upgradeIdentities(scope, *journal) error {
	return fmt.Errorf("unsupported repository output journal version")
}
