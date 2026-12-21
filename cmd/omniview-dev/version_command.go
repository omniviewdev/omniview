package main

import (
	"encoding/json"
	"fmt"
	"os"
	"runtime/debug"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/omniviewdev/omniview/internal/devcompose"
	"github.com/omniviewdev/omniview/internal/devcontract"
	"github.com/omniviewdev/omniview/internal/devcontrol"
	"github.com/omniviewdev/omniview/internal/devsdk"
	buildversion "github.com/omniviewdev/omniview/internal/version"
)

const (
	unknownVersionValue = "unknown"
	executableKey       = "executable"
	revisionKey         = "revision"
	capabilitiesKey     = "capabilities"
	versionKey          = "version"
)

const controllerBuildHint = `from the trusted host checkout run DEV="$(GOWORK=off task --silent dev:cli:build)" and use "$DEV" version --json`

// Report this executable's embedded identity, not the checkout at the caller's
// cwd. Build settings such as ldflags and the environment are not public.
func newVersionCommand() *cobra.Command {
	var machine bool
	var workspace, root string
	var required []string
	cmd := &cobra.Command{
		Use:   "version",
		Short: "Show controller build and capabilities; optionally compare an authenticated workspace host",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if root != "" && workspace == "" {
				return controlUsage("version --root requires --workspace")
			}
			executable, revision, modified, version := controllerBuildIdentity()
			capabilities := controllerCapabilities(cmd.Root())
			for i, capability := range required {
				if !slices.Contains(capabilities, capability) {
					failure := devcontract.Fail(exitInvalid, "missing_capability", fmt.Sprintf("controller lacks requested capability #%d; %s", i+1, controllerBuildHint))
					failure.Details = map[string]any{"requirementNumber": i + 1, executableKey: executable, revisionKey: revision, capabilitiesKey: capabilities}
					return failure
				}
			}
			policy := devsdk.PolicyFingerprint()
			result := map[string]any{
				executableKey: executable, versionKey: version, revisionKey: revision, "modified": modified,
				schemaVersionKey: devcontract.SchemaVersion, "protocolVersion": devcontract.ProtocolVersion,
				"sdkFloor": devsdk.FloorVersion, "sdkPolicy": policy, "compositionVersion": devcompose.Version,
				capabilitiesKey: capabilities, "pnpmVersion": devcompose.Version,
			}
			var host devcontrol.InstanceInspection
			if workspace != "" {
				response, err := inspectVersionHost(cmd, root, workspace, &host)
				if err != nil {
					return err
				}
				result["host"] = map[string]any{"authenticated": true, workspaceIDKey: host.WorkspaceID, "generation": host.Generation,
					versionKey: host.Version, revisionKey: host.Commit, executableKey: host.Process.Executable, "stateRoot": host.StateRoot,
					"mode": host.HostMode, "ui": host.HostUI, schemaVersionKey: host.SchemaVersion, "protocolVersion": response.ProtocolVersion}
			}
			out := cmd.OutOrStdout()
			if machine {
				return json.NewEncoder(out).Encode(result)
			}
			fmt.Fprintf(out, "Controller: %s (%s)\nRevision: %s (modified: %s)\nSchema: %d; protocol: %d; composition: %s\nSDK floor: %s; policy: %s\nCapabilities: %s\n",
				executable, version, revision, modified, devcontract.SchemaVersion, devcontract.ProtocolVersion, devcompose.Version, devsdk.FloorVersion, policy, strings.Join(capabilities, ", "))
			if workspace != "" {
				fmt.Fprintf(out, "Authenticated host: %s (%s, revision %s, mode %s, UI %s, schema %d, protocol %d)\nAuthenticated state: %s\n", host.Process.Executable, host.Version, host.Commit, host.HostMode, host.HostUI, host.SchemaVersion, devcontract.ProtocolVersion, host.StateRoot)
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&machine, "json", false, "machine-readable result")
	cmd.Flags().StringArrayVar(&required, "require", nil, "require an exact controller command path or capability before contacting a host (repeatable)")
	cmd.Flags().StringVar(&workspace, "workspace", "", "also authenticate this workspace host")
	cmd.Flags().StringVar(&root, "root", "", "repository collection root for --workspace")
	return cmd
}

func controllerBuildIdentity() (string, string, string, string) {
	executable, err := os.Executable()
	if err != nil {
		executable = unknownVersionValue
	}
	revision, modified, version := unknownVersionValue, unknownVersionValue, unknownVersionValue
	if info, ok := debug.ReadBuildInfo(); ok {
		if info.Main.Version != "" {
			version = info.Main.Version
		}
		for _, setting := range info.Settings {
			switch setting.Key {
			case "vcs.revision":
				revision = setting.Value
			case "vcs.modified":
				modified = setting.Value
			}
		}
	}
	// Desktop releases disable VCS stamping and set these via -X.
	if buildversion.GitCommit != "" && buildversion.GitCommit != unknownVersionValue {
		revision, version = buildversion.GitCommit, buildversion.Version
	}
	return executable, revision, modified, version
}

func controllerCapabilities(root *cobra.Command) []string {
	capabilities := []string{"link-evidence-auto", "vendored-tarballs"}
	var collect func(*cobra.Command)
	collect = func(parent *cobra.Command) {
		for _, child := range parent.Commands() {
			if !child.IsAvailableCommand() || child.Name() == "completion" {
				continue
			}
			if child.HasSubCommands() {
				collect(child)
			} else {
				capabilities = append(capabilities, strings.TrimPrefix(child.CommandPath(), root.Name()+" "))
			}
		}
	}
	collect(root)
	return capabilities
}

func inspectVersionHost(cmd *cobra.Command, root, workspace string, host *devcontrol.InstanceInspection) (devcontract.Response, error) {
	selected, err := resolveControlWorkspace(cmd.Context(), root, workspace)
	if err != nil {
		return devcontract.Response{}, controlFailure(err)
	}
	client, response, err := connectControl(cmd.Context(), selected, host)
	if err != nil {
		return devcontract.Response{}, controlFailure(err)
	}
	client.Close()
	if host.HostMode != "native" && host.HostMode != browserMode {
		host.HostMode = unknownVersionValue
	}
	if host.HostUI != "current" && host.HostUI != "next" {
		host.HostUI = unknownVersionValue
	}
	if host.Commit == "" {
		host.Commit = unknownVersionValue
	}
	return response, nil
}
