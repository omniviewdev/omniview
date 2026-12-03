package plugin

import (
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/credentialstore"
)

// What a start is attached is what its connection is bound to when the start asks for it, and never what the plugin's records said
// when a read of them began: a read that a replacement overtook does not put the table back. The first start of a run reads the
// plugin's records, and the read is held after it has the record of the connection and before the table has it, which is where a
// replacement of the binding, or of the credential, can complete.

// holdFirstReadOfBindingRecord holds the first read of the record of the connection's bindings after it has the record, and closes the
// channel that it returns when it is held. The function that it returns lets it go.
func holdFirstReadOfBindingRecord(c *bindingChain, connection string) (<-chan struct{}, func()) {
	record := bindingRecordID(credentialPluginID, connection)
	reached, free := make(chan struct{}), make(chan struct{})
	var once, freed sync.Once
	c.hooks().hooks(func(id string, next func() (credentialstore.Record, error)) (credentialstore.Record, error) {
		got, err := next()
		held := false
		if id == record {
			once.Do(func() { held = true })
		}
		if held {
			close(reached)
			<-free
		}
		return got, err
	}, nil)
	release := func() { freed.Do(func() { close(free) }) }
	c.t.Cleanup(release)
	return reached, release
}

// A replacement of the binding completes while the read of the first start of the run is held: the start is attached the credential
// that the replacement bound, whose lease the plugin reads, and so is the start after it. The linearisation point of the replacement is
// the moment its table is made, under the registration of the connection: a start that is registered after it is attached the new
// credential, and a read of the records that began before it does not put the old one back.
func TestAStartIsAttachedTheCredentialItsConnectionIsBoundToNowAndNotTheOneThatAReadSawBeforeItWasReplaced(t *testing.T) {
	c := newLoadedBindingChain(t, true)
	one, two := c.enter("secret-1"), c.enter("secret-2")
	c.set("conn-1", one)
	n := c.restart() // A new run of the host: the table is not read.
	reached, free := holdFirstReadOfBindingRecord(n, "conn-1")
	started := make(chan error, 1)
	go func() { started <- n.start("conn-1") }()
	receive(t, reached, "the read of the first start to be held, with the record that binds the first credential")

	outcome, err := n.pm.SetCredentialBinding(n.hostContext(), credentialPluginID, "conn-1", api, two, BindingApplyAtNextStart)

	require.NoError(t, err, "the replacement completes while the read is held")
	require.Equal(t, BindingSavedForNextStart, outcome.Applied)
	require.Equal(t, n.boundTo("conn-1", two), n.bindings("conn-1"))
	free()
	require.NoError(t, receive(t, started, "the start"))
	attached := n.observer.attaches()
	require.Len(t, attached, 1)
	require.Equal(t, "ok:1:"+digestOf("secret-2"), n.check("conn-1"), "the start is attached the credential that replaced the first")
	require.Equal(t, n.boundTo("conn-1", two), n.bindings("conn-1"))

	require.NoError(t, n.stop("conn-1"))
	require.NoError(t, n.start("conn-1"))
	require.Equal(t, "ok:1:"+digestOf("secret-2"), n.check("conn-1"), "and so is the start after it: the table did not go back to the first")
}

// A credential whose material is replaced while the read is held is the credential that the start attaches, and the plugin reads it at
// its current revision, whatever the read saw: a lease is made from the record when the plugin asks for it. The linearisation point of
// the replacement is the store's write of the record.
func TestAStartIsAttachedACredentialAtTheRevisionItHasWhenThePluginReadsItWhateverAReadSawBeforeItWasReplaced(t *testing.T) {
	c := newLoadedBindingChain(t, true)
	one := c.enter("secret-1")
	c.set("conn-1", one)
	n := c.restart()
	reached, free := holdFirstReadOfBindingRecord(n, "conn-1")
	started := make(chan error, 1)
	go func() { started <- n.start("conn-1") }()
	receive(t, reached, "the read of the first start to be held")

	revision, err := n.pm.StoredCredentials().Replace(n.hostContext(), credentialPluginID, one, tokenMaterial("secret-1-replaced"))

	require.NoError(t, err, "the replacement completes while the read is held")
	require.EqualValues(t, 2, revision)
	free()
	require.NoError(t, receive(t, started, "the start"))
	require.Equal(t, "ok:2:"+digestOf("secret-1-replaced"), n.check("conn-1"), "the client reads the material that replaced the first, at its revision")
}
