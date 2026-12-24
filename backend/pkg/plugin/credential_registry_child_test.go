package plugin

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/status"

	"github.com/omniviewdev/plugin-sdk/pkg/credential"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/sdk"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

// The plugin of the credential registry tests: a consumer that declares one slot, "api", and a managed client whose start
// takes the slot's source, as a plugin built on the SDK does. The host asks it to do something through the source by
// calling Describe on its type, with the command as the material: a command is one of the words below, a space and a
// connection, and several are joined with a semicolon so that they run in one call. What each came to is appended to the
// file the host names, a line each, because the plugin cannot answer once its bind is gone: the call that asked it to
// close the bind has no reply to carry one.
//
//	start c    start the connection's managed client, which takes the slot's source
//	stop c     stop it
//	get c      Get on the source; the lease is kept for invalidate
//	invalidate c   Invalidate the lease that get kept
//	watch c    open a Watch and read its first notification
//	recv c     read the next notification, parked until there is one
//	unwatch c  close the Watch
//	close-bind    close the plugin's side of the bind, as a plugin that loses its callback connection does
//
// An outcome is "ok", with the revision and a digest of the material for a lease and the revision and status for a
// notification, or "err:" and the class of the error: what the SDK tells a plugin and nothing else.

const credentialConsumerCallTimeout = 30 * time.Second

func credentialConsumerConnections() []string { return []string{"conn-1", "conn-2", "conn-3"} }

// credentialConsumerClient is the native client of the consumer: it holds the source of the slot, which is what the test is about.
type credentialConsumerClient struct{ source credential.Source }

type credentialConsumer struct {
	token      string
	results    string
	controller *resourcev2.Controller[credentialConsumerClient]
	closer     io.Closer

	mu      sync.Mutex
	sources map[string]credential.Source
	leases  map[string]credential.Lease
	watches map[string]credential.ReplacementStream
	file    sync.Mutex
}

func serveCredentialSources(t *testing.T, id string) {
	t.Helper()
	token := id + ".token/v1"
	consumer := &credentialConsumer{
		token: token, results: os.Getenv(credentialChildResultEnv),
		sources: make(map[string]credential.Source), leases: make(map[string]credential.Lease),
		watches: make(map[string]credential.ReplacementStream),
	}
	plugin := sdk.NewPlugin(sdk.PluginOpts{ID: id})
	valid := func(context.Context, credential.Material) error { return nil }
	require.NoError(t, credential.RegisterPlugin(plugin, credential.PluginOpts{
		Types: []credential.Type{
			{
				ID: token, Fields: []credential.Field{{Name: "token", Secret: true, Required: true}},
				Validate: valid, Describe: consumer.run,
			},
			// The types that a user enters a stored credential of (credential_stored_child_test.go): one with a required
			// field, a required secret and an optional one, and one that extends a canonical type and adds an optional field.
			{
				ID: id + ".login/v1", Validate: valid, Fields: []credential.Field{
					{Name: "user", Required: true}, {Name: "secret", Secret: true, Required: true}, {Name: "note"},
				},
			},
			{ID: id + ".jwt/v1", Extends: credential.TypeBearer, Validate: valid, Fields: []credential.Field{{Name: "audience"}}},
		},
		Slots: []credential.Slot{{
			Name: "api", Accepts: []string{token, id + ".login/v1", id + ".jwt/v1", credential.TypeBearer, credential.TypeBasic, credential.TypeAWSCredentials},
		}},
	}))
	controller, err := resourcev2.NewController(resourcev2.Config[credentialConsumerClient]{
		// An empty catalog, which the host's admission of a started connection accepts: the host starts the connections of this plugin.
		Catalog: func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
			return resourcev2.Catalog{
				Provider: id, Revision: "r1", Coverage: resourcev2.Coverage{Kind: "complete", Paths: []string{}}, Types: []resourcev2.ResourceType{},
			}, nil
		},
		Lifecycle: &resourcev2.Lifecycle[credentialConsumerClient]{
			LoadConnections: func(context.Context) ([]types.Connection, error) {
				// A host test makes discovery fail by creating the file it named: the plugin then runs on with what it has.
				if file := os.Getenv(credentialChildLoadFailsEnv); file != "" {
					if _, err := os.Stat(file); err == nil {
						return nil, errors.New("discovery failed")
					}
				}
				var connections []types.Connection
				for _, id := range credentialConsumerConnections() {
					connections = append(connections, types.Connection{ID: id})
				}
				return connections, nil
			},
			CreateClient:    consumer.create,
			CheckConnection: consumer.check,
			DestroyClient: func(context.Context, *credentialConsumerClient) error {
				return nil
			},
		},
	})
	require.NoError(t, err)
	consumer.controller = controller
	provider := resourcev2.Provider(controller)
	if os.Getenv(credentialChildWatchEnv) != "" {
		provider = &credentialBrowser{Controller: controller, changed: make(chan struct{}, 1)}
	}
	sdk.RegisterResourcePlugin(plugin, provider)
	_, err = controller.LoadConnections(context.Background())
	require.NoError(t, err)
	closer, ok := plugin.GetPluginMap()[credential.PluginID].(io.Closer)
	require.True(t, ok)
	consumer.closer = closer
	plugin.Serve()
}

// credentialChildTargetEnv names a file that holds the origin that the plugin tells the host it sends its credential to. It is read each
// time a client is made, so that a test can point the connection at another server between two starts, and a plugin that has none
// names no target, as a plugin that is older than the feature does.
const credentialChildTargetEnv = "OMNIVIEW_CREDENTIAL_TEST_TARGET_FILE"

// create is the managed client's start: it takes the source of the slot, and fails the start when the slot has none. When the
// host names a file (credentialChildCreatedEnv) it is written down, a line for each client, as the plugin sees the start.
func (c *credentialConsumer) create(ctx context.Context, connection types.Connection) (*credentialConsumerClient, error) {
	options := reportedTarget()
	source, err := credential.SourceFor(ctx, "api", options...)
	if err == nil && len(options) != 0 {
		// A plugin that says where it sends its credential takes it when it starts, as the Kubernetes plugin does, so that a host that
		// refuses the target fails the start.
		var lease credential.Lease
		lease, err = source.Get(ctx)
		lease.Wipe()
	}
	if file := os.Getenv(credentialChildCreatedEnv); file != "" {
		if handle, openErr := os.OpenFile(file, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600); openErr == nil {
			_, _ = fmt.Fprintf(handle, "%s=%s\n", connection.ID, credentialConsumerClass(err))
			_ = handle.Close()
		}
	}
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	c.sources[connection.ID] = source
	c.mu.Unlock()
	return &credentialConsumerClient{source: source}, nil
}

// reportedTarget is the target that the file of credentialChildTargetEnv names, as the option of the source, or none.
func reportedTarget() []credential.SourceOption {
	file := os.Getenv(credentialChildTargetEnv)
	if file == "" {
		return nil
	}
	address, err := os.ReadFile(file)
	if err != nil {
		return nil
	}
	claim, err := credential.Origin(strings.TrimSpace(string(address)))
	if err != nil {
		return nil
	}
	return []credential.SourceOption{credential.WithTarget(claim)}
}

// credentialCloseBindConnection is the connection whose check closes the plugin's side of the bind, as a plugin that loses
// its callback connection does (credential_attach_child_test.go: the host has no channel for it but its own calls).
const credentialCloseBindConnection = "conn-3"

// check is the managed client's check, which the host asks for through the resource provider (it needs no role the host does
// not negotiate): it takes the lease of the client's source and says what that came to in the details of the status, as the
// commands of Describe do ("ok", the revision and a digest of the material, or "err:" and the class).
func (c *credentialConsumer) check(ctx context.Context, connection types.Connection, client *credentialConsumerClient) (types.ConnectionStatus, error) {
	if connection.ID == credentialCloseBindConnection {
		_ = c.closer.Close()
		return types.ConnectionStatus{Connection: &connection, Status: types.ConnectionStatusConnected}, nil
	}
	outcome, _ := c.useSource(ctx, "get", connection.ID, client.source, credential.Lease{})
	status := types.ConnectionStatusConnected
	if !strings.HasPrefix(outcome, "ok") {
		status = types.ConnectionStatusFailed
	}
	return types.ConnectionStatus{Connection: &connection, Status: status, Details: outcome}, nil
}

// run is Describe: it runs the commands of the material, and answers with a label that says nothing of them. For a call
// that failed it also writes down the text of its error, which is all the SDK let reach the plugin: the tests of the host
// read it to say that nothing a lease source said is in it. When the result file cannot be written the call fails with
// that error, and it is said on the plugin's own stderr as well, for the call whose reply can no longer arrive (the one
// that closes the bind runs its commands after that).
func (c *credentialConsumer) run(_ context.Context, material credential.Material) (credential.Metadata, error) {
	var unwritten error
	for _, command := range strings.Split(string(material["token"]), ";") {
		outcome, err := c.execute(command)
		unwritten = errors.Join(unwritten, c.record(command, outcome))
		if err != nil {
			unwritten = errors.Join(unwritten, c.record(command+" text", err.Error()))
		}
	}
	if unwritten != nil {
		fmt.Fprintln(os.Stderr, "the credential child could not write its result file:", unwritten)
		return credential.Metadata{}, unwritten
	}
	return credential.Metadata{Type: c.token, IdentityLabel: "done", Provenance: "", PrivilegeTier: nil, TargetClaims: nil}, nil
}

// record appends what a command came to to the result file, and returns the error of writing it.
func (c *credentialConsumer) record(command, outcome string) error {
	if c.results == "" {
		return nil
	}
	c.file.Lock()
	defer c.file.Unlock()
	handle, err := os.OpenFile(c.results, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if _, err = fmt.Fprintf(handle, "%s=%s\n", command, outcome); err != nil {
		return errors.Join(err, handle.Close())
	}
	return handle.Close()
}

// credentialConsumerClass is what a plugin is told of a failed call, as a word: the reason it can act on, or the class.
func credentialConsumerClass(err error) string {
	switch {
	case err == nil:
		return "ok"
	case errors.Is(err, credential.ErrCredentialRequired):
		return "err:credential-required"
	case errors.Is(err, credential.ErrInteractionRequired):
		return "err:reauthentication-required"
	case errors.Is(err, credential.ErrSourceRetired):
		return "err:source-retired"
	case errors.Is(err, credential.ErrLeaseExpired):
		return "err:lease-expired"
	default:
		return "err:" + status.Code(err).String()
	}
}

// execute runs one command, and returns what it came to as a word, and the error of the call when it failed.
func (c *credentialConsumer) execute(command string) (string, error) {
	verb, connection, _ := strings.Cut(command, " ")
	ctx, cancel := context.WithTimeout(context.Background(), credentialConsumerCallTimeout)
	defer cancel()
	c.mu.Lock()
	source, lease, stream := c.sources[connection], c.leases[connection], c.watches[connection]
	c.mu.Unlock()
	switch verb {
	case "start":
		_, err := c.controller.StartConnection(ctx, connection)
		if err != nil {
			return "err:" + resourcev2.ErrorCode(err), err
		}
		return "ok", nil
	case "stop":
		_, err := c.controller.StopConnection(ctx, connection)
		return credentialConsumerClass(err), err
	case "close-bind":
		err := c.closer.Close()
		return credentialConsumerClass(err), err
	case "get", "invalidate", "watch":
		if source == nil {
			return "err:no-source", nil
		}
		return c.useSource(ctx, verb, connection, source, lease)
	case "recv", "unwatch":
		if stream == nil {
			return "err:no-watch", nil
		}
		if verb == "unwatch" {
			err := stream.Close()
			return credentialConsumerClass(err), err
		}
		return credentialConsumerNotification(stream)
	default:
		return "err:unknown-command", nil
	}
}

// useSource is the commands that call the source of a slot.
func (c *credentialConsumer) useSource(
	ctx context.Context, verb, connection string, source credential.Source, lease credential.Lease,
) (string, error) {
	switch verb {
	case "get":
		got, err := source.Get(ctx)
		if err != nil {
			return credentialConsumerClass(err), err
		}
		c.mu.Lock()
		c.leases[connection] = got
		c.mu.Unlock()
		return fmt.Sprintf("ok:%d:%s", got.Revision, credentialDigest(got.Material["token"])), nil
	case "invalidate":
		err := source.Invalidate(ctx, lease, credential.TargetRejected)
		return credentialConsumerClass(err), err
	default:
		// A Watch is not given a deadline by the SDK, and neither is this one: it is read until the host ends it.
		opened, err := source.Watch(context.Background())
		if err != nil {
			return credentialConsumerClass(err), err
		}
		c.mu.Lock()
		c.watches[connection] = opened
		c.mu.Unlock()
		return credentialConsumerNotification(opened)
	}
}

// credentialDigest is what the host and the plugin compare of material instead of the material: the first bytes of its
// SHA-256, as hexadecimal text.
func credentialDigest(material []byte) string {
	sum := sha256.Sum256(material)
	return hex.EncodeToString(sum[:6])
}

func credentialConsumerNotification(stream credential.ReplacementStream) (string, error) {
	next, err := stream.Recv()
	if err != nil {
		return credentialConsumerClass(err), err
	}
	return fmt.Sprintf("ok:%d:%s", next.Revision, next.Status), nil
}

// credentialBrowser is the plugin's controller with a connection watch, as a plugin that discovers its connections from a file
// has: the host is told, with a frame, whenever the connections of the plugin changed (credentialChildWatchEnv). It is told of
// every overlay that is applied, which is the one change of its connections this plugin makes, and the host reads the list
// again on each frame.
type credentialBrowser struct {
	*resourcev2.Controller[credentialConsumerClient]
	changed chan struct{}
}

func (b *credentialBrowser) Features(ctx context.Context) (resourcev2.FeatureSet, error) {
	features, err := b.Controller.Features(ctx)
	if err == nil {
		features.Traits = append(features.Traits, resourcev2.FeatureConnectionBrowser)
	}
	return features, err
}

func (b *credentialBrowser) ApplyConnectionOverlay(ctx context.Context, overlay resourcev2.ConnectionOverlay) error {
	err := b.Controller.ApplyConnectionOverlay(ctx, overlay)
	select {
	case b.changed <- struct{}{}:
	default:
	}
	return err
}

func (*credentialBrowser) UpdateConnection(context.Context, types.Connection) (types.Connection, error) {
	return types.Connection{}, resourcev2.NewError("UNSUPPORTED", "")
}

func (*credentialBrowser) DeleteConnection(context.Context, string) error {
	return resourcev2.NewError("UNSUPPORTED", "")
}

func (b *credentialBrowser) WatchConnections(ctx context.Context, out chan<- []types.Connection) error {
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-b.changed:
			connections, err := b.ListConnections(ctx)
			if err != nil {
				return err
			}
			select {
			case out <- connections:
			case <-ctx.Done():
				return nil
			}
		}
	}
}
