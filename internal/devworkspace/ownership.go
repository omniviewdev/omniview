package devworkspace

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/omniviewdev/omniview/internal/devcompose"
	"github.com/omniviewdev/omniview/internal/devoutputs"
)

const (
	ownershipViteCache       = "vite-cache"
	ownershipViteLoaderCache = "vite-loader-cache"
)

const (
	typescriptCacheProducer = "typescript-cache"
)

// InspectOwnership enumerates every selected composition module root and staged
// producer, including unowned standalone trees. It does not install, lock, or
// create metadata. Launch repeats admission before starting each real writer.
func InspectOwnership(ctx context.Context, w Workspace) (devoutputs.Inspection, error) {
	if err := ctx.Err(); err != nil {
		return devoutputs.Inspection{}, err
	}
	j, journalErr := loadLinkJournal(w)
	if os.IsNotExist(journalErr) {
		journalErr = nil
	}
	var requests []devoutputs.Request
	plan, err := preservationComposition(w, j, journalErr)
	if err == nil {
		requests = append(requests, devoutputs.ModuleRequest(w.Root))
		for _, pkg := range plan.Packages {
			requests = append(requests, devoutputs.ModuleRequest(pkg.Path))
		}
		requests, err = appendBuildProducers(requests, w)
	}
	return inspectOwnership(ctx, w, requests, err, j, journalErr)
}

// Edited source inputs can prevent a new plan. While a validated transaction
// exists it alone defines the dependency trees eligible for preservation.
func preservationComposition(w Workspace, j *linkJournal, journalErr error) (*devcompose.Plan, error) {
	if journalErr != nil {
		return nil, journalErr
	}
	if j != nil {
		return j.Plan.Composition, nil
	}
	plan, err := makeLinkPlan(w)
	return plan.Composition, err
}

func appendBuildProducers(requests []devoutputs.Request, w Workspace) ([]devoutputs.Request, error) {
	nodes, err := planBuildNodes(w)
	if err != nil {
		return requests, err
	}
	for _, node := range nodes {
		switch node.Kind {
		case bindingsNode:
			requests = append(requests, devoutputs.Request{Consumer: node.Directory, Producer: devoutputs.Bindings})
		case "javascript":
			requests = append(requests, devoutputs.Request{Consumer: node.Directory, Producer: devoutputs.Distribution})
			if node.ID == "vite-plugin" {
				requests = append(requests, devoutputs.Request{Consumer: node.Directory, Producer: devoutputs.Shims})
			}
			if node.ID == "host-frontend" {
				requests = append(requests, devoutputs.Request{Consumer: node.Directory, Producer: devoutputs.YAMLWorker})
			}
		}
	}
	return requests, nil
}

func inspectOwnership(ctx context.Context, w Workspace, requests []devoutputs.Request, planningErr error, j *linkJournal, journalErr error) (devoutputs.Inspection, error) {
	report, err := devoutputs.Inspect(ctx, w.ResolvedWorkspace, requests)
	if err != nil {
		report.Ready = false
		return report, err
	}
	report.LifecyclePhase = linkUnlinkedPhase
	var notes []string
	if planningErr != nil {
		report.Ready = false
		notes = append(notes, "Partial inspection only; selected producer planning failed: "+planningErr.Error())
	}
	if journalErr != nil {
		report.LifecyclePhase = observationUnknown
	} else if j != nil {
		report.LifecyclePhase = j.Phase
	}
	if err = ctx.Err(); err != nil {
		return report, err
	}
	executable, _ := os.Executable()
	summary := summarizeOwnership(&report)
	if summary.active > 0 {
		notes = append(notes, fmt.Sprintf("%d active or interrupted writers: stop external writers and use workspace down only if the managed owner is running. If receipts remain after shutdown, stopped status alone cannot prove writer retirement. Keep the journals and bytes intact; use a fresh workspace if the owner cannot finalize them.", summary.active))
		report.ReentryGuidance = strings.Join(notes, " ")
		return report, ctx.Err()
	}
	if planningErr == nil && !report.Restoring && report.LifecyclePhase != observationUnknown {
		addOwnershipCommands(executable, w, &report)
	}
	notes = summary.notes(&report, notes)
	pending, pendingErr := retainedOperation(w)
	var facts recoveryFacts
	facts.linkPhase, facts.retained, facts.unknown = report.LifecyclePhase, pending, pendingErr != nil
	_, advice := recoveryDecision(facts)
	if pending && !report.Ready {
		advice = "A retained operation exists. Resolve ownership blockers first, then inspect the selected supervisor and retained operation before resuming."
	}
	if planningErr == nil && pendingErr == nil && !pending && j != nil && j.Phase == linkPhaseLinked {
		advice = summary.linkedAdvice(w, j, &report, advice)
	}
	if planningErr == nil && pendingErr == nil && !pending && summary.dependencyBlocker && summary.interrupted == 0 && (report.LifecyclePhase == linkApplyingPhase || report.LifecyclePhase == linkUnlinkingPhase) {
		notes = append(notes, "Destructive alternative only after verifying all writers stopped and preserving needed bytes: workspace reset-modules deletes all selected dependency trees, including unrecorded roots, and caches. It neither reinstalls nor finishes the interrupted transaction.")
	}
	if advice != "" {
		notes = append(notes, advice)
	}
	report.ReentryGuidance = strings.Join(notes, " ")
	return report, ctx.Err()
}

const outputAbsent = "absent"

func addOwnershipCommands(executable string, w Workspace, report *devoutputs.Inspection) {
	for _, item := range report.Entries {
		if item.Conflict != nil {
			ownershipCommands(executable, w, item.Conflict, report.LifecyclePhase, true)
		}
	}
}

type ownershipSummary struct {
	active, unowned, owned, interrupted int
	missingModules, dependencyBlocker   bool
}

func summarizeOwnership(report *devoutputs.Inspection) ownershipSummary {
	var summary ownershipSummary
	for _, item := range report.Entries {
		if item.Producer == modulesProducer && item.Ownership == outputAbsent {
			summary.missingModules = true
		}
		c := item.Conflict
		if c == nil {
			continue
		}
		if item.Producer == modulesProducer || item.Producer == ownershipViteCache || item.Producer == ownershipViteLoaderCache || item.Producer == typescriptCacheProducer {
			summary.dependencyBlocker = true
		}
		switch {
		case c.WriterPending:
			summary.active++
		case c.PreservedAt != "" || strings.HasPrefix(c.Phase, "publication:") || c.Phase == "cleanup":
			summary.interrupted++
		case c.Ownership == "unowned":
			summary.unowned++
		default:
			summary.owned++
		}
	}
	return summary
}

func (summary ownershipSummary) notes(report *devoutputs.Inspection, notes []string) []string {
	if summary.interrupted > 0 || report.Restoring {
		notes = append(notes, "Finish pending preservation, publication or restoration before starting another writer. Keep each original destination.")
	}
	if summary.unowned > 0 {
		notes = append(notes, fmt.Sprintf("%d unowned conflicts: preserve existing standalone bytes externally. No adoption or deletion is authorized.", summary.unowned))
	}
	if summary.owned > 0 {
		notes = append(notes, fmt.Sprintf("%d changed owned boundaries: review the differences, including missing files. Preserve present output before repair.", summary.owned))
	}
	if report.Ready {
		notes = append(notes, "No ownership conflicts observed.")
	}
	return notes
}

func (summary ownershipSummary) linkedAdvice(w Workspace, j *linkJournal, report *devoutputs.Inspection, advice string) string {
	if summary.missingModules {
		advice = "Selected modules are absent. While stopped, unlink and recompose with workspace link before launching."
	} else if err := devcompose.CheckInputs(*j.Plan.Composition); err != nil {
		advice = "Composition inputs changed or are unavailable. Do not reinstall the old graph with reset-modules. Stop writers, preserve changes and unlink before recomposing."
	} else if report.Ready {
		if launch, loadErr := LoadLaunchOptions(w); loadErr == nil && launch.Validate() == nil {
			advice = "After verifying the selected workspace is stopped and dependencies are installed, replay the saved launch with workspace restart."
		}
	} else if summary.dependencyBlocker && summary.interrupted == 0 && !report.Restoring {
		advice = "Destructive alternative only after verifying all writers stopped and preserving needed bytes: workspace reset-modules deletes all selected dependency trees, including unrecorded roots, and caches, then reinstalls. It is not preservation."
	}
	return advice
}

// OwnershipMetadataPaths exposes output metadata separately from runtime and
// profile state. The producer journal intentionally lives outside worktrees.
func OwnershipMetadataPaths(w Workspace) map[string]string {
	directory := filepath.Join(filepath.Dir(filepath.Dir(w.Root)), ".omniview-dev", "repository-outputs", w.Manifest.WorkspaceID)
	return map[string]string{
		"repositoryOutputs":         filepath.Join(directory, "journal.json"),
		"repositoryOutputDirectory": directory,
		"workspaceOwnership":        filepath.Join(w.Root, ".local", "ownership.json"),
		"links":                     filepath.Join(w.Root, ".local", "links.json"),
		"launchStatus":              filepath.Join(w.Root, ".local", "launch-status.json"),
		"profileState":              w.StateRoot,
	}
}
