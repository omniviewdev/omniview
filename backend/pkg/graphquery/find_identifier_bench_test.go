package graphquery

import (
	"context"
	"path"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

// BenchmarkFindIdentifier is the read of the palette's identifier search, over the Ingress fixture of the history: a window pastes the identifier of the security group that two Ingresses use and that the other plugin
// lists, and the hub reads it as every kind that accepts it, across the connections the window may read. "holders" is that read, which finds the security group that holds the identifier, in the connection of the other
// plugin that the call did not name; "none" is a text that no kind accepts, which the hub answers empty at once. Run it with
//
//	go test -run '^$' -bench BenchmarkFindIdentifier -benchmem ./backend/pkg/graphquery/
func BenchmarkFindIdentifier(b *testing.B) {
	rig := newIngressRig(b)
	feedType(rig.linkSource(rig.fixture.Rules()), "aws", "a1", "securitygroups")
	rig.hub.wholePopulation = func(context.Context, string, access.Location) bool { return true }
	scope := invocation.NewScope(invocation.KindWindow)
	allowAll := invocation.AuthorizeFunc(func(invocation.Principal, string, invocation.Target) error { return nil })
	ctx, err := invocation.NewBoundary(allowAll).Admit(linkContext(b.Context(), scope), OperationFind, invocation.Target{
		Provider: "kubernetes", Connection: "k1", ResourceType: "", Object: "", Action: "", Scope: nil,
	})
	require.NoError(b, err)
	principal := scope.Principal()
	target := rig.root().Root.Target
	target.Reference = nil
	shared := path.Base(rig.fixture.SharedSecurityGroup())
	for _, leaf := range []struct {
		name, text string
		want       bool
	}{{"holders", shared, true}, {"none", "not an identifier", false}} {
		b.Run(leaf.name, func(b *testing.B) {
			request := FindRequest{Target: target, Identifier: leaf.text}
			found, findErr := rig.hub.Find(ctx, principal, request)
			require.NoError(b, findErr)
			require.Equal(b, leaf.want, len(found.Matches) > 0, "the benchmark reads the world it says: %d matches", len(found.Matches))
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				if _, findErr = rig.hub.Find(ctx, principal, request); findErr != nil {
					b.Fatal(findErr)
				}
			}
		})
	}
}
