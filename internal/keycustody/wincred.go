package keycustody

import "context"

// The statuses of Windows Credential Manager: the error numbers of Win32 (winerror.h) that the custody tells apart, and one of its
// own for a value that does not fit. Every other number means that Credential Manager could not be asked.
const (
	winSuccess            int32 = 0
	winAccessDenied       int32 = 5
	winNotFound           int32 = 1168
	winAlreadyExists      int32 = 183
	winNoSuchLogonSession int32 = 1312
	winBlobTooLarge       int32 = -1
)

// maxCredentialBlobSize is CRED_MAX_CREDENTIAL_BLOB_SIZE, the most that a generic credential holds.
const maxCredentialBlobSize = 5 * 512

var (
	errCredentialManagerSession = &cause{is: ErrUnavailable, sentence: "This Windows logon session has no Credential Manager, so " +
		"credentials cannot be read or saved. Sign in to Windows directly, not through a service or a network logon, and start " +
		"Omniview there."}
	errCredentialManagerDenied = &cause{is: ErrLocked, sentence: "Windows denied access to Credential Manager, so credentials " +
		"cannot be read or saved. Check the Windows policy for stored credentials, then try again."}
	errCredentialManagerFailed = &cause{is: ErrUnavailable, sentence: "Windows Credential Manager did not do what was asked, so " +
		"credentials cannot be read or saved. Check that the Credential Manager service is running, then try again."}
	errCredentialTooLarge = &cause{is: ErrUnavailable, sentence: "The value is longer than the 2,560 bytes that Windows " +
		"Credential Manager holds, so nothing was saved."}
)

var windowsKeystore = keystore{kind: KindWindowsCredentialManager, classify: classifyWindows, noAnswer: 0, dismissed: 0} //nolint:gochecknoglobals // Immutable.

// classifyWindows is classify for the statuses of Credential Manager.
func classifyWindows(operation keychainOperation, status int32) error {
	switch {
	case status == winSuccess, status == winNotFound && operation == operationDelete:
		return nil
	case status == winNotFound && operation == operationOpen:
		return ErrNoKey
	case status == winAlreadyExists && operation == operationCreate:
		return ErrKeyExists
	case status == winNoSuchLogonSession:
		return errCredentialManagerSession
	case status == winAccessDenied:
		return errCredentialManagerDenied
	case status == winBlobTooLarge:
		return errCredentialTooLarge
	default:
		return errCredentialManagerFailed
	}
}

// credentialAPI is the three calls of Credential Manager on a generic credential of the current user, named by its target. Each
// answers the Win32 error number, 0 for success.
type credentialAPI interface {
	// readCredential copies the blob of the credential into the buffer, as much of it as the buffer holds, and answers the length
	// that the blob has.
	readCredential(target string, buffer []byte) (length int, status int32)
	// writeCredential makes the credential, in place of one of the target if there is one.
	writeCredential(target, comment string, blob []byte) int32
	deleteCredential(target string) int32
	// exclusively runs fn while no other process of the user's logon session runs one.
	exclusively(fn func() int32) int32
}

// credentialManager is the keychainAPI over Credential Manager. It never asks a person anything, so interactive is not looked at.
type credentialManager struct{ api credentialAPI }

var _ replaceableKeychain = credentialManager{api: nil}

func targetOf(item keychainItem) string { return item.service + "/" + item.account }

// add makes the credential only if there is none of the target. Credential Manager has no add that refuses a target that is taken,
// so the look and the write are two calls, which no other process is let in between: two copies of one state root can name one
// KeyID.
func (c credentialManager) add(ctx context.Context, item keychainItem, secret []byte, interactive bool) int32 {
	if len(secret) > maxCredentialBlobSize {
		return winBlobTooLarge
	}
	return c.api.exclusively(func() int32 {
		switch _, status := c.api.readCredential(targetOf(item), nil); status {
		case winSuccess:
			return winAlreadyExists
		case winNotFound:
			return c.replace(ctx, item, secret, interactive)
		default:
			return status
		}
	})
}

func (c credentialManager) replace(_ context.Context, item keychainItem, secret []byte, _ bool) int32 {
	if len(secret) > maxCredentialBlobSize {
		return winBlobTooLarge
	}
	return c.api.writeCredential(targetOf(item), item.label, secret)
}

func (c credentialManager) read(_ context.Context, item keychainItem, buffer []byte, _ bool) (int, int32) {
	return c.api.readCredential(targetOf(item), buffer)
}

func (c credentialManager) remove(_ context.Context, item keychainItem, _ bool) int32 {
	return c.api.deleteCredential(targetOf(item))
}
