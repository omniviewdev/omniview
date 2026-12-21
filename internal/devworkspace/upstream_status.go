package devworkspace

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/omniviewdev/omniview/internal/devsession"
)

const (
	recoveryExecutable = "omniview-dev"
	recoverySubcommand = "workspace"
	ownershipVerb      = "ownership"
	workspaceArg       = "--workspace"
	phaseBuildError    = "build-error"
)

// addUpstreamStatus reads diagnostics only; it never fetches or creates authority.
func (m *Manager) addUpstreamStatus(status *Status) {
	var facts recoveryFacts
	facts.failure = failureCode(status.LastError)
	if facts.failure == "" && (status.Phase == buildFailurePhase || status.Phase == phaseBuildError) {
		facts.failure = "build_failed"
	}
	// Never replay an opaque shell command sent by an older supervisor.
	defer func() {
		verb, advice := recoveryDecision(facts)
		status.RecoveryCommand = workspaceRecoveryCommand(status.Workspace, verb)
		status.RecoveryGuidance = advice
	}()
	base, err := upstreamRecoveryDirectory(m, status.Workspace)
	if err != nil {
		facts.unknown = true
		return
	}
	var followed FollowStatus
	if devsession.ReadPrivateJSON(filepath.Join(base, "follow-status.json"), &followed) == nil &&
		followed.WorkspaceID == status.Manifest.WorkspaceID {
		owner := devsession.ProcessOwner{
			WorkspaceID: followed.WorkspaceID, Generation: followed.Owner, Role: "follower", Source: status.Root,
		}
		if followed.Enabled && devsession.VerifyOwnedProcess(followed.Process, owner) != nil {
			followed.Enabled = false
			followed.Result = "owner_exited"
		}
		status.Follow = &followed
	}
	path := filepath.Join(base, "refresh.json")
	if err = validateRecoveryPaths([]string{path}); err != nil {
		facts.unknown = true
		return
	}
	if intent, intentErr := loadRefreshIntent(status.Workspace, path); intentErr == nil {
		if intent.validateLaunch() != nil {
			facts.unknown = true
			return
		}
		m.checkRecoveryAuthority(status, &intent, &facts)
		status.Update = intent.Plan
		facts.retained = true
	} else if !os.IsNotExist(intentErr) {
		facts.unknown = true
	}
	if sourceIntent, sourceErr := readSourceUpdate(m, status.Workspace); sourceErr == nil {
		status.Update = &sourceIntent.Plan
		facts.retained = true
	} else if !os.IsNotExist(sourceErr) {
		facts.unknown = true
	}
	if !facts.unknown && !facts.retained && (status.Phase == sourceUpdateStopped || status.Phase == refreshCrashed) {
		facts.linkPhase, err = linkRecoveryPhase(status.Workspace)
		facts.unknown = err != nil
	}
}

func (m *Manager) checkRecoveryAuthority(status *Status, intent *refreshIntent, facts *recoveryFacts) {
	switch intent.Phase {
	case refreshStart, refreshVerify:
		if _, authorityErr := m.requireRefreshLaunchAuthority(*intent, *status); authorityErr != nil {
			facts.mismatch = true
			facts.generation, facts.attempts = status.Generation, intent.LaunchGenerations
		}
	case refreshStop:
		if owner := status.observedOwner; owner != nil && (intent.StopOwner == nil || *intent.StopOwner != *owner) {
			facts.mismatch, facts.generation = true, status.Generation
			if intent.StopOwner != nil {
				facts.attempts = []string{intent.StopOwner.Generation}
			}
		}
	}
}

func workspaceRecoveryCommand(w Workspace, verb string) string {
	if verb == "" {
		return ""
	}
	executable, err := os.Executable()
	if err != nil {
		return ""
	}
	argv := []string{executable, recoverySubcommand, verb, workspaceArg, w.ManifestPath}
	if verb == ownershipVerb {
		argv = append(argv, "--json")
	}
	return shellCommand(argv)
}

func shellArgument(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "'\\''") + "'"
}

func shellCommand(arguments []string) string {
	quoted := make([]string, len(arguments))
	for i, argument := range arguments {
		quoted[i] = shellArgument(argument)
	}
	return strings.Join(quoted, " ")
}
