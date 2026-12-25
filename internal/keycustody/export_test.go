package keycustody

import "testing"

// KeychainFake is the keychain in memory of the tests of this package, for the tests of the store over the keychain custody:
// they import the store, which imports this package, so they are in the external test package.
type KeychainFake = fakeKeychain

// NewKeychainOverFake returns the keychain custody of the production instance that the marker names, over a keychain in memory.
func NewKeychainOverFake(tb testing.TB, marker ProductionMarker) (Custody, *KeychainFake) {
	tb.Helper()
	fake := newFakeKeychain()
	return NewKeychainOver(tb, marker, fake), fake
}

// NewKeychainOver returns a custody of the instance over the keychain in memory that another has used: the host after a restart.
func NewKeychainOver(tb testing.TB, marker ProductionMarker, fake *KeychainFake) Custody {
	tb.Helper()
	custody, err := newKeychain(fake, marker, newGate())
	if err != nil {
		tb.Fatalf("keycustody.NewKeychainOver: %v", err)
	}
	return custody
}

// SecretsFake is the Secret Service in memory of the tests of this package, for the tests of the store over its custody.
type SecretsFake = fakeSecrets

// NewSecretServiceOverFake returns the Secret Service custody of the production instance that the marker names, over a service
// in memory.
func NewSecretServiceOverFake(tb testing.TB, marker ProductionMarker) (Custody, *SecretsFake) {
	tb.Helper()
	fake := newFakeSecrets()
	custody, err := newKeystoreCustody(secretKeystore, fake.service(), marker, newGate())
	if err != nil {
		tb.Fatalf("keycustody.NewSecretServiceOverFake: %v", err)
	}
	return custody, fake
}
