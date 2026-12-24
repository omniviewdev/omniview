//go:build !linux && !darwin && !windows

package devsession

import (
	"context"

	"github.com/omniviewdev/omniview/internal/devcontract"
)

func inspectProcess(int) (string, string, error) {
	return "", "", ErrUnsupportedIdentity
}

func processStartIdentity(int) (string, error) {
	return "", ErrUnsupportedIdentity
}

func awaitProcessEnd(context.Context, int, string) error {
	return ErrUnsupportedIdentity
}

func terminateExactProcess(devcontract.ProcessIdentity) error {
	return ErrUnsupportedIdentity
}
