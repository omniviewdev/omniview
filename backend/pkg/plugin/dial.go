package plugin

import (
	"context"
	"slices"
	"strings"

	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	sdk "github.com/omniviewdev/plugin-sdk/pkg/sdk"
)

// traitAnnouncement is the request metadata in which the SDK's client says which traits its host reads.
const traitAnnouncement = "omniview-resource-feature-extensions"

// The SDK's client announces every trait it can read, so taking an SDK announces its traits. This host does not act on a
// connection's former ids yet (H4 PR 4 does), and until it does they are to reach no page, agent or plugin: it does not say
// that it reads them, and a plugin then sends neither the trait nor the member.
func withholdTraits(ctx context.Context) context.Context {
	md, ok := metadata.FromOutgoingContext(ctx)
	if !ok || len(md.Get(traitAnnouncement)) == 0 {
		return ctx
	}
	md = md.Copy()
	values := md.Get(traitAnnouncement)
	for i, value := range values {
		values[i] = strings.Join(slices.DeleteFunc(strings.Split(value, ","), func(name string) bool {
			return name == string(resourcev2.FeatureConnectionFormerIDs)
		}), ",")
	}
	return metadata.NewOutgoingContext(ctx, md)
}

// hostDialOptions are the options of the host's connection to a plugin's process.
func hostDialOptions() []grpc.DialOption {
	return append(sdk.GRPCDialOptions(),
		grpc.WithChainUnaryInterceptor(func(
			ctx context.Context, method string, req, reply any, cc *grpc.ClientConn, invoker grpc.UnaryInvoker, opts ...grpc.CallOption,
		) error {
			return invoker(withholdTraits(ctx), method, req, reply, cc, opts...)
		}),
		grpc.WithChainStreamInterceptor(func(
			ctx context.Context, desc *grpc.StreamDesc, cc *grpc.ClientConn, method string, streamer grpc.Streamer, opts ...grpc.CallOption,
		) (grpc.ClientStream, error) {
			return streamer(withholdTraits(ctx), desc, cc, method, opts...)
		}))
}
