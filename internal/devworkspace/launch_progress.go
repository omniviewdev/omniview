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
	var record supervisorRecord
	path := launchPath(a.workspace, "supervisor.json")
	if err := readLaunchJSON(path, &record); err != nil {
		if os.IsNotExist(err) && a.token == nil {
			return Status{}, nil
		}
		return Status{}, err
	}
	if a.token == nil && record.Generation == a.previous {
		return Status{}, nil
	}
	if record.Process.PID != a.pid || (a.expected != "" && record.Generation != a.expected) || (a.token != nil && record != a.record) {
		return Status{}, devcontract.Fail(4, "stale_target", "a different supervisor appeared during launch")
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
	if err := verifyObservedSupervisor(a.workspace, record); err != nil {
		return Status{}, err
	}
	progress.Workspace = a.workspace
	return progress, nil
}

func (m *Manager) awaitLaunch(ctx context.Context, w Workspace, previous, expected, attempt string, pid int, exited <-chan error, diagnostics io.Writer) (Status, error) {
	client := supervisorClient(supervisorProgressCommand, supervisorStatusClientTimeout)
	defer client.CloseIdleConnections()
	observer := launchAttempt{client: client, workspace: w, previous: previous, expected: expected, pid: pid}
	const interval = 150 * time.Millisecond
	timer := time.NewTimer(interval)
	defer timer.Stop()
	delay := interval
	var lastFailure string
	started := time.Now()
	const noticeInterval = 10 * time.Second
	nextNotice := started.Add(noticeInterval)
	last := Status{Workspace: w, Phase: "starting-supervisor"}
	for {
		progress, err := observer.observe(ctx)
		if err == nil && progress.Generation != "" {
			last = progress
			if progress.Phase == "ready" || progress.Phase == "error" {
				current, statusErr := m.Status(ctx, w.Manifest.WorkspaceID)
				err = statusErr
				if err == nil {
					if current.Generation != progress.Generation {
						return current, devcontract.Fail(4, "stale_target", "supervisor changed before launch confirmation")
					}
					last = current
					switch current.Phase {
					case "ready":
						return current, nil
					case "error":
						if current.LastError != nil {
							return current, workspaceError(current.LastError)
						}
						return current, devcontract.Fail(5, "launch_failed", "supervisor failed; inspect private supervisor.log")
					}
				}
			}
		}
		var refusal *devcontract.Error
		var mismatch *devsession.ProcessIdentityMismatch
		switch {
		case errors.As(err, &refusal):
			if refusal.Code != "timeout" && refusal.Code != "supervisor_unreachable" {
				return last, refusal
			}
			lastFailure = refusal.Code
		case errors.Is(err, devsession.ErrOwnership), errors.As(err, &mismatch):
			return last, workspaceError(err)
		case err != nil:
			lastFailure = "supervisor_unreachable"
		case last.Phase == "busy" || last.Phase == followUnreachable:
			lastFailure = last.Phase
		default:
			lastFailure = ""
		}
		if lastFailure != "" {
			delay = min(2*delay, 2*time.Second)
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
		case <-exited:
			if failed, readErr := readSupervisorFailure(w, attempt); readErr == nil && failed.LastError != nil {
				if (expected != "" && failed.Generation != expected) || (observer.record.Generation != "" && failed.Generation != observer.record.Generation) {
					return last, devcontract.Fail(4, "stale_target", "launch failure belongs to a different supervisor generation")
				}
				return failed, workspaceError(failed.LastError)
			}
			if observer.record.Generation != "" {
				terminal := supervisorHistory(Status{Workspace: w, Generation: observer.record.Generation, Phase: "stopped"})
				if terminal.LastError != nil {
					return terminal, workspaceError(terminal.LastError)
				}
			}
			return last, devcontract.Fail(5, "supervisor_exited", "owned supervisor exited before readiness; inspect private supervisor.log")
		case <-ctx.Done():
			stage := last.launchPredicate()
			failure := devcontract.Fail(7, "timeout", fmt.Sprintf("workspace launch interrupted after %s waiting for %s; inspect the retained supervisor before retrying", time.Since(started).Round(time.Millisecond), stage))
			failure.Details = map[string]any{"phase": last.Phase, "waitStage": stage, "log": launchPath(w, "supervisor.log")}
			if last.LastProbeFailure != "" {
				failure.Details["lastProbeFailure"] = last.LastProbeFailure
				failure.Message += "; last failed check: " + last.LastProbeFailure
			}
			if lastFailure != "" {
				failure.Details["lastObservation"] = lastFailure
				failure.Message += "; last observation: " + lastFailure
			}
			return last, failure
		case <-timer.C:
		}
	}
}
