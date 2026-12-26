//go:build !server

package keycustody

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The tests in this file write to the Credential Manager of the user who runs them, and remove what they wrote, so they run only
// where the environment asks for them: the Windows job of CI, or
//
//	set OMNIVIEW_TEST_CREDENTIAL_MANAGER=1 && go test ./internal/keycustody
func requireCredentialManagerTest(t *testing.T) {
	t.Helper()
	if os.Getenv("OMNIVIEW_TEST_CREDENTIAL_MANAGER") == "" {
		t.Skip("set OMNIVIEW_TEST_CREDENTIAL_MANAGER=1 to write to and remove from this user's Credential Manager")
	}
}

// removingCustody removes the keys that a test made when the test ends.
type removingCustody struct {
	Custody
	t *testing.T
}

func (c removingCustody) Create(ctx context.Context, scope KeyID) (Key, error) {
	key, err := c.Custody.Create(ctx, scope)
	if err == nil {
		c.t.Cleanup(func() { assert.NoError(c.t, c.Delete(context.Background(), scope)) })
	}
	return key, err
}

func TestWindowsCredentialManagerMeetsTheContractOfACustody(t *testing.T) {
	requireCredentialManagerTest(t)

	testCustodyContract(t, func(t *testing.T) Custody {
		return removingCustody{Custody: ForProduction(newProductionMarker(t, "feature-ci-test")), t: t}
	})
}

func TestWindowsCredentialManagerHoldsARegistryTokenAndNoLongerAValueThanItCan(t *testing.T) {
	requireCredentialManagerTest(t)
	store := NewRegistryTokenStore()
	ctx := context.Background()
	account := "test-" + string(NewKeyID())
	t.Cleanup(func() { assert.NoError(t, store.Delete(context.Background(), account)) })
	require.NoError(t, store.Set(ctx, account, "first-token"))
	require.NoError(t, store.Set(ctx, account, "second-token"))

	err := store.Set(ctx, account, strings.Repeat("a", maxCredentialBlobSize+1))

	require.ErrorIs(t, err, ErrUnavailable)
	assert.Equal(t, errCredentialTooLarge.sentence, Advice(err))
	got, err := store.Get(ctx, account)
	require.NoError(t, err)
	assert.Equal(t, "second-token", got)
	require.NoError(t, store.Delete(ctx, account))
	_, err = store.Get(ctx, account)
	require.ErrorIs(t, err, ErrNoKey)
}
