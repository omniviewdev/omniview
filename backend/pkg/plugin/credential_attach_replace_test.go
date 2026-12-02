package plugin

import (
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/credentialhost"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
)

// What the manager says an attach would do (CredentialSourcesAttachment), which the controller reads before it asks for the
// attach: a replacement of sources a client may run on is told, a set that is current is told, and everything that cannot end
// the sources of a client is told as nothing. Asking does nothing: no call to the plugin, no revision spent, no reference
// revoked.
func TestWhatAnAttachWouldDoIsReadFromTheRecordAndNothingIsDone(t *testing.T) {
	f := newAttachFixture(t, api)
	ask := func(connection string, epoch uint64) resource.CredentialAttachment {
		return f.pm.CredentialSourcesAttachment(credentialPluginID, connection, epoch)
	}

	require.Equal(t, resource.CredentialAttachmentNone, ask("c1", 0), "nothing is bound and nothing is on record")
	require.NoError(t, f.attach("c1", 0))
	require.Equal(t, resource.CredentialAttachmentNone, ask("c1", 0), "the empty set on record holds no source a client could run on")
	require.Equal(t, resource.CredentialAttachmentNone, ask("c1", 1), "and the next epoch sends the empty set over it")

	f.bind("c2", onAPI("cred-1"))
	require.Equal(t, resource.CredentialAttachmentReplaced, ask("c2", 0), "a set that binds a credential is sent where nothing is on record")
	require.NoError(t, f.attach("c2", 0))
	require.Equal(t, resource.CredentialAttachmentCurrent, ask("c2", 0), "attached under this epoch, bound as it is now")
	require.Equal(t, resource.CredentialAttachmentReplaced, ask("c2", 1), "the epoch moved: a stop, or a profile that was retired")
	f.bind("c2", onAPI("cred-2"))
	require.Equal(t, resource.CredentialAttachmentReplaced, ask("c2", 0), "bound to another credential")
	f.bind("c2", nil)
	require.Equal(t, resource.CredentialAttachmentReplaced, ask("c2", 0), "bound to none: the set on record is replaced by the empty one")
	f.bind("c2", onAPI("cred-1"))
	require.Equal(t, resource.CredentialAttachmentCurrent, ask("c2", 0), "bound as it was attached again")

	f.bind("c3", map[string]credentialhost.CredentialID{"undeclared": "cred-1"})
	require.Equal(t, resource.CredentialAttachmentNone, ask("c3", 0), "a set the SDK would refuse is refused before anything is touched, and ends nothing")

	require.Len(t, f.attached(), 2, "the plugin was told nothing by any of the questions")
	require.True(t, f.served(f.attached()[1].refs[0]), "and nothing was revoked")
	set, err := f.generation().Prepare("c4", nil)
	require.NoError(t, err)
	require.EqualValues(t, 1, set.Revision(), "no revision was spent")
}

// A plugin with no bind, one that declares no slot and one that does not declare the capability are never told that an attach
// would end the sources of a client: whatever they are asked, nothing is stopped for them.
func TestAPluginWithNoBindOrNoSlotIsNeverToldToStopAClientForItsSources(t *testing.T) {
	t.Run("no bind", func(t *testing.T) {
		pm, _, _ := newCredentialBindManager(t)
		require.Equal(t, resource.CredentialAttachmentNone, pm.CredentialSourcesAttachment("nobody", "c1", 0))
	})
	t.Run("a bind and no slot", func(t *testing.T) {
		f := newAttachFixture(t)
		f.bind("c1", onAPI("cred-1"))
		require.Equal(t, resource.CredentialAttachmentNone, f.pm.CredentialSourcesAttachment(credentialPluginID, "c1", 0))
	})
	t.Run("a bind that was retired", func(t *testing.T) {
		f := newAttachFixture(t, api)
		f.bind("c1", onAPI("cred-1"))
		require.NoError(t, f.attach("c1", 0))
		f.pm.retireCredential(credentialPluginID)
		requireStopsReturn(t, f.pm)
		require.Equal(t, resource.CredentialAttachmentNone, f.pm.CredentialSourcesAttachment(credentialPluginID, "c1", 0),
			"the attach is refused for want of a bind, and nothing is stopped for a refusal")
	})
}

// Asking what an attach would do waits for nothing the plugin's records or its controllers hold: it is a read of the holder under
// the holder's own mutex, so a start never waits on a load that is finishing or on a transaction.
func TestAskingWhatAnAttachWouldDoWaitsForNoLockButTheHolders(t *testing.T) {
	f := newAttachFixture(t, api)
	f.bind("c1", onAPI("cred-1"))
	f.pm.recordsMu.Lock()
	release := sync.OnceFunc(f.pm.recordsMu.Unlock)
	defer release()
	answer := make(chan resource.CredentialAttachment, 1)

	go func() { answer <- f.pm.CredentialSourcesAttachment(credentialPluginID, "c1", 0) }()

	require.Equal(t, resource.CredentialAttachmentReplaced, receive(t, answer, "the answer, with the records of the manager locked by somebody else"))
	release()
}
