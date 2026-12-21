package devworkspace

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"

	"github.com/omniviewdev/omniview/internal/devcontract"
	"github.com/omniviewdev/omniview/internal/devsession"
)

const supervisorProgressCommand = "launch-progress"

// The host probe can traverse several predicates on each retry. Keep this
// observation in memory; phase transitions persist the terminal diagnosis.
func (s *workspaceSupervisor) noteLaunchWait(stage string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.sessionCanceled() {
		s.status.WaitStage = stage
	}
}

// Waiting for a transition must not inspect repositories, resolve dependencies,
// or queue behind a host that is still starting. Only full status confirms ready.
func (s *workspaceSupervisor) launchProgress() Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	var progress Status
	progress.Manifest.WorkspaceID = s.workspace.Manifest.WorkspaceID
	progress.Generation = s.generation
	progress.Phase = s.status.Phase
	progress.WaitStage = s.status.WaitStage
	progress.LastProbeFailure = s.status.LastProbeFailure
	progress.FailedStage = s.status.FailedStage
	return progress
}

func (s *Status) launchPredicate() string {
	if s.WaitStage != "" {
		return s.WaitStage
	}
	return s.Phase
}

// launchAttempt pins the first publication by the child we launched. The PID
// alone is never authority: verify the recorded process and authenticate both
// the workspace and generation on every observation.
type launchAttempt struct {
	client    *http.Client
	workspace Workspace
	previous  string
	expected  string
	pid       int
	record    supervisorRecord
	token     []byte
}

func (a *launchAttempt) observe(ctx context.Context) (Status, error) {
	var pending Status
	var record supervisorRecord
	path := launchPath(a.workspace, "supervisor.json")
	if err := readLaunchJSON(path, &record); err != nil {
		if os.IsNotExist(err) && a.token == nil {
			return pending, nil
		}
		return Status{}, err
	}
	if a.token == nil && record.Generation == a.previous {
		return pending, nil
	}
	if record.Process.PID != a.pid || (a.expected != "" && record.Generation != a.expected) || (a.token != nil && record != a.record) {
		return Status{}, devcontract.Fail(workspaceConflictExit, "stale_target", "a different supervisor appeared during launch")
	}
	if err := verifySupervisor(record, a.workspace); err != nil {
		return Status{}, err
	}
	if a.token == nil {
		token, err := readSupervisorToken(a.workspace, record)
		if err != nil {
			return Status{}, err
		}
		a.record, a.token = record, token
	}
	progress, err := requestSupervisor(ctx, a.client, record, a.token, supervisorProgressCommand)
	if err != nil {
		return Status{}, err
	}
	if err = verifyObservedSupervisor(a.workspace, record); err != nil {
		return Status{}, err
	}
	progress.Workspace = a.workspace
	return progress, nil
}

// poll returns done only for a confirmed terminal phase or generation mismatch.
// Observation failures are classified separately so transient errors can retry.
func (a *launchAttempt) poll(ctx context.Context, m *Manager, last *Status) (bool, error) {
	progress, err := a.observe(ctx)
	if err != nil || progress.Generation == "" {
		return false, err
	}
	*last = progress
	if progress.Phase != buildReadyPhase && progress.Phase != launchErrorPhase {
		return false, nil
	}
	current, err := m.Status(ctx, a.workspace.Manifest.WorkspaceID)
	if err != nil {
		return false, err
	}
	*last = current
	if current.Generation != progress.Generation {
		return true, devcontract.Fail(workspaceConflictExit, "stale_target", "supervisor changed before launch confirmation")
	}
	switch current.Phase {
	case buildReadyPhase:
		return true, nil
	case launchErrorPhase:
		if current.LastError != nil {
			return true, workspaceError(current.LastError)
		}
		return true, devcontract.Fail(launchFailureExit, "launch_failed", "supervisor failed; inspect private supervisor.log")
	default:
		return false, nil
	}
}

func launchObservationFailure(phase string, err error) (string, error) {
	var refusal *devcontract.Error
	var mismatch *devsession.ProcessIdentityMismatch
	switch {
	case errors.As(err, &refusal):
		if refusal.Code != "timeout" && refusal.Code != supervisorUnreachableCode {
			return "", refusal
		}
		return refusal.Code, nil
	case errors.Is(err, devsession.ErrOwnership), errors.As(err, &mismatch):
		return "", workspaceError(err)
	case err != nil:
		return supervisorUnreachableCode, nil //nolint:nilerr // Retry transport failures until exit or cancellation.
	case phase == "busy" || phase == followUnreachable:
		return phase, nil
	default:
		return "", nil
	}
}

func (a *launchAttempt) exitStatus(attempt string, last Status) (Status, error) {
	generation := a.record.Generation
	if failed, err := readSupervisorFailure(a.workspace, attempt); err == nil && failed.LastError != nil {
		if (a.expected != "" && failed.Generation != a.expected) || (generation != "" && failed.Generation != generation) {
			return last, devcontract.Fail(workspaceConflictExit, "stale_target", "launch failure belongs to a different supervisor generation")
		}
		return failed, workspaceError(failed.LastError)
	}
	if generation != "" {
		terminal := stoppedSupervisorHistory(a.workspace, generation)
		if terminal.LastError != nil {
			return terminal, workspaceError(terminal.LastError)
		}
	}
	return last, devcontract.Fail(launchFailureExit, "supervisor_exited", "owned supervisor exited before readiness; inspect private supervisor.log")
}

func launchInterrupted(last *Status, started time.Time, lastFailure string) error {
	stage := last.launchPredicate()
	failure := devcontract.Fail(launchTimeoutExit, "timeout", fmt.Sprintf("workspace launch interrupted after %s waiting for %s; inspect the retained supervisor before retrying", time.Since(started).Round(time.Millisecond), stage))
	failure.Details = map[string]any{"phase": last.Phase, "waitStage": stage, "log": launchPath(last.Workspace, "supervisor.log")}
	if last.LastProbeFailure != "" {
		failure.Details["lastProbeFailure"] = last.LastProbeFailure
		failure.Message += "; last failed check: " + last.LastProbeFailure
	}
	if lastFailure != "" {
		failure.Details["lastObservation"] = lastFailure
		failure.Message += "; last observation: " + lastFailure
	}
	return failure
}

func (m *Manager) awaitLaunch(ctx context.Context, w Workspace, previous, expected, attempt string, pid int, exited <-chan error, diagnostics io.Writer) (Status, error) {
	client := supervisorClient(supervisorProgressCommand, supervisorStatusClientTimeout)
	defer client.CloseIdleConnections()
	var observer launchAttempt
	observer.client, observer.workspace = client, w
	observer.previous, observer.expected, observer.pid = previous, expected, pid
	const interval = 150 * time.Millisecond
	timer := time.NewTimer(interval)
	defer timer.Stop()
	delay := interval
	const backoff = 2
	started := time.Now()
	const noticeInterval = 10 * time.Second
	nextNotice := started.Add(noticeInterval)
	var last Status
	last.Workspace, last.Phase = w, "starting-supervisor"
	for {
		done, err := observer.poll(ctx, m, &last)
		if done {
			return last, err
		}
		lastFailure, fatal := launchObservationFailure(last.Phase, err)
		if fatal != nil {
			return last, fatal
		}
		if lastFailure != "" {
			delay = min(backoff*delay, backoff*time.Second)
		} else {
			delay = interval
		}
		if diagnostics != nil && time.Now().After(nextNotice) {
			fmt.Fprintf(diagnostics, "Workspace launch [%s]: waiting for %s", time.Since(started).Round(time.Second), last.launchPredicate())
			if last.LastProbeFailure != "" {
				fmt.Fprintf(diagnostics, " (last failed check: %s)", last.LastProbeFailure)
			}
			if lastFailure != "" {
				fmt.Fprintf(diagnostics, " (last observation: %s)", lastFailure)
			}
			fmt.Fprintln(diagnostics)
			nextNotice = time.Now().Add(noticeInterval)
		}
		timer.Reset(delay)
		select {
		case <-exited: //nolint:errcheck // Exit only signals completion. Only authenticated failure records supply the cause.
			return observer.exitStatus(attempt, last)
		case <-ctx.Done():
			return last, launchInterrupted(&last, started, lastFailure)
		case <-timer.C:
		}
	}
}
