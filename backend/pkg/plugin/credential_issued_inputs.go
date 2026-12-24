package plugin

import (
	"context"
	"errors"
	"maps"
	"slices"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/credentialhost"
	"github.com/omniviewdev/plugin-sdk/pkg/credential"
)

// The inputs of a call to an issuer. An issuer that declares inputs (credential.Issuer.Requires) reads credentials of its own plugin while
// it makes a lease: a Vault plugin that issues a Kubernetes token reads the token that it signs in to Vault with. The recipe names the
// credential of each input, and the host does the rest, for each Issue and each Renew that it asks for:
//
//  1. It reads each input itself, as the issuer will be served it (the lease source of every bind, for the issuer's plugin, with
//     Requester.Input), and gives the copy back at once. A credential that is gone, that needs a sign-in (it was rejected, or the store that
//     holds it is locked), that cannot be read, or that the input does not take, is found here, and the issuer is not asked, so that nothing
//     is made upstream that cannot be served. What is found is the failure of the attempt (credentialhost.InputError).
//  2. It caps the lease by what the inputs have left. A credential that ends is no input of a lease that outlives it: the longest lease
//     is the recipe's cap or what the shortest of them has left, whichever is less (credentialhost.InputCap), and the attempt waits for the
//     credential to be replaced when it has less left than a lease can be served for. A credential that was entered has no end.
//  3. It mints one reference for each input in the Generation of the issuer plugin's bind (credentialhost.Generation.BeginOperation), and
//     hands them to the issuer's SDK with the call, which is all that the issuer reads them through: for one Get, as the issuer calls
//     Input, which is made of the same lease source, and for no more than the call, which revokes them when it returns.
//  4. When the issuer fails with an input, which it says by the slot that it names in its failure, the lease that it was served for the
//     input is reported rejected, as a target's rejection of a lease is, so that a credential that is no good is not served again until
//     a person replaces it, and the attempt is an input that needs a sign-in, which is not parked: it is made again after a backoff, finds
//     the credential in need of attention, and goes on as it does for any, until the person replaces it, which makes the attempt at once.
//
// The issuer never learns which credential it was served, or for whom the lease is made.

// callInputs is the inputs of one call to an issuer: the operation that holds their references, which is nil for a recipe that has none,
// and the longest lease that the call may ask for.
type callInputs struct {
	op     *credentialhost.Operation
	maxTTL time.Duration
}

// sources are the references that the issuer's call carries, and none for a call that has no inputs.
func (c *callInputs) sources() []credential.SourceRef {
	if c.op == nil {
		return nil
	}
	return c.op.Sources()
}

// end revokes the references of the call. It is made when the call has returned, whatever it came to.
func (c *callInputs) end() {
	if c.op != nil {
		c.op.End()
	}
}

// begin reads the inputs of the recipe and mints their references (see above), and returns them with the cap of the call, or the failure
// of the attempt, which the cache is told as it is told any: credentialhost.ErrUnavailable for what may end, an InputError for what the
// input says. The recipe's cap is limit.
func (b issuedBackend) begin(
	ctx context.Context, process credentialProcess, declared credential.IssuerDeclaration, recipe credentialhost.Recipe, limit time.Duration,
) (*callInputs, error) {
	if len(recipe.Inputs) == 0 {
		return &callInputs{op: nil, maxTTL: limit}, nil
	}
	maxTTL, err := b.resolve(ctx, process, declared, recipe, limit)
	if err != nil {
		return nil, err
	}
	op, err := process.credentials.BeginOperation(recipe.Inputs)
	if err != nil {
		// The bind of the issuer ended meanwhile, which the cache attempts again once the plugin is bound again.
		return nil, credentialhost.ErrUnavailable
	}
	return &callInputs{op: op, maxTTL: maxTTL}, nil
}

// resolve reads each input of the recipe once, in the order of the names of the inputs, and gives back what it read. It returns the longest
// lease that the call may ask for.
func (b issuedBackend) resolve(
	ctx context.Context, process credentialProcess, declared credential.IssuerDeclaration, recipe credentialhost.Recipe, limit time.Duration,
) (time.Duration, error) {
	source := b.source()
	maxTTL := limit
	for _, name := range slices.Sorted(maps.Keys(recipe.Inputs)) {
		who := credentialhost.Requester{
			Plugin: recipe.Issuer.Plugin, Connection: "", Slot: name, Revision: 0, Bind: process.credentials.ID(), Target: nil, Input: true,
		}
		lease, err := source.Lease(ctx, who, recipe.Inputs[name])
		if err != nil {
			return 0, inputFailure(name, err)
		}
		ends, finite := lease.Expiry.ExpiresAt()
		taken := slices.ContainsFunc(declared.Requires, func(slot credential.Slot) bool {
			return slot.Name == name && slices.Contains(slot.Accepts, lease.Type)
		})
		source.Release(lease)
		switch {
		case !taken:
			// The issuer no longer takes this type of credential for the input: it is the declaration of a plugin that was updated, which
			// a recipe made for another is not served by, as one whose issuer no longer declares what it was made for is not.
			return 0, credentialhost.ErrNotConfigured
		case finite:
			var longest bool
			if maxTTL, longest = credentialhost.InputCap(maxTTL, time.Until(ends)); !longest {
				return 0, credentialhost.ErrUnavailable
			}
		}
	}
	return maxTTL, nil
}

// inputFailure is the failure of an attempt whose input could not be read: a credential that is gone, or that needs a person, is the
// input's, which the cache tells apart, and any other failure of the source is one that may end.
func inputFailure(name string, err error) error {
	switch {
	case errors.Is(err, credentialhost.ErrNotConfigured):
		return &credentialhost.InputError{Slot: name, Failure: credentialhost.InputGone}
	case errors.Is(err, credentialhost.ErrSignInRequired):
		return &credentialhost.InputError{Slot: name, Failure: credentialhost.InputSignIn}
	}
	return credentialhost.ErrUnavailable
}

// answered is what the cache is told of the issuer's answer (issuedOf), but for an issuer that fails because an input needs a person: it
// names the slot of the input in its failure (credential.FailureError), and says that the service that the credential is for refused it.
// The lease that it was served for the input is reported rejected, and the failure is the input's, which does not park the recipe. The
// report is made in the interest of the next attempts, and a failure of it, which is the store being unable to write the status, is no
// failure of this one: the credential is still ready, so that the next attempt reads it and asks the issuer, which fails with the slot
// again, and the report is made again (the source acts only on the lease that is still the current one). The cache spaces the attempts
// by its backoff, so that a credential that could not be marked is sent to the issuer once for each, and no lease is made of it. A store
// that is locked or unreadable fails the read of the input too, and the issuer is not asked.
func (c *callInputs) answered(
	ctx context.Context, declared credential.IssuerDeclaration, result credential.IssueResult, err error,
) (credentialhost.Issued, error) {
	var failure *credential.FailureError
	if err != nil && c.op != nil && errors.As(err, &failure) && failure.Kind == credential.ErrInteractionRequired && failure.Slot != "" {
		_ = c.op.Reject(ctx, failure.Slot)
		return credentialhost.Issued{}, &credentialhost.InputError{Slot: failure.Slot, Failure: credentialhost.InputSignIn}
	}
	return issuedOf(declared, result, err)
}
