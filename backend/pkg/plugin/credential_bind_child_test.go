package plugin

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"testing"

	goplugin "github.com/hashicorp/go-plugin"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	"github.com/omniviewdev/plugin-sdk/pkg/credential"
	"github.com/omniviewdev/plugin-sdk/pkg/credential/protocol"
	"github.com/omniviewdev/plugin-sdk/pkg/sdk"
	lc "github.com/omniviewdev/plugin-sdk/pkg/v1/lifecycle"
	pb "github.com/omniviewdev/plugin-sdk/proto/v1/credential"
)

// The plugin of the credential bind tests (credential_bind_test.go): a real process (the test binary) that serves the
// credential capability. Most modes serve it through the SDK's own serve path, as a plugin built on the SDK does; the
// modes that misbehave speak the credential wire by hand, as a plugin that does not use the SDK may, because the SDK
// never lets the text of an error out of a plugin and the host must not rely on that.

const (
	// credentialChildEnv is the mode of the child, and the child does nothing when it is not set.
	credentialChildEnv = "OMNIVIEW_CREDENTIAL_TEST_CHILD"
	// credentialChildBinary names the test binary the plugin's executable runs.
	credentialChildBinary = "OMNIVIEW_CREDENTIAL_TEST_BINARY"
	// credentialChildPIDEnv names the file the child appends its process id to, a line each.
	credentialChildPIDEnv = "OMNIVIEW_CREDENTIAL_TEST_PID_FILE"
	// credentialChildHeardEnv names the file the child that speaks the wire by hand appends the requests it receives to,
	// a line each.
	credentialChildHeardEnv = "OMNIVIEW_CREDENTIAL_TEST_HEARD_FILE"
	// credentialChildResultEnv names the file the consumer child appends what each command it was given came to, a line
	// each (credential_registry_child_test.go).
	credentialChildResultEnv = "OMNIVIEW_CREDENTIAL_TEST_RESULT_FILE"
	// credentialChildCreatedEnv names the file the consumer child appends each client it creates to, a line each: the
	// connection and what the slot's source was when the client was created, which is what the plugin saw of the start.
	credentialChildCreatedEnv = "OMNIVIEW_CREDENTIAL_TEST_CREATED_FILE"

	// credentialCanary is what a plugin that wants it known writes into the error of a credential call. Nothing of it
	// may reach the host's record of the failure, its events or its logs.
	credentialCanary = "the-plugin-wrote-this-sentence"

	// The plugin serves the credential capability through the SDK and answers everything.
	credentialModeSDK = "sdk"
	// credentialModeClosed is that plugin, with its own binding closed before it serves: it refuses every bind, as the
	// SDK does once it has bound or has given up on binding.
	credentialModeClosed = "closed"
	// credentialModeWrongVersion answers the bind with another version than the one the host offered.
	credentialModeWrongVersion = "wrong-version"
	// credentialModeBindError answers the bind with an error that carries credentialCanary.
	credentialModeBindError = "bind-error"
	// credentialModeNegotiateError answers the negotiation with an error that carries credentialCanary.
	credentialModeNegotiateError = "negotiate-error"
	// credentialModeForeignDeclarations declares a type of another plugin's namespace.
	credentialModeForeignDeclarations = "foreign-declarations"
	// credentialModeReservedIssuer declares, by hand, an issuer under the name that the host reserves to the credentials that
	// users enter by hand. The SDK refuses to register an issuer of that name, so the plugin is one that does not go through
	// the SDK: the host's check stands on its own.
	credentialModeReservedIssuer = "reserved-issuer"
	// credentialModeStall never answers the bind.
	credentialModeStall = "stall"
	// credentialModeUndeclared serves the credential service and advertises it in its lifecycle: the plugin of a manifest
	// that does not declare the capability, which the host must ask nothing of.
	credentialModeUndeclared = "undeclared"
	// credentialModePlain serves the lifecycle every plugin has and nothing else, and writes down every call the host
	// makes to it, to a service it serves and to one it does not. It does not serve the credential capability.
	credentialModePlain = "plain"
	// credentialModeNoLifecycle serves no lifecycle either, and writes down every call the host makes to it all the same.
	credentialModeNoLifecycle = "no-lifecycle"
	// credentialModeSources is a consumer: it declares a slot and a managed client that takes the slot's source when it
	// starts, and it runs the commands the host gives it through that source, as a plugin does.
	credentialModeSources = "sources"
	// credentialModePresentation serves the credential capability through the SDK and declares presentation on everything that may carry
	// it (presentedCredentialOpts).
	credentialModePresentation = "presentation"
	// credentialModeHostilePresentation names credential.presentation.v1 by hand and declares a title with markup, which the SDK's client
	// in the host refuses. The SDK refuses to register such a declaration, so the plugin is one that does not go through the SDK: the host
	// does not rely on the plugin's SDK for the text that a person reads.
	credentialModeHostilePresentation = "hostile-presentation"
	// credentialModeUnaskedPresentation declares a title that is plain text without naming credential.presentation.v1, as a plugin that
	// ignores its agreement does: a host that did not negotiate presentation reads none.
	credentialModeUnaskedPresentation = "unasked-presentation"
)

// TestCredentialBindChildProcess is the plugin of this file. It does nothing unless the parent test started it.
func TestCredentialBindChildProcess(t *testing.T) {
	mode := os.Getenv(credentialChildEnv)
	if mode == "" {
		return
	}
	id := os.Getenv("OMNIVIEW_PLUGIN_ID")
	if file := os.Getenv(credentialChildPIDEnv); file != "" {
		handle, err := os.OpenFile(file, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		require.NoError(t, err)
		_, err = fmt.Fprintf(handle, "%d\n", os.Getpid())
		require.NoError(t, err)
		require.NoError(t, handle.Close())
	}
	switch mode {
	case credentialModeSDK, credentialModeClosed:
		serveCredentialThroughTheSDK(t, id, "robot", mode == credentialModeClosed)
	case credentialModeSources:
		serveCredentialSources(t, id)
	case credentialModePresentation:
		servePresentedCredential(t, id)
	default:
		serveCredentialByHand(id, mode)
	}
	os.Exit(0)
}

// serveCredentialThroughTheSDK serves a plugin that declares a type, a slot and an issuer of the name issuer, whose issuer asks
// the host to present a challenge: the one call that a plugin can make to the host of a bind with nothing attached.
func serveCredentialThroughTheSDK(t *testing.T, id, issuer string, closed bool) {
	t.Helper()
	token := id + ".token/v1"
	p := sdk.NewPlugin(sdk.PluginOpts{ID: id})
	require.NoError(t, credential.RegisterPlugin(p, credential.PluginOpts{
		Types: []credential.Type{{
			ID: token, Fields: []credential.Field{{Name: "token", Secret: true, Required: true}},
			Validate: func(context.Context, credential.Material) error { return nil },
		}},
		Issuers: []credential.Issuer{{
			ID: issuer, Produces: token, Revocation: credential.TTLBound,
			Interaction: []credential.PromptKind{credential.KindApprovalPending},
			Discover:    credential.OneCandidate("candidate", credential.Metadata{Type: token, IdentityLabel: "robot"}),
			Issue: func(ctx context.Context, in credential.IssueRequest) (credential.IssueResult, error) {
				_, err := in.Prompt(ctx, credential.ApprovalPendingPrompt{})
				return nil, err
			},
		}},
		Slots: []credential.Slot{{Name: "api", Accepts: []string{token}}},
	}))
	if closed {
		closer, ok := p.GetPluginMap()[credential.PluginID].(io.Closer)
		require.True(t, ok)
		require.NoError(t, closer.Close())
	}
	p.Serve()
}

// credentialForeign is the credential service of a plugin that is not built on the SDK. It declares one type and one
// slot of its own, and misbehaves as its mode says.
type credentialForeign struct {
	pb.UnimplementedCredentialPluginServer
	pb.UnimplementedCredentialBindingServer
	id, mode string
}

// credentialChildHeard writes down one request the host made to the child.
func credentialChildHeard(request string) {
	file := os.Getenv(credentialChildHeardEnv)
	if file == "" {
		return
	}
	handle, err := os.OpenFile(file, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	_, _ = handle.WriteString(request + "\n")
	_ = handle.Close()
}

func (f *credentialForeign) Negotiate(context.Context, *pb.Features) (*pb.Features, error) {
	credentialChildHeard("negotiate")
	if f.mode == credentialModeNegotiateError {
		return nil, status.Error(codes.Internal, credentialCanary)
	}
	features := []string{
		string(protocol.FeatureHostCallback), string(protocol.FeatureMaterial), string(protocol.FeatureSlots), string(protocol.FeatureTypes),
	}
	if f.mode == credentialModeHostilePresentation {
		features = append(features, string(protocol.FeaturePresentation))
	}
	return &pb.Features{Version: protocol.Version, Features: features}, nil
}

func (f *credentialForeign) Declarations(context.Context, *pb.Version) (*pb.Inventory, error) {
	credentialChildHeard("declarations")
	owner := f.id
	if f.mode == credentialModeForeignDeclarations {
		owner = "someone-else"
	}
	token := owner + ".token/v1"
	inventory := &pb.Inventory{
		Version: protocol.Version,
		Types:   []*pb.Type{{Id: token, Fields: []*pb.Field{{Name: "token", Secret: true, Required: true}}}},
		Slots:   []*pb.Slot{{Name: "api", Accepts: []string{token}}},
	}
	switch f.mode {
	case credentialModeReservedIssuer:
		inventory.Issuers = []*pb.Issuer{{Id: storedLeaseIssuer, Produces: token, RevocationClass: string(credential.TTLBound)}}
	case credentialModeHostilePresentation:
		inventory.Types[0].Title = "<b>Acme</b>"
	case credentialModeUnaskedPresentation:
		inventory.Types[0].Title = "Acme"
	}
	return inventory, nil
}

func (f *credentialForeign) Bind(ctx context.Context, _ *pb.BindRequest) (*pb.Version, error) {
	credentialChildHeard("bind")
	switch f.mode {
	case credentialModeWrongVersion:
		return &pb.Version{Version: protocol.Version + 1}, nil
	case credentialModeStall:
		<-ctx.Done()
		return nil, ctx.Err()
	default:
		return nil, status.Error(codes.Internal, credentialCanary)
	}
}

// credentialForeignPlugin serves credentialForeign on the plugin's gRPC server.
type credentialForeignPlugin struct {
	goplugin.NetRPCUnsupportedPlugin
	service *credentialForeign
}

func (p *credentialForeignPlugin) GRPCServer(_ *goplugin.GRPCBroker, server *grpc.Server) error {
	pb.RegisterCredentialPluginServer(server, p.service)
	pb.RegisterCredentialBindingServer(server, p.service)
	return nil
}

func (*credentialForeignPlugin) GRPCClient(context.Context, *goplugin.GRPCBroker, *grpc.ClientConn) (any, error) {
	return nil, errors.New("the host dispenses the SDK's client, never this one")
}

// credentialInertPlugin is a plugin that serves nothing. A go-plugin process speaks gRPC only if it serves a plugin that
// does, and the process of a plugin that serves no lifecycle has no other.
type credentialInertPlugin struct {
	goplugin.NetRPCUnsupportedPlugin
}

func (credentialInertPlugin) GRPCServer(*goplugin.GRPCBroker, *grpc.Server) error { return nil }

func (credentialInertPlugin) GRPCClient(context.Context, *goplugin.GRPCBroker, *grpc.ClientConn) (any, error) {
	return nil, errors.New("the host dispenses nothing from this plugin")
}

// credentialChildRecording is a gRPC server that writes down every call the host makes to it, to a service it serves
// and to one it does not, and answers a call to a service it does not serve as a server does by default.
func credentialChildRecording(options []grpc.ServerOption) *grpc.Server {
	return grpc.NewServer(append(options,
		grpc.ChainUnaryInterceptor(func(ctx context.Context, request any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
			credentialChildHeard(info.FullMethod)
			return handler(ctx, request)
		}),
		grpc.ChainStreamInterceptor(func(server any, stream grpc.ServerStream, info *grpc.StreamServerInfo, handler grpc.StreamHandler) error {
			credentialChildHeard(info.FullMethod)
			return handler(server, stream)
		}),
		// The stream interceptor above has already written the call down: a call to a service that is not served runs
		// through the interceptors as a stream does.
		grpc.UnknownServiceHandler(func(any, grpc.ServerStream) error {
			return status.Error(codes.Unimplemented, "unknown service")
		}),
	)...)
}

// serveCredentialByHand serves the plugin of a mode that does not go through the SDK: the lifecycle every plugin has
// (but for the plugin that has none), the credential service of its mode (but for the plugins that serve none) and, for
// the two plugins that write down every call the host makes to them, a server that records it.
func serveCredentialByHand(id, mode string) {
	plugins := goplugin.PluginSet{}
	recording := mode == credentialModePlain || mode == credentialModeNoLifecycle
	if mode != credentialModeNoLifecycle {
		advertised := []string{credential.PluginID}
		if recording {
			advertised = nil
		}
		plugins["lifecycle"] = &lc.Plugin{Impl: &lc.Server{
			PluginID: id, SDKProtocolVersion: int32(plugintypes.CurrentProtocolVersion), Capabilities: advertised,
		}}
	}
	if recording {
		plugins["inert"] = credentialInertPlugin{}
	} else {
		plugins[credential.PluginID] = &credentialForeignPlugin{service: &credentialForeign{id: id, mode: mode}}
	}
	goplugin.Serve(&goplugin.ServeConfig{
		HandshakeConfig:  (&config.PluginMeta{ID: id}).GenerateHandshakeConfig(),
		VersionedPlugins: map[int]goplugin.PluginSet{plugintypes.CurrentProtocolVersion: plugins},
		GRPCServer: func(options []grpc.ServerOption) *grpc.Server {
			if recording {
				return credentialChildRecording(options)
			}
			return grpc.NewServer(options...)
		},
	})
}
