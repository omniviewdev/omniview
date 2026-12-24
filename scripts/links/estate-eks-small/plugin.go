package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/hashicorp/go-hclog"
	goplugin "github.com/hashicorp/go-plugin"

	resource "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	resourceplugin "github.com/omniviewdev/plugin-sdk/pkg/resource/v2/plugin"
)

// connection is the profile of the plugin that the script starts, and the region it reads. The account is what the recorded STS answer says.
const (
	profile = "estate"
	region  = "eu-west-1"
)

// buildPlugin builds the AWS plugin of a checkout into a directory of its own. It never writes to the checkout.
func buildPlugin(ctx context.Context, checkout, directory string) (string, error) {
	binary := filepath.Join(directory, "aws-plugin")
	command := exec.CommandContext(ctx, "go", "build", "-trimpath", "-o", binary, "./pkg")
	command.Dir = checkout
	command.Env = append(withoutKeys(os.Environ(), "GOWORK", "GOFLAGS"), "GOWORK=off", "GOFLAGS=-mod=readonly")
	var output bytes.Buffer
	command.Stdout, command.Stderr = &output, &output
	if err := command.Run(); err != nil {
		return "", fmt.Errorf("build the AWS plugin in %s: %w\n%s", checkout, err, output.String())
	}
	return binary, nil
}

// withoutKeys returns an environment without the named variables.
func withoutKeys(environment []string, keys ...string) []string {
	kept := make([]string, 0, len(environment))
	for _, entry := range environment {
		key, _, _ := strings.Cut(entry, "=")
		if !slices.Contains(keys, key) {
			kept = append(kept, entry)
		}
	}
	return kept
}

// A plugin is the real AWS plugin, started as a process the way the host starts it, and the client of its resource RPC.
type plugin struct {
	client *resourceplugin.Client
	kill   func()
}

// privateFile is the mode of the files of the sandbox: the owner reads and writes them, and no one else.
const privateFile os.FileMode = 0o600

// pluginStartTimeout bounds how long the plugin has to start and say its address.
const pluginStartTimeout = 30 * time.Second

// sandbox is the home directory and the state directory that the plugin runs in, and the files that name them.
type sandbox struct {
	home, state, pluginDir, config, credentials string
}

// writeSandbox makes the home directory that holds one profile, and the state directory that holds the declaration of the plugin. extraConfig is written after the profile, in the same file.
func writeSandbox(manifest, directory, extraConfig string) (sandbox, error) {
	home := filepath.Join(directory, "home")
	state := filepath.Join(directory, "state")
	box := sandbox{
		home: home, state: state, pluginDir: filepath.Join(state, "plugins", "aws"),
		config: filepath.Join(home, ".aws", "config"), credentials: filepath.Join(home, ".aws", "credentials"),
	}
	for _, path := range []string{filepath.Join(home, ".aws"), box.pluginDir} {
		if err := os.MkdirAll(path, 0o700); err != nil {
			return box, err
		}
	}
	if err := os.WriteFile(box.config, []byte("[profile "+profile+"]\nregion = "+region+"\n"+extraConfig), privateFile); err != nil {
		return box, err
	}
	// The plugin loads the profile by name, and a profile that is named takes its keys from the files and from nowhere else, so the
	// profile holds the static keys, which mean nothing to any account.
	if err := os.WriteFile(box.credentials, []byte("["+profile+"]\naws_access_key_id = estate-replay\naws_secret_access_key = estate-replay\n"), privateFile); err != nil {
		return box, err
	}
	declaration, err := os.ReadFile(manifest)
	if err != nil {
		return box, err
	}
	root, err := os.OpenRoot(box.pluginDir)
	if err != nil {
		return box, err
	}
	defer root.Close()
	return box, root.WriteFile("plugin.yaml", declaration, privateFile)
}

// enterSandbox gives the plugin the environment of this process: the plugin client appends it after the environment of the command, and a
// variable that is set twice has its last value. So the sandbox is made in this process, and whatever this machine has of AWS, of the home
// directory and of the host is replaced before the plugin starts and never reaches it.
func enterSandbox(box sandbox, endpoint string) error {
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		if key == "HOME" || key == "USERPROFILE" || strings.HasPrefix(key, "AWS_") || strings.HasPrefix(key, "OMNIVIEW_") {
			if err := os.Unsetenv(key); err != nil {
				return err
			}
		}
	}
	for key, value := range map[string]string{
		"HOME": box.home, "USERPROFILE": box.home, "OMNIVIEW_STATE_DIR": box.state,
		"AWS_CONFIG_FILE": box.config, "AWS_SHARED_CREDENTIALS_FILE": box.credentials,
		"AWS_ENDPOINT_URL": endpoint, "AWS_EC2_METADATA_DISABLED": "true",
	} {
		if err := os.Setenv(key, value); err != nil {
			return err
		}
	}
	return nil
}

// startPlugin starts the plugin binary with an environment that reaches no AWS: a home directory that holds one profile, static keys
// that mean nothing, and the endpoint that every AWS client of the plugin is sent to.
func startPlugin(ctx context.Context, binary, manifest, endpoint, directory, extraConfig string, verbose bool) (*plugin, error) {
	box, err := writeSandbox(manifest, directory, extraConfig)
	if err != nil {
		return nil, err
	}
	if err = enterSandbox(box, endpoint); err != nil {
		return nil, err
	}
	logger := hclog.NewNullLogger()
	if verbose {
		logger = hclog.New(&hclog.LoggerOptions{Name: "aws-plugin", Level: hclog.Debug})
	}
	process := goplugin.NewClient(&goplugin.ClientConfig{
		HandshakeConfig: goplugin.HandshakeConfig{ProtocolVersion: 1, MagicCookieKey: "OMNIVIEW", MagicCookieValue: "aws"},
		Plugins: map[string]goplugin.Plugin{"resource": &resourceplugin.GRPCPlugin{
			NetRPCUnsupportedPlugin: goplugin.NetRPCUnsupportedPlugin{}, Impl: nil, SettingsProvider: nil, OwnerID: "",
		}},
		Cmd: exec.CommandContext(ctx, binary), AllowedProtocols: []goplugin.Protocol{goplugin.ProtocolGRPC}, StartTimeout: pluginStartTimeout,
		Logger: logger,
	})
	client, err := dispenseResource(process)
	if err != nil {
		process.Kill()
		return nil, err
	}
	return &plugin{client: client, kill: process.Kill}, nil
}

// dispenseResource connects to the started plugin and takes its resource capability.
func dispenseResource(process *goplugin.Client) (*resourceplugin.Client, error) {
	rpc, err := process.Client()
	if err != nil {
		return nil, fmt.Errorf("start the AWS plugin: %w", err)
	}
	dispensed, err := rpc.Dispense("resource")
	if err != nil {
		return nil, fmt.Errorf("the AWS plugin has no resource capability: %w", err)
	}
	client, ok := dispensed.(*resourceplugin.Client)
	if !ok {
		return nil, errors.New("the resource capability of the AWS plugin is not the SDK's resource client")
	}
	return client, nil
}

// A listing is what the plugin lists of one type: the records of every page, by identity.
type listing struct {
	Type     string         `json:"type"`
	Coverage string         `json:"coverage"`
	Records  []listedRecord `json:"records"`
}

type listedRecord struct {
	ID    string            `json:"id"`
	Scope map[string]string `json:"scope,omitempty"`
	Body  any               `json:"body"`
}

// list starts the connection, reads the catalog and lists each type in the region of the profile, as the host does: every dimension of the
// type that the read does not narrow is any, and each read is named after the catalog that admitted it.
func (p *plugin) list(ctx context.Context, types []string) (resource.Catalog, []listing, error) {
	var none resource.Catalog
	connections, err := p.client.LoadConnections(ctx)
	if err != nil {
		return none, nil, fmt.Errorf("load the connections: %w", err)
	}
	if len(connections) != 1 || connections[0].ID != profile {
		offered := make([]string, 0, len(connections))
		for _, connection := range connections {
			offered = append(offered, connection.ID)
		}
		return none, nil, fmt.Errorf("the plugin offers the connections %q, and not the one profile %q", offered, profile)
	}
	route, catalog, _, err := p.connect(ctx)
	if err != nil {
		return none, nil, err
	}
	ctx = resource.WithCatalogRevision(ctx, catalog.Revision)
	listings := make([]listing, 0, len(types))
	for _, typeID := range types {
		index := slices.IndexFunc(catalog.Types, func(descriptor resource.ResourceType) bool { return descriptor.Type == typeID })
		if index < 0 {
			return none, nil, fmt.Errorf("the catalog has no %s", typeID)
		}
		listed, listErr := p.listType(ctx, route, catalog.Types[index])
		if listErr != nil {
			return none, nil, listErr
		}
		listings = append(listings, listed)
	}
	return catalog, listings, nil
}

// connect starts the connection of the profile and reads its catalog, as the host does when it connects. It returns the status the start answered.
func (p *plugin) connect(ctx context.Context) (resource.AccessRoute, resource.Catalog, string, error) {
	route := resource.AccessRoute{Connection: profile}
	status, err := p.client.StartConnection(ctx, profile)
	if err != nil {
		return route, resource.Catalog{}, "", fmt.Errorf("start the connection: %w", err)
	}
	catalog, err := p.client.Catalog(ctx, resource.CatalogRequest{Route: route, Refresh: false})
	if err != nil {
		return route, resource.Catalog{}, "", fmt.Errorf("read the catalog: %w", err)
	}
	return route, catalog, string(status.Status), nil
}

func (p *plugin) listType(ctx context.Context, route resource.AccessRoute, descriptor resource.ResourceType) (listing, error) {
	var scope resource.QueryScope
	for _, dimension := range descriptor.QueryDimensions {
		constraint := resource.ScopeConstraint{Dimension: dimension.Name, Match: resource.ScopeAny, Values: nil}
		if dimension.Name == "region" {
			regions := []string{region}
			constraint = resource.ScopeConstraint{Dimension: dimension.Name, Match: resource.ScopeOneOf, Values: &regions}
		}
		scope = append(scope, constraint)
	}
	request := resource.EnumerateRequest{Target: resource.ReadTarget{
		Route: route, Provider: "aws", Authority: "live", Type: descriptor.Type, Representation: "json", Scope: scope,
	}, PageSize: 0, Cursor: nil}
	listed := listing{Type: descriptor.Type, Coverage: "complete", Records: []listedRecord{}}
	for first := true; first || request.Cursor != nil; first = false {
		page, err := p.client.Enumerate(ctx, request)
		if err != nil {
			return listed, fmt.Errorf("list %s: %w", descriptor.Type, err)
		}
		if page.Coverage.Kind != "complete" {
			listed.Coverage = page.Coverage.Kind
		}
		for _, record := range page.Records {
			kept, decodeErr := listRecord(record)
			if decodeErr != nil {
				return listed, fmt.Errorf("decode a body of %s: %w", descriptor.Type, decodeErr)
			}
			listed.Records = append(listed.Records, kept)
		}
		request.Cursor = page.NextCursor
	}
	slices.SortFunc(listed.Records, func(a, b listedRecord) int { return strings.Compare(a.ID, b.ID) })
	return listed, nil
}

// listRecord keeps the identity, the scope and the decoded body of a record of a page.
func listRecord(record resource.Record) (listedRecord, error) {
	body, err := resource.NativeFromValue(record.Body)
	if err != nil {
		return listedRecord{}, err
	}
	scopes := make(map[string]string, len(record.Reference.Address.Scope))
	for _, entry := range record.Reference.Address.Scope {
		scopes[entry.Dimension] = entry.Value
	}
	return listedRecord{ID: record.Reference.Address.ID, Scope: scopes, Body: body}, nil
}

// sdkVersion reads the pin of the plugin SDK in the go.mod of a checkout.
func sdkVersion(checkout string) string {
	raw, err := os.ReadFile(filepath.Join(checkout, "go.mod"))
	if err != nil {
		return ""
	}
	if match := regexp.MustCompile(`(?m)^\s*github.com/omniviewdev/plugin-sdk\s+(\S+)`).FindSubmatch(raw); match != nil {
		return string(match[1])
	}
	return ""
}

// revisionOf reads the commit of a checkout, and whether its tree differs from it.
func revisionOf(ctx context.Context, checkout string) (string, bool, error) {
	head := exec.CommandContext(ctx, "git", "rev-parse", "--verify", "HEAD")
	commit, err := gitOutput(head, checkout)
	if err != nil {
		return "", false, fmt.Errorf("read the commit of %s: %w", checkout, err)
	}
	changes := exec.CommandContext(ctx, "git", "status", "--porcelain", "--untracked-files=no")
	status, err := gitOutput(changes, checkout)
	if err != nil {
		return "", false, fmt.Errorf("read the state of %s: %w", checkout, err)
	}
	return commit, status != "", nil
}

// gitOutput runs a git command in a checkout, and returns what it printed without the end of line.
func gitOutput(command *exec.Cmd, checkout string) (string, error) {
	var out bytes.Buffer
	command.Dir = checkout
	command.Stdout = &out
	command.Stderr = io.Discard
	err := command.Run()
	return strings.TrimSpace(out.String()), err
}
