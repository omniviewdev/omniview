package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/omniviewdev/omniview/internal/devcontract"
	"github.com/omniviewdev/omniview/internal/devcontrol"
	"github.com/omniviewdev/omniview/internal/devsession"
	"github.com/omniviewdev/omniview/internal/instance"
)

func controlFailure(err error) *devcontract.Error {
	var typed *devcontract.Error
	if errors.As(err, &typed) {
		return typed
	}
	return devcontract.Fail(exitOperation, "operation_failed", "development control operation failed")
}

func executeControlCommand(cmd *cobra.Command, command controlCommand) error {
	ctx, out, diagnostics := cmd.Context(), cmd.OutOrStdout(), cmd.ErrOrStderr()
	if strings.HasPrefix(command.operation, "extensions.") {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, command.timeout)
		defer cancel()
	}
	jsonRequested, _ := cmd.Flags().GetBool("json")
	// A command that answers for people prints no JSON on standard output, not even for a refusal.
	human := command.answer != nil && !jsonRequested
	if human {
		out = io.Discard
	}
	fail := func(err error) error {
		typed := controlFailure(err)
		_ = json.NewEncoder(out).Encode(map[string]any{"error": typed})
		if !jsonRequested {
			fmt.Fprintf(diagnostics, "%s: %s\n", typed.Code, typed.Message)
		}
		return commandExit(devcontract.ExitCode(typed))
	}
	workspace, err := resolveControlWorkspace(ctx, command.root, command.workspace)
	if err != nil {
		return fail(err)
	}
	client, inspection, err := connectControl(ctx, workspace, new(devcontrol.InstanceInspection))
	if err != nil {
		return fail(err)
	}
	defer client.Close()
	var response devcontract.Response
	if command.operation == "instance.inspect" {
		response = inspection
	} else if command.operation == "operation.wait" {
		response, err = client.Wait(ctx, command.params.(devcontrol.OperationParams).OperationID, command.timeout)
	} else {
		response, err = client.Call(ctx, command.operation, command.params)
		if err == nil && command.wait && response.OperationID != "" && (response.Status == "accepted" || response.Status == "running") {
			response, err = client.Wait(ctx, response.OperationID, command.timeout)
		}
	}
	if err != nil && (response.Status == "" || response.Error == nil) {
		return fail(err)
	}
	if human {
		return command.answer(cmd, response)
	}
	if response.Error != nil && response.OperationID != "" && response.Error.Details["diagnosticsOperationID"] == response.OperationID {
		// Bind retrieval to the resolved manifest, not the caller's later cwd.
		// Single-quote shell arguments without interpreting paths.
		quote := func(value string) string { return "'" + strings.ReplaceAll(value, "'", "'\"'\"'") + "'" }
		response.Error.Details["diagnosticsCommand"] = "operation get " + quote(response.OperationID) +
			" --unsafe-output --workspace " + quote(workspace.ManifestPath)
	}
	if command.operation == "plugin.dev.logs" && response.Error == nil && !command.unsafeOutput {
		var page devcontrol.LogPage
		if json.Unmarshal(response.Result, &page) != nil {
			return fail(devcontract.Fail(exitOperation, "invalid_response", "invalid log response"))
		}
		for _, entry := range page.Entries {
			if _, writeErr := fmt.Fprintf(diagnostics, "%s [%s] [%s] %s\n", entry.Timestamp, entry.Source, entry.Level, entry.Message); writeErr != nil {
				return fail(devcontract.Fail(exitOperation, "output_failed", "cannot write log output"))
			}
		}
		// Stdout contains only the structured pagination metadata, never diagnostics.
		response.Result, _ = json.Marshal(struct {
			NextCursor int  `json:"nextCursor"`
			Truncated  bool `json:"truncated"`
			Count      int  `json:"count"`
		}{page.NextCursor, page.Truncated, len(page.Entries)})
	}
	if command.unsafeOutput {
		if _, writeErr := fmt.Fprintln(diagnostics, "WARNING: --unsafe-output includes raw plugin/build logs in JSON stdout; arbitrary plugin output may contain secrets. Store and share this output deliberately."); writeErr != nil {
			return fail(devcontract.Fail(exitOperation, "output_failed", "cannot write unsafe-output warning"))
		}
	}
	if command.includeSensitive {
		if _, writeErr := fmt.Fprintln(diagnostics, "WARNING: --include-sensitive includes raw plugin errors and stacks in JSON stdout; plugin diagnostics may contain secrets. Store and share this output deliberately."); writeErr != nil {
			return fail(devcontract.Fail(exitOperation, "output_failed", "cannot write sensitive-output warning"))
		}
	}
	if response.Error != nil && !jsonRequested {
		fmt.Fprintf(diagnostics, "%s: %s\n", response.Error.Code, response.Error.Message)
	}
	if encodeErr := json.NewEncoder(out).Encode(response); encodeErr != nil {
		return commandExit(5)
	}
	if err != nil {
		return commandExit(devcontract.ExitCode(err))
	}
	if response.Error != nil {
		return commandExit(devcontract.ExitCode(response.Error))
	}
	return nil
}

type controlCommand struct {
	operation        string
	params           any
	workspace, root  string
	wait             bool
	unsafeOutput     bool
	includeSensitive bool
	timeout          time.Duration
	// answer, when set, prints the response for a person and returns the exit status; --json asks for the response envelope instead.
	answer func(*cobra.Command, devcontract.Response) error
}

func addControlCommands(root *cobra.Command, in io.Reader) {
	addControlCommandsWithExecutor(root, in, executeControlCommand)
}

func addControlCommandsWithExecutor(root *cobra.Command, in io.Reader, execute func(*cobra.Command, controlCommand) error) {
	groups := map[string]*cobra.Command{}
	for _, name := range []string{instanceGroup, pluginGroup, settingsGroup, operationGroup, extensionsGroup, connectionGroup} {
		group := &cobra.Command{Use: name, Short: "Manage " + name}
		root.AddCommand(group)
		groups[name] = group
	}
	groups[credentialsGroup] = &cobra.Command{Use: credentialsGroup, Short: "Manage credentials in a development instance"}
	root.AddCommand(groups[credentialsGroup])
	dev := &cobra.Command{Use: "dev", Short: "Manage plugin development"}
	groups[pluginGroup].AddCommand(dev, newPluginVerifyCommand())
	for _, operation := range []string{
		"instance.inspect", "plugin.list", "plugin.get", "plugin.uninstall", "plugin.install-archive", "plugin.install-version",
		"plugin.dev.link", "plugin.dev.unlink", "plugin.dev.start", "plugin.dev.stop", "plugin.dev.restart", "plugin.dev.status", "plugin.dev.rebuild", "plugin.dev.logs",
		"settings.schema", "settings.get", "settings.set", "settings.set-many", "operation.get", "operation.wait",
		"extensions.windows", "extensions.inspect", "extensions.lookup",
		connectionList, "connection.start", "connection.check",
		credentialsStatus, credentialsDeclarations, credentialsList, credentialsCreate, credentialsReplace, credentialsRename, credentialsDelete,
		credentialsBindings, credentialsBind, credentialsUnbind, credentialsReset,
		credentialsIssuers, credentialsCandidates, credentialsCreateIssued, credentialsResetRecipe, credentialsTypes, credentialsUses, credentialsRevocations,
	} {
		command := &controlCommand{operation: operation}
		parts := strings.Split(operation, ".")
		leaf := &cobra.Command{Use: parts[len(parts)-1] + " [ID | PATH]", Short: "Run " + strings.ReplaceAll(operation, ".", " ")}
		if operation == "instance.inspect" {
			leaf.Use = "inspect [WORKSPACE]"
			leaf.Long = "Inspect the authenticated instance selected by a workspace name, UUID, manifest or directory. " +
				"The positional workspace and --workspace must agree when both are supplied."
		}
		if parts[0] == extensionsGroup {
			leaf.Use = parts[len(parts)-1]
			leaf.Short = "Read live extension registry diagnostics"
			if operation == "extensions.lookup" {
				leaf.Short = "Run the live supported extension context matcher"
			}
			if operation == "extensions.windows" {
				leaf.Short = "List registered live extension diagnostics windows"
			}
		}
		if operation == "plugin.install-archive" || operation == "plugin.install-version" {
			leaf.Long = leaf.Short + ".\n\nManaged development profiles require independent fixed-SDK backend artifact evidence. " +
				"These commands do not import release provenance; a published archive or checksum alone is insufficient. " +
				"Use workspace edit --workspace MANIFEST --add-plugin PLUGIN --ref REPOSITORY=RELEASE --apply to build selected source against the verified SDK. " +
				"MANIFEST is an absolute workspace manifest path or directory. " +
				"Installing an archive or version in place of a selected managed source breaks source readiness. " +
				"Use a separate consumer workspace for installed versions. Ordinary desktop-profile admission is a separate policy."
		}
		if parts[0] == credentialsGroup {
			describeCredentialCommand(leaf, operation)
		}
		flags := leaf.Flags()
		flags.StringVar(&command.workspace, "workspace", "", "explicit workspace name, UUID, manifest or directory")
		flags.StringVar(&command.root, "root", "", "registered repository collection root for workspace names")
		jsonUsage, waitDefault := "suppress human diagnostics; stdout is always JSON", false
		if parts[0] == credentialsGroup {
			jsonUsage, waitDefault = "print the JSON response envelope instead of the human answer", true
		}
		flags.Bool("json", false, jsonUsage)
		if parts[0] != extensionsGroup {
			flags.BoolVar(&command.wait, "wait", waitDefault, "wait for accepted mutation completion")
		}
		flags.DurationVar(&command.timeout, "timeout", 30*time.Second, "maximum wait; timeout does not cancel mutation")
		if parts[0] == extensionsGroup {
			flags.Lookup("timeout").Usage = "maximum request duration (up to 30s); cancellation stops waiting for this read"
		}
		var prepare func([]string) error
		switch parts[0] {
		case connectionGroup:
			prepare = bindConnectionControlCommand(command, leaf)
		case pluginGroup:
			prepare = bindPluginControlCommand(command, flags)
		case settingsGroup:
			prepare = bindSettingsControlCommand(command, flags, in)
		case extensionsGroup:
			prepare = bindExtensionControlCommand(command, flags)
		case operationGroup:
			prepare = bindOperationControlCommand(command, flags)
		case credentialsGroup:
			prepare = bindCredentialControlCommand(command, flags, in)
		default:
			prepare = func(args []string) error {
				if len(args) != 0 && command.workspace != "" && command.workspace != args[0] {
					return devcontract.Fail(exitInvalid, "conflicting_target", "positional workspace and --workspace disagree")
				}
				target, err := controlTarget(command.workspace, args, "positional workspace and --workspace disagree")
				if err != nil {
					return err
				}
				command.workspace = target
				command.params = devcontrol.EmptyParams{}
				return nil
			}
		}
		leaf.RunE = func(cmd *cobra.Command, args []string) error {
			if command.timeout <= 0 {
				return controlUsage("timeout must be positive")
			}
			if parts[0] == extensionsGroup && command.timeout > 30*time.Second {
				return controlUsage("extension diagnostics timeout must not exceed 30s")
			}
			if len(args) > 1 {
				return controlUsage("at most one positional target is accepted")
			}
			if err := prepare(args); err != nil {
				return err
			}
			return execute(cmd, *command)
		}
		parent := groups[parts[0]]
		if len(parts) == 3 {
			parent = dev
		}
		parent.AddCommand(leaf)
	}
}

func controlUsage(message string) error {
	return devcontract.Fail(exitUsage, "usage", message)
}

func controlTarget(explicit string, positionals []string, disagreement string) (string, error) {
	if len(positionals) == 0 {
		return explicit, nil
	}
	if explicit != "" && explicit != positionals[0] {
		return "", controlUsage(disagreement)
	}
	return positionals[0], nil
}

func requireControlID(id string) error {
	if strings.TrimSpace(id) == "" || strings.ContainsAny(id, "/\\\x00\r\n") {
		return controlUsage("a valid explicit ID is required")
	}
	return nil
}

// Explicit path syntax never falls back to a registry lookup. With a collection
// selected, a bare slug wins even when the caller has a same-named directory.
func workspaceSelectorIsName(root, selector string) bool {
	if selector == "" || selector == "." || selector == ".." || selector == "workspace.json" ||
		filepath.IsAbs(selector) || strings.ContainsAny(selector, "/\\") {
		return false
	}
	if root != "" {
		return true
	}
	_, err := os.Lstat(selector)
	return os.IsNotExist(err)
}

func resolveControlWorkspace(ctx context.Context, root, explicit string) (devcontract.ResolvedWorkspace, error) {
	var command workspaceCommand
	command.verb, command.root, command.target = workspaceInspect, root, explicit
	w, _, err := resolveWorkspaceCLI(ctx, command)
	return w.ResolvedWorkspace, err
}

func missingControlDiscovery(stateRoot string) error {
	failure := devcontract.Fail(exitUnavailable, "instance_not_running", "no instance discovery in the selected profile; use the same HOME and state directory as launch before assuming the host stopped")
	failure.Details = map[string]any{"selectedStateRoot": stateRoot, "authenticated": false}
	return failure
}

func connectControl(ctx context.Context, workspace devcontract.ResolvedWorkspace, actual *devcontrol.InstanceInspection) (*devcontrol.Client, devcontract.Response, error) {
	var empty devcontract.Response
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, empty, err
	}
	profile, err := instance.Resolve(instance.Options{Workspace: workspace.ManifestPath, StateRoot: workspace.StateRoot, Home: home})
	if err != nil {
		return nil, empty, err
	}
	// Opening a store creates its directory. A lookup with a different HOME
	// must not create a second profile just to report missing discovery.
	if _, statErr := os.Lstat(profile.RuntimeRoot); os.IsNotExist(statErr) {
		return nil, empty, missingControlDiscovery(workspace.StateRoot)
	}
	store, err := devsession.OpenDiscoveryStore(profile.RuntimeRoot)
	if err != nil {
		return nil, empty, devcontract.Fail(exitInvalid, "invalid_discovery", "cannot open private workspace discovery")
	}
	discovery, err := store.Read(ctx, workspace.Manifest.WorkspaceID, "")
	if err != nil {
		return nil, empty, controlDiscoveryError(workspace.StateRoot, err)
	}
	host, err := workspace.RepositoryPath("omniview")
	if err != nil {
		return nil, empty, err
	}
	if discovery.StateRoot != workspace.StateRoot || discovery.Process.Source != host || discovery.Process.Role != "host" || discovery.Endpoints.Control == nil {
		return nil, empty, devcontract.Fail(exitInvalid, "conflicting_target", "discovered instance does not match the selected workspace source/profile")
	}
	expected := devsession.ProcessOwner{WorkspaceID: discovery.WorkspaceID, Generation: discovery.Generation, Role: "host", Source: host}
	if err = devsession.VerifyOwnedProcess(discovery.Process, expected); err != nil {
		return nil, empty, devcontract.Fail(exitInvalid, "stale_target", "discovered process identity is no longer owned by this generation")
	}
	token, err := os.ReadFile(discovery.TokenFile)
	if err != nil {
		return nil, empty, devcontract.Fail(exitUnauthorized, "unauthorized", "cannot read private control token")
	}
	client, err := devcontrol.NewClient(*discovery.Endpoints.Control, token, discovery.WorkspaceID, discovery.Generation)
	if err != nil {
		return nil, empty, err
	}
	response, err := client.Call(ctx, "instance.inspect", devcontrol.EmptyParams{})
	if err != nil {
		client.Close()
		var failure *devcontract.Error
		if errors.As(err, &failure) && failure.Code == "stale_target" && response.ProtocolVersion != devcontract.ProtocolVersion &&
			response.WorkspaceID == discovery.WorkspaceID && response.Generation == discovery.Generation {
			return nil, empty, devcontract.Fail(exitInvalid, "stale_target", fmt.Sprintf("instance.inspect returned protocol %d; controller expects %d; %s", response.ProtocolVersion, devcontract.ProtocolVersion, controllerBuildHint))
		}
		return nil, empty, err
	}
	if json.Unmarshal(response.Result, actual) != nil {
		client.Close()
		return nil, empty, devcontract.Fail(exitOperation, "invalid_response", "control endpoint returned an invalid instance descriptor")
	}
	if actual.SchemaVersion != devcontract.SchemaVersion {
		client.Close()
		return nil, empty, devcontract.Fail(exitInvalid, "stale_target", fmt.Sprintf("instance.inspect returned schema %d; controller expects %d; %s", actual.SchemaVersion, devcontract.SchemaVersion, controllerBuildHint))
	}
	if actual.Kind != "development" || actual.WorkspaceID != workspace.Manifest.WorkspaceID || actual.InstanceID != discovery.InstanceID || actual.Generation != discovery.Generation || actual.StateRoot != workspace.StateRoot || actual.Process != discovery.Process || actual.Endpoints.Control == nil || *actual.Endpoints.Control != *discovery.Endpoints.Control {
		client.Close()
		return nil, empty, devcontract.Fail(exitInvalid, "stale_target", "authenticated endpoint identity differs from the selected discovery generation")
	}
	return client, response, nil
}

func controlDiscoveryError(stateRoot string, err error) error {
	if errors.Is(err, os.ErrNotExist) {
		return missingControlDiscovery(stateRoot)
	}
	var record *devsession.RecordError
	if errors.As(err, &record) {
		failure := devcontract.Fail(exitInvalid, "invalid_discovery", record.Error()+"; "+controllerBuildHint)
		failure.Details = map[string]any{"record": record.Kind, "reason": record.Reason, "supportedSchemaVersion": devcontract.SchemaVersion}
		return failure
	}
	return devcontract.Fail(exitInvalid, "invalid_discovery", fmt.Sprintf("cannot validate discovery (expected schema %d); preserve state, check ownership and private permissions; %s", devcontract.SchemaVersion, controllerBuildHint))
}
