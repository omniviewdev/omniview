package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/omniviewdev/omniview/internal/devcontract"
)

func TestUnresolvedGroupHelpNeverSucceeds(t *testing.T) {
	for _, tc := range []struct {
		path, hint string
	}{
		{"workspace source", "repository add --help"},
		{"workspace start", "workspace up --help"},
		{"plugin dev build-archive", "plugin dev --help"},
		{"plugin PRIVATE_INPUT", "plugin --help"},
		{"help plugin dev PRIVATE_INPUT", "plugin dev --help"},
		{"PRIVATE_INPUT", "omniview-dev --help"},
	} {
		for _, suffix := range [][]string{{"-h"}, {"--help"}, {"--help", "--json"}} {
			args := append(strings.Fields(tc.path), suffix...)
			var out, diag bytes.Buffer
			code := run(args, &out, &diag)
			text := out.String() + diag.String()
			hint := tc.hint
			if args[0] == "help" && slices.Contains(suffix, "--json") {
				// Cobra's help command rejects --json before resolving topics.
				hint = "omniview-dev help --help"
			}
			if code != 2 || !strings.Contains(text, hint) || strings.Contains(text, "PRIVATE_INPUT") || strings.Contains(text, "build-archive") {
				t.Fatalf("%v: exit %d: %s", args, code, text)
			}
			if slices.Contains(suffix, "--json") && (diag.Len() != 0 || !json.Valid(out.Bytes())) {
				t.Fatalf("invalid JSON response: %s", text)
			}
		}
	}
	var out, diag bytes.Buffer
	if code := run([]string{"help", "workspace", "PRIVATE_INPUT"}, &out, &diag); code != 2 || strings.Contains(out.String()+diag.String(), "PRIVATE_INPUT") {
		t.Fatalf("unresolved help topic: %d %s %s", code, &out, &diag)
	}
}

func TestResolvedGroupHelpSucceeds(t *testing.T) {
	var out, diag bytes.Buffer
	for _, args := range [][]string{{"diagnostics", "--workspace", "PRIVATE_INPUT", "--help"}, {"plugin", "get", "PRIVATE_INPUT", "-h"}, {"help", "workspace", "up"}} {
		out.Reset()
		diag.Reset()
		if code := run(args, &out, &diag); code != 0 || !strings.Contains(out.String(), "Usage:") || diag.Len() != 0 {
			t.Fatalf("valid %v: %d %s %s", args, code, &out, &diag)
		}
	}
}

func TestCommandSupportHelp(t *testing.T) {
	for _, args := range [][]string{
		{"plugin", "verify", "--help"},
		{"help", "plugin", "verify"},
		{"help", "plugin", "verify", "-h"},
	} {
		var out, diag bytes.Buffer
		if code := run(args, &out, &diag); code != 0 || diag.Len() != 0 ||
			!strings.Contains(out.String(), "omniview-dev plugin verify --path DIR") {
			t.Fatalf("%v: %d %s %s", args, code, &out, &diag)
		}
	}
	var out, diag bytes.Buffer
	if code := run([]string{"--help"}, &out, &diag); code != 0 ||
		!strings.Contains(out.String(), `version --json --require "plugin verify"`) ||
		!strings.Contains(out.String(), "omniview-dev plugin --help") {
		t.Fatalf("feature detection guidance: %d %s %s", code, &out, &diag)
	}
}

func TestRetiredSDKFlagNeverEchoesPrivateInput(t *testing.T) {
	for _, flag := range []string{"--reviewed-sdk-revision=PRIVATE_INPUT", "--reviewed-sdk-revision-PRIVATE_INPUT"} {
		var out, diag bytes.Buffer
		code := run([]string{"workspace", "create", "feature", flag, "--json"}, &out, &diag)
		if code != 2 || !json.Valid(out.Bytes()) || diag.Len() != 0 || strings.Contains(out.String(), "PRIVATE_INPUT") ||
			strings.Contains(out.String(), "--repo plugin-sdk") != strings.Contains(flag, "=") {
			t.Fatalf("retired flag: %d %s %s", code, &out, &diag)
		}
	}
}

func TestRetiredSDKFlagOnExistingWorkspace(t *testing.T) {
	for _, verb := range []string{"up", "preflight"} {
		var out, diag bytes.Buffer
		code := run([]string{"workspace", verb, "--mode", "browser", "--reviewed-sdk-revision", "PRIVATE_INPUT", "--json"}, &out, &diag)
		if code != 2 || !json.Valid(out.Bytes()) || diag.Len() != 0 || !strings.Contains(out.String(), "--reviewed-sdk-revision was removed; omit") ||
			strings.Contains(out.String(), "--repo") || strings.Contains(out.String(), "PRIVATE_INPUT") {
			t.Fatalf("%s retired flag: %d %s %s", verb, code, &out, &diag)
		}
	}
}

func TestVersionRequiresCapabilitiesBeforeConnecting(t *testing.T) {
	root, requests := controlFixture(t, nil)
	var out, diag bytes.Buffer
	args := []string{"version", "--json", "--workspace", root, "--require", "plugin verify", "--require", "link-evidence-auto", "--require", "vendored-tarballs", "--require", "PRIVATE_INPUT"}
	code := run(args, &out, &diag)
	var result struct {
		Error devcontract.Error `json:"error"`
	}
	if code != 4 || len(*requests) != 0 || diag.Len() != 0 || json.Unmarshal(out.Bytes(), &result) != nil ||
		result.Error.Code != "missing_capability" || result.Error.Details["requirementNumber"] != float64(4) ||
		!strings.Contains(result.Error.Message, "dev:cli:build") || strings.Contains(out.String(), "PRIVATE_INPUT") {
		t.Fatalf("capability refusal: %d %s %s", code, &out, &diag)
	}
}

func TestHostProtocolSkewStopsBeforePluginRequest(t *testing.T) {
	root, requests := controlFixture(t, nil, func(_ devcontract.Request, response *devcontract.Response) {
		response.ProtocolVersion++
	})
	var out, diag bytes.Buffer
	code := run([]string{"plugin", "list", "--workspace", root, "--json"}, &out, &diag)
	if code != 4 || len(*requests) != 1 || !strings.Contains(out.String(), "instance.inspect returned protocol") || !strings.Contains(out.String(), "dev:cli:build") {
		t.Fatalf("protocol refusal: %d %s %s", code, &out, &diag)
	}
}

func TestHostSchemaSkewStopsBeforePluginRequest(t *testing.T) {
	root, requests := controlFixture(t, func(d *devcontract.InstanceDescriptor) { d.SchemaVersion++ })
	var out, diag bytes.Buffer
	code := run([]string{"plugin", "list", "--workspace", root, "--json"}, &out, &diag)
	if code != 4 || len(*requests) != 1 || !strings.Contains(out.String(), "instance.inspect returned schema") || !strings.Contains(out.String(), "dev:cli:build") {
		t.Fatalf("schema refusal: %d %s %s", code, &out, &diag)
	}
}

func TestVersionOnlyAuthenticatesExplicitWorkspace(t *testing.T) {
	root, requests := controlFixture(t, func(d *devcontract.InstanceDescriptor) {
		d.Commit = "host-revision"
		d.DisplayName = "PRIVATE_INPUT"
	})
	t.Setenv(devcontract.WorkspaceEnvironment, filepath.Join(root, "workspace.json"))
	var out, diag bytes.Buffer
	if code := run([]string{"version", "--json"}, &out, &diag); code != 0 || len(*requests) != 0 {
		t.Fatalf("offline version: %d %s %s", code, &out, &diag)
	}
	var result struct {
		Executable   string   `json:"executable"`
		Capabilities []string `json:"capabilities"`
		Host         *struct {
			Authenticated bool   `json:"authenticated"`
			Revision      string `json:"revision"`
		} `json:"host"`
	}
	if json.Unmarshal(out.Bytes(), &result) != nil || result.Executable == "" || result.Host != nil || !slices.Contains(result.Capabilities, "instance inspect") {
		t.Fatalf("controller identity: %s", &out)
	}
	out.Reset()
	if code := run([]string{"version", "--json", "--workspace", root}, &out, &diag); code != 0 || len(*requests) != 1 || json.Unmarshal(out.Bytes(), &result) != nil || result.Host == nil || !result.Host.Authenticated || result.Host.Revision != "host-revision" || strings.Contains(out.String(), "PRIVATE_INPUT") {
		t.Fatalf("host identity: %d %s %s", code, &out, &diag)
	}
}

func TestRejectedSettingsTextAndJSONUseSameSafeMessage(t *testing.T) {
	root, requests := controlFixture(t, nil, func(request devcontract.Request, response *devcontract.Response) {
		if request.Operation == "settings.bulk" {
			response.Status = "failed"
			response.OperationID = ""
			response.Error = devcontract.Fail(exitUnavailable, "setting_not_found", "unregistered settings: 1 (limits.typo)")
		}
	})
	for _, machine := range []bool{false, true} {
		var out, diag bytes.Buffer
		args := []string{"settings", "set-many", "--workspace", root, "--values", `{"limits.typo":"PRIVATE_VALUE"}`}
		if machine {
			args = append(args, "--json")
		}
		code := run(args, &out, &diag)
		if code != 3 || !json.Valid(out.Bytes()) || !strings.Contains(out.String(), "limits.typo") || strings.Contains(out.String()+diag.String(), "PRIVATE_VALUE") {
			t.Fatalf("settings projection: %d %s %s", code, &out, &diag)
		}
		if machine && diag.Len() != 0 || !machine && !strings.Contains(diag.String(), "limits.typo") {
			t.Fatalf("diagnostics: %s", &diag)
		}
	}
	for _, request := range *requests {
		if request.Operation == "settings.schema" {
			t.Fatal("rejected settings triggered another schema lookup")
		}
	}
}

func TestDiscoveryMissDescribesSelectedHomeOnly(t *testing.T) {
	root, requests := controlFixture(t, nil)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	var out, diag bytes.Buffer
	code := run([]string{"instance", "inspect", "--workspace", root, "--json"}, &out, &diag)
	var result struct {
		Error *devcontract.Error `json:"error"`
	}
	if code != 3 || json.Unmarshal(out.Bytes(), &result) != nil || result.Error == nil || result.Error.Details["authenticated"] != false || !strings.Contains(result.Error.Message, "HOME") || len(*requests) != 0 {
		t.Fatalf("wrong home discovery: %d %s %s", code, &out, &diag)
	}
	if _, err := os.Lstat(filepath.Join(home, ".omniview-dev", "profiles")); !os.IsNotExist(err) {
		t.Fatalf("discovery lookup created another profile: %v", err)
	}
}

func TestControlAndWorkspaceSelectorsIgnoreDecoyWithRoot(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: real workspace and Git repositories")
	}
	f := newCLIEdgeFixture(t)
	t.Chdir(t.TempDir())
	slug := f.workspace.Manifest.Slug
	if err := os.Mkdir(slug, 0700); err != nil {
		t.Fatal(err)
	}
	for _, selector := range []string{slug, f.workspace.Manifest.WorkspaceID} {
		for _, args := range [][]string{{selector}, {"--workspace", selector}} {
			out := f.success(append([]string{"workspace", "inspect", "--root", f.root, "--json"}, args...)...)
			if !bytes.Contains(out, []byte(f.workspace.Manifest.WorkspaceID)) {
				t.Fatalf("wrong workspace: %s", out)
			}
		}
		w, err := resolveControlWorkspace(t.Context(), f.root, selector)
		if err != nil || w.ManifestPath != f.workspace.ManifestPath {
			t.Fatalf("control lookup: %s %v", w.ManifestPath, err)
		}
	}
	if _, err := resolveControlWorkspace(t.Context(), f.root, "./"+slug); err == nil {
		t.Fatal("invalid explicit relative path fell through to registry")
	}
}
