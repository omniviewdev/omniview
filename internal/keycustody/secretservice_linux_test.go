//go:build linux && !android && !server

package keycustody

import (
	"os"
	"testing"
)

// The tests in this file run against a real Secret Service on the session bus. They leave items behind in its default keyring, so
// they run only where the environment says that the keyring is a throwaway: a container.
const secretServiceTestEnv = "OMNIVIEW_TEST_SECRET_SERVICE"

func requireThrowawaySecretService(t *testing.T) {
	t.Helper()
	if os.Getenv(secretServiceTestEnv) == "" {
		t.Skip("set " + secretServiceTestEnv + "=1 in a container with a throwaway Secret Service")
	}
}

func TestTheSecretServiceCustodyMeetsTheContractOfACustody(t *testing.T) {
	requireThrowawaySecretService(t)
	testCustodyContract(t, func(t *testing.T) Custody { return ForProduction(newProductionMarker(t, "feature-secretservice-test")) })
}
