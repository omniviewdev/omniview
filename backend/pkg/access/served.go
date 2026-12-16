package access

import (
	"context"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

// ServedBy says which plugin serves a type in an environment, from every connection the host has open and not only from the ones a caller may read: it is how the hub names the plugin of the
// resource that a link reaches and that the caller may not read, so that the caller is told that something of that plugin and type is linked and nothing more (a stub).
//
// It answers a plugin and says nothing of a resource, a connection or a scope, and it is used for that and for nothing else: what a caller may read is [Policy.Reach]'s, and no rule of a caller,
// no switch of recording and no bound of a call narrows this answer, so a caller must never be given it for a type it asked about. The host's own source is no connection and is never one of the
// answers: what the host records of itself is not a plugin's, and a caller that may not read it is told nothing of it. It reports false for a type that no open connection observes in the
// environment, and for a call that ended.
func (p *Policy) ServedBy(ctx context.Context, environment graphhistory.Environment, typ string) (string, bool) {
	for _, key := range p.sources.Connected() {
		observation, err := p.sources.Observe(ctx, key.Plugin, key.Connection)
		if err != nil {
			if ctx.Err() != nil {
				return "", false
			}
			continue
		}
		for i := range observation.Types {
			if observation.Types[i].Type == typ && observation.Types[i].Environment == environment {
				return key.Plugin, true
			}
		}
	}
	return "", false
}
