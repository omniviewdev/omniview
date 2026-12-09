package plugin

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/credentialhost"
	"github.com/omniviewdev/plugin-sdk/pkg/credential"
)

// The values of the fields of a stored credential that its type declares to be no secret, which the form that replaces its material
// starts from (StoredCredentials.PlainFields). What matters is what is never in them: the value of a secret field, however the type
// came to say it is one.

// plainOf is PlainFields, and requires that it answers.
func (f *storedFixture) plainOf(plugin string, id credentialhost.CredentialID) map[string]string {
	f.t.Helper()
	plain, err := f.stored.PlainFields(context.Background(), plugin, id)
	require.NoError(f.t, err)
	return plain
}

// pin makes the plugin's declarations those of inventory, as the bind of a plugin that was updated does.
func (f *storedFixture) pin(plugin string, inventory credential.Inventory) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.bound[plugin] = inventory
}

func TestStoredPlainFieldsAreTheOnesTheTypeDeclaresNoSecretAndNeverASecret(t *testing.T) {
	f := newStoredFixture(t, storedPluginA)
	secret := storedSentinel + "-secret"
	cases := map[string]struct {
		id   credentialhost.CredentialID
		want map[string]string
	}{
		"a type with a secret field and two plain ones": {
			id:   f.create(storedPluginA, loginOf(storedPluginA), "a login", material(map[string]string{"user": "ada", "secret": secret, "note": "on call"})),
			want: map[string]string{"user": "ada", "note": "on call"},
		},
		"a plain field that was left empty is not there": {
			id:   f.create(storedPluginA, loginOf(storedPluginA), "a login without a note", material(map[string]string{"user": "grace", "secret": secret})),
			want: map[string]string{"user": "grace"},
		},
		"a type whose only field is a secret": {
			id:   f.create(storedPluginA, tokenOf(storedPluginA), "a token", tokenMaterial(secret)),
			want: map[string]string{},
		},
		"a canonical type": {
			id:   f.create(storedPluginA, credential.TypeBasic, "a basic", material(map[string]string{"username": "linus", "password": secret})),
			want: map[string]string{"username": "linus"},
		},
		"a type that extends a canonical one and adds a plain field": {
			id:   f.create(storedPluginA, jwtOf(storedPluginA), "a jwt", material(map[string]string{"token": secret, "audience": "api.example"})),
			want: map[string]string{"audience": "api.example"},
		},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			got := f.plainOf(storedPluginA, c.id)
			require.Equal(t, c.want, got)
			for field, value := range got {
				require.NotContains(t, value, secret, "the value of %s", field)
			}
		})
	}
}

func TestStoredPlainFieldsAreWhatTheTypeDeclaresNowAndNotWhatItDeclaredWhenTheCredentialWasMade(t *testing.T) {
	f := newStoredFixture(t, storedPluginA)
	id := f.create(storedPluginA, loginOf(storedPluginA), "a login", material(map[string]string{"user": "ada", "secret": storedSentinel, "note": "on call"}))
	require.Equal(t, map[string]string{"user": "ada", "note": "on call"}, f.plainOf(storedPluginA, id))

	// The plugin is updated, and its type declares the user a secret now: what the credential holds of it is no longer a plain value.
	later := storedInventory(storedPluginA)
	for i := range later.Types {
		if later.Types[i].ID == loginOf(storedPluginA) {
			later.Types[i].Fields[0].Secret = true
		}
	}
	f.pin(storedPluginA, later)
	require.Equal(t, "user", later.Types[1].Fields[0].Name)
	require.Equal(t, map[string]string{"note": "on call"}, f.plainOf(storedPluginA, id))

	// The type goes: nothing declares what is plain.
	f.pin(storedPluginA, credential.Inventory{})
	require.Empty(t, f.plainOf(storedPluginA, id))

	// A plugin that has no bind cannot say which fields are no secret, and nothing is read for it.
	f.unbind(storedPluginA)
	_, err := f.stored.PlainFields(context.Background(), storedPluginA, id)
	require.ErrorIs(t, err, ErrCredentialPluginNotBound)
}

func TestStoredPlainFieldsAreOfTheOwnersCredentialsThatExist(t *testing.T) {
	f := newStoredFixture(t, storedPluginA, storedPluginB)
	id := f.create(storedPluginA, loginOf(storedPluginA), "a login", material(map[string]string{"user": "ada", "secret": storedSentinel}))

	_, err := f.stored.PlainFields(context.Background(), storedPluginB, id)
	require.ErrorIs(t, err, ErrCredentialNotFound, "another plugin's credential is not found")

	require.NoError(t, f.stored.Delete(context.Background(), storedPluginA, id))
	_, err = f.stored.PlainFields(context.Background(), storedPluginA, id)
	require.ErrorIs(t, err, ErrCredentialNotFound, "a credential that was deleted is not found")
}
