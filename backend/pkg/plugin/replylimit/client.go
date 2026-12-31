// Package replylimit is the host's client of a plugin's resources, which lets a caller bound the bytes of the reply to one exact Get.
package replylimit

import (
	"context"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	resourceplugin "github.com/omniviewdev/plugin-sdk/pkg/resource/v2/plugin"
	resourcepb "github.com/omniviewdev/plugin-sdk/proto/resource/v2"
)

// maxGetReplyBytes is the most that any caller may reserve for one reply.
const maxGetReplyBytes = 2 << 20

// NewClient is the published SDK client of a plugin's resources over a connection that holds a Get to the limit its context reserves.
func NewClient(conn grpc.ClientConnInterface) *resourceplugin.Client {
	client := resourceplugin.NewClient(getLimitConn{conn})
	// What this host does with the features that ask something of it. Add one here only with the code that does it.
	client.Announce(
		resourcev2.FeatureActivityRun,     // The actions host takes the run out of every event before it records or passes one on: see splitRun there.
		resourcev2.FeatureActionFormHints, // A window reads the titles, the defaults and the read of an action's form.
		resourcev2.FeatureActionPlan,      // The actions host plans what accepts chosen objects, asks and writes: see RunPlanned there.
		resourcev2.FeatureConnectionTarget,
		// Started by the host only after its sign-in was proven good, and told to no window: see connection_life_signin_once.go.
		resourcev2.FeatureConnectionUnpromptedSignIn,
	)
	return client
}

type getLimitKey struct{}

// With spends a caller-reserved wire byte limit on an exact resource Get. Ordinary Get calls, catalog discovery and
// other RPCs are unaffected. A limit inside another is never wider than it.
func With(ctx context.Context, maxBytes int) context.Context {
	if previous, ok := Of(ctx); ok {
		maxBytes = min(maxBytes, previous)
	}
	return context.WithValue(ctx, getLimitKey{}, min(maxBytes, maxGetReplyBytes))
}

// Of reports the wire byte limit [With] reserved for the exact resource Get that ctx makes. The transport enforces
// it; a replacement transport in a test may enforce it the same way.
func Of(ctx context.Context) (int, bool) {
	limit, ok := ctx.Value(getLimitKey{}).(int)
	return limit, ok
}

type getLimitConn struct{ grpc.ClientConnInterface }

func (c getLimitConn) Invoke(ctx context.Context, method string, args, reply any, opts ...grpc.CallOption) error {
	if limit, ok := Of(ctx); ok && method == resourcepb.ResourceProvider_Call_FullMethodName {
		if req, isRequest := args.(*resourcepb.Request); isRequest && req.GetGet() != nil {
			if limit <= 0 {
				return status.Error(codes.ResourceExhausted, "No resource reply budget.")
			}
			opts = append(opts, grpc.MaxCallRecvMsgSize(limit)) // after the SDK-wide limit
		}
	}
	return c.ClientConnInterface.Invoke(ctx, method, args, reply, opts...)
}
