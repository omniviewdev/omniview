package devworkspace

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/omniviewdev/omniview/internal/devcontract"
	"github.com/omniviewdev/omniview/internal/devsession"
)

type supervisorRecord struct {
	WorkspaceID string                      `json:"workspaceID"`
	Generation  string                      `json:"generation"`
	Endpoint    string                      `json:"endpoint"`
	TokenFile   string                      `json:"tokenFile"`
	Process     devcontract.ProcessIdentity `json:"process"`
}

type workspaceSupervisor struct {
	manager           *Manager
	workspace         Workspace
	options           LaunchOptions
	generation        string
	owner             devcontract.ProcessIdentity
	record            supervisorRecord
	registry          *devsession.Registry
	output            io.Writer
	mu                sync.Mutex
	persistMu         sync.Mutex
	runMu             supervisorMutex
	sourceMu          supervisorMutex
	watchCancel       context.CancelFunc
	status            Status
	binary            string
	children          map[string]*ownedChild
	leases            map[string]devsession.Lease
	graphInstance     *BuildGraph
	sessionCancel     context.CancelFunc
	sessionContext    context.Context
	exit              chan struct{}
	exitOnce          sync.Once
	shutdownRequested chan struct{}
	launchDone        chan struct{}
	watchDone         chan struct{}
	childContext      context.Context
	goBuildCache      string
	childCancel       context.CancelFunc
	hostCaptureReady  chan struct{}
	lastHost          *ownedChild
	// Committed only after the host and all managed plugins become ready.
	hostFrontendPort int
	// A partial replacement remains owed even if Vite reuses the committed port.
	hostReplacementPending bool
	processStartMu         sync.Mutex
	processMu              sync.Mutex
	managedProcesses       map[string]*managedProcessRecord
	managedKeys            map[string]string
	managedClosing         bool
	unixSocketDirectory    *devsession.UnixSocketDirectory
	feedbackMu             sync.Mutex
	feedback               *viteFeedback
	feedbackShutdownError  error
	ownedCleanupComplete   bool
	terminalFailure        *devcontract.Error
	terminalStage          string
}

func verifySupervisor(record supervisorRecord, w Workspace) error {
	if record.WorkspaceID != w.Manifest.WorkspaceID || record.Generation == "" {
		return devcontract.Fail(workspaceConflictExit, "stale_target", "supervisor identity does not match selected workspace")
	}
	endpoint, err := url.Parse(record.Endpoint)
	if err != nil || endpoint.Scheme != "http" || endpoint.Hostname() != "127.0.0.1" || endpoint.Port() == "" || endpoint.User != nil || endpoint.Path != "/v1/supervisor" || endpoint.RawQuery != "" || endpoint.Fragment != "" {
		return devcontract.Fail(workspaceConflictExit, "supervisor_conflict", "invalid private supervisor endpoint")
	}
	if err = devsession.VerifyOwnedProcess(record.Process, devsession.ProcessOwner{WorkspaceID: record.WorkspaceID, Generation: record.Generation, Role: "supervisor", Source: record.Process.Source}); err != nil {
		return err
	}
	if record.Process.Source != w.Root {
		return devcontract.Fail(workspaceConflictExit, "stale_target", "live supervisor source differs from the selected workspace root")
	}
	return nil
}
func readSupervisorToken(w Workspace, record supervisorRecord) ([]byte, error) {
	if record.TokenFile != launchPath(w, "supervisor-"+record.Generation+".secret") {
		return nil, devcontract.Fail(workspaceConflictExit, "supervisor_conflict", "supervisor token path differs from its generation")
	}
	if err := devsession.ValidatePrivateFile(record.TokenFile); err != nil {
		return nil, err
	}
	token, err := os.ReadFile(record.TokenFile)
	if err == nil && len(token) < 32 {
		err = devcontract.Fail(workspaceConflictExit, "supervisor_conflict", "supervisor token is invalid")
	}
	return token, err
}
func callSupervisor(ctx context.Context, record supervisorRecord, token []byte, command string) (Status, error) {
	return callSupervisorWithStatusTimeout(ctx, record, token, command, supervisorStatusClientTimeout)
}

func callSupervisorWithStatusTimeout(ctx context.Context, record supervisorRecord, token []byte, command string, statusTimeout time.Duration) (Status, error) {
	client := supervisorClient(command, statusTimeout)
	defer client.CloseIdleConnections()
	return requestSupervisor(ctx, client, record, token, command)
}

func supervisorClient(command string, statusTimeout time.Duration) *http.Client {
	const dialTimeout = 3 * time.Second
	var dialer net.Dialer
	dialer.Timeout = dialTimeout
	transport := &http.Transport{DialContext: dialer.DialContext}
	client := &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	if command == supervisorStatusCommand || command == supervisorProgressCommand {
		// Cover the response body too: a flushed header does not prove liveness.
		client.Timeout = statusTimeout
	}
	return client
}

func requestSupervisor(ctx context.Context, client *http.Client, record supervisorRecord, token []byte, command string) (Status, error) {
	var status Status
	raw, err := json.Marshal(map[string]string{"workspaceID": record.WorkspaceID, "generation": record.Generation, "command": command})
	if err != nil {
		return status, err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, record.Endpoint, bytes.NewReader(raw))
	if err != nil {
		return status, err
	}
	request.Header.Set("Authorization", "Bearer "+string(token))
	request.Header.Set("Content-Type", "application/json")
	response, err := client.Do(request)
	if err != nil {
		return status, err
	}
	defer response.Body.Close()
	var result struct {
		Status Status             `json:"status"`
		Error  *devcontract.Error `json:"error,omitempty"`
	}
	const maxResponse = 4 << 20
	body := &io.LimitedReader{R: response.Body, N: maxResponse + 1}
	decoder := json.NewDecoder(body)
	if err = decoder.Decode(&result); err != nil {
		if body.N == 0 {
			return status, devcontract.Fail(launchFailureExit, "invalid_response", "supervisor response exceeds 4 MiB")
		}
		return status, err
	}
	_, err = decoder.Token()
	if body.N == 0 {
		return status, devcontract.Fail(launchFailureExit, "invalid_response", "supervisor response exceeds 4 MiB")
	}
	if !errors.Is(err, io.EOF) {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return status, err
		}
		return status, devcontract.Fail(launchFailureExit, "invalid_response", "supervisor returned multiple JSON values")
	}
	if result.Error != nil {
		return result.Status, workspaceError(result.Error)
	}
	if response.StatusCode != http.StatusOK {
		return result.Status, devcontract.Fail(launchFailureExit, "supervisor_failed", "supervisor request failed")
	}
	if result.Status.Manifest.WorkspaceID != record.WorkspaceID || result.Status.Generation != record.Generation {
		return result.Status, devcontract.Fail(workspaceConflictExit, "stale_target", "supervisor response identity differs from the exact request")
	}
	return result.Status, nil
}

const supervisorRestartCommand = "restart"

const supervisorSourceUpdateCommand = "source-update"

const supervisorStatusCommand = "status"

// Leave time for the authenticated response after observation finishes.
const supervisorStatusObservationTimeout = 15 * time.Second
const supervisorStatusClientTimeout = 20 * time.Second

const supervisorStopCommand = "stop"

const supervisorManagedMode = "managed"

const supervisorPluginFailureExitCode = 5

func supervisorHandler(workspaceID, generation string, token []byte, execute func(context.Context, string) (Status, error)) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fail := func(code int, err *devcontract.Error) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(code)
			_ = json.NewEncoder(w).Encode(map[string]any{"error": err})
		}
		if r.Method != http.MethodPost || r.URL.Path != "/v1/supervisor" || r.URL.RawQuery != "" || r.Header.Get("Origin") != "" {
			fail(http.StatusBadRequest, devcontract.Fail(workspaceUsageExit, "invalid_request", "supervisor accepts only explicit local POST requests"))
			return
		}
		host := r.Host
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}
		if host != "127.0.0.1" {
			fail(http.StatusBadRequest, devcontract.Fail(workspaceUsageExit, "invalid_request", "supervisor requires loopback Host"))
			return
		}
		credential := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		if len(credential) != len(token) || subtle.ConstantTimeCompare([]byte(credential), token) != 1 {
			fail(401, devcontract.Fail(6, "unauthorized", "supervisor token required"))
			return
		}
		if r.Header.Get("Content-Type") != "application/json" {
			fail(http.StatusBadRequest, devcontract.Fail(workspaceUsageExit, "invalid_request", "JSON request required"))
			return
		}
		var request struct {
			WorkspaceID string `json:"workspaceID"`
			Generation  string `json:"generation"`
			Command     string `json:"command"`
		}
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
		decoder.DisallowUnknownFields()
		if decoder.Decode(&request) != nil || decoder.Decode(new(any)) != io.EOF {
			fail(http.StatusBadRequest, devcontract.Fail(workspaceUsageExit, "invalid_request", "invalid supervisor request"))
			return
		}
		if request.WorkspaceID != workspaceID || request.Generation != generation {
			fail(http.StatusConflict, devcontract.Fail(workspaceConflictExit, "stale_target", "supervisor generation differs"))
			return
		}
		switch request.Command {
		case supervisorStatusCommand, supervisorProgressCommand, supervisorStopCommand, supervisorRestartCommand, supervisorSourceUpdateCommand:
		default:
			fail(http.StatusBadRequest, devcontract.Fail(workspaceUsageExit, "invalid_request", "unknown supervisor command"))
			return
		}
		status, err := execute(r.Context(), request.Command)
		// An archive runtime has no in-place source update path; its live
		// status says so before the manager captures any update intent.
		status.SourceUpdateSupported = status.PluginRuntime != PluginRuntimeArchive
		w.Header().Set("Content-Type", "application/json")
		failure := workspaceError(err)
		_ = json.NewEncoder(w).Encode(map[string]any{"status": status, "error": failure})
	})
}

// ServeSupervisor is the long-lived hidden CLI entrypoint. It holds real Cmd
// ownership for every host/frontend lifetime; a later CLI only authenticates it.
func (m *Manager) ServeSupervisor(ctx context.Context, name string, output io.Writer) (resultErr error) {
	ctx, stopSignals := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stopSignals()
	attempt := os.Getenv("OMNIVIEW_LAUNCH_ATTEMPT")
	if attempt != "" {
		if err := validateLaunchGeneration(attempt); err != nil {
			return err
		}
		if err := os.Unsetenv("OMNIVIEW_LAUNCH_ATTEMPT"); err != nil {
			return err
		}
	}
	w, err := m.Inspect(ctx, name)
	if err != nil {
		return err
	}
	generation := os.Getenv(supervisorGenerationEnvironment)
	retained := generation != ""
	var published bool
	defer func() {
		if !published && resultErr != nil && attempt != "" {
			failure := supervisorFailureStatus(w, generation, "supervisor-start", workspaceOwnershipError(resultErr, w))
			resultErr = errors.Join(resultErr, saveSupervisorFailure(attempt, failure))
		}
	}()
	var owner devcontract.ProcessIdentity
	if generation == "" {
		generation = NewGeneration()
		owner, err = devsession.CaptureProcess(os.Getpid(), devsession.ProcessOwner{WorkspaceID: w.Manifest.WorkspaceID, Generation: generation, Role: "supervisor", Source: w.Root})
	} else {
		owner, err = m.claimSupervisorLaunch(ctx, w, generation)
	}
	if err != nil {
		return err
	}
	lockPath, err := GeneratedLockPath(w, "supervisor")
	if err != nil {
		return err
	}
	lockContext, cancelLock := context.WithTimeout(ctx, 250*time.Millisecond)
	lock, err := devsession.AcquirePrivateLock(lockContext, filepath.Dir(lockPath), filepath.Base(lockPath))
	cancelLock()
	if err != nil {
		return devcontract.Fail(workspaceConflictExit, "workspace_running", "another supervisor owns this workspace or its lock cannot be acquired")
	}
	defer func() { _ = lock.Unlock() }()
	log, err := openGeneratedLog(w, "supervisor.log")
	if err != nil {
		return err
	}
	defer log.Close()
	// Parallel graph producers, the bindings/host builds and children share it.
	output = &lockedWriter{writer: log}
	defer func() {
		if resultErr != nil {
			_, _ = fmt.Fprintln(log, "supervisor failed:", resultErr)
		}
	}()
	options, err := LoadLaunchOptions(w)
	if err != nil {
		return err
	}
	if err = options.validate(); err != nil {
		return err
	}
	registry, err := devsession.OpenRegistry(filepath.Join(m.options.Home, ".omniview-dev", "sessions"), devsession.RegistryOptions{})
	if err != nil {
		return err
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	defer listener.Close()
	token, err := devsession.GenerateToken()
	if err != nil {
		return err
	}
	record := supervisorRecord{WorkspaceID: w.Manifest.WorkspaceID, Generation: generation, Endpoint: "http://" + listener.Addr().String() + "/v1/supervisor", TokenFile: launchPath(w, "supervisor-"+generation+".secret"), Process: owner}
	if err = writeLaunchSecret(record.TokenFile, token); err != nil {
		return err
	}
	// Source mutation guards from the short CLI must not reject this exact owner
	// while it applies the stopped overlay before any host child exists.
	localManager := *m
	s := &workspaceSupervisor{manager: &localManager, workspace: w, options: options, generation: generation, owner: owner, record: record, registry: registry, output: output, status: Status{Workspace: w, Generation: generation, Phase: "starting", Builds: map[string]BuildEvent{}, SDK: workspaceSDKStatus(ctx, w)}, children: map[string]*ownedChild{}, leases: map[string]devsession.Lease{}, exit: make(chan struct{})}
	s.status.Launch = publicLaunch(options)
	s.shutdownRequested = make(chan struct{})
	s.sessionContext, s.sessionCancel = context.WithCancel(ctx)
	s.childContext, s.childCancel = context.WithCancel(context.WithoutCancel(ctx))
	defer s.childCancel()
	localManager.options.Stopped = func(ctx context.Context, selected devcontract.ResolvedWorkspace) error {
		if selected.Manifest.WorkspaceID != w.Manifest.WorkspaceID || selected.Root != w.Root {
			return devcontract.Fail(workspaceConflictExit, "stale_target", "bootstrap guard targets another workspace")
		}
		if err := devsession.VerifyOwnedProcess(owner, devsession.ProcessOwner{WorkspaceID: w.Manifest.WorkspaceID, Generation: generation, Role: "supervisor", Source: w.Root}); err != nil {
			return err
		}
		s.mu.Lock()
		host := s.children[managedHostTarget]
		s.mu.Unlock()
		if host != nil {
			select {
			case <-host.done:
				if err := host.terminalStopError(ctx); err != nil {
					return errors.Join(devcontract.Fail(workspaceConflictExit, "workspace_running", "owned host disposal is unresolved"), err)
				}
			default:
				return devcontract.Fail(workspaceConflictExit, "workspace_running", "owned host is already active")
			}
		}
		return ctx.Err()
	}
	if err = saveLaunchJSON(launchPath(w, "supervisor.json"), record); err != nil {
		return err
	}
	published = true
	s.persist()
	mux := http.NewServeMux()
	mux.Handle("/v1/supervisor", supervisorHandler(w.Manifest.WorkspaceID, generation, token, s.execute))
	mux.Handle("/v1/process", s.processHandler(token))
	server := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, IdleTimeout: 30 * time.Second}
	serverErrors := make(chan error, 1)
	go func() { serverErrors <- server.Serve(listener) }()
	s.launchDone = make(chan struct{})
	go func() {
		defer close(s.launchDone)
		s.runMu.Lock()
		defer s.runMu.Unlock()
		if launchErr := s.launch(s.sessionContext); launchErr != nil && !s.sessionCanceled() {
			if childErr := s.exitedServiceFailure(); childErr != nil {
				launchErr = errors.Join(childErr, launchErr)
			}
			if !retained {
				s.requestRetirement(launchErr)
				return
			}
			// An authenticated refresh owns its retained launch until the
			// controller explicitly stops it or resumes the same intent.
			s.failed(launchErr)
			if stopErr := s.stopChildren(context.Background()); stopErr != nil {
				s.failed(errors.Join(launchErr, stopErr))
			}
		}
	}()
	select {
	case <-s.sessionContext.Done():
		if ctx.Err() != nil {
			s.setPhase(launchStoppingPhase, nil)
		}
	case err = <-serverErrors:
		if !errors.Is(err, http.ErrServerClosed) {
			s.requestRetirement(err)
		}
	}
	s.sessionCancel()
	<-s.launchDone
	// Join any already-admitted source transaction before reading watchDone.
	s.sourceMu.Lock()
	s.sourceMu.Unlock() //nolint:staticcheck // SA2001: the lock pair is a barrier, not a data access.
	if drainErr := s.drain(); drainErr != nil {
		resultErr = errors.Join(resultErr, drainErr)
	}
	const shutdownTimeout = 5 * time.Second
	shutdown, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	_ = server.Shutdown(shutdown)
	s.mu.Lock()
	terminal, stage := s.terminalFailure, s.terminalStage
	s.mu.Unlock()
	if attempt != "" && terminal != nil {
		failure := supervisorFailureStatus(w, generation, stage, terminal)
		resultErr = errors.Join(resultErr, saveSupervisorFailure(attempt, failure))
	}
	return resultErr
}

func (s *workspaceSupervisor) joinWatcher(ctx context.Context) error {
	s.mu.Lock()
	watchDone := s.watchDone
	s.mu.Unlock()
	if watchDone != nil {
		select {
		case <-watchDone:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}

func (s *workspaceSupervisor) drain() error {
	var resultErr error
	_ = s.joinWatcher(context.Background())
	// Cancellation requests shutdown; it does not prove disposal. In particular,
	// never leave an unreaped Cmd behind by returning through the deferred closes.
	for {
		s.runMu.Lock()
		stopErr := s.stopChildren(context.Background())
		if stopErr == nil || s.ownedCleanupComplete {
			s.childCancel()
			if stopErr != nil {
				resultErr = errors.Join(resultErr, stopErr)
				s.failed(stopErr)
			} else {
				s.setPhase(launchStoppedPhase, nil)
			}
			s.runMu.Unlock()
			break
		}
		s.failed(stopErr)
		s.runMu.Unlock()
		// Keep serving authenticated Stop while ownership is unresolved. If the
		// HTTP server failed, retain the owner and its error until disposal works.
		time.Sleep(time.Second)
	}
	return resultErr
}
func writeLaunchSecret(path string, token []byte) error { return writeOwnedLaunchSecret(path, token) }
func (s *workspaceSupervisor) environment() ([]string, error) {
	base, err := workspaceEnvironment(os.Environ(), s.workspace, s.generation, s.options)
	if err != nil {
		return nil, err
	}
	env := append(base, "OMNIVIEW_DEV_CLI="+s.owner.Executable, "GOCACHE="+s.goBuildCache)
	s.feedbackMu.Lock()
	defer s.feedbackMu.Unlock()
	if s.feedback != nil {
		env = append(env, s.feedback.environment)
	}
	return env, nil
}
func (s *workspaceSupervisor) snapshot() Status {
	s.mu.Lock()
	raw, _ := json.Marshal(s.status)
	s.mu.Unlock()
	var status Status
	_ = json.Unmarshal(raw, &status)
	status.ManagedProcesses = s.managedProcessStatus()
	status.SourceUpdateSupported = !s.options.archiveRuntime()
	if s.options.archiveRuntime() {
		status.PluginRuntime = PluginRuntimeArchive
	}
	return status
}
func (s *workspaceSupervisor) persist() {
	s.persistMu.Lock()
	defer s.persistMu.Unlock()
	if err := saveLaunchJSON(launchPath(s.workspace, "launch-status.json"), s.snapshot()); err != nil {
		s.mu.Lock()
		s.status.Phase = launchErrorPhase
		s.status.LastError = devcontract.Fail(workspaceConflictExit, "generated_conflict", "cannot persist owned launch status; inspect private supervisor.log")
		s.status.FailedStage = "launch-status"
		if s.terminalFailure == nil {
			s.terminalFailure = s.status.LastError
			s.terminalStage = s.status.FailedStage
		}
		s.mu.Unlock()
		if s.sessionCancel != nil {
			s.sessionCancel()
		}
		_, _ = fmt.Fprintln(s.output, "cannot persist owned launch status:", err)
	}
}
func (s *workspaceSupervisor) setPhase(phase string, err error) {
	var served map[string]CheckoutStatus
	if phase == buildReadyPhase {
		if s.sessionCanceled() {
			return
		}
		parent := s.sessionContext
		if parent == nil {
			parent = context.Background()
		}
		ctx, cancel := context.WithTimeout(parent, 30*time.Second)
		served = checkoutStatuses(ctx, s.workspace)
		cancel()
	}
	s.mu.Lock()
	if phase == buildReadyPhase && s.sessionCanceled() {
		s.mu.Unlock()
		return
	}
	if phase == buildReadyPhase {
		// A child can exit during the checkout observation. It never reached
		// readiness, even if a subsequent monitor sees a zero exit code.
		if role, child := s.exitedServiceLocked(); child != nil {
			s.mu.Unlock()
			s.requestRetirement(s.childFailure(role, child))
			return
		}
	}
	if err != nil {
		s.status.FailedStage = s.status.Phase
		if s.status.WaitStage != "" {
			s.status.FailedStage = s.status.WaitStage
		}
	}
	if phase == buildReadyPhase {
		// This is an observation at readiness, not a build-input attestation.
		s.status.ReadyCheckouts = served
		s.status.FailedStage = ""
		s.status.RecoveryCommand = ""
	}
	s.status.Phase = phase
	if phase == buildReadyPhase || phase == launchStoppedPhase || phase == launchErrorPhase {
		s.status.WaitStage = ""
	}
	s.status.LastError = nil
	if phase == launchStoppingPhase || phase == launchStoppedPhase || phase == launchErrorPhase {
		s.status.Instance = nil
		for role, service := range s.status.Services {
			service.Ready = false
			s.status.Services[role] = service
		}
	}
	if err != nil {
		s.status.LastError = workspaceOwnershipError(err, s.workspace)
		s.status.RecoveryCommand = failureRecoveryCommand(s.workspace, s.status.LastError)
		if phase == launchStoppingPhase && s.terminalFailure == nil {
			s.terminalFailure = s.status.LastError
			s.terminalStage = s.status.FailedStage
		}
	} else if phase == launchStoppedPhase && s.terminalFailure != nil {
		s.status.LastError = s.terminalFailure
		s.status.FailedStage = s.terminalStage
		s.status.RecoveryCommand = failureRecoveryCommand(s.workspace, s.terminalFailure)
	}
	s.mu.Unlock()
	s.persist()
}
func (s *workspaceSupervisor) failed(err error) { s.setPhase(launchErrorPhase, err) }

func (s *workspaceSupervisor) sessionCanceled() bool {
	if s.sessionContext != nil && s.sessionContext.Err() != nil {
		return true
	}
	select {
	case <-s.shutdownRequested:
		return true
	default:
		return false
	}
}

func (s *workspaceSupervisor) setWaitStage(stage string) {
	s.mu.Lock()
	s.status.WaitStage = stage
	s.mu.Unlock()
	s.persist()
}
func (s *workspaceSupervisor) execute(ctx context.Context, command string) (Status, error) {
	if command == supervisorProgressCommand {
		return s.launchProgress(), nil
	}
	if command == supervisorStatusCommand {
		observation, cancel := context.WithTimeout(ctx, supervisorStatusObservationTimeout)
		defer cancel()
		status := s.statusResponse(observation)
		if err := observation.Err(); err != nil {
			return status, err
		}
		return status, nil
	}
	if command == supervisorSourceUpdateCommand {
		return s.applySourceUpdate(ctx)
	}
	if command == supervisorStopCommand || command == supervisorRestartCommand {
		if err := s.sourceMu.LockContext(ctx); err != nil {
			return s.snapshot(), err
		}
		defer s.sourceMu.Unlock()
		// Admission survives the caller's deadline. The owner joins launch and
		// completes disposal before releasing its process and workspace lock.
		s.admitShutdown()
		s.setWaitStage("build-authority")
		s.setPhase(launchStoppingPhase, nil)
		s.sessionCancel()
		if err := s.joinWatcher(ctx); err != nil {
			s.failed(err)
			return s.snapshot(), err
		}
		if err := s.runMu.LockContext(ctx); err != nil {
			s.failed(err)
			return s.snapshot(), err
		}
		defer s.runMu.Unlock()
		err := s.stopChildren(ctx)
		if err != nil {
			s.failed(err)
		} else {
			s.setPhase(launchStoppedPhase, nil)
		}
		if s.ownedCleanupComplete {
			s.exitOnce.Do(func() { close(s.exit) })
		}
		return s.snapshot(), err
	}
	return Status{}, fmt.Errorf("unknown supervisor operation")
}

func (s *workspaceSupervisor) statusResponse(ctx context.Context) Status {
	// Observation must never queue behind a mutation or keep source authority
	// while waiting for a host that may itself be paused in a debugger.
	if !s.sourceMu.TryLock() {
		return s.busyStatus()
	}
	status := s.snapshot()
	s.sourceMu.Unlock()
	if status.Phase != buildReadyPhase {
		return s.observeStatus(ctx, status)
	}
	client, descriptor, err := ConnectWorkspaceControl(ctx, status.Workspace, s.manager.options.Home, status.Generation)
	if err != nil {
		status.Phase = followUnreachable
		status.Instance = nil
		return s.observeStatus(ctx, status)
	}
	defer client.Close()
	status.Instance = &descriptor
	// Reconcile live producer observations only in this response. A
	// transient build failure or intentional plugin stop must neither
	// poison the supervisor phase nor restart a managed generation.
	for _, plugin := range status.Manifest.Plugins {
		if s.options.archiveRuntime() {
			info, infoErr := readArchivePluginInfo(ctx, client, plugin.ID)
			ready := false
			if infoErr == nil {
				ready, infoErr = archivePluginReady(info)
			}
			if infoErr != nil || !ready {
				status.Phase = launchErrorPhase
				status.LastError = workspaceError(infoErr)
				if infoErr == nil {
					status.LastError = devcontract.Fail(supervisorPluginFailureExitCode, "plugin_not_ready", fmt.Sprintf("archive plugin %s is not ready: phase %s", plugin.ID, info.Phase))
				}
				break
			}
			continue
		}
		state, stateErr := readPluginState(ctx, client, plugin.ID)
		if stateErr != nil {
			status.Phase = launchErrorPhase
			status.LastError = workspaceError(stateErr)
			break
		}
		stage := devcontract.FailedReadinessStage(
			state.BuildStatus, state.ViteStatus, state.RPCStatus, state.ControllerStatus,
		)
		if state.LastError != nil || stage != "" || !state.Ready ||
			state.Generation == "" || state.Mode != supervisorManagedMode {
			status.Phase = launchErrorPhase
			status.LastError = s.pluginFailure(plugin.ID, stage, state.LastError)
			break
		}
	}
	status = s.observeStatus(ctx, status)
	if !s.sourceMu.TryLock() {
		return s.busyStatus()
	}
	defer s.sourceMu.Unlock()
	s.mu.Lock()
	current := s.status.Phase == buildReadyPhase && !s.sessionCanceled() && sameManifest(s.status.Manifest, status.Manifest)
	s.mu.Unlock()
	if !current {
		return s.busyStatus()
	}
	return status
}

func (s *workspaceSupervisor) busyStatus() Status {
	status := s.snapshot()
	if status.Phase == buildReadyPhase {
		status.Phase = "busy"
		if status.WaitStage == "" {
			status.WaitStage = "source-authority"
		}
	}
	status.Instance = nil
	for role, service := range status.Services {
		service.Ready = false
		status.Services[role] = service
	}
	status.Health = initialRuntimeHealth("alive", observationUnknown, observationUnknown)
	status.Health.UI = documentUnobserved
	return status
}
func (s *workspaceSupervisor) stopChildren(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if s.ownedCleanupComplete {
		return s.feedbackShutdownError
	}
	s.setWaitStage("feedback")
	integrityErr, holdErr := s.holdExistingFeedback(ctx)
	if holdErr != nil {
		return errors.Join(holdErr, s.feedbackShutdownError)
	}
	if integrityErr != nil && s.feedbackShutdownError == nil {
		// Feedback integrity never authorizes abandoning otherwise exact-owned
		// children. Retire them normally without repairing foreign metadata.
		s.feedbackShutdownError = integrityErr
	}
	if integrityErr != nil {
		if err := s.retireUnfencedFeedbackConsumers(ctx); err != nil {
			// Without a durable hold or confirmed feedback-process retirement,
			// preserve the live backend and every remaining ownership handle.
			return errors.Join(err, s.feedbackShutdownError)
		}
	}
	// Ask A08 to shut down each exact managed generation before host teardown.
	s.setWaitStage("plugin-control")
	if len(s.workspace.Manifest.Plugins) != 0 {
		const pluginStopTimeout = 30 * time.Second
		controlCtx, cancelControl := context.WithTimeout(ctx, pluginStopTimeout)
		// RPC is advisory. The retained process groups below remain the
		// disposal authority even if the exact host is already gone.
		_ = s.stopManagedPlugins(controlCtx)
		cancelControl()
	}
	s.setWaitStage("managed-processes")
	managedErr := s.stopManagedProcesses(ctx)
	s.mu.Lock()
	children := make(map[string]*ownedChild, len(s.children))
	for role, child := range s.children {
		children[role] = child
	}
	s.mu.Unlock()
	first := managedErr
	failedStage := "managed-processes"
	for _, role := range []string{managedHostTarget, viteServiceRole} {
		if child := children[role]; child != nil {
			s.setWaitStage(role)
			if err := child.stop(ctx); err != nil {
				if first == nil {
					first = err
					failedStage = role
				}
			}
		}
	}
	s.setWaitStage("managed-processes")
	if err := s.stopManagedProcesses(ctx); err != nil && first == nil {
		first = err
		failedStage = "managed-processes"
	}
	// Preserve every retained handle and capability if any disposal is still
	// uncertain. A later authenticated Stop must be able to retry the real owner.
	if first != nil {
		s.setWaitStage(failedStage)
		return errors.Join(first, s.feedbackShutdownError)
	}
	// The namespace may contain stale Unix socket inodes after a killed
	// plugin. Only confirmed disposal of every owned group authorizes cleanup.
	s.setWaitStage("sockets")
	if s.unixSocketDirectory != nil {
		if err := s.unixSocketDirectory.Close(); err != nil {
			return errors.Join(err, s.feedbackShutdownError)
		}
		s.unixSocketDirectory = nil
	}
	s.setWaitStage("leases")
	for role, lease := range s.leases {
		if err := s.registry.Release(ctx, lease.Key, s.generation); err != nil {
			if first == nil {
				first = err
			}
			continue
		}
		delete(s.leases, role)
	}
	if first != nil {
		return errors.Join(first, s.feedbackShutdownError)
	}
	// A pre-host refusal cannot have published discovery. In particular,
	// never try to retire a different generation left by a previous run.
	if s.hostCaptureReady != nil || children[managedHostTarget] != nil {
		s.setWaitStage("discovery")
		if err := s.clearHostDiscovery(ctx); err != nil {
			return errors.Join(err, s.feedbackShutdownError)
		}
	}
	s.mu.Lock()
	for role, child := range children {
		if s.children[role] == child {
			delete(s.children, role)
		}
	}
	s.mu.Unlock()
	s.setWaitStage("feedback")
	if err := s.closeFeedback(); err != nil {
		return errors.Join(err, s.feedbackShutdownError)
	}
	s.ownedCleanupComplete = true
	s.setWaitStage("")
	return s.feedbackShutdownError
}
