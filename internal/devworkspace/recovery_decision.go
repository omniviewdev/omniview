package devworkspace

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/omniviewdev/omniview/internal/devcontract"
	"github.com/omniviewdev/omniview/internal/devoutputs"
)

// Recovery hints are observations, not authorization. In particular, never
// append reset, restart or recovery to a list of preservation commands: each
// changes the evidence on which the next decision must be based.
type recoveryFacts struct {
	failure, linkPhase          string
	retained, unknown, mismatch bool
	generation                  string
	attempts                    []string
}

func recoveryDecision(f recoveryFacts) (verb, guidance string) {
	switch {
	case f.mismatch:
		return "inspect", fmt.Sprintf("Selected supervisor generation %q does not have verified authority for retained refresh attempts %q. Inspect the selected owner. Only if you intend to stop that owner, run workspace down; inspect again while stopped before resuming retained work.", f.generation, f.attempts)
	case f.unknown:
		return "inspect", "Recovery evidence is incomplete or invalid. Preserve the journals and inspect the selected workspace before making changes."
	case f.failure == "source_drift":
		return "ownership", "Inspect output ownership before retiring stale inputs. Do not reinstall the old composition."
	case f.failure == "ownership_conflict":
		return "ownership", "Inspect every affected producer and preserve changes. Stop managed and external writers before reconciliation. Recheck ownership before resuming."
	case f.retained:
		return "recover", "Resume the retained operation; do not start a separate launch."
	case f.linkPhase == "unlinking":
		return "ownership", "Finish the interrupted teardown: stop writers, resolve ownership conflicts, then run workspace unlink before launching."
	case f.linkPhase == "applying" || f.failure == "link_interrupted":
		return "ownership", "Stop writers and resolve ownership conflicts. Resume workspace link only with the same selection, evidence and unchanged inputs; otherwise run workspace unlink before recomposing."
	case f.failure == "link_conflict" || f.failure == "link_merge_conflict":
		return "inspect", "Preserve dependency edits and resolve overlay conflicts before relinking."
	case f.failure != "":
		return "inspect", "Review the failed stage and correct its cause before restarting."
	default:
		return "", ""
	}
}

func failureCode(err *devcontract.Error) string {
	if err == nil {
		return ""
	}
	return err.Code
}

func failureRecoveryCommand(w Workspace, failure *devcontract.Error) string {
	verb, _ := recoveryDecision(recoveryFacts{failure: failureCode(failure)})
	return workspaceRecoveryCommand(w, verb)
}

func runningRecoveryCommand(status Status) string {
	if status.RecoveryCommand != "" {
		return status.RecoveryCommand
	}
	return workspaceRecoveryCommand(status.Workspace, "inspect")
}

func interruptedLink(w Workspace, phase string) error {
	verb, advice := recoveryDecision(recoveryFacts{linkPhase: phase, failure: "link_interrupted"})
	command := workspaceRecoveryCommand(w, verb)
	failure := devcontract.Fail(4, "link_interrupted", "dependency link transaction is incomplete ("+phase+"). "+advice+" Inspect with: "+command)
	failure.Details = map[string]any{"linkPhase": phase, "recoveryCommand": command}
	return failure
}

func linkRecoveryPhase(w Workspace) (string, error) {
	j, err := loadLinkJournal(w)
	if os.IsNotExist(err) {
		return "unlinked", nil
	}
	if err != nil {
		return "unknown", err
	}
	return j.Phase, nil
}

func ownershipCommands(executable string, w Workspace, conflict *devoutputs.Conflict, phase string, inspected bool) {
	conflict.LifecyclePhase = phase
	conflict.NextCommands = nil
	if executable == "" || phase == "unknown" {
		conflict.Guidance += " Recovery evidence unavailable; no repair command can be selected."
		return
	}
	if !inspected {
		verb, _ := recoveryDecision(recoveryFacts{failure: "ownership_conflict"})
		conflict.NextCommands = append(conflict.NextCommands, []string{executable, "workspace", verb, "--workspace", w.ManifestPath, "--json"})
	}
	if conflict.WriterPending {
		return
	}
	conflict.NextCommands = append(conflict.NextCommands, []string{executable, "workspace", "down", "--workspace", w.ManifestPath})
	if conflict.PreservedAt == "" && (conflict.TargetState != "present" || strings.HasPrefix(conflict.Phase, "publication:") || conflict.Phase == "cleanup") {
		return
	}
	commands, err := producerPreservationCommands(executable, w, conflict)
	if err != nil {
		conflict.Guidance += " " + err.Error()
		return
	}
	conflict.NextCommands = append(conflict.NextCommands, commands...)
	if len(commands) != 0 {
		conflict.Guidance += " Recheck ownership after preservation. Do not relaunch until all blockers are resolved."
	}
}

func retainedOperation(w Workspace) (bool, error) {
	m := &Manager{Root: filepath.Dir(filepath.Dir(w.Root))}
	base, err := upstreamRecoveryDirectory(m, w)
	if err != nil {
		return false, err
	}
	path := filepath.Join(base, "refresh.json")
	if err = validateRecoveryPaths([]string{path}); err != nil {
		return false, err
	}
	pending, err := readRecoveryRefresh(w, path)
	if err != nil {
		return false, err
	}
	_, err = readSourceUpdate(m, w)
	if err != nil && !os.IsNotExist(err) {
		return false, err
	}
	return pending || err == nil, nil
}
