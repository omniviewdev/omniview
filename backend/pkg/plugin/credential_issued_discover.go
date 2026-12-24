package plugin

import (
	"context"
	"errors"
	"slices"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/omniviewdev/plugin-sdk/pkg/credential"
)

// The ask of an issuer for its candidates. A window asks for them to list them, and the creation of a recipe asks for them to check the
// candidate of the recipe, and an issuer that is slow, or that many callers ask at once, is not asked for each of them: the callers
// that ask the same issuer of the same bind while an ask is under way wait for its one answer, and each is given a list of its own.
// Nothing is kept once the answer is given: a caller that comes after it asks again.
//
// The ask has the host's deadline (issuedDiscoverTimeout) whatever the deadline of the caller that began it, and it is ended when the
// last caller that waits for it gives up, so that it outlives its callers by no more than the call takes to end. A caller that gives
// up is told so, with its context's error, and leaves the ask to the callers that still wait for it.
//
// What the ask ends in is told in the host's own words (discoveryFailure), read from the reason or the class that the SDK's client
// reduced it to and never from any text of the plugin's.

// discoveryKey is what an ask is of: the issuer of a plugin, as one bind of the plugin has it. An answer is only shared by callers that
// have the same bind, because Create requires that the issuer that answered is the one that is bound when it writes.
type discoveryKey struct {
	plugin     string
	issuer     string
	generation string
}

// discovery is one ask that is under way, and what the callers that wait for it wait for. candidates and err are written before done is
// closed and are read after it is; waiting is guarded by IssuedCredentials.asking.
type discovery struct {
	done       chan struct{}
	end        context.CancelFunc
	waiting    int
	candidates []credential.Candidate
	err        error
}

// boundDiscovery is the context of an ask of an issuer for its candidates: it ends when the host's deadline for the ask passes.
func boundDiscovery(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(ctx, issuedDiscoverTimeout)
}

// discover asks the issuer of the plugin's bind for the candidates that it offers, or waits for the ask of the same issuer of the same
// bind that is under way. It holds no gate. A caller whose context ends is told its error, and the ask goes on for the ones that wait;
// a caller whose context has ended already begins no ask.
func (s *IssuedCredentials) discover(
	ctx context.Context, plugin string, process credentialProcess, issuer string,
) ([]credential.Candidate, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	key := discoveryKey{plugin: plugin, issuer: issuer, generation: process.generation}
	asked := s.join(ctx, key, process.issuer)
	select {
	case <-asked.done:
		return slices.Clone(asked.candidates), asked.err
	case <-ctx.Done():
		s.leave(key, asked)
		return nil, ctx.Err()
	}
}

// join is the ask of the key that is under way, which it makes the caller wait for, or a new one that the caller begins. The ask is
// made in a goroutine of its own, with the context of the caller that began it but not its end, so that the ask is not ended with that
// caller while others wait for it.
func (s *IssuedCredentials) join(ctx context.Context, key discoveryKey, client issuerClient) *discovery {
	s.asking.Lock()
	defer s.asking.Unlock()
	asked, underway := s.asked[key]
	if !underway {
		call, end := s.bound(context.WithoutCancel(ctx))
		asked = &discovery{done: make(chan struct{}), end: end, waiting: 0, candidates: nil, err: nil}
		s.asked[key] = asked
		go s.ask(call, key, asked, client)
	}
	asked.waiting++
	return asked
}

// leave is a caller that stops waiting for the ask. The last one to leave ends the ask, and nobody can join it from then on: a caller
// that comes after begins another.
func (s *IssuedCredentials) leave(key discoveryKey, asked *discovery) {
	s.asking.Lock()
	asked.waiting--
	last := asked.waiting == 0
	if last && s.asked[key] == asked {
		delete(s.asked, key)
	}
	s.asking.Unlock()
	if last {
		asked.end()
	}
}

// ask makes the call to the issuer, and tells every caller that waits for it what it ended in.
func (s *IssuedCredentials) ask(call context.Context, key discoveryKey, asked *discovery, client issuerClient) {
	asked.candidates, asked.err = s.askIssuer(call, key, client)
	asked.end()
	s.asking.Lock()
	if s.asked[key] == asked {
		delete(s.asked, key)
	}
	s.asking.Unlock()
	close(asked.done)
}

// askIssuer is the call to the plugin, and what it ends in as the host tells it. A call that panics is a failure of the plugin that the
// host tells as one, and says so in its log, with the call, the plugin and a fixed reason and nothing of what was raised, as it does for a
// call that asks for a lease (issuedBackend.guarded): a panic is a defect of the host or of the SDK that nobody would otherwise see.
func (s *IssuedCredentials) askIssuer(call context.Context, key discoveryKey, client issuerClient) ([]credential.Candidate, error) {
	var candidates []credential.Candidate
	err := ErrCredentialIssuerFailed // what is left of a call that panicked
	func() {
		defer func() {
			if recover() != nil {
				s.records.logger.Warnw(call, issuerPanicked, "call", "discover", "pluginID", key.plugin, "reason", "panic")
			}
		}()
		candidates, err = client.Discover(call, key.issuer)
	}()
	if err == nil {
		return candidates, nil
	}
	// The host's own deadline is the host's, and so is the end of the last caller that waited, whatever the plugin's client said of it.
	if ctxErr := call.Err(); ctxErr != nil {
		return nil, ctxErr
	}
	// A plugin whose bind is gone, or is another's now, is one that is not running, whatever its client said of the call.
	if current, bound := s.processOf(key.plugin); !bound || current.generation != key.generation {
		return nil, ErrCredentialIssuerNotBound
	}
	return nil, discoveryFailure(err)
}

// discoveryFailure is the failure of the host's own words that stands for what a running plugin's discovery ended in, read from the
// reason or the class that the SDK's client reduced it to, and never from any text, as issuerFailure does for a lease:
//
//	access, a sign-in or a credential is required, or the call is   ErrCredentialIssuerAccessRequired: the plugin wants what the
//	denied or unauthenticated                                       host cannot give it while it asks for the candidates
//	not found, unimplemented                                        an IssuedCredentialError with the reason issuer: the plugin
//	                                                                does not declare the issuer
//	data loss                                                       ErrCredentialIssuerAnswerInvalid: an answer that the SDK refused,
//	                                                                in the plugin before it was sent or in the host's client after
//	                                                                it arrived (a label or a key that is too long, text that is not
//	                                                                printable, too many or too large candidates, another type): a
//	                                                                defect of the plugin. A plugin that is built with an SDK older
//	                                                                than the one that gave it this class says internal of it, and is
//	                                                                told as the next row
//	any other class                                                 ErrCredentialIssuerFailed: the plugin's own failure, or no answer
func discoveryFailure(err error) error {
	if errors.Is(err, credential.ErrAccessRequired) || errors.Is(err, credential.ErrInteractionRequired) ||
		errors.Is(err, credential.ErrCredentialRequired) {
		return ErrCredentialIssuerAccessRequired
	}
	code := status.Code(err)
	if code == codes.PermissionDenied || code == codes.Unauthenticated {
		return ErrCredentialIssuerAccessRequired
	}
	if code == codes.NotFound || code == codes.Unimplemented {
		return invalidIssued(IssuedReasonIssuer)
	}
	if code == codes.DataLoss {
		return ErrCredentialIssuerAnswerInvalid
	}
	return ErrCredentialIssuerFailed
}
