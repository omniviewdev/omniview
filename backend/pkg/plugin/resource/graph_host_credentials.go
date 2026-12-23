package resource

import (
	"context"
	"sync"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/hostgraph"
)

// The writers of credentials and issuers (package hostgraph) read the facts that the plugin manager answers. A change has
// their topic told. A read that the facts could not answer is asked again after a wait that grows, because a locked
// keychain that opens again tells nobody.

// The waits before facts that were not known are asked for again: the first, and the most that doubling reaches.
const (
	credentialRetryFirst = hostgraph.RetryAfter
	credentialRetryMost  = 5 * time.Minute
	credentialRetryGrow  = 2
)

// hostCredentials is what the ingest holds of the source of the facts.
type hostCredentials struct {
	mu     sync.Mutex
	source CredentialFactsSource
	// wait is the last wait before a retry, and waiting says that one is under way.
	wait    time.Duration
	waiting bool
}

// SetCredentialFacts gives the writers of the host environment the facts of the credentials, has their changes list them
// again, and has them read once now. It is called once, before plugin operations begin.
func (g *GraphIngest) SetCredentialFacts(source CredentialFactsSource) {
	if g == nil {
		return
	}
	g.hostCredentials.mu.Lock()
	g.hostCredentials.source = source
	g.hostCredentials.mu.Unlock()
	source.OnCredentialChange(g.credentialsChanged)
	g.credentialsChanged()
}

// credentialsChanged tells the writers that the facts may have changed. It may be called once after the ingest has ended,
// and then nothing lists.
func (g *GraphIngest) credentialsChanged() {
	if host := g.host.Load(); host != nil {
		host.WakeTopic(hostgraph.CredentialsTopic)
	}
}

// readHostCredentials is the source of the writers: the facts as the host graph takes them. It is called from the one
// goroutine of the writers.
func (g *GraphIngest) readHostCredentials(ctx context.Context) hostgraph.Credentials {
	g.hostCredentials.mu.Lock()
	source := g.hostCredentials.source
	g.hostCredentials.mu.Unlock()
	var out hostgraph.Credentials
	if source == nil {
		return out
	}
	facts := source.CredentialFacts(ctx)
	g.retryCredentials(facts.Known)
	if !facts.Known {
		return out
	}
	out.Known, out.BoundPlugins = true, facts.BoundPlugins
	out.Credentials = make([]hostgraph.Credential, 0, len(facts.Credentials))
	for _, fact := range facts.Credentials {
		out.Credentials = append(out.Credentials, hostgraph.Credential{
			ID: fact.ID, Unreadable: fact.Unreadable, IssuerPlugin: fact.IssuerPlugin, Issuer: fact.Issuer, Inputs: fact.Inputs,
		})
	}
	for _, issuer := range facts.Issuers {
		out.Issuers = append(out.Issuers, hostgraph.Issuer{Plugin: issuer.Plugin, Issuer: issuer.Issuer})
	}
	return out
}

// retryCredentials starts one wait after facts that were not known, twice as long as the one before, and forgets the
// length once they are known.
func (g *GraphIngest) retryCredentials(known bool) {
	held := &g.hostCredentials
	held.mu.Lock()
	defer held.mu.Unlock()
	if known {
		held.wait = 0
		return
	}
	if held.waiting || g.ctx.Err() != nil {
		return
	}
	held.wait = min(max(held.wait*credentialRetryGrow, credentialRetryFirst), credentialRetryMost)
	held.waiting = true
	after := g.clock.After(held.wait)
	g.work.Add(1)
	go func() {
		defer g.work.Done()
		select {
		case <-g.ctx.Done():
		case <-after:
			held.mu.Lock()
			held.waiting = false
			held.mu.Unlock()
			g.credentialsChanged()
		}
	}()
}
