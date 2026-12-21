package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/omniviewdev/omniview/internal/devcontract"
	"github.com/omniviewdev/omniview/internal/devoutputs"
	"github.com/omniviewdev/omniview/internal/devsdk"
	"github.com/omniviewdev/omniview/internal/devworkspace"
)

const (
	workspaceEvidence       = "evidence"
	workspacePreflight      = "preflight"
	workspaceRollback       = "rollback"
	workspaceCollections    = "collections"
	workspacePaths          = "paths"
	workspaceUnlink         = "unlink"
	workspaceProfile        = "profile"
	workspaceEdit           = "edit"
	workspaceLink           = "link"
	workspaceRestart        = "restart"
	workspaceDown           = "down"
	workspaceSupervise      = "supervise"
	workspaceInit           = "init"
	workspaceCreate         = "create"
	workspaceGroup          = "workspace"
	workspaceInspect        = "inspect"
	workspaceResume         = "resume"
	browserMode             = "browser"
	stickyPolicy            = "sticky"
	workspaceFollow         = "follow"
	defaultFollowInterval   = 30 * time.Second
	defaultWorkspaceTimeout = 20 * time.Minute
	workspaceRecover        = "recover"
	workspaceStopped        = "stopped"
	workspaceResetModules   = "reset-modules"
	workspaceRefresh        = "refresh"
	workspaceUpdate         = "update"
)

type repeatedWorkspaceFlag []string

func (v *repeatedWorkspaceFlag) String() string         { return strings.Join(*v, ",") }
func (v *repeatedWorkspaceFlag) Set(value string) error { *v = append(*v, value); return nil }
func (v *repeatedWorkspaceFlag) Type() string           { return "string" }

type workspaceCommand struct {
	restoreWorktree                                                                             string
	verb, root, target, explicit, name, slug, stateRoot, linkEvidence                           string
	modulePath, marker                                                                          string
	producer, consumer, preserveAt                                                              string
	ownership, observeUI                                                                        bool
	json, start, deleteState, deleteBranches, apply, check                                      bool
	repositories, plugins, refs, addRepositories, removeRepositories, addPlugins, removePlugins repeatedWorkspaceFlag
	sources, sourceRefs, sourceDirectories                                                      repeatedWorkspaceFlag
	ports                                                                                       repeatedWorkspaceFlag
	upstreams                                                                                   repeatedWorkspaceFlag
	interval                                                                                    time.Duration
	portPolicy                                                                                  string
	launch                                                                                      devworkspace.LaunchOptions
	supplied                                                                                    map[string]bool
}

func addWorkspaceCommands(root *cobra.Command) {
	group := &cobra.Command{Use: workspaceGroup, Short: "Manage development workspaces"}
	for _, verb := range []string{
		workspaceInit, workspaceCreate, "up", workspacePreflight, workspaceRefresh, workspaceUpdate, workspaceFollow, workspaceRecover, workspaceEvidence,
		"ownership", "bindings", "reconcile-output",
		"verify-reload",
		workspaceDown, workspaceRestart, workspaceEdit, workspaceLink, removeVerb, workspaceProfile, workspaceInspect, workspacePaths, listVerb, workspaceCollections, workspaceUnlink, workspaceResetModules,
		workspaceResume, workspaceRollback, workspaceSupervise,
	} {
		group.AddCommand(newWorkspaceCommand(verb, func(cmd *cobra.Command, c workspaceCommand) error {
			_, code := executeWorkspaceCommand(cmd.Context(), c, cmd.OutOrStdout(), cmd.ErrOrStderr())
			return commandExit(code)
		}))
	}
	group.AddCommand(newCheckCommand(), newPNPMLockCommand(), newRetainedCommand())
	root.AddCommand(group)
	addRepositoryCommands(root)
}

func newWorkspaceCommand(verb string, execute func(*cobra.Command, workspaceCommand) error) *cobra.Command {
	c := workspaceCommand{verb: verb, supplied: map[string]bool{}}
	cmd := &cobra.Command{Use: verb + " [NAME]", Short: "Workspace " + verb}
	if verb == workspaceInit || verb == listVerb || verb == workspaceCollections {
		cmd.Use = verb
	}
	flags := cmd.Flags()
	flags.StringVar(&c.root, "root", "", "machine-local source registry/collection root")
	flags.StringVar(&c.explicit, workspaceGroup, "", "workspace name, UUID, manifest or directory (use ./name for a relative path)")
	flags.BoolVar(&c.json, "json", false, "machine-readable output; diagnostics remain stderr")
	launchFlags := func() {
		flags.StringVar(&c.launch.Mode, "mode", browserMode, "browser or native")
		flags.StringVar(&c.launch.UI, "ui", "", "current or next; overrides OMNIVIEW_UI, saved selection, then current")
		flags.BoolVar(&c.launch.MCP, "mcp", false, "enable authenticated native MCP; private confirmation unavailable, use native without --mcp for confirmed actions")
		flags.BoolVar(&c.launch.IsolatedPluginHome, "isolated-plugin-home", false, "run plugins with an isolated home instead of the user's home")
		flags.BoolVar(&c.launch.Watch, "watch", true, "own source build/watch for the session lifetime")
		flags.BoolVar(&c.launch.LiveFrontend, "live-frontend", true, "run actual strict host Vite and HMR")
		flags.StringVar(&c.launch.PluginRuntime, "plugin-runtime", devworkspace.PluginRuntimeManaged, "managed (linked sources) or archive (installed static archives; requires --mode browser --watch=false --live-frontend=false)")
		flags.StringVar(&c.linkEvidence, "link-evidence", "", "optional FILE containing the pinned pnpm protocol probe report (JSON); up and create --start otherwise use the collection's stored report, or run the probe once and store it")
		flags.StringVar(&c.launch.BaselineSource, "seed-from", "", "stopped source state root; safe-preferences-and-inactive-inventory-v1 copies only allowlisted safe preferences and inactive plugin inventory, not a profile clone; excludes Grafana connections/credentials and metric bindings/configuration")
		flags.StringVar(&c.launch.BaselineVersion, "seed-version", "", "nonsecret baseline source build version")
		flags.DurationVar(&c.launch.Timeout, "timeout", defaultWorkspaceTimeout, "bounded build/readiness deadline")
	}
	if c.verb == workspaceCreate || c.verb == workspaceEdit || c.verb == "up" {
		flags.StringVar(&c.portPolicy, "port-policy", "", "sticky or strict durable listener policy")
		flags.Var(&c.ports, "port", "ROLE=PORT override (repeatable); 0 clears")
	}
	switch c.verb {
	case workspaceInit:
		flags.Var(&c.sources, "source", "ID=source-path (repeatable)")
		flags.Var(&c.sourceRefs, "source-ref", "ID=default-ref (repeatable)")
		flags.Var(&c.sourceDirectories, "source-directory", "ID=worktree-directory (repeatable)")
	case workspaceCreate:
		flags.StringVar(&c.name, "name", "", "workspace display name")
		flags.Var(&c.repositories, "repo", "selected repository ID (repeatable)")
		flags.Var(&c.plugins, "plugin", "plugin ID from committed plugin.yaml; explicit --repo providers take precedence, unresolved IDs require unambiguous offline discovery (repeatable)")
		flags.Var(&c.refs, "ref", "ID=ref override (repeatable)")
		flags.BoolVar(&c.start, "start", false, "build and launch after creation")
		flags.StringVar(&c.stateRoot, "state-root", "", "absolute canonical path ending in /state under a dedicated absent or empty container, without symlinks (e.g. /private/tmp/example/profile/state)")
		launchFlags()
	case "up", workspacePreflight:
		launchFlags()
		if c.verb == workspacePreflight {
			cmd.Short = "Report all launch input prerequisites without installing or starting"
			flags.BoolVar(&c.ownership, "ownership", false, "deep read-only inspection of all selected dependency and producer ownership")
		}
	case workspaceRefresh, workspaceUpdate, workspaceFollow, workspaceRecover:
		if c.verb == workspaceUpdate || c.verb == workspaceFollow {
			flags.Var(&c.repositories, "repo", "selected repository ID to observe or fast-forward (repeatable)")
		}
		if c.verb == workspaceUpdate {
			cmd.Short = "Fetch and safely update configured workspace upstreams"
			cmd.Long = "Fetch selected configured upstream branches and apply one safe cohort " +
				"through the workspace lifecycle. --check only reports the plan and never stops the app " +
				"or changes worktrees. " +
				"Running workspaces return to ready; stopped workspaces remain stopped. " +
				"Omitted launch flags preserve saved options. Pins and tags are skipped; " +
				"no reset, stash, clean, merge or rebase runs automatically."
			flags.BoolVar(&c.check, "check", false, "fetch and report available updates and blockers without applying")
		}
		if c.verb == workspaceFollow {
			cmd.Short = "Observe workspace upstreams in the foreground"
			cmd.Long = "Observe selected configured upstream branches in the foreground. " +
				"--apply explicitly permits safe updates, dependency installation and execution of upstream code " +
				"with your local permissions; this is not a sandbox. Omitted launch flags preserve saved options. " +
				"Stopped workspaces stay stopped. Ctrl-C stops following; an idle app stays running. " +
				"--watch still controls only the local build graph. " +
				"--json streams one diagnostic object per observation."
			flags.DurationVar(&c.interval, "interval", defaultFollowInterval, "upstream observation interval (minimum 5s)")
			flags.BoolVar(&c.apply, "apply", false,
				"explicitly trust selected upstream code and apply safe updates automatically")
		}
		launchFlags()
	case workspaceEvidence:
		flags.StringVar(&c.linkEvidence, "link-evidence", "", "FILE containing a successful pinned pnpm protocol probe report; applies links, omit to inspect saved proof")
	case "verify-reload":
		flags.StringVar(&c.modulePath, "module", "", "Vite module URL path for edited source")
		flags.StringVar(&c.marker, "marker", "", "unique standalone source marker, delimited by quotes or whitespace")
	case workspaceDown, workspaceRestart:
		flags.DurationVar(&c.launch.Timeout, "timeout", defaultWorkspaceTimeout, "bounded stop/restart wait")
		if c.verb == workspaceRestart {
			cmd.Long = "Restart using saved launch settings and protocol evidence. " +
				"Launch flags are not accepted; use workspace refresh to change saved launch settings."
		}
	case workspaceEdit:
		cmd.Long = "Change source selection. Plain edit requires a stopped workspace; run " +
			"omniview-dev workspace down --workspace MANIFEST first. " +
			"--apply manages stopping and refresh using retained launch settings and protocol evidence."
		flags.BoolVar(&c.apply, "apply", false, "apply edits and refresh; restart only a previously running workspace")
		flags.DurationVar(&c.launch.Timeout, "timeout", 0, "single deadline for --apply, including stop and readiness (default: saved launch timeout)")
		flags.StringVar(&c.name, "name", "", "new display name")
		flags.StringVar(&c.slug, "slug", "", "new workspace slug")
		flags.Var(&c.addRepositories, "add-repo", "repository ID (repeatable)")
		flags.Var(&c.removeRepositories, "remove-repo", "repository ID (repeatable)")
		flags.Var(&c.addPlugins, "add-plugin", "plugin ID (repeatable)")
		flags.Var(&c.removePlugins, "remove-plugin", "plugin ID (repeatable)")
		flags.Var(&c.refs, "ref", "ID=ref override (repeatable)")
		flags.Var(&c.upstreams, "upstream", "ID=REMOTE/BRANCH update policy (repeatable); does not change the selected ref")
	case workspaceLink:
		flags.StringVar(&c.linkEvidence, "link-evidence", "", "FILE containing the actual successful pinned pnpm protocol probe report (JSON)")
	case removeVerb:
		flags.BoolVar(&c.deleteState, "delete-state", false, "explicitly delete owned stopped profile state")
		flags.BoolVar(&c.deleteBranches, "delete-branches", false, "explicitly delete owned feature branches")
	case workspaceProfile:
		flags.StringVar(&c.stateRoot, "state-root", "", "absolute canonical path ending in /state under a dedicated absent or empty container, without symlinks (e.g. /private/tmp/example/profile/state)")
	case "ownership":
		cmd.Short = "Inspect all selected dependency and producer boundaries without changing metadata or files"
	case "bindings":
		cmd.Short = "Generate bindings through the stopped managed workspace task producer"
	case "reconcile-output":
		cmd.Short = "Preserve one changed producer output externally and restore its committed baseline"
		flags.StringVar(&c.producer, "producer", "", "bindings, distribution, shims, yaml-worker, or whole-boundary preservation: modules, vite-loader-cache, vite-cache, typescript-cache")
		flags.StringVar(&c.consumer, "consumer", "", "absolute selected producer consumer directory")
		flags.StringVar(&c.preserveAt, "preserve-at", "", "unused absolute path inside an existing private canonical same-filesystem parent outside the collection and profile")
	case workspaceResetModules:
		cmd.Short = "Delete and reinstall owned dependency trees of a stopped workspace"
		cmd.Long = "Explicit recovery for an externally changed dependency tree (for example a stray pnpm install). " +
			"The workspace must be stopped and linked. Every journal-owned node_modules tree and dependency cache " +
			"(TypeScript, Vite loader and Vite optimizer caches) and any node_modules at the selected package roots " +
			"is deleted and reinstalled through the recorded composition installer. Foreign bytes are never adopted; " +
			"distributions, bindings, shims and other outputs are left untouched. During an interrupted unlink or remove " +
			"it only deletes those trees; rerun the interrupted command afterwards."
	case workspaceCollections:
		cmd.Short = "List validated collections associated with this Git repository without selecting a profile"
	case workspaceInspect:
		flags.BoolVar(&c.observeUI, "observe-ui", false, "inspect mounted current or next shell documents and plugin state; not artifact or rendering proof")
	case workspaceResume:
		flags.StringVar(&c.restoreWorktree, "restore-worktree", "", "explicitly recreate a missing stopped checkout by repository ID only when its Git registration is absent and its owned tip is unchanged; uncommitted files cannot be recovered")
	case workspacePaths, listVerb, workspaceUnlink, workspaceRollback, workspaceSupervise:
	}
	cmd.RunE = func(cmd *cobra.Command, positionals []string) error {
		c.supplied = map[string]bool{}
		flags.Visit(func(f *pflag.Flag) { c.supplied[f.Name] = true })
		if err := func() error {
			if len(positionals) > 1 {
				return devcontract.Fail(exitUsage, "usage", "at most one workspace target is accepted")
			}
			if len(positionals) == 1 {
				c.target = positionals[0]
			}
			if c.explicit != "" && c.target != "" && c.explicit != c.target {
				return devcontract.Fail(exitInvalid, "conflicting_target", "workspace arguments disagree")
			}
			if c.explicit != "" {
				c.target = c.explicit
			}
			if (c.verb == workspaceInit || c.verb == listVerb) && c.target != "" {
				return devcontract.Fail(exitUsage, "usage", "this command accepts --root, not a workspace target")
			}
			if c.verb == workspaceCollections && (c.target != "" || c.root != "") {
				return devcontract.Fail(exitUsage, "usage", "collections accepts no target or --root; run from a Git checkout, then select a listed root explicitly")
			}
			if c.supplied[workspaceGroup] && c.explicit == "" {
				return devcontract.Fail(exitUsage, "usage", "--workspace requires a nonempty selector")
			}
			if c.supplied["state-root"] && c.stateRoot == "" {
				return devcontract.Fail(exitUsage, "usage", "--state-root requires a canonical path ending in /state")
			}
			if c.verb == workspaceEdit && c.supplied["timeout"] && !c.apply {
				return devcontract.Fail(exitUsage, "usage", "edit --timeout requires --apply")
			}
			if c.verb == workspaceEvidence && c.supplied["link-evidence"] && c.linkEvidence == "" {
				return devcontract.Fail(exitUsage, "invalid_link_evidence", "--link-evidence requires a report file path")
			}
			if c.verb == workspaceCreate && !c.start && c.supplied["link-evidence"] {
				return devcontract.Fail(exitUsage, "usage", "create --link-evidence requires --start; otherwise supply --link-evidence FILE on workspace up")
			}
			if c.supplied["timeout"] && c.launch.Timeout <= 0 {
				return devcontract.Fail(exitUsage, "usage", "timeout must be positive")
			}
			if c.verb == workspaceFollow && c.interval < 5*time.Second {
				return devcontract.Fail(exitUsage, "usage", "follow interval must be at least 5s")
			}
			return nil
		}(); err != nil {
			return err
		}
		return execute(cmd, c)
	}
	return cmd
}

func workspaceAssignments(values []string) (map[string]string, error) {
	result := map[string]string{}
	for _, value := range values {
		key, item, ok := strings.Cut(value, "=")
		if !ok || key == "" || item == "" {
			return nil, devcontract.Fail(exitUsage, "usage", "mapping flags require nonempty ID=value")
		}
		if _, exists := result[key]; exists {
			return nil, devcontract.Fail(exitUsage, "duplicate_selection", "mapping ID selected more than once")
		}
		result[key] = item
	}
	return result, nil
}

func workspaceCollectionRoot(explicit string) (string, error) {
	if explicit != "" {
		return devcontract.CanonicalPath(explicit)
	}
	directory, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if _, err = os.Stat(filepath.Join(directory, ".omniview-dev", "repositories.json")); err == nil {
			return directory, nil
		} else if !os.IsNotExist(err) {
			return "", err
		}
		parent := filepath.Dir(directory)
		if parent == directory {
			break
		}
		directory = parent
	}
	return "", devcontract.Fail(exitUnavailable, "missing_registry", "select --root COLLECTION or run inside an initialized collection; discover known roots with workspace collections from a host checkout")
}

// workspaceManagerOptions are the options every CLI verb opens a collection
// with: lifecycle operations require a stopped workspace, and builds judge a
// published plugin SDK under the production release policy (a released tag at
// or above the controller's own pinned SDK). The policy is a constructor input;
// nothing reads it from the environment.
func workspaceManagerOptions() devworkspace.Options {
	return devworkspace.Options{Stopped: devworkspace.RequireStopped, SDKPolicy: devsdk.ReleasePolicy()}
}

func resolveWorkspaceCLI(ctx context.Context, c workspaceCommand) (devworkspace.Workspace, *devworkspace.Manager, error) {
	// An explicit manifest/path is authoritative; an invalid explicit context can
	// never fall through to another registry workspace or production state.
	if !workspaceSelectorIsName(c.root, c.target) {
		return resolveExplicitWorkspace(ctx, c)
	}
	root, err := workspaceCollectionRoot(c.root)
	if err != nil {
		return devworkspace.Workspace{}, nil, err
	}
	manager, err := devworkspace.Open(root, workspaceManagerOptions())
	if err != nil {
		return devworkspace.Workspace{}, nil, err
	}
	w, err := manager.Inspect(ctx, c.target)
	if err != nil {
		return w, manager, err
	}
	resolved, err := devcontract.ResolveWorkspace(devcontract.ResolveOptions{Explicit: w.ManifestPath, EnvironmentManifest: os.Getenv(devcontract.WorkspaceEnvironment), StateRoot: os.Getenv("OMNIVIEW_STATE_DIR")})
	if err != nil {
		return w, manager, err
	}
	w.ResolvedWorkspace = resolved
	return w, manager, nil
}

func workspaceLaunchOptions(c workspaceCommand, w devworkspace.Workspace) (devworkspace.LaunchOptions, error) {
	options, _, err := workspaceLaunchPlan(c, w)
	return options, err
}

func workspaceLaunchPlan(c workspaceCommand, w devworkspace.Workspace) (devworkspace.LaunchOptions, workspaceLaunchSelection, error) {
	savedUI := false
	options := c.launch
	if previous, err := devworkspace.LaunchDefaults(w); err == nil {
		savedUI = previous.UI != ""
		if options.LinkEvidence.Protocol == "" {
			options.LinkEvidence = previous.LinkEvidence
		}
		if !c.supplied["ui"] {
			options.UI = previous.UI
		}
		if c.verb == "up" || c.verb == workspaceRefresh || c.verb == workspaceUpdate ||
			c.verb == workspaceFollow || c.verb == workspaceRecover || c.verb == workspacePreflight {
			applySavedLaunchDefaults(c, &options, previous)
		}
	} else if !os.IsNotExist(err) {
		return options, workspaceLaunchSelection{}, err
	}
	options, err := workspaceLaunchInputs(c, options)
	return options, launchSelection(c, options, savedUI), err
}

// workspaceLaunchInputs also validates create inputs without reading workspace state.
func workspaceLaunchInputs(c workspaceCommand, options devworkspace.LaunchOptions) (devworkspace.LaunchOptions, error) {
	evidence := c.linkEvidence
	if err := devworkspace.ResolveLaunchUI(&options, c.supplied["ui"]); err != nil {
		return options, err
	}
	if evidence == "" && c.supplied["link-evidence"] {
		return options, devcontract.Fail(exitUsage, "invalid_link_evidence", "--link-evidence requires a report file path")
	}
	if evidence != "" {
		if strings.HasPrefix(strings.TrimSpace(evidence), "{") || strings.HasPrefix(strings.TrimSpace(evidence), "[") {
			return options, devcontract.Fail(exitUsage, "invalid_link_evidence", "--link-evidence expects a report file path, not inline JSON; see docs/development-cli.md#protocol-evidence")
		}
		raw, err := os.ReadFile(evidence)
		if err != nil {
			failure := devcontract.Fail(exitUnavailable, "link_evidence_required", "cannot read protocol report FILE; provide --link-evidence FILE from the successful pinned protocol probe; see docs/development-cli.md#protocol-evidence")
			// File paths are useful for missing input, but arbitrary inline input
			// and filesystem errors must not become diagnostic payloads.
			if os.IsNotExist(err) && !strings.ContainsAny(evidence, "\x00\r\n@=?#") && !strings.Contains(evidence, "://") {
				failure.Details = map[string]any{"reportFile": evidence}
			}
			return options, failure
		}
		// Decode into a fresh value: absent fields must not inherit saved proof.
		var proof devworkspace.LinkProtocolEvidence
		err = json.Unmarshal(raw, &proof)
		options.LinkEvidence = proof
		if err != nil {
			return options, devcontract.Fail(exitUsage, "invalid_link_evidence", "pinned protocol probe report is invalid JSON")
		}
		if err = options.ValidateProof(); err != nil {
			return options, err
		}
	} else if c.root != "" && c.verb != "up" && c.verb != workspaceCreate {
		stored, err := devworkspace.StoredLinkProtocolEvidence(c.root, options.LinkEvidence)
		if err != nil {
			return options, err
		}
		options.LinkEvidence = stored
	}
	if options.BaselineSource != "" {
		canonical, err := devcontract.CanonicalPath(options.BaselineSource)
		if err != nil {
			return options, err
		}
		options.BaselineSource = canonical
	}
	return options, nil
}

// deriveLinkEvidence gives a launch that named no --link-evidence the pinned pnpm protocol evidence: the one it holds, the collection's stored report, or the report of a
// probe it runs (devworkspace.EnsureLinkProtocolEvidence). The probe ends at the command's --timeout and when the process is interrupted or terminated, and disposes of
// what it made on the way out. Evidence that could not be had is the exit of a missing report, with a sentence that says how to go on.
func deriveLinkEvidence(ctx context.Context, collection string, options devworkspace.LaunchOptions, diagnostics io.Writer) (devworkspace.LinkProtocolEvidence, error) {
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	if options.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, options.Timeout)
		defer cancel()
	}
	evidence, err := devworkspace.EnsureLinkProtocolEvidence(ctx, collection, options.LinkEvidence, diagnostics)
	if err != nil {
		var issue *devcontract.Error
		if errors.As(err, &issue) && issue.Code == "link_protocol_unproved" {
			return options.LinkEvidence, err
		}
		message := err.Error()
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			message = "it was interrupted (" + message + ")"
		}
		return options.LinkEvidence, devcontract.Fail(exitUnavailable, "link_protocol_probe_failed", message+"; retry the command, or pass --link-evidence FILE from a probe run on a machine that can reach the registry (docs/development-cli.md#protocol-evidence)")
	}
	return evidence, nil
}

func executeWorkspaceCommand(ctx context.Context, c workspaceCommand, out, diagnostics io.Writer) (bool, int) {
	var value any
	var selection workspaceLaunchSelection
	fail := func(err error) (bool, int) {
		var ownershipConflict *devoutputs.Conflict
		if errors.As(err, &ownershipConflict) {
			if c.json {
				_ = json.NewEncoder(out).Encode(map[string]any{"error": ownershipConflict})
			} else {
				fmt.Fprintln(diagnostics, ownershipConflict)
			}
			return true, 4
		}
		var payload *devcontract.Error
		if !errors.As(err, &payload) {
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				payload = devcontract.Fail(exitInterrupted, "timeout", "workspace operation interrupted or timed out; inspect the selected workspace before retrying")
			} else {
				payload = devcontract.Fail(exitOperation, "operation_failed", err.Error())
			}
		}
		if payload.Exit == 0 {
			payload.Exit = 5
		}
		var plan *devworkspace.UpdatePlan
		if result, ok := value.(devworkspace.RefreshResult); ok {
			plan = result.Plan
		}
		if c.json {
			response := map[string]any{"error": payload}
			if plan != nil {
				response["plan"] = plan
			}
			_ = json.NewEncoder(out).Encode(response)
		} else {
			if plan != nil {
				printWorkspaceUpdatePlan(diagnostics, *plan)
			}
			fmt.Fprintf(diagnostics, "%s: %s\n", payload.Code, payload.Message)
			if issues, ok := payload.Details["issues"].([]*devcontract.Error); ok && len(issues) > 1 {
				for _, issue := range issues[1:] {
					fmt.Fprintf(diagnostics, "%s: %s\n", issue.Code, issue.Message)
				}
			}
			if blocked, ok := payload.Details["blockedChecks"].([]string); ok {
				fmt.Fprintf(diagnostics, "Not checked: %s\n", strings.Join(blocked, ", "))
			}
		}
		return true, devcontract.ExitCode(payload)
	}
	var err error
	switch c.verb {
	case workspaceCollections:
		directory, cwdErr := os.Getwd()
		if cwdErr != nil {
			return fail(cwdErr)
		}
		value, err = devworkspace.DiscoverCollections(ctx, directory)
	case workspaceInit:
		root := c.root
		if root == "" {
			root, err = os.Getwd()
			if err != nil {
				return fail(err)
			}
		}
		paths, parseErr := workspaceAssignments(c.sources)
		if parseErr != nil {
			return fail(parseErr)
		}
		refs, parseErr := workspaceAssignments(c.sourceRefs)
		if parseErr != nil {
			return fail(parseErr)
		}
		directories, parseErr := workspaceAssignments(c.sourceDirectories)
		if parseErr != nil {
			return fail(parseErr)
		}
		ids := make([]string, 0, len(paths))
		for id := range paths {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		specs := make([]devworkspace.SourceSpec, 0, len(paths))
		for _, id := range ids {
			specs = append(specs, devworkspace.SourceSpec{ID: id, Path: paths[id], DefaultRef: refs[id], Directory: directories[id]})
		}
		for id := range refs {
			if _, ok := paths[id]; !ok {
				return fail(devcontract.Fail(exitUsage, "unselected_ref", "--source-ref must name an explicit --source"))
			}
		}
		for id := range directories {
			if _, ok := paths[id]; !ok {
				return fail(devcontract.Fail(exitUsage, "unselected_directory", "--source-directory must name an explicit --source"))
			}
		}
		value, err = devworkspace.Init(ctx, devworkspace.InitOptions{Root: root, Sources: specs})
	case workspaceCreate, listVerb:
		root, rootErr := workspaceCollectionRoot(c.root)
		if rootErr != nil {
			return fail(rootErr)
		}
		manager, openErr := devworkspace.Open(root, workspaceManagerOptions())
		if openErr != nil {
			return fail(openErr)
		}
		if c.verb == listVerb {
			value, err = manager.List(ctx)
			break
		}
		if c.target == "" {
			return fail(devcontract.Fail(exitUsage, "usage", "create requires a workspace slug"))
		}
		refs, parseErr := workspaceAssignments(c.refs)
		if parseErr != nil {
			return fail(parseErr)
		}
		ports, portErr := workspacePortPolicy(c, devcontract.PortPolicy{Policy: stickyPolicy, Overrides: nil}, c.plugins)
		if portErr != nil {
			return fail(portErr)
		}
		c.root = manager.Root
		create := devworkspace.CreateOptions{
			Slug: c.target, DisplayName: c.name, Repositories: c.repositories, Plugins: c.plugins,
			Refs: refs, Ports: ports, StateRoot: c.stateRoot, LaunchPreferences: nil, Baseline: nil,
		}
		if profileErr := manager.PreflightCreateProfile(&create); profileErr != nil {
			return fail(profileErr)
		}
		options, optionErr := workspaceLaunchInputs(c, c.launch)
		if c.start {
			var cancel context.CancelFunc
			ctx, cancel = context.WithTimeout(ctx, options.Timeout)
			defer cancel()
			report, assessErr := manager.AssessCreateLaunch(ctx, &create, options)
			if assessErr != nil {
				return fail(assessErr)
			}
			if err = prepareWorkspaceLaunch(ctx, c, report, &options, optionErr, diagnostics); err != nil {
				return fail(err)
			}
		} else if optionErr != nil {
			return fail(optionErr)
		} else if err = options.Validate(); err != nil {
			return fail(err)
		}
		selection = launchSelection(c, options, false)
		if workspaceLaunchOverride(c) {
			create.LaunchPreferences = options.Preferences()
		}
		var w devworkspace.Workspace
		w, err = manager.Create(ctx, create)
		if err != nil && w.Manifest.WorkspaceID != "" && w.Phase != "" {
			err = workspaceCreateFailure(err, w, manager.Root)
		}
		value = w
		if err == nil && c.start {
			value, err = manager.Start(ctx, w.Manifest.WorkspaceID, options, "", diagnostics)
		}
	case workspaceResume, workspaceRecover, workspaceRollback, removeVerb:
		target := c.target
		path := ""
		collection := c.root
		if target != "" && !workspaceSelectorIsName(c.root, target) {
			path = target
			if filepath.Base(path) == "workspace.json" {
				path = filepath.Dir(path)
			}
			path, err = devcontract.CanonicalPath(path)
			if err != nil {
				return fail(err)
			}
			if collection == "" {
				collection = filepath.Dir(filepath.Dir(path))
			}
		}
		root, rootErr := workspaceCollectionRoot(collection)
		if rootErr != nil {
			return fail(rootErr)
		}
		manager, openErr := devworkspace.Open(root, workspaceManagerOptions())
		if openErr != nil {
			return fail(openErr)
		}
		if path != "" {
			if filepath.Dir(path) != filepath.Join(root, "workspaces") {
				return fail(devcontract.Fail(exitInvalid, "conflicting_target", "explicit lifecycle workspace path is outside the selected collection"))
			}
			target = filepath.Base(path)
		}
		if target == "" {
			resolved, resolveErr := devcontract.ResolveWorkspace(devcontract.ResolveOptions{EnvironmentManifest: os.Getenv(devcontract.WorkspaceEnvironment), StateRoot: os.Getenv("OMNIVIEW_STATE_DIR")})
			if resolveErr != nil {
				return fail(resolveErr)
			}
			target = resolved.Manifest.WorkspaceID
		}
		target, err = manager.ValidateLifecycleContext(ctx, target, os.Getenv(devcontract.WorkspaceEnvironment), os.Getenv("OMNIVIEW_STATE_DIR"))
		if err != nil {
			return fail(err)
		}
		switch c.verb {
		case workspaceResume:
			if c.supplied["restore-worktree"] {
				value, err = manager.RestoreWorktree(ctx, target, c.restoreWorktree)
			} else {
				value, err = manager.ResumeWorkspace(ctx, target)
			}
			if err == nil {
				value, err = manager.Status(ctx, target)
			}
		case workspaceRecover:
			var recovered devworkspace.Workspace
			recovered, err = manager.PrepareRecovery(ctx, target)
			if err != nil {
				return fail(err)
			}
			c.root = root
			refresh, optionErr := workspaceRefreshOptions(c, recovered, diagnostics)
			if optionErr != nil {
				return fail(optionErr)
			}
			value, err = manager.Recover(ctx, recovered.Manifest.WorkspaceID, refresh)
		case workspaceRollback:
			err = manager.RollbackWorkspace(ctx, target)
			value = map[string]any{"rolledBack": err == nil}
		case removeVerb:
			value, err = manager.RemoveWorkspace(ctx, target, devworkspace.RemoveOptions{PurgeState: c.deleteState, DeleteBranches: c.deleteBranches}, diagnostics)
		}
	default:
		w, manager, resolveErr := resolveWorkspaceCLI(ctx, c)
		if resolveErr != nil {
			return fail(resolveErr)
		}
		if manager != nil {
			c.root = manager.Root
		}
		var linkIssue *devcontract.Error
		if manager != nil && (c.verb == "up" || c.verb == workspaceLink || c.verb == workspacePreflight) && c.linkEvidence == "" {
			evidence, evidenceErr := manager.LinkEvidence(ctx, w.Manifest.WorkspaceID)
			switch {
			case evidenceErr == nil:
				c.launch.LinkEvidence = evidence
			case os.IsNotExist(evidenceErr):
				// A fresh workspace has no retained evidence yet.
			case c.verb != workspacePreflight:
				return fail(evidenceErr)
			case !errors.As(evidenceErr, &linkIssue):
				linkIssue = devcontract.Fail(exitInvalid, "link_conflict", "cannot read retained dependency link state; inspect workspace ownership before launch")
			}
		}
		switch c.verb {
		case workspacePreflight:
			options, selected, optionErr := workspaceLaunchPlan(c, w)
			report, inputErr := devworkspace.PreflightLaunch(ctx, w, options, devsdk.ReleasePolicy()).WithInputs(optionErr, false)
			if inputErr != nil {
				return fail(inputErr)
			}
			if linkIssue != nil {
				report.Issues = append(report.Issues, linkIssue)
				report.Ready = false
			}
			report.OwnershipChecked = c.ownership
			if c.ownership {
				inspection, inspectionErr := devworkspace.InspectOwnership(ctx, w)
				if inspectionErr != nil {
					return fail(inspectionErr)
				}
				report.Ownership = &inspection
				if !inspection.Ready {
					report.Issues = append(report.Issues, devcontract.Fail(exitInvalid, "ownership_conflict", "selected dependency or producer ownership is blocked; inspect ownership.entries"))
					report.Ready = false
				}
			}
			if c.json {
				if encodeErr := json.NewEncoder(out).Encode(struct {
					devworkspace.LaunchPreflight
					Selection workspaceLaunchSelection `json:"launchSelection"`
				}{report, selected}); encodeErr != nil {
					return fail(encodeErr)
				}
			} else {
				selected.print(out)
				for _, issue := range report.Issues {
					fmt.Fprintf(out, "%s: %s\n", issue.Code, issue.Message)
				}
				if report.SDK != nil {
					printSDKStatus(out, *report.SDK)
				}
				if report.Ready {
					fmt.Fprintln(out, "Launch inputs ready; launch still checks source trust, dependencies and runtime compatibility.")
				}
			}
			if !report.Ready {
				return true, 3
			}
			return true, 0
		case "ownership":
			var inspection devoutputs.Inspection
			inspection, err = devworkspace.InspectOwnership(ctx, w)
			if err != nil {
				return fail(err)
			}
			if c.json {
				_ = json.NewEncoder(out).Encode(inspection)
			} else {
				fmt.Fprintf(out, "Scope: %s\nMetadata: %s\nLink phase: %s\n", inspection.Scope, inspection.MetadataPath, inspection.LifecyclePhase)
				for _, entry := range inspection.Entries {
					fmt.Fprintf(out, "%s %s %s %s\n", entry.Producer, entry.Ownership, entry.Phase, entry.Target)
					if entry.Conflict != nil {
						fmt.Fprintln(out, entry.Conflict)
					}
				}
				fmt.Fprintln(out, inspection.ReentryGuidance)
			}
			if !inspection.Ready {
				return true, 4
			}
			return true, 0
		case "bindings":
			value, err = manager.GenerateBindings(ctx, w.Manifest.WorkspaceID, diagnostics)
		case "reconcile-output":
			value, err = manager.ReconcileOutput(ctx, w.Manifest.WorkspaceID, c.consumer, c.producer, c.preserveAt)
		case workspaceInspect:
			if manager == nil {
				if c.observeUI {
					return fail(devcontract.Fail(exitUnavailable, "workspace_unavailable", "UI observation requires an owned workspace supervisor"))
				}
				value = w
			} else if c.observeUI {
				value, err = manager.InspectUI(ctx, w.Manifest.WorkspaceID)
			} else {
				value, err = manager.Status(ctx, w.Manifest.WorkspaceID)
			}
		case workspacePaths:
			if manager != nil {
				value, err = manager.Paths(ctx, w.Manifest.WorkspaceID)
			} else {
				paths := map[string]string{}
				for _, repo := range w.Manifest.Repositories {
					path, pathErr := w.RepositoryPath(repo.ID)
					if pathErr != nil {
						return fail(pathErr)
					}
					paths[repo.ID] = path
				}
				value = map[string]any{workspaceIDKey: w.Manifest.WorkspaceID, "root": w.Root, "stateRoot": w.StateRoot, "repositories": paths}
			}
		case "up":
			ports, portErr := workspacePortPolicy(c, w.Manifest.Ports, manifestPluginIDs(w.Manifest))
			if portErr != nil {
				return fail(portErr)
			}
			options, selected, optionErr := workspaceLaunchPlan(c, w)
			if options.Timeout > 0 {
				var cancel context.CancelFunc
				ctx, cancel = context.WithTimeout(ctx, options.Timeout)
				defer cancel()
			}
			report := devworkspace.PreflightLaunch(ctx, w, options, devsdk.ReleasePolicy())
			if stoppedErr := devworkspace.RequireStopped(ctx, w.ResolvedWorkspace); stoppedErr != nil {
				var issue *devcontract.Error
				if !errors.As(stoppedErr, &issue) {
					return fail(stoppedErr)
				}
				report.Issues = append(report.Issues, issue)
			}
			if err = prepareWorkspaceLaunch(ctx, c, report, &options, optionErr, diagnostics); err != nil {
				return fail(err)
			}
			selection = selected
			if ports != nil {
				var edit devworkspace.EditOptions
				edit.Ports, edit.UI = ports, options.UI
				edited, editErr := manager.Reconfigure(ctx, w.Manifest.WorkspaceID, edit)
				if editErr != nil {
					return fail(editErr)
				}
				w = edited.Workspace
			}
			value, err = manager.Start(ctx, w.Manifest.WorkspaceID, options, "", diagnostics)
		case workspaceDown, workspaceRestart:
			wait, cancel := context.WithTimeout(ctx, c.launch.Timeout)
			defer cancel()
			if c.verb == workspaceDown {
				value, err = manager.Down(wait, w.Manifest.WorkspaceID)
			} else {
				value, err = manager.Restart(wait, w.Manifest.WorkspaceID)
			}
		case workspaceSupervise:
			err = manager.ServeSupervisor(ctx, w.Manifest.WorkspaceID, diagnostics)
			value = map[string]any{workspaceIDKey: w.Manifest.WorkspaceID, workspaceStopped: err == nil}
		case workspaceUnlink:
			value, err = manager.Unlink(ctx, w.Manifest.WorkspaceID)
		case workspaceResetModules:
			value, err = manager.ResetModules(ctx, w.Manifest.WorkspaceID)
		case workspaceLink:
			options, optionErr := workspaceLaunchOptions(c, w)
			if optionErr != nil {
				return fail(optionErr)
			}
			value, err = manager.Link(ctx, w.Manifest.WorkspaceID, devworkspace.LinkOptions{Evidence: options.LinkEvidence, UI: options.UI})
		case workspaceProfile:
			if c.stateRoot == "" {
				return fail(devcontract.Fail(exitUsage, "usage", "profile requires --state-root"))
			}
			value, err = bindWorkspaceProfile(ctx, manager, w, c.stateRoot)
		case workspaceRefresh, workspaceUpdate, workspaceFollow:
			refresh, optionErr := workspaceRefreshOptions(c, w, diagnostics)
			if optionErr != nil {
				return fail(optionErr)
			}
			if c.verb == workspaceFollow {
				if c.apply {
					selected := make(map[string]bool, len(c.repositories))
					for _, id := range c.repositories {
						selected[id] = true
					}
					var ids []string
					for _, repo := range w.Manifest.Repositories {
						if len(selected) == 0 || selected[repo.ID] {
							ids = append(ids, repo.ID)
						}
					}
					sort.Strings(ids)
					if _, writeErr := fmt.Fprintf(diagnostics, "Follow apply trusts upstream code from selected repositories: %s. "+
						"Updates may install dependencies and execute code with your local permissions; "+
						"this is not a sandbox.\n", strings.Join(ids, ", ")); writeErr != nil {
						return true, 5
					}
				}
				followContext, cancel := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
				defer cancel()
				err = manager.Follow(followContext, w.Manifest.WorkspaceID, devworkspace.FollowOptions{
					UpdateOptions: devworkspace.UpdateOptions{
						RefreshOptions: refresh, Repositories: c.repositories, Check: false,
					},
					Interval: c.interval, Apply: c.apply,
				}, func(status devworkspace.FollowStatus) error {
					if c.json {
						return json.NewEncoder(out).Encode(status)
					}
					delivery := &outputDelivery{writer: out}
					printWorkspaceFollow(delivery, status)
					return delivery.err
				})
				if err != nil && (followContext.Err() == nil || !errors.Is(err, context.Canceled)) {
					return fail(err)
				}
				return true, 0
			}
			if c.verb == workspaceUpdate {
				value, err = manager.Update(ctx, w.Manifest.WorkspaceID, devworkspace.UpdateOptions{
					RefreshOptions: refresh, Repositories: c.repositories, Check: c.check,
				})
			} else {
				value, err = manager.Refresh(ctx, w.Manifest.WorkspaceID, refresh)
			}
		case "verify-reload":
			if c.modulePath == "" || c.marker == "" {
				return fail(devcontract.Fail(exitUsage, "usage", "verify-reload requires --module and --marker"))
			}
			value, err = manager.VerifySourceReload(ctx, w.Manifest.WorkspaceID, c.modulePath, c.marker)
		case workspaceEvidence:
			if c.linkEvidence == "" {
				value, err = manager.ProtocolEvidence(ctx, w.Manifest.WorkspaceID)
				if os.IsNotExist(err) {
					failure := devcontract.Fail(exitUnavailable, "evidence_missing", "workspace has no retained protocol proof; run the pinned protocol probe, then workspace preflight and up with --link-evidence FILE; see docs/development-cli.md#protocol-evidence")
					failure.Details = map[string]any{workspaceIDKey: w.Manifest.WorkspaceID, "state": "absent", "helpCommand": "omniview-dev workspace evidence --help"}
					err = failure
				}
			} else {
				options, optionErr := workspaceLaunchOptions(c, w)
				if optionErr != nil {
					return fail(optionErr)
				}
				value, err = manager.Link(ctx, w.Manifest.WorkspaceID, devworkspace.LinkOptions{Evidence: options.LinkEvidence, UI: options.UI})
			}
		case workspaceEdit:
			refs, parseErr := workspaceAssignments(c.refs)
			if parseErr != nil {
				return fail(parseErr)
			}
			upstreams, parseErr := workspaceAssignments(c.upstreams)
			if parseErr != nil {
				return fail(parseErr)
			}
			options := devworkspace.EditOptions{
				DisplayName: nil, Slug: nil, PreserveSelection: false, Ports: nil,
				AddRepositories: c.addRepositories, RemoveRepositories: c.removeRepositories,
				AddPlugins: c.addPlugins, RemovePlugins: c.removePlugins, Refs: refs, Upstreams: upstreams,
			}
			if c.supplied["name"] {
				options.DisplayName = &c.name
			}
			if c.supplied["slug"] {
				options.Slug = &c.slug
			}
			ports, portErr := workspacePortPolicy(c, w.Manifest.Ports, manifestPluginIDs(w.Manifest))
			if portErr != nil {
				return fail(portErr)
			}
			options.Ports = ports
			var refresh devworkspace.RefreshOptions
			refresh.Diagnostics = diagnostics
			var applyExecutable string
			if c.apply {
				if c.supplied["timeout"] {
					var cancel context.CancelFunc
					ctx, cancel = context.WithTimeout(ctx, c.launch.Timeout)
					defer cancel()
				}
				applyExecutable, err = os.Executable()
				if err != nil {
					return fail(err)
				}
				if err = ctx.Err(); err != nil {
					return fail(workspaceEditDeadline(err, workspacePreflight))
				}
				if preflightErr := manager.PreflightEdit(ctx, w.Manifest.WorkspaceID, options); preflightErr != nil {
					return fail(workspaceEditDeadline(preflightErr, workspacePreflight))
				}
				if _, proofErr := manager.ProtocolEvidence(ctx, w.Manifest.WorkspaceID); proofErr != nil {
					if !os.IsNotExist(proofErr) {
						return fail(workspaceEditDeadline(proofErr, "proof"))
					}
					return fail(devcontract.Fail(exitUnavailable, "apply_bootstrap_required", "edit --apply requires accepted protocol evidence; edit without --apply, then run workspace up with protocol evidence"))
				}
				savedLaunch, launchErr := devworkspace.LoadLaunchOptions(w)
				if launchErr != nil {
					if !os.IsNotExist(launchErr) {
						return fail(launchErr)
					}
					return fail(devcontract.Fail(exitUnavailable, "apply_bootstrap_required", "edit --apply requires saved launch options; edit without --apply, then run workspace up"))
				}
				if launchErr = devworkspace.ResolveLaunchUI(&savedLaunch, false); launchErr != nil {
					return fail(launchErr)
				}
				options.UI = savedLaunch.UI
				refresh.Launch = &savedLaunch
				if launchErr = savedLaunch.Validate(); launchErr != nil {
					return fail(launchErr)
				}
				if c.supplied["timeout"] {
					savedLaunch.Timeout = c.launch.Timeout
				} else {
					timeout := savedLaunch.Timeout
					if timeout <= 0 {
						timeout = defaultWorkspaceTimeout
					}
					var cancel context.CancelFunc
					ctx, cancel = context.WithTimeout(ctx, timeout)
					defer cancel()
				}
				// Never stop a successor published after this observation.
				status, statusErr := manager.Status(ctx, w.Manifest.WorkspaceID)
				if statusErr != nil {
					return fail(workspaceEditDeadline(statusErr, workspaceInspect))
				}
				refresh.Restart = workspaceWasRunning(status)
				if err = ctx.Err(); err != nil {
					return fail(workspaceEditDeadline(err, "stop"))
				}
				if stopErr := manager.StopObserved(ctx, status); stopErr != nil {
					return fail(workspaceEditDeadline(stopErr, "stop"))
				}
			}
			selectionEdit := false
			for _, flag := range []string{
				"name", "slug", "add-repo", "remove-repo", "add-plugin", "remove-plugin", "ref", "port-policy", "port",
			} {
				selectionEdit = selectionEdit || c.supplied[flag]
			}
			if c.apply && ctx.Err() != nil {
				return fail(workspaceEditDeadline(ctx.Err(), workspaceEdit))
			}
			if len(upstreams) > 0 && !selectionEdit {
				value, err = manager.ConfigureUpstreams(ctx, w.Manifest.WorkspaceID, upstreams)
			} else {
				value, err = manager.Reconfigure(ctx, w.Manifest.WorkspaceID, options)
			}
			if err != nil && c.apply {
				return fail(workspaceEditDeadline(err, workspaceEdit))
			}
			if err == nil && c.apply {
				edited := value
				switch result := edited.(type) {
				case devworkspace.ReconfigureResult:
					w = result.Workspace
				case devworkspace.Workspace:
					w = result
				}
				value, err = manager.Refresh(ctx, w.Manifest.WorkspaceID, refresh)
				if err != nil {
					err = workspaceApplyFailure(workspaceEditDeadline(err, "refresh"), w, edited, applyExecutable)
				}
			}
		}
	}
	if err != nil {
		return fail(err)
	}
	if selection.Mode != "" {
		if !c.json {
			selection.print(out)
		} else {
			switch result := value.(type) {
			case devworkspace.Workspace:
				value = struct {
					devworkspace.Workspace
					Selection workspaceLaunchSelection `json:"launchSelection"`
				}{result, selection}
			case devworkspace.Status:
				value = struct {
					devworkspace.Status
					Selection workspaceLaunchSelection `json:"launchSelection"`
				}{result, selection}
			}
		}
	}
	if c.json || c.verb == workspaceSupervise {
		if err = json.NewEncoder(out).Encode(value); err != nil {
			fmt.Fprintln(diagnostics, "cannot write workspace result")
			return true, 5
		}
	} else {
		printWorkspaceValue(out, value)
	}
	return true, 0
}

func workspaceEditDeadline(err error, phase string) error {
	var typed *devcontract.Error
	if !errors.As(err, &typed) && (errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled)) {
		failure := devcontract.Fail(exitInterrupted, "timeout", "workspace edit --apply interrupted or timed out during "+phase+"; inspect workspace state before retrying")
		failure.Details = map[string]any{"phase": phase}
		return failure
	}
	return err
}

func workspaceApplyFailure(err error, edited devworkspace.Workspace, selection any, executable string) *devcontract.Error {
	var payload *devcontract.Error
	if !errors.As(err, &payload) {
		payload = devcontract.Fail(exitOperation, "apply_failed", err.Error())
	}
	partial := *payload
	partial.Details = make(map[string]any, len(payload.Details)+6)
	for key, detail := range payload.Details {
		partial.Details[key] = detail
	}
	partial.Details["editApplied"] = true
	partial.Details["manifest"] = edited.ManifestPath
	partial.Details["completedPhase"] = workspaceEdit
	partial.Details["pendingPhase"] = "refresh"
	partial.Details["selection"] = selection
	next := "'" + strings.ReplaceAll(executable, "'", "'\\''") + "' workspace recover --workspace '" + strings.ReplaceAll(edited.ManifestPath, "'", "'\\''") + "'"
	partial.Details["nextCommand"] = next
	partial.Message = "selection edit persisted; apply failed: " + payload.Message + "; resume with: " + next
	return &partial
}

func printWorkspaceValue(out io.Writer, value any) {
	switch result := value.(type) {
	case []devworkspace.Workspace:
		for _, workspace := range result {
			fmt.Fprintf(out, "%s (%s) %s %s\n", workspace.Manifest.Slug, workspace.Manifest.WorkspaceID, workspace.Phase, workspace.Root)
			if workspace.InspectionError != "" {
				fmt.Fprintf(out, "  Inspection error: %s\n", workspace.InspectionError)
			}
		}
		return
	case devworkspace.RefreshResult:
		if result.Plan != nil {
			printWorkspaceUpdatePlan(out, *result.Plan)
		}
		if result.Phase != "" {
			fmt.Fprintf(out, "Refresh: %s\n", result.Phase)
		}
		if result.BackupDirectory != "" {
			fmt.Fprintf(out, "Recovery evidence: %s\n", result.BackupDirectory)
		}
		if result.Status.Manifest.WorkspaceID != "" {
			printWorkspaceValue(out, result.Status)
		}
		return
	case devworkspace.UpdatePlan:
		printWorkspaceUpdatePlan(out, result)
		return
	case devworkspace.ResetModulesReport:
		fmt.Fprintf(out, "Reset modules: %s\n", result.WorkspaceID)
		for _, path := range result.Removed {
			fmt.Fprintf(out, "Removed: %s\n", path)
		}
		if result.Reinstalled {
			fmt.Fprintln(out, "Reinstalled: dependency trees recorded by the composition installer")
		} else if result.Phase == "unlinking" {
			fmt.Fprintln(out, "Not reinstalled: the dependency unlink was interrupted (phase "+result.Phase+"); "+
				"rerun the interrupted `workspace unlink` or `workspace remove`")
		} else {
			fmt.Fprintln(out, "Not reinstalled: selected dependency trees were removed while the first launch was still applying (phase "+result.Phase+"); "+
				"continue with the remaining recovery actions from the original ownership conflict")
		}
		return
	case devworkspace.Registry:
		for _, repository := range result.Repositories {
			fmt.Fprintf(out, "%s: %s (ref=%s directory=%s)\n", repository.ID, repository.CommonDir, repository.DefaultRef, repository.Directory)
		}
		return
	}
	if status, ok := value.(devworkspace.Status); ok {
		fmt.Fprintf(out, "%s (%s)\nWorkspace: %s\nSelected state: %s\nStatus: %s\n", status.Manifest.DisplayName, status.Manifest.WorkspaceID, status.Root, status.StateRoot, status.Phase)
		if status.Instance != nil {
			fmt.Fprintf(out, "Authenticated host state: %s\n", status.Instance.StateRoot)
		} else {
			fmt.Fprintln(out, "Authenticated host state: unobserved")
		}
		if launch := status.Launch; launch != nil {
			ui := launch.UI
			if ui == "" {
				ui = "current (legacy default)"
			}
			fmt.Fprintf(out, "Launch: ui=%s mode=%s watch=%t live-frontend=%t mcp=%t\n", ui, launch.Mode, launch.Watch, launch.LiveFrontend, launch.MCP)
			if launch.MCP || launch.Mode == browserMode {
				fmt.Fprintln(out, "Private confirmation unavailable. Use native mode without --mcp for actions requiring human confirmation.")
			}
		}
		if status.Phase == "ready" {
			fmt.Fprintln(out, "Infrastructure ready. This does not prove UI or plugin execution.")
		}
		switch status.Health.UI {
		case "document-observed":
			for _, document := range status.Health.Documents {
				fmt.Fprintf(out, "UI: %s shell=%s role=%s generation=%s observed at %s\n", document.Window, document.Shell, document.Role, document.Generation, document.CapturedAt.Format(time.RFC3339Nano))
				if document.FailedStage != "" {
					fmt.Fprintf(out, "  Failed UI stage: %s\n", document.FailedStage)
				}
				for _, plugin := range status.Manifest.Plugins {
					state := document.Plugins[plugin.ID]
					fmt.Fprintf(out, "  Plugin UI %s: %s", plugin.ID, state.Phase)
					if state.FailureKind != "" {
						fmt.Fprintf(out, " (%s)", state.FailureKind)
					}
					fmt.Fprintln(out)
				}
			}
		case "unsupported":
			fmt.Fprintln(out, "UI: this host does not support document inspection. Check the selected host and controller versions.")
		default:
			if status.Instance == nil {
				fmt.Fprintln(out, "UI: unobserved.")
			} else {
				fmt.Fprintln(out, "UI: unobserved. Use workspace inspect --observe-ui with a workspace window open.")
			}
		}
		if status.Health.Publication != 0 {
			fmt.Fprintf(out, "Frontend publication: %d held=%t duration=%dms\n", status.Health.Publication, status.Health.PublicationHeld, status.Health.PublicationMillis)
		}
		if status.Seed != nil {
			fmt.Fprintf(out, "Seed policy: %s\nCopied scope: %s\nExcluded: %s\nSeed is not a profile clone or integration-readiness proof.\n", status.Seed.Policy, strings.Join(status.Seed.CopiedScope, ", "), strings.Join(status.Seed.Exclusions, ", "))
		}
		fmt.Fprintf(out, "Health: process=%s build=%s dependencies=%s served-source=%s checkout-since-ready=%s readiness=%s hmr=%s reload=%s\n", status.Health.Liveness, status.Health.Build, status.Health.Dependencies, status.Health.ServedSource, status.Health.CheckoutSinceReady, status.Health.Readiness, status.Health.HMR, status.Health.SourceReload)
		if status.SDK != nil {
			printSDKStatus(out, *status.SDK)
		}
		if status.WaitStage != "" {
			fmt.Fprintf(out, "Waiting for: %s\n", status.WaitStage)
		}
		if status.LastProbeFailure != "" {
			fmt.Fprintf(out, "Last failed readiness check: %s\n", status.LastProbeFailure)
		}
		if status.FailedStage != "" {
			fmt.Fprintf(out, "Failed stage: %s\n", status.FailedStage)
		}
		if status.RecoveryGuidance != "" {
			fmt.Fprintln(out, status.RecoveryGuidance)
		}
		if status.RecoveryCommand != "" {
			fmt.Fprintf(out, "Recovery: %s\n", status.RecoveryCommand)
		}
		for _, repo := range status.Manifest.Repositories {
			path, _ := status.RepositoryPath(repo.ID)
			fmt.Fprintf(out, "%s: %s\n", repo.ID, path)
			if checkout, exists := status.Checkouts[repo.ID]; exists {
				fmt.Fprintf(out, "  Checkout: %s branch=%s raw Git dirty=%t digest=%s\n", checkout.Commit, checkout.Branch, checkout.Dirty, checkout.SourceDigest)
				if checkout.Dirty {
					fmt.Fprintf(out, "  Changes: attested producer/overlay=%d authored or unknown=%d\n", checkout.AttestedChanges, checkout.AuthoredOrUnknown)
				}
				if checkout.Error != "" {
					fmt.Fprintf(out, "  Checkout error: %s\n", checkout.Error)
				}
			}
			if ready, exists := status.ReadyCheckouts[repo.ID]; exists {
				fmt.Fprintf(out, "  Checkout at last ready (not served provenance): %s dirty=%t digest=%s\n", ready.Commit, ready.Dirty, ready.SourceDigest)
			}
		}
		if status.Instance != nil {
			endpoints := status.Instance.Endpoints
			for _, item := range []struct {
				name  string
				value *string
			}{{"Browser", endpoints.Browser}, {"Vite", endpoints.Vite}, {"HMR", endpoints.HMR}, {"Control", endpoints.Control}, {"MCP", endpoints.MCP}} {
				if item.value != nil {
					fmt.Fprintf(out, "%s: %s\n", item.name, *item.value)
				}
			}
		}
		return
	}
	encoder := json.NewEncoder(out)
	encoder.SetIndent("", "  ")
	_ = encoder.Encode(value)
}

// printSDKStatus names the SDK mode a workspace builds against and, in
// published mode, each Go consumer's declared requirement, the effective
// version a launch verified (when one did) and how that was established.
func printSDKStatus(out io.Writer, sdk devworkspace.SDKStatus) {
	if sdk.Mode == devsdk.ModeSource {
		fmt.Fprintf(out, "SDK: source (selected repository %s)\n", sdk.RepositoryID)
		return
	}
	fmt.Fprintln(out, "SDK: published (each Go consumer builds against the plugin SDK its own go.mod requires; no SDK checkout)")
	for _, consumer := range sdk.Consumers {
		resolved := "not resolved"
		if consumer.ResolvedVersion != "" {
			resolved = "resolved " + consumer.ResolvedVersion
		}
		fmt.Fprintf(out, "  %s: requires %s, %s (%s)\n", consumer.RepositoryID, consumer.RequiredVersion, resolved, consumer.Verification)
	}
}

func printWorkspaceUpdatePlan(out io.Writer, plan devworkspace.UpdatePlan) {
	fmt.Fprintf(out, "Update: %s\n", plan.Result)
	if plan.OperationID != "" {
		fmt.Fprintf(out, "Operation: %s\n", plan.OperationID)
	}
	fmt.Fprintf(out, "Dependencies changed: %t\n", plan.DependencyChanged)
	for _, repo := range plan.Repositories {
		fmt.Fprintf(out, "%s: %s selection=%s upstream=%s/%s\n",
			repo.ID, repo.Classification, repo.SelectionKind, repo.Remote, repo.Branch)
		fmt.Fprintf(out, "  Old: %s\n  Target: %s\n  Actual HEAD: %s\n", repo.OldSHA, repo.TargetSHA, repo.ActualHEAD)
		if repo.TreesEqual {
			fmt.Fprintln(out, "  Committed trees match. Tree equality does not authorize replacing history.")
		}
		if repo.Classification == "divergent" {
			fmt.Fprintln(out, "  History diverged. Align explicitly or merge manually; no history was replaced automatically.")
		}
		if repo.BlockedReason != "" {
			fmt.Fprintf(out, "  Blocked: %s\n", repo.BlockedReason)
		}
		if repo.BlockedDetail != "" {
			fmt.Fprintf(out, "  Detail: %s\n", repo.BlockedDetail)
		}
		if pin := repo.LocalPin; pin != nil {
			fmt.Fprintf(out, "  Local %s at %s: %s\n  %s\n", pin.Branch, pin.TargetSHA, pin.Guidance, pin.NextCommand)
		}
		for _, choice := range repo.ConfigurationChoices {
			fmt.Fprintf(out, "  To track a reviewed remote branch: %s\n", choice.NextCommand)
		}
		for _, path := range repo.BlockerPaths {
			fmt.Fprintf(out, "  Blocker path: %s\n", path)
		}
	}
	if plan.NextCommand != "" {
		fmt.Fprintf(out, "Next: %s\n", plan.NextCommand)
	}
}

func printWorkspaceFollow(out io.Writer, status devworkspace.FollowStatus) {
	fmt.Fprintf(out, "Follow: %s enabled=%t apply=%t workspace=%s\n",
		status.Result, status.Enabled, status.Apply, status.WorkspaceID)
	if status.Owner != "" {
		fmt.Fprintf(out, "Owner: %s\n", status.Owner)
	}
	if !status.LastObservation.IsZero() {
		fmt.Fprintf(out, "Last observation: %s\n", status.LastObservation.Format(time.RFC3339))
	}
	if status.ActiveOperation != "" {
		fmt.Fprintf(out, "Active operation: %s\n", status.ActiveOperation)
	}
	if status.PendingCohort != "" {
		fmt.Fprintf(out, "Pending cohort: %s\n", status.PendingCohort)
	}
	if status.Plan != nil {
		printWorkspaceUpdatePlan(out, *status.Plan)
	}
	if status.BlockedReason != "" {
		fmt.Fprintf(out, "Blocked: %s\n", status.BlockedReason)
	}
	if status.Error != "" {
		fmt.Fprintf(out, "Observation error: %s\n", status.Error)
	}
	if !status.NextAttempt.IsZero() {
		fmt.Fprintf(out, "Next observation: %s\n", status.NextAttempt.Format(time.RFC3339))
	}
	if status.NextCommand != "" {
		fmt.Fprintf(out, "Next: %s\n", status.NextCommand)
	}
}

func bindWorkspaceProfile(ctx context.Context, manager *devworkspace.Manager, w devworkspace.Workspace, stateRoot string) (devworkspace.Workspace, error) {
	if err := devworkspace.RequireStopped(ctx, w.ResolvedWorkspace); err != nil {
		return w, err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return w, err
	}
	resolved, err := devcontract.SetCustomProfile(ctx, w.ResolvedWorkspace, stateRoot, home)
	if err != nil {
		return w, err
	}
	w.ResolvedWorkspace = resolved
	return w, nil
}

func workspaceLaunchOverride(c workspaceCommand) bool {
	// Recovery without flags must replay the recorded intent, even from a
	// shell configured for a different UI.
	if c.verb != workspaceRecover && os.Getenv("OMNIVIEW_UI") != "" {
		return true
	}
	for _, name := range []string{
		"mode", "ui", "mcp", "isolated-plugin-home", "watch", "live-frontend", "plugin-runtime", "link-evidence", "seed-from", "seed-version", "timeout",
	} {
		if c.supplied[name] {
			return true
		}
	}
	return false
}

func workspaceRefreshOptions(c workspaceCommand, w devworkspace.Workspace, diagnostics io.Writer) (devworkspace.RefreshOptions, error) {
	var refresh devworkspace.RefreshOptions
	refresh.Diagnostics = diagnostics
	if workspaceLaunchOverride(c) {
		launch, err := workspaceLaunchOptions(c, w)
		if err != nil {
			return refresh, err
		}
		refresh.Evidence = launch.LinkEvidence
		refresh.Launch = &launch
	}
	return refresh, nil
}

func workspaceWasRunning(status devworkspace.Status) bool {
	return status.Generation != "" && status.Phase != workspaceStopped && status.Phase != "crashed"
}

func resolveExplicitWorkspace(ctx context.Context, c workspaceCommand) (devworkspace.Workspace, *devworkspace.Manager, error) {
	resolved, err := devcontract.ResolveWorkspace(devcontract.ResolveOptions{CWD: "", Home: "", Explicit: c.target, EnvironmentManifest: os.Getenv(devcontract.WorkspaceEnvironment), StateRoot: os.Getenv("OMNIVIEW_STATE_DIR")})
	if err != nil {
		return devworkspace.Workspace{}, nil, err
	}
	var w devworkspace.Workspace
	w.ResolvedWorkspace = resolved
	root := c.root
	if root == "" {
		root = filepath.Dir(filepath.Dir(resolved.Root))
	}
	manager, err := devworkspace.Open(root, workspaceManagerOptions())
	if err != nil {
		var typed *devcontract.Error
		if c.root == "" && (c.verb == workspaceInspect || c.verb == workspacePaths) && errors.As(err, &typed) && typed.Code == "missing_registry" {
			return w, nil, nil
		}
		return w, nil, err
	}
	managed, err := manager.Inspect(ctx, resolved.Manifest.WorkspaceID)
	if err == nil && managed.Root != resolved.Root {
		return managed, manager, devcontract.Fail(exitInvalid, "conflicting_target", "explicit workspace path disagrees with the selected collection")
	}
	return managed, manager, err
}

func applySavedLaunchDefaults(c workspaceCommand, options *devworkspace.LaunchOptions, previous devworkspace.LaunchOptions) {
	if !c.supplied["isolated-plugin-home"] {
		options.IsolatedPluginHome = previous.IsolatedPluginHome
	}
	if !c.supplied["mode"] {
		options.Mode = previous.Mode
	}
	if !c.supplied["mcp"] {
		options.MCP = previous.MCP
	}
	if !c.supplied["watch"] {
		options.Watch = previous.Watch
	}
	if !c.supplied["live-frontend"] {
		options.LiveFrontend = previous.LiveFrontend
	}
	if !c.supplied["plugin-runtime"] {
		options.PluginRuntime = previous.PluginRuntime
	}
	if !c.supplied["seed-from"] {
		options.BaselineSource = previous.BaselineSource
	}
	if !c.supplied["seed-version"] {
		options.BaselineVersion = previous.BaselineVersion
	}
	if !c.supplied["timeout"] {
		options.Timeout = previous.Timeout
	}
}
