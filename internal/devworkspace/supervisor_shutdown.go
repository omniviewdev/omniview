package devworkspace

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/omniviewdev/omniview/internal/devcontract"
)

const (
	launchStoppingPhase   = "stopping"
	viteServiceRole       = "vite"
	pluginViteServiceRole = "plugin-vite"
)

// ManagedProcessStatus is a diagnostic observation, not a process capability.
type ManagedProcessStatus struct {
	Role             string `json:"role"`
	PluginID         string `json:"pluginID"`
	PluginGeneration string `json:"pluginGeneration"`
	Disposal         string `json:"disposal"`
}

func (s *workspaceSupervisor) managedProcessStatus() []ManagedProcessStatus {
	s.processMu.Lock()
	observations := make([]ManagedProcessStatus, 0, len(s.managedProcesses))
	for _, record := range s.managedProcesses {
		child := record.child
		disposal := "unresolved"
		if child.mu.TryLock() {
			switch {
			case child.disposalErr != nil || child.finalizeErr != nil:
				disposal = "unresolved"
			case child.disposed:
				select {
				case <-child.done:
					disposal = "disposed"
				default:
					disposal = "finalizing"
				}
			case child.stopping:
				disposal = launchStoppingPhase
			default:
				disposal = "owned"
			}
			child.mu.Unlock()
		}
		observations = append(observations, ManagedProcessStatus{
			Role: pluginViteServiceRole, PluginID: record.start.PluginID,
			PluginGeneration: record.start.PluginGeneration, Disposal: disposal,
		})
	}
	s.processMu.Unlock()
	slices.SortFunc(observations, func(a, b ManagedProcessStatus) int {
		if a.PluginID != b.PluginID {
			return strings.Compare(a.PluginID, b.PluginID)
		}
		return strings.Compare(a.PluginGeneration, b.PluginGeneration)
	})
	return observations
}

// Start holds the workspace operation guard until the parent consumes the
// result. Keep just the last receipt; never accept a previous invocation.
const supervisorFailureFile = "launch-failure.json"

// An attempt identifies one parent/child invocation, even before a supervisor
// record exists. It never grants launch, stop or recovery authority.
type supervisorFailureReceipt struct {
	Attempt     string             `json:"attempt"`
	WorkspaceID string             `json:"workspaceID"`
	Root        string             `json:"root"`
	Generation  string             `json:"generation"`
	Stage       string             `json:"stage"`
	Failure     *devcontract.Error `json:"failure"`
	Exit        int                `json:"exit"`
}

func saveSupervisorFailure(attempt string, status Status) error {
	if err := validateLaunchGeneration(attempt); err != nil {
		return err
	}
	receipt := supervisorFailureReceipt{
		Attempt: attempt, WorkspaceID: status.Manifest.WorkspaceID, Root: status.Root,
		Generation: status.Generation, Stage: status.FailedStage,
		Failure: status.LastError, Exit: status.LastError.Exit,
	}
	return saveLaunchJSON(launchPath(status.Workspace, supervisorFailureFile), receipt)
}

func readSupervisorFailure(w Workspace, attempt string) (Status, error) {
	if err := validateLaunchGeneration(attempt); err != nil {
		return Status{}, err
	}
	var receipt supervisorFailureReceipt
	if err := readLaunchJSON(launchPath(w, supervisorFailureFile), &receipt); err != nil {
		return Status{}, err
	}
	if _, err := publishedGeneratedFileDigest(w, supervisorFailureFile); err != nil {
		return Status{}, err
	}
	if receipt.Attempt != attempt || receipt.WorkspaceID != w.Manifest.WorkspaceID || receipt.Root != w.Root ||
		validateLaunchGeneration(receipt.Generation) != nil || receipt.Failure == nil || receipt.Failure.Code == "" || receipt.Exit < 2 || receipt.Exit > 7 {
		return Status{}, devcontract.Fail(workspaceConflictExit, "stale_target", "launch failure does not match the selected invocation")
	}
	receipt.Failure.Exit = receipt.Exit
	status := supervisorFailureStatus(w, receipt.Generation, receipt.Stage, receipt.Failure)
	status.RecoveryCommand = failureRecoveryCommand(w, receipt.Failure)
	return status, nil
}

func supervisorFailureStatus(w Workspace, generation, stage string, failure *devcontract.Error) Status {
	var status Status
	status.Workspace, status.Generation, status.Phase = w, generation, launchErrorPhase
	status.FailedStage, status.LastError = stage, failure
	return status
}

// The owner joins producers and performs disposal. A child observer must not
// compete for ownership or release leases independently of that drain.
func (s *workspaceSupervisor) requestRetirement(err error) {
	s.admitShutdown()
	s.setPhase(launchStoppingPhase, err)
	s.sessionCancel()
}

func (s *workspaceSupervisor) admitShutdown() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.shutdownRequested != nil {
		select {
		case <-s.shutdownRequested:
		default:
			close(s.shutdownRequested)
		}
	}
}

// Record evidence on the exact live child, never the generation (which survives
// a host replacement). Only the monitor may retire after observing disposal.
func (s *workspaceSupervisor) confirmNativeQuit(identity devcontract.ProcessIdentity) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	host := s.children[managedHostTarget]
	_, exited := s.exitedServiceLocked()
	if host == nil || host.identity != identity || exited != nil || s.sessionCanceled() ||
		s.options.Mode != nativeLaunchMode || s.status.Phase != buildReadyPhase ||
		s.status.Instance == nil || s.status.Instance.Process != identity {
		return devcontract.Fail(workspaceConflictExit, "stale_target", "native quit requires the current ready native host")
	}
	host.nativeQuit = true
	return nil
}

// Check Vite first: a simultaneous frontend loss is never a native quit.
func (s *workspaceSupervisor) exitedServiceLocked() (string, *ownedChild) {
	for _, role := range []string{viteServiceRole, managedHostTarget} {
		if child := s.children[role]; child != nil {
			select {
			case <-child.done:
				return role, child
			default:
			}
		}
	}
	return "", nil
}

func (s *workspaceSupervisor) exitedServiceFailure() error {
	s.mu.Lock()
	role, child := s.exitedServiceLocked()
	s.mu.Unlock()
	if child == nil {
		return nil
	}
	child.mu.Lock()
	stopping := child.stopping
	child.mu.Unlock()
	if stopping {
		return nil
	}
	return s.childFailure(role, child)
}

func (s *workspaceSupervisor) childFailure(role string, child *ownedChild) error {
	return s.childDiagnostic(role, child.outcome())
}

func (s *workspaceSupervisor) childStartFailure(role string, err error) error {
	outcome := childOutcome{"start-failed", -1}
	var capture *childCaptureError
	if errors.As(err, &capture) {
		outcome = childOutcome{"capture-failed", capture.state.ExitCode()}
	}
	// Preserve ownership, cancellation and finalization refusals above an
	// exit report, including sentinel errors without a typed wrapper.
	if failure := workspaceError(err); failure.Code != "launch_failed" {
		return err
	}
	return s.childDiagnostic(role, outcome)
}

func (s *workspaceSupervisor) childDiagnostic(role string, outcome childOutcome) error {
	s.mu.Lock()
	stage := s.status.WaitStage
	if stage == "" {
		stage = s.status.Phase
	}
	s.mu.Unlock()
	log := launchPath(s.workspace, "supervisor.log")
	failure := devcontract.Fail(launchFailureExit, "launch_failed", fmt.Sprintf("%s failed during %s (%s); inspect private log %s", role, stage, outcome.description(), log))
	failure.Details = map[string]any{"role": role, "stage": stage, "exitKind": outcome.kind, "logPath": log}
	if outcome.code >= 0 {
		failure.Details["exitCode"] = outcome.code
	}
	return failure
}
