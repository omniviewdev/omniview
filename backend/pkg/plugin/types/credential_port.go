package types

import (
	"context"
	"net/url"

	"github.com/omniviewdev/plugin-sdk/pkg/credential"
)

// CredentialPort is what a built-in plugin, which runs inside the host, reads the secrets of its datasources through. The
// host makes one for each activation of the built-in, and it answers nothing once that activation has ended. A person
// binds a credential to a slot of a datasource as they bind one to a slot of a connection of a plugin process, with the
// same grant.
type CredentialPort interface {
	// Lease returns the lease of the credential that is bound to the datasource's slot, read at this call, and what gives
	// it back, which wipes it. to is the URL of the request that the credential is put on: for a datasource that is
	// tested before it is saved, whose lease the host opened for one test, one to another origin than the person was
	// asked about is given nothing. The provider takes it for one request and keeps neither the lease nor a byte of it: an
	// unbinding, a deleted credential and a removed datasource take effect at the next call. The error holds nothing of
	// the datasource or of the credential.
	Lease(ctx context.Context, datasource, slot string, to *url.URL) (lease credential.Lease, release func(), err error)
	// Forget has the host forget the bindings of a datasource, so that one made later under its id starts with none. The
	// built-in calls it before it deletes the datasource. The end of ctx does not stop it. An error says that nothing was
	// forgotten, because the activation has ended: the built-in keeps the removal pending, and repeats it on the next
	// activation's port before the id is used again.
	Forget(ctx context.Context, datasource string) error
}
