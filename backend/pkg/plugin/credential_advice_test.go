package plugin

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/internal/keycustody"
)

// advisedError is a failure of a custody that says what is missing, as those of the Windows and Secret Service keystores do.
type advisedError struct {
	is       error
	sentence string
}

func (e advisedError) Error() string  { return e.is.Error() }
func (e advisedError) Unwrap() error  { return e.is }
func (e advisedError) Advice() string { return e.sentence }

// keylessCustody is a custody that cannot make a key: a first save meets it.
type keylessCustody struct {
	keycustody.Custody
	failure error
}

func (c keylessCustody) Create(context.Context, keycustody.KeyID) (keycustody.Key, error) {
	return keycustody.Key{}, c.failure
}

func TestARefusedSaveSaysWhatTheKeystoreSaysIsMissing(t *testing.T) {
	for _, row := range []struct {
		failure error
		code    string
	}{
		{advisedError{is: keycustody.ErrUnavailable, sentence: "Start a keyring."}, "CREDENTIAL_NO_KEYCHAIN"},
		{advisedError{is: keycustody.ErrLocked, sentence: "Unlock your keyring."}, "CREDENTIAL_KEYCHAIN_LOCKED"},
	} {
		f := newStoredFixture(t, storedPluginA)
		f.custody = keylessCustody{Custody: f.custody, failure: row.failure}
		f.start()

		_, err := f.stored.Create(context.Background(),
			NewCredential{Type: tokenOf(storedPluginA), Label: "a token", Material: tokenMaterial("secret-one")})

		var app *apperror.AppError
		require.ErrorAs(t, frontendError(err), &app)
		assert.Equal(t, row.code, app.Code)
		assert.Equal(t, keycustody.Advice(row.failure), app.Detail)
	}
}

// The panel of the Credentials page is drawn from the status, and says what the keystore says, and not only the reason.
func TestTheStatusOfAStoreThatCannotBeReadSaysWhatTheKeystoreSaysIsMissing(t *testing.T) {
	f := newStoredFixture(t, storedPluginA)
	f.createToken(storedPluginA, "secret-one")
	f.flaky.fail(advisedError{is: keycustody.ErrNoKey, sentence: "Start the earlier keyring."})
	f.start()

	status, _, ok := f.records.status(context.Background())

	require.True(t, ok)
	assert.Equal(t, StoredReasonKeyMissing, status.Reason)
	assert.Equal(t, "Start the earlier keyring.", status.Advice)
}
