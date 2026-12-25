package devworkspace

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/omniviewdev/omniview/internal/devbaseline"
	"github.com/omniviewdev/omniview/internal/devcompose"
	"github.com/omniviewdev/omniview/internal/devcontract"
	"github.com/omniviewdev/omniview/internal/devdiag"
	"github.com/omniviewdev/omniview/internal/devsdk"
	"github.com/omniviewdev/omniview/internal/devsession"
)

const (
	launchStoppedPhase        = "stopped"
	recoveryCommandDetail     = "recoveryCommand"
	launchRunArg              = "run"
	workspaceCommandArg       = "workspace"
	linkEvidenceRequiredCode  = "link_evidence_required"
	supervisorUnreachableCode = "supervisor_unreachable"
	launchPrerequisiteExit    = 3
)

// LaunchOptions is persisted privately so up/restart use the same explicit
// source trust, tooling and mode. No credentials are copied into this record.
type LaunchOptions struct {
	Mode               string `json:"mode"`
	UI                 string `json:"ui,omitempty"`
	IsolatedPluginHome bool   `json:"isolatedPluginHome,omitempty"`
	MCP                bool   `json:"mcp"`
	Watch              bool   `json:"watch"`
	LiveFrontend       bool   `json:"liveFrontend"`
	// PluginRuntime selects how selected plugins reach the host: managed
	// source links (default) or installed static archives built from the
	// same selected sources. Empty means managed.
	PluginRuntime   string               `json:"pluginRuntime,omitempty"`
	LinkEvidence    LinkProtocolEvidence `json:"linkEvidence"`
	BaselineSource  string               `json:"baselineSource,omitempty"`
	BaselineVersion string               `json:"baselineVersion,omitempty"`
	Timeout         time.Duration        `json:"timeout"`
}

const (
	launchFailureExit  = 5
	launchTimeoutExit  = 7
	launchErrorPhase   = "error"
	launchCrashedPhase = "crashed"
)

func stoppedSupervisorHistory(w Workspace, generation string) Status {
	var status Status
	status.Workspace, status.Generation, status.Phase = w, generation, launchStoppedPhase
	return supervisorHistory(status)
}

// Plugin runtime selections.
const (
	PluginRuntimeManaged = "managed"
	PluginRuntimeArchive = "archive"
)

// archiveRuntime reports whether selected plugins are published as installed
// archives instead of being linked as managed sources.
func (o LaunchOptions) archiveRuntime() bool { return o.PluginRuntime == PluginRuntimeArchive }

func (o LaunchOptions) validate() error {
	if err := validateUI(o.UI); err != nil {
		return err
	}
	if o.Mode != browserMode && o.Mode != nativeLaunchMode {
		return devcontract.Fail(workspaceUsageExit, "invalid_mode", "mode must be browser or native")
	}
	if o.MCP && o.Mode != nativeLaunchMode {
		return devcontract.Fail(workspaceUsageExit, "invalid_mcp_mode", "native MCP requires --mode native")
	}
	return o.validatePluginRuntime()
}

func (o LaunchOptions) validatePluginRuntime() error {
	switch o.PluginRuntime {
	case "", PluginRuntimeManaged:
	case PluginRuntimeArchive:
		if o.Mode != browserMode || o.Watch || o.LiveFrontend {
			return devcontract.Fail(workspaceUsageExit, "archive_runtime_options", "--plugin-runtime archive requires --mode browser --watch=false --live-frontend=false")
		}
	default:
		return devcontract.Fail(workspaceUsageExit, "invalid_plugin_runtime", "plugin runtime must be managed or archive")
	}
	return nil
}

// Validate checks launch selection before creating worktrees or starting tools.
func (o LaunchOptions) Validate() error { return o.validate() }

func LoadLaunchOptions(w Workspace) (LaunchOptions, error) {
	var o LaunchOptions
	err := readLaunchJSON(launchPath(w, "launch.json"), &o)
	return o, err
}

const (
	goFlagsEnv  = "GOFLAGS"
	goWorkEnv   = "GOWORK"
	nodePathEnv = "NODE_PATH"
	// goModuleModeEnv is pinned to "on" for every Go command the controller runs
	// for a build, exactly as the SDK verifier pins it: a GOPATH-mode build
	// would ignore the go.mod the verification read.
	goModuleModeEnv = "GO111MODULE"
	// sdkSourceEnv is the variable the Taskfile reads to replace the SDK with a
	// local checkout. Only the selected workspace SDK may set it.
	sdkSourceEnv         = "SDK_SOURCE"
	bindingsNode         = "bindings"
	buildingPhase        = "building"
	buildFailureExitCode = 5
)

// sdkSourceEnvironment reports whether key names the variable that makes the
// Taskfile replace the SDK with a local checkout. Windows environment names
// are case-insensitive, so every ambient-environment filter (workspace child
// environments, graph commands, dependency commands) matches it with this one
// predicate rather than an exact-case comparison.
func sdkSourceEnvironment(key string) bool { return strings.EqualFold(key, sdkSourceEnv) }

const supervisorGenerationEnvironment = "OMNIVIEW_SUPERVISOR_GENERATION"

// workspaceEnvironment builds the child environment of a selected workspace.
// Only the workspace's selected SDK checkout can set SDK_SOURCE; an ambient
// value in any letter case is dropped. An unresolvable selection is an error:
// a child must never start with the ambient value dropped but the selected one
// silently missing.
func workspaceEnvironment(base []string, w Workspace, generation string, o LaunchOptions) ([]string, error) {
	selection, err := devsdk.SelectionOf(w.ResolvedWorkspace)
	if err != nil {
		return nil, fmt.Errorf("resolve the selected SDK for the workspace environment: %w", err)
	}
	env := make([]string, 0, len(base)+12)
	for _, entry := range base {
		key, _, _ := strings.Cut(entry, "=")
		if strings.EqualFold(key, "PNPM_CONFIG_WORKSPACE_DIR") || strings.EqualFold(key, "NPM_CONFIG_WORKSPACE_DIR") {
			continue
		}
		if strings.EqualFold(key, "OMNIVIEW_LAUNCH_ATTEMPT") || strings.EqualFold(key, "OMNIVIEW_SUPERVISOR_ISOLATED_PLUGIN_HOME") || (o.UI != "" && strings.EqualFold(key, "OMNIVIEW_UI")) {
			continue
		}
		if strings.EqualFold(key, viteFeedbackEnvironment) || strings.EqualFold(key, kitHMREnvironment) || sdkSourceEnvironment(key) {
			continue
		}
		if strings.HasPrefix(key, "OMNIVIEW_PROCESS_BRIDGE_") || key == "OMNIVIEW_NATIVE_PURGE_LOCK_FDS" || key == "OMNIVIEW_NATIVE_ORIGINAL_XDG" || key == "OMNIVIEW_PNPM_NODE_PATH" {
			continue
		}
		switch key {
		case goWorkEnv, goFlagsEnv, "GO_MODFILE", "GOROOT", nodePathEnv, "OMNIVIEW_PLUGIN_PNPM_COMMANDS", "OMNIVIEW_VITE_ALLOWED_ROOTS", "WAILS_VITE_PORT", "FORCE_COLOR", "NO_COLOR", "OMNIVIEW_WORKSPACE_FILE", "OMNIVIEW_STATE_DIR", "OMNIVIEW_INSTANCE_ID", "OMNIVIEW_GENERATION", supervisorGenerationEnvironment, "OMNIVIEW_WORKSPACE_GRAPH_WATCH", "FRONTEND_DEVSERVER_URL", "WAILS_SERVER_HOST", "WAILS_SERVER_PORT", "WAILS_MCP_HOST", "WAILS_MCP_PORT", "WAILS_MCP_TOKEN", "WAILS_MCP", "OMNIVIEW_CHANNEL":
			continue
		}
		env = append(env, entry)
	}
	env = append(env, goWorkEnv+"=off", goFlagsEnv+"=", "FORCE_COLOR=0", "NO_COLOR=1", "OMNIVIEW_CHANNEL=local",
		"OMNIVIEW_WORKSPACE_FILE="+w.ManifestPath, "OMNIVIEW_STATE_DIR="+w.StateRoot,
		"OMNIVIEW_INSTANCE_ID="+w.Manifest.WorkspaceID, "OMNIVIEW_GENERATION="+generation)
	if directory, ok := selection.Directory(); ok {
		env = append(env, sdkSourceEnv+"="+directory)
	}
	if o.UI != "" {
		env = append(env, "OMNIVIEW_UI="+o.UI)
	}
	if o.Watch {
		env = append(env, "OMNIVIEW_WORKSPACE_GRAPH_WATCH=1")
	}
	return env, nil
}

// Start creates a persistent, authenticated supervisor using this exact CLI
// executable. The short-lived caller never adopts or kills a recorded PID.
func (m *Manager) Start(ctx context.Context, name string, o LaunchOptions, executable string, diagnostics io.Writer) (Status, error) {
	return m.startGeneration(ctx, name, o, executable, diagnostics, "")
}

func (m *Manager) startGeneration(ctx context.Context, name string, o LaunchOptions, executable string, diagnostics io.Writer, generation string) (Status, error) {
	w, err := m.Inspect(ctx, name)
	if err != nil {
		return Status{}, err
	}
	if err = o.validate(); err != nil {
		return Status{}, err
	}
	if o.Timeout <= 0 {
		o.Timeout = 20 * time.Minute
	}
	ctx, cancelStart := context.WithTimeout(ctx, o.Timeout)
	defer cancelStart()
	operationUnlock, err := withWorkspaceOperation(ctx, w)
	if err != nil {
		return Status{}, err
	}
	defer operationUnlock()
	if w.Phase != "complete" {
		w, err = m.Resume(ctx, w.Manifest.WorkspaceID)
		if err != nil {
			return Status{}, err
		}
		name = w.Manifest.WorkspaceID
	}
	if err = ReconcileGeneratedRoot(w); err != nil {
		return Status{}, err
	}
	status, err := m.Status(ctx, name)
	if err != nil {
		return status, err
	}
	if status.Phase != launchStoppedPhase && status.Phase != launchCrashedPhase {
		recovery := runningRecoveryCommand(status)
		message := fmt.Sprintf("workspace has an owned supervisor in launch phase %q; next: %s", status.Phase, recovery)
		if status.RecoveryGuidance != "" {
			message += ". " + status.RecoveryGuidance
		}
		failure := devcontract.Fail(workspaceConflictExit, "workspace_running", message)
		failure.Details = map[string]any{recoveryCommandDetail: recovery}
		return status, failure
	}
	selection, err := devsdk.SelectionOf(w.ResolvedWorkspace)
	if err != nil {
		return Status{}, err
	}
	if err = refusePublishedNative(selection, o); err != nil {
		return Status{}, err
	}
	// Resolve the child environment first: a selection that cannot be resolved
	// must refuse the launch before any launch state is written.
	environment, err := workspaceEnvironment(os.Environ(), w, "", o)
	if err != nil {
		return Status{}, err
	}
	if err = ResumeGeneratedPublication(w); err != nil {
		return Status{}, err
	}
	if err = saveLaunchJSON(launchPath(w, "launch.json"), o); err != nil {
		return Status{}, err
	}
	if executable == "" {
		executable, err = m.supervisorExecutable()
		if err != nil {
			return Status{}, err
		}
	}
	command := exec.CommandContext(context.WithoutCancel(ctx), executable, workspaceCommandArg, "supervise", rootArg, m.Root, workspaceArg, w.Root) //nolint:gosec // G204: the selected supervisor executable receives workspace paths as separate arguments.
	attempt := uuid.NewString()
	command.Env = environment
	command.Env = append(command.Env, "OMNIVIEW_LAUNCH_ATTEMPT="+attempt)
	if generation != "" {
		command.Env = append(command.Env, supervisorGenerationEnvironment+"="+generation)
	}
	detachSupervisor(command)
	if err = command.Start(); err != nil {
		return Status{}, err
	}
	if generation != "" {
		// Keep the native child handle unreaped until its identity is captured:
		// a recycled PID must never receive this operation's authorization.
		owner := devsession.ProcessOwner{WorkspaceID: w.Manifest.WorkspaceID, Generation: generation, Role: "supervisor", Source: w.Root}
		launched := launchedExecutable(command)
		process, captureErr := captureExecutedProcess(ctx, launched, supervisorExecutable(), execCaptureTimeout, func() (devcontract.ProcessIdentity, error) {
			return devsession.CaptureProcess(command.Process.Pid, owner)
		})
		if captureErr == nil {
			actualExecutable := process.Executable
			if resolved, resolveErr := filepath.EvalSymlinks(actualExecutable); resolveErr == nil {
				actualExecutable = resolved
			}
			if actualExecutable != launched {
				failure := devcontract.Fail(workspaceConflictExit, "launch_authorization_invalid", "retained supervisor launch did not execute the selected native controller")
				failure.Details = map[string]any{"selectedExecutable": launched, "actualExecutable": process.Executable}
				captureErr = failure
			}
		}
		if captureErr == nil {
			captureErr = m.authorizeSupervisorLaunch(ctx, w, generation, process)
		}
		if captureErr != nil {
			// An unauthorized child cannot publish a supervisor record and
			// exits after its bounded handoff wait. Reap only our own handle.
			go func() { _ = command.Wait() }()
			return Status{}, captureErr
		}
	}
	// Reap only our own supervisor handle if it exits during startup. This does
	// not signal it when the short CLI returns or grant detached PID ownership.
	supervisorExited := make(chan error, 1)
	go func() { supervisorExited <- command.Wait() }()
	return m.awaitLaunch(ctx, w, status.Generation, generation, attempt, command.Process.Pid, supervisorExited, diagnostics)
}

func (m *Manager) Down(ctx context.Context, name string) (Status, error) {
	return m.down(ctx, name, true)
}

// StopObserved stops only the native invocation authenticated by Status. A
// stopped observation must never grant authority over a later launch.
func (m *Manager) StopObserved(ctx context.Context, status Status) error {
	if status.observedOwner == nil {
		release, err := m.fenceAndJoinUpdates(ctx, status.Manifest.WorkspaceID)
		if err != nil {
			return err
		}
		defer release()
		return RequireStopped(ctx, status.ResolvedWorkspace)
	}
	_, err := m.downSupervisor(ctx, status.Manifest.WorkspaceID, true, status.Generation, status.observedOwner)
	return err
}

func (m *Manager) down(ctx context.Context, name string, fence bool) (Status, error) {
	return m.downSupervisor(ctx, name, fence, "", nil)
}

func (m *Manager) downAuthorizedGeneration(ctx context.Context, name string, process devcontract.ProcessIdentity) (Status, error) {
	return m.downSupervisor(ctx, name, false, process.Generation, &process)
}

func (m *Manager) fenceAndJoinUpdates(ctx context.Context, name string) (func(), error) {
	if err := m.fenceFollow(ctx, name); err != nil {
		return nil, err
	}
	return m.waitUpdateAuthority(ctx, name)
}

func (m *Manager) downSupervisor(ctx context.Context, name string, fence bool, generation string, process *devcontract.ProcessIdentity) (Status, error) {
	if fence {
		release, err := m.fenceAndJoinUpdates(ctx, name)
		if err != nil {
			return Status{}, err
		}
		defer release()
	}
	status, err := m.supervisorTargetCommand(ctx, name, supervisorStopCommand, generation, process)
	if err != nil || status.Generation == "" || runtime.GOOS == "darwin" {
		return status, err
	}
	w, err := m.Inspect(ctx, name)
	if err != nil {
		return status, err
	}
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	for {
		var record supervisorRecord
		if err = readLaunchJSON(launchPath(w, "supervisor.json"), &record); err != nil {
			return status, err
		}
		if record.Generation != status.Generation {
			return status, devcontract.Fail(workspaceConflictExit, "stale_target", "workspace generation changed during shutdown")
		}
		if process != nil && record.Process != *process {
			return status, devcontract.Fail(workspaceConflictExit, "stale_target", "supervisor native invocation changed during shutdown")
		}
		if err = verifySupervisor(record, w); errors.Is(err, devsession.ErrProcessGone) {
			return status, nil
		} else if err != nil {
			return status, err
		}
		select {
		case <-ctx.Done():
			return status, devcontract.Fail(launchTimeoutExit, "timeout", "owned supervisor did not finish shutdown")
		case <-ticker.C:
		}
	}
}
func (m *Manager) Restart(ctx context.Context, name string) (Status, error) {
	w, err := m.Inspect(ctx, name)
	if err != nil {
		return Status{}, err
	}
	options, err := LoadLaunchOptions(w)
	if err != nil {
		return Status{}, err
	}
	if err = ResolveLaunchUI(&options, false); err != nil {
		return Status{}, err
	}
	// Restart can start an absent or exited generation, but never adopts a
	// foreign live process. Live owners still use authenticated restart.
	stopped, err := m.supervisorCommand(ctx, name, supervisorRestartCommand)
	if err != nil {
		return stopped, err
	}
	if runtime.GOOS == "darwin" || stopped.Generation == "" {
		return m.Start(ctx, name, options, "", io.Discard)
	}
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	for {
		var record supervisorRecord
		if err = readLaunchJSON(launchPath(w, "supervisor.json"), &record); err != nil {
			return stopped, err
		}
		if record.Generation != stopped.Generation {
			return stopped, devcontract.Fail(workspaceConflictExit, "stale_target", "workspace generation changed during restart")
		}
		if err = verifySupervisor(record, w); errors.Is(err, devsession.ErrProcessGone) {
			break
		} else if err != nil {
			return stopped, err
		}
		select {
		case <-ctx.Done():
			return stopped, devcontract.Fail(launchTimeoutExit, "timeout", "owned supervisor did not finish shutdown")
		case <-ticker.C:
		}
	}
	return m.Start(ctx, name, options, "", io.Discard)
}
func (m *Manager) supervisorCommand(ctx context.Context, name, command string) (Status, error) {
	return m.supervisorTargetCommand(ctx, name, command, "", nil)
}

func (m *Manager) supervisorTargetCommand(ctx context.Context, name, command, generation string, process *devcontract.ProcessIdentity) (Status, error) {
	w, err := m.Inspect(ctx, name)
	if err != nil {
		return Status{}, err
	}
	var record supervisorRecord
	if err = readLaunchJSON(launchPath(w, "supervisor.json"), &record); err != nil {
		if os.IsNotExist(err) && generation != "" {
			return Status{}, devcontract.Fail(workspaceConflictExit, "stale_target", "selected supervisor generation disappeared before shutdown")
		}
		if os.IsNotExist(err) && (command == supervisorStopCommand || command == supervisorRestartCommand) {
			var stopped Status
			stopped.Workspace, stopped.Phase = w, launchStoppedPhase
			return stopped, nil
		}
		return Status{}, err
	}
	if generation != "" && record.Generation != generation {
		return Status{}, devcontract.Fail(workspaceConflictExit, "stale_target", "workspace generation changed before shutdown")
	}
	if process != nil && record.Process != *process {
		return Status{}, devcontract.Fail(workspaceConflictExit, "stale_target", "supervisor native invocation changed before shutdown")
	}
	if err = verifySupervisor(record, w); err != nil {
		if errors.Is(err, devsession.ErrProcessGone) && (command == supervisorStopCommand || command == supervisorRestartCommand) {
			return stoppedSupervisorHistory(w, record.Generation), nil
		}
		return Status{}, err
	}
	token, err := readSupervisorToken(w, record)
	if err != nil {
		return Status{}, err
	}
	if command != supervisorStopCommand && command != supervisorRestartCommand {
		return callSupervisor(ctx, record, token, command)
	}
	status, err := shutdownSupervisor(ctx, w, record, token, command)
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return status, devcontract.Fail(launchTimeoutExit, "timeout", "shutdown interrupted or timed out; it may still complete. Inspect the selected workspace before retrying: "+workspaceRecoveryCommand(w, recoveryInspect))
	}
	return status, err
}

func (s *workspaceSupervisor) runLaunchCommand(ctx context.Context, directory string, environment []string, output io.Writer, program string, args ...string) ([]byte, error) {
	command := exec.Command(program, args...)
	command.Dir = directory
	// Every build command runs in module mode, exactly as the SDK verifier does:
	// GO111MODULE=off would make the compiler ignore the go.mod it verified.
	command.Env = append(append([]string(nil), environment...), goModuleModeEnv+"=on")
	var stdout strings.Builder
	command.Stdout = &stdout
	stderr := &childOutput{output: output}
	command.Stderr = stderr
	err := RunRepositoryCommand(ctx, command, devsession.ProcessOwner{WorkspaceID: s.workspace.Manifest.WorkspaceID, Generation: s.generation, Role: "build", Source: directory})
	if output != nil && stdout.Len() > 0 {
		_, _ = io.WriteString(output, stdout.String())
	}
	if err != nil {
		if ctx.Err() != nil && !errors.Is(err, errOwnedCommandUncertain) {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("%s failed in selected checkout: %w\n%s", program, err, devdiag.Safe(stdout.String()+"\n"+stderr.text, s.workspace.Root))
	}
	return []byte(stdout.String()), nil
}

// graph links the selected composition and builds the supervisor's build
// graph, wiring the native/server host build, host reuse, bindings adapter and
// launch-status events.
func (s *workspaceSupervisor) graph(ctx context.Context) (*BuildGraph, error) {
	o := s.options
	if err := compatibilityPreflight(ctx, s.workspace, s.sdkVerifier(), s.goRunner()); err != nil {
		return nil, err
	}
	report, err := s.manager.Link(ctx, s.workspace.Manifest.WorkspaceID, LinkOptions{Evidence: o.LinkEvidence, UI: o.UI})
	if err != nil {
		var typed *devcontract.Error
		if !errors.As(err, &typed) || typed.Code != linkResolutionFailureCode || report.Phase != linkPhaseLinked {
			return nil, err
		}
	}
	host, err := s.workspace.RepositoryPath("omniview")
	if err != nil {
		return nil, err
	}
	if _, err = devcompose.Installed(s.workspace.ResolvedWorkspace, host); err != nil {
		return nil, fmt.Errorf("supervisor build requires the completed aggregate install and recursive peer transaction: %w", err)
	}
	return s.manager.NewBuildGraph(ctx, s.workspace.Manifest.WorkspaceID, BuildOptions{
		Generation: s.generation, GoBuildCacheDirectory: s.goBuildCache, VerifySDK: s.sdkVerifier(), ObserveSDK: s.observeSDK, DowngradeSDK: s.downgradeSDK,
		HostBuild: s.buildHost, HostVariant: s.hostVariant(), HostOutput: s.hostOutput(), ReuseHost: s.hostReuse(),
		Bindings: func(ctx context.Context, host, outputDirectory string) (resultErr error) {
			hostModOutput, prepareErr := prepareStableHostModTree(s.workspace, s.generation)
			if prepareErr != nil {
				return prepareErr
			}
			defer func() {
				if errors.Is(resultErr, errOwnedCommandUncertain) {
					_ = hostModOutput.stageFile.Close()
					return
				}
				resultErr = errors.Join(resultErr, recordStableHostModTree(hostModOutput))
			}()
			args := []string{bindingsNode, "DEV=true", "EXTRA_TAGS=devcontrol",
				"BINDINGS_OUTPUT_DIRECTORY=" + outputDirectory, "HOST_MOD_OUTPUT_DIRECTORY=" + hostModOutput.Directory,
				"GO_BUILD_CACHE_DIRECTORY=" + s.goBuildCache}
			if o.Mode == browserMode {
				args = append(args, "SERVER=true")
			}
			if o.MCP {
				args = append(args, "WAILS_MCP=1")
			}
			environment, environmentErr := s.environment()
			if environmentErr != nil {
				return environmentErr
			}
			_, resultErr = s.runLaunchCommand(ctx, host, environment, s.output, "task", args...)
			return resultErr
		}, Output: s.output, OnEvent: func(event BuildEvent) {
			s.mu.Lock()
			s.status.Builds[event.Node] = event
			switch event.Phase {
			case buildingPhase:
				s.status.Phase = buildingPhase
				s.status.LastError = nil
			case launchErrorPhase, "invalidated":
				s.status.Phase = "build-error"
				s.status.FailedStage = event.Node
				s.status.LastError = supervisedBuildError(event, s.workspace)
				s.status.RecoveryCommand = failureRecoveryCommand(s.workspace, s.status.LastError)
			}
			s.mu.Unlock()
			s.persist()
		},
	})
}

// sdkVerifier is the verifier every SDK observation of this supervisor shares,
// built under the manager's injected policy.
func (s *workspaceSupervisor) sdkVerifier() devsdk.Verifier {
	return devsdk.NewVerifier(s.manager.options.SDKPolicy)
}

// goRunner runs the Go commands of published-SDK verification under this
// supervisor's ownership, in the workspace child environment.
func (s *workspaceSupervisor) goRunner() devsdk.Runner {
	return func(ctx context.Context, directory string, environment []string, args ...string) ([]byte, error) {
		base, err := s.environment()
		if err != nil {
			return nil, err
		}
		return s.runLaunchCommand(ctx, directory, append(base, environment...), nil, "go", args...)
	}
}

// hostSDKDirectory returns the selected SDK directory a host build must use.
// The verified identity names the canonical checkout while the manifest names
// the path as written, so the two are equal only while that directory is not
// redirected. A symlink swapped in for the selected directory after the
// identity was verified (a watch rebuild runs long after bootstrap) would make
// canonical resolution observe another checkout under an unchanged name, which
// the canonical comparisons alone cannot see. Refuse it before any command runs.
func hostSDKDirectory(request HostBuildRequest) (string, error) {
	source, isSource := request.SDK.Source()
	if !isSource {
		return "", fmt.Errorf("native host build requires a verified source SDK identity")
	}
	selection, err := devsdk.SelectionOf(request.Workspace.ResolvedWorkspace)
	if err != nil {
		return "", err
	}
	directory, selected := selection.Directory()
	if !selected {
		return "", fmt.Errorf("native host build requires a selected local SDK source")
	}
	canonical, err := devcontract.CanonicalPath(directory)
	if err != nil {
		return "", err
	}
	if canonical != directory || source.Directory != directory {
		return "", fmt.Errorf("selected SDK source directory was redirected after it was verified; refusing the host build")
	}
	return directory, nil
}

// buildHost compiles the selected host against the owned host modfile into a
// generated bin tree and adopts it as the launch binary once published.
//
// The controller, not the selected host's scripts, is the authority over which
// SDK the host is built against. In source mode it requires the generated
// modfile to replace the SDK with exactly the selected, verified checkout. In
// published mode it refuses SDK replacements in the host go.mod before the
// host's own hostmod runs (the graph's verification of go.mod), then verifies
// the generated host.mod/host.sum itself with its own read-only module commands
// before and after the compile, and checks the built binary's module identity.
func (s *workspaceSupervisor) buildHost(ctx context.Context, request HostBuildRequest) (resultErr error) {
	published := request.SDK.Mode() == devsdk.ModePublished
	sdkDirectory := ""
	if !published {
		var err error
		if sdkDirectory, err = hostSDKDirectory(request); err != nil {
			return err
		}
	}
	host, err := request.Workspace.RepositoryPath("omniview")
	if err != nil {
		return err
	}
	hostModOutput, err := prepareStableHostModTree(s.workspace, s.generation)
	if err != nil {
		return err
	}
	defer func() {
		if errors.Is(resultErr, errOwnedCommandUncertain) {
			_ = hostModOutput.stageFile.Close()
			return
		}
		resultErr = errors.Join(resultErr, recordStableHostModTree(hostModOutput))
	}()
	env, err := s.environment()
	if err != nil {
		return err
	}
	hostmod := []string{launchRunArg, "./scripts/hostmod/main.go", rootArg, host, "--output-directory", hostModOutput.Directory}
	hostmod = append(hostmod, "--link-history-provider")
	if !published {
		hostmod = append(hostmod, "--sdk-source", sdkDirectory)
	}
	raw, err := s.runLaunchCommand(ctx, host, env, s.output, "go", append(hostmod, "--format", "json")...)
	if err != nil {
		return err
	}
	var hostModule struct {
		Modfile string `json:"modfile"`
	}
	if err = json.Unmarshal(raw, &hostModule); err != nil {
		return err
	}
	linked := hostModule.Modfile == filepath.Join(hostModOutput.Directory, linkedModfileName)
	if !linked && hostModule.Modfile != filepath.Join(hostModOutput.Directory, plainModfileName) {
		return fmt.Errorf("host module preparation returned no owned effective modfile")
	}
	verify := s.sdkVerifier()
	var observe func(context.Context) (devsdk.Identity, error)
	if published {
		selection, selectionErr := devsdk.SelectionOf(request.Workspace.ResolvedWorkspace)
		if selectionErr != nil {
			return selectionErr
		}
		observe = func(ctx context.Context) (devsdk.Identity, error) {
			return verify(ctx, devsdk.Request{
				Selection: selection,
				Consumer:  devsdk.Consumer{Name: "omniview", Directory: host, Modfile: hostModule.Modfile},
				Run:       s.goRunner(),
			})
		}
	} else {
		// Inspect the exact alternate host graph, not just the source go.mod.
		raw, err = s.runLaunchCommand(ctx, host, env, nil, "go", "list", "-modfile="+hostModule.Modfile, "-m", "-json", devsdk.Module)
		if err != nil {
			return err
		}
		var module struct {
			Path, Dir string
			Replace   *struct{ Dir, Version string }
		}
		if err = json.Unmarshal(raw, &module); err != nil {
			return err
		}
		if module.Path != devsdk.Module || module.Replace == nil || module.Replace.Version != "" {
			return fmt.Errorf("effective native host graph has no selected local SDK replacement")
		}
		actual, canonicalErr := devcontract.CanonicalPath(module.Replace.Dir)
		if canonicalErr != nil {
			return canonicalErr
		}
		if actual != sdkDirectory {
			return fmt.Errorf("effective native host graph changed selected SDK source")
		}
		checkout, selectionErr := devsdk.SourceSelection(actual)
		if selectionErr != nil {
			return selectionErr
		}
		observe = func(ctx context.Context) (devsdk.Identity, error) {
			return verify(ctx, devsdk.Request{Selection: checkout})
		}
	}
	before, err := observe(ctx)
	if err != nil {
		return err
	}
	if before != request.SDK {
		if published {
			return devsdk.IdentityChanged("omniview", "the generated host module states a different published plugin SDK than the host's verified go.mod")
		}
		return fmt.Errorf("SDK source changed before native host build")
	}
	prepared, err := PrepareGeneratedTree(s.workspace, s.hostOutput(), s.generation)
	if err != nil {
		return err
	}
	bin := prepared.Directory
	tags := "devcontrol"
	if s.options.Mode == browserMode {
		tags = "server," + tags
	}
	if s.options.MCP {
		tags += ",mcp"
	}
	binary := filepath.Join(bin, s.hostExecutable())
	defer func() {
		if errors.Is(resultErr, errOwnedCommandUncertain) {
			_ = prepared.stageFile.Close()
			return
		}
		recordErr := RecordGeneratedTree(prepared)
		resultErr = errors.Join(resultErr, recordErr)
		if resultErr == nil {
			s.mu.Lock()
			s.binary = filepath.Join(prepared.Destination, s.hostLaunchRelative())
			s.mu.Unlock()
		}
	}()
	build := []string{"build", "-modfile=" + hostModule.Modfile}
	if linked {
		// The overlay that adds the import of the history provider sits beside its module file, under the same stem.
		build = append(build, "-overlay="+strings.TrimSuffix(hostModule.Modfile, ".mod")+".overlay.json")
	}
	if published {
		// Never the repository's vendor tree, never an implicit module edit.
		build = append(build, "-mod=readonly")
	}
	build = append(build, "-tags="+hostUITags(tags), "-buildvcs=false", "-ldflags=-X github.com/omniviewdev/omniview/internal/instance.buildChannel=local", "-o", binary, ".")
	if _, err = s.runLaunchCommand(ctx, host, env, s.output, "go", build...); err != nil {
		return err
	}
	if linked {
		if _, err = s.runLaunchCommand(ctx, host, env, s.output, "go", launchRunArg, "./scripts/hostmod/main.go", "--verify-binary", binary); err != nil {
			return err
		}
	}
	after, err := observe(ctx)
	if err != nil {
		return err
	}
	if before != after {
		if published {
			return devsdk.IdentityChanged("omniview", "the effective published plugin SDK changed during the host build")
		}
		return fmt.Errorf("SDK source changed during native host build")
	}
	if published {
		if err = devsdk.VerifyBinary("omniview", binary, before); err != nil {
			return err
		}
	}
	if s.options.Mode == nativeLaunchMode && runtime.GOOS == "darwin" {
		if _, err = s.runLaunchCommand(ctx, host, env, s.output, "task", "darwin:create:dev:app:bundle", "BIN_DIR="+bin, "HOST_MOD_OUTPUT_DIRECTORY="+hostModOutput.Directory, "GO_BUILD_CACHE_DIRECTORY="+s.goBuildCache); err != nil {
			return err
		}
	}
	return nil
}

// nextUI reports whether the new UI is being built: as in the Taskfile and the release build, unless OMNIVIEW_UI asks for the old one.
func nextUI() bool { return os.Getenv("OMNIVIEW_UI") != currentUIFlavor }

// hostUITags mirrors the Taskfile and release build's compile-time flavour.
// Do not enable Wails' broader private_mac_apis tag.
func hostUITags(tags string) string {
	if nextUI() {
		return tags + ",ui_next"
	}
	return tags
}

// hostOutput is the generated tree buildHost publishes for this mode.
func (s *workspaceSupervisor) hostOutput() string { return filepath.Join("bin", s.options.Mode) }

// hostVariant names every host build setting that is not a source file.
func (s *workspaceSupervisor) hostVariant() string {
	runtimeKind := s.options.PluginRuntime
	if runtimeKind == "" {
		runtimeKind = PluginRuntimeManaged
	}
	variant := fmt.Sprintf("mode=%s mcp=%t plugins=%s platform=%s/%s", s.options.Mode, s.options.MCP, runtimeKind, runtime.GOOS, runtime.GOARCH)
	if provider, _ := historyProviderBuild(s.historyProviderEnvironment()); provider != "" {
		variant += " history-provider=" + provider
	}
	return variant
}

// hostExecutable is the go build output name inside the host output tree.
func (s *workspaceSupervisor) hostExecutable() string {
	name := "Omniview"
	if s.options.Mode == browserMode {
		name += "-server"
	}
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return name
}

// hostLaunchRelative is the launched executable inside the host output tree.
func (s *workspaceSupervisor) hostLaunchRelative() string {
	if s.options.Mode == nativeLaunchMode && runtime.GOOS == "darwin" {
		return filepath.Join("Omniview.dev.app", "Contents", "MacOS", "Omniview")
	}
	return s.hostExecutable()
}

// reuseHost adopts the published host from an unchanged previous build. The
// graph has already verified the whole output tree against its ledger record
// and passes the SDK identity it verified just now. Under a published identity
// the adopted binary's Go build information must name exactly that release: a
// host built against another release is never adopted, so the graph rebuilds it.
func (s *workspaceSupervisor) reuseHost(_ context.Context, sdk devsdk.Identity) error {
	destination, err := generatedPath(s.workspace, s.hostOutput())
	if err != nil {
		return err
	}
	binary := filepath.Join(destination, s.hostLaunchRelative())
	info, err := os.Lstat(binary)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("published host executable is not a regular file")
	}
	if sdk.Mode() == devsdk.ModePublished {
		if err = devsdk.VerifyBinary("omniview", binary, sdk); err != nil {
			return err
		}
	}
	s.mu.Lock()
	s.binary = binary
	s.mu.Unlock()
	return nil
}

// hostReuse is what the build graph asks to adopt an unchanged host: reuseHost, except for a host that links a history provider the graph
// cannot fingerprint, which it builds again.
func (s *workspaceSupervisor) hostReuse() func(context.Context, devsdk.Identity) error {
	if _, adoptable := historyProviderBuild(s.historyProviderEnvironment()); !adoptable {
		return func(context.Context, devsdk.Identity) error { return errHistoryProviderUnfingerprinted }
	}
	return s.reuseHost
}

func (s *workspaceSupervisor) seed(ctx context.Context) error {
	s.mu.Lock()
	s.status.Seed = nil
	s.mu.Unlock()
	if s.options.BaselineSource == "" {
		return nil
	}
	profile, err := profileFor(s.workspace, s.manager.options.Home, s.generation)
	if err != nil {
		return err
	}
	marker := launchPath(s.workspace, "baseline-seeded.json")
	type seedRecord struct {
		Source string `json:"source"`
		Digest string `json:"digest"`
	}
	var prior seedRecord
	if err = readLaunchJSON(marker, &prior); err == nil {
		if prior.Source != s.options.BaselineSource {
			return devcontract.Fail(workspaceConflictExit, "baseline_conflict", "workspace was already seeded from another explicit source")
		}
		raw, err := os.ReadFile(filepath.Join(s.workspace.StateRoot, "baseline.json"))
		if err != nil {
			return err
		}
		var saved devbaseline.Baseline
		if err = json.Unmarshal(raw, &saved); err != nil {
			return err
		}
		normalized, err := json.Marshal(saved)
		if err != nil {
			return err
		}
		if digestGenerated(normalized) != prior.Digest {
			return devcontract.Fail(workspaceConflictExit, "baseline_conflict", "seeded baseline receipt changed or disappeared")
		}
		return s.recordSeed(ctx, false)
	} else if !os.IsNotExist(err) {
		return err
	}
	intentPath := launchPath(s.workspace, "baseline-intent.json")
	var intent struct {
		Source   string                `json:"source"`
		Baseline *devbaseline.Baseline `json:"baseline"`
	}
	if err = readLaunchJSON(intentPath, &intent); os.IsNotExist(err) {
		intent.Source = s.options.BaselineSource
		intent.Baseline, err = devbaseline.Snapshot(ctx, devbaseline.SnapshotOptions{SourceRoot: s.options.BaselineSource, SourceVersion: s.options.BaselineVersion})
		if err != nil {
			return err
		}
		if err = saveLaunchJSON(intentPath, intent); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	if intent.Source != s.options.BaselineSource || intent.Baseline == nil {
		return devcontract.Fail(workspaceConflictExit, "baseline_conflict", "pending baseline intent belongs to another explicit source")
	}
	destinationManifest := filepath.Join(s.workspace.StateRoot, "baseline.json")
	if info, statErr := os.Lstat(destinationManifest); statErr == nil {
		if !info.Mode().IsRegular() {
			return devcontract.Fail(workspaceConflictExit, "baseline_conflict", "published baseline is not a regular file")
		}
		raw, err := os.ReadFile(destinationManifest)
		if err != nil {
			return err
		}
		var actual devbaseline.Baseline
		if err = json.Unmarshal(raw, &actual); err != nil {
			return err
		}
		matches, err := devbaseline.SameContent(&actual, intent.Baseline)
		if err != nil {
			return err
		}
		if !matches {
			return devcontract.Fail(workspaceConflictExit, "baseline_conflict", "existing initialized profile does not match the recorded seed intent")
		}
	} else if !os.IsNotExist(statErr) {
		return statErr
	} else {
		result, importErr := devbaseline.Import(ctx, intent.Baseline, devbaseline.ImportOptions{Destination: profile, Home: s.manager.options.Home})
		if importErr != nil {
			return importErr
		}
		s.mu.Lock()
		s.status.Seed = &result
		s.mu.Unlock()
	}
	if err := s.recordSeed(ctx, true); err != nil {
		return err
	}
	raw, err := os.ReadFile(destinationManifest)
	if err != nil {
		return err
	}
	var published devbaseline.Baseline
	if err := json.Unmarshal(raw, &published); err != nil {
		return err
	}
	receipt, err := json.Marshal(published)
	if err != nil {
		return err
	}
	return saveLaunchJSON(marker, seedRecord{Source: s.options.BaselineSource, Digest: digestGenerated(receipt)})
}

func (s *workspaceSupervisor) recordSeed(ctx context.Context, initial bool) error {
	result, err := devbaseline.InspectImport(ctx, s.workspace.StateRoot, initial)
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.status.Seed = &result
	s.mu.Unlock()
	return nil
}

func inspectWorkspaceSeed(ctx context.Context, w Workspace) (devbaseline.Result, error) {
	var marker struct {
		Source string `json:"source"`
		Digest string `json:"digest"`
	}
	if err := readLaunchJSON(launchPath(w, "baseline-seeded.json"), &marker); err != nil {
		return devbaseline.Result{}, err
	}
	raw, err := os.ReadFile(filepath.Join(w.StateRoot, "baseline.json"))
	if err != nil {
		return devbaseline.Result{}, err
	}
	var saved devbaseline.Baseline
	if err := json.Unmarshal(raw, &saved); err != nil {
		return devbaseline.Result{}, err
	}
	normalized, err := json.Marshal(saved)
	if err != nil {
		return devbaseline.Result{}, err
	}
	if digestGenerated(normalized) != marker.Digest {
		return devbaseline.Result{}, devcontract.Fail(workspaceConflictExit, "baseline_conflict", "seeded baseline receipt changed or disappeared")
	}
	return devbaseline.InspectImport(ctx, w.StateRoot, false)
}

func NewGeneration() string { return uuid.NewString() }

// supervisorExecutable resolves the CLI executable that hosts a new supervisor
// when Start or Restart receive none: the manager's injected resolver, or this
// process's own executable.
func (m *Manager) supervisorExecutable() (string, error) {
	if m.options.Executable != nil {
		return m.options.Executable()
	}
	return os.Executable()
}
