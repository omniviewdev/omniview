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

	goplugin "github.com/hashicorp/go-plugin"

	"github.com/hashicorp/go-hclog"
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

// startPlugin starts the plugin binary with an environment that reaches no AWS: a home directory that holds one profile, static keys
// that mean nothing, and the endpoint that every AWS client of the plugin is sent to.
func startPlugin(binary, manifest, endpoint, directory string, verbose bool) (*plugin, error) {
	home := filepath.Join(directory, "home")
	state := filepath.Join(directory, "state")
	pluginDir := filepath.Join(state, "plugins", "aws")
	for _, path := range []string{filepath.Join(home, ".aws"), pluginDir} {
		if err := os.MkdirAll(path, 0o700); err != nil {
			return nil, err
		}
	}
	config := filepath.Join(home, ".aws", "config")
	if err := os.WriteFile(config, []byte("[profile "+profile+"]\nregion = "+region+"\n"), 0o600); err != nil {
		return nil, err
	}
	// The plugin loads the profile by name, and a profile that is named takes its keys from the files and from nowhere else, so the
	// profile holds the static keys, which mean nothing to any account.
	credentials := filepath.Join(home, ".aws", "credentials")
	if err := os.WriteFile(credentials, []byte("["+profile+"]\naws_access_key_id = estate-replay\naws_secret_access_key = estate-replay\n"), 0o600); err != nil {
		return nil, err
	}
	declaration, err := os.ReadFile(manifest)
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(pluginDir, "plugin.yaml"), declaration, 0o600); err != nil {
		return nil, err
	}
	// The plugin gets the environment of this process: the plugin client appends it after the environment of the command, and a variable
	// that is set twice has its last value. So the sandbox is made in this process, and whatever this machine has of AWS, of the home
	// directory and of the host is replaced before the plugin starts and never reaches it.
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		if key == "HOME" || key == "USERPROFILE" || strings.HasPrefix(key, "AWS_") || strings.HasPrefix(key, "OMNIVIEW_") {
			if err := os.Unsetenv(key); err != nil {
				return nil, err
			}
		}
	}
	for key, value := range map[string]string{
		"HOME": home, "USERPROFILE": home, "OMNIVIEW_STATE_DIR": state,
		"AWS_CONFIG_FILE": config, "AWS_SHARED_CREDENTIALS_FILE": credentials,
		"AWS_ENDPOINT_URL": endpoint, "AWS_EC2_METADATA_DISABLED": "true",
	} {
		if err := os.Setenv(key, value); err != nil {
			return nil, err
		}
	}
	command := exec.Command(binary)
	logger := hclog.NewNullLogger()
	if verbose {
		logger = hclog.New(&hclog.LoggerOptions{Name: "aws-plugin", Level: hclog.Debug})
	}
	process := goplugin.NewClient(&goplugin.ClientConfig{
		HandshakeConfig: goplugin.HandshakeConfig{ProtocolVersion: 1, MagicCookieKey: "OMNIVIEW", MagicCookieValue: "aws"},
		Plugins:         map[string]goplugin.Plugin{"resource": &resourceplugin.GRPCPlugin{}},
		Cmd:             command, AllowedProtocols: []goplugin.Protocol{goplugin.ProtocolGRPC}, StartTimeout: 30 * time.Second,
		Logger: logger,
	})
	rpc, err := process.Client()
	if err != nil {
		process.Kill()
		return nil, fmt.Errorf("start the AWS plugin: %w", err)
	}
	dispensed, err := rpc.Dispense("resource")
	if err != nil {
		process.Kill()
		return nil, fmt.Errorf("the AWS plugin has no resource capability: %w", err)
	}
	client, ok := dispensed.(*resourceplugin.Client)
	if !ok {
		process.Kill()
		return nil, errors.New("the resource capability of the AWS plugin is not the SDK's resource client")
	}
	return &plugin{client: client, kill: process.Kill}, nil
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
func (p *plugin) list(ctx context.Context, types []string) ([]listing, error) {
	connections, err := p.client.LoadConnections(ctx)
	if err != nil {
		return nil, fmt.Errorf("load the connections: %w", err)
	}
	if len(connections) != 1 || connections[0].ID != profile {
		offered := make([]string, 0, len(connections))
		for _, connection := range connections {
			offered = append(offered, connection.ID)
		}
		return nil, fmt.Errorf("the plugin offers the connections %q, and not the one profile %q", offered, profile)
	}
	if _, err := p.client.StartConnection(ctx, profile); err != nil {
		return nil, fmt.Errorf("start the connection: %w", err)
	}
	route := resource.AccessRoute{Connection: profile}
	catalog, err := p.client.Catalog(ctx, resource.CatalogRequest{Route: route})
	if err != nil {
		return nil, fmt.Errorf("read the catalog: %w", err)
	}
	ctx = resource.WithCatalogRevision(ctx, catalog.Revision)
	listings := make([]listing, 0, len(types))
	for _, typeID := range types {
		index := slices.IndexFunc(catalog.Types, func(descriptor resource.ResourceType) bool { return descriptor.Type == typeID })
		if index < 0 {
			return nil, fmt.Errorf("the catalog has no %s", typeID)
		}
		listed, err := p.listType(ctx, route, catalog.Types[index])
		if err != nil {
			return nil, err
		}
		listings = append(listings, listed)
	}
	return listings, nil
}

func (p *plugin) listType(ctx context.Context, route resource.AccessRoute, descriptor resource.ResourceType) (listing, error) {
	var scope resource.QueryScope
	for _, dimension := range descriptor.QueryDimensions {
		constraint := resource.ScopeConstraint{Dimension: dimension.Name, Match: resource.ScopeAny}
		if dimension.Name == "region" {
			regions := []string{region}
			constraint = resource.ScopeConstraint{Dimension: dimension.Name, Match: resource.ScopeOneOf, Values: &regions}
		}
		scope = append(scope, constraint)
	}
	request := resource.EnumerateRequest{Target: resource.ReadTarget{
		Route: route, Provider: "aws", Authority: "live", Type: descriptor.Type, Representation: "json", Scope: scope,
	}}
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
			body, err := resource.NativeFromValue(record.Body)
			if err != nil {
				return listed, fmt.Errorf("decode a body of %s: %w", descriptor.Type, err)
			}
			scopes := make(map[string]string, len(record.Reference.Address.Scope))
			for _, entry := range record.Reference.Address.Scope {
				scopes[entry.Dimension] = entry.Value
			}
			listed.Records = append(listed.Records, listedRecord{ID: record.Reference.Address.ID, Scope: scopes, Body: body})
		}
		request.Cursor = page.NextCursor
	}
	slices.SortFunc(listed.Records, func(a, b listedRecord) int { return strings.Compare(a.ID, b.ID) })
	return listed, nil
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
	git := func(arguments ...string) (string, error) {
		command := exec.CommandContext(ctx, "git", append([]string{"-C", checkout}, arguments...)...)
		var out bytes.Buffer
		command.Stdout = &out
		command.Stderr = io.Discard
		err := command.Run()
		return strings.TrimSpace(out.String()), err
	}
	commit, err := git("rev-parse", "--verify", "HEAD")
	if err != nil {
		return "", false, fmt.Errorf("read the commit of %s: %w", checkout, err)
	}
	status, err := git("status", "--porcelain", "--untracked-files=no")
	if err != nil {
		return "", false, fmt.Errorf("read the state of %s: %w", checkout, err)
	}
	return commit, status != "", nil
}
