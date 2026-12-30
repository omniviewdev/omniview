//go:build !darwin

package devoutputs

import "errors"

const journalVersion = 1

func observeVolumes() func() { return func() {} }

func upgradeIdentities(scope, *journal) error {
	return errors.New("unsupported repository output journal version")
}
