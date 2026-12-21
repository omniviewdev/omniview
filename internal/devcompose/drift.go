package devcompose

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/omniviewdev/omniview/internal/devcontract"
)

// InputDriftError identifies source changes, not changes to generated files or modules.
type InputDriftError struct {
	WorkspaceID     string   `json:"workspaceID"`
	Added           []string `json:"added,omitempty"`
	Changed         []string `json:"changed,omitempty"`
	Removed         []string `json:"removed,omitempty"`
	PackagesAdded   []string `json:"packagesAdded,omitempty"`
	PackagesChanged []string `json:"packagesChanged,omitempty"`
	PackagesRemoved []string `json:"packagesRemoved,omitempty"`
}

const driftExit = 4

func (d *InputDriftError) Unwrap() error {
	failure := devcontract.Fail(driftExit, "source_drift", d.Error())
	failure.Details = map[string]any{"phase": "composition-inputs", "inputDrift": d}
	return failure
}

func (d *InputDriftError) Error() string {
	var b strings.Builder
	b.WriteString("pnpm composition: source inputs changed")
	for _, group := range []struct {
		label string
		paths []string
	}{
		{"added", d.Added}, {"changed", d.Changed}, {"removed", d.Removed},
		{"packages added", d.PackagesAdded}, {"packages changed", d.PackagesChanged}, {"packages removed", d.PackagesRemoved},
	} {
		if len(group.paths) != 0 {
			fmt.Fprintf(&b, "; %s: %q", group.label, group.paths)
		}
	}
	fmt.Fprintf(&b, "; preserve edits and review output ownership before repair: omniview-dev workspace ownership %s", d.WorkspaceID)
	return b.String()
}

func differences[T comparable](before, after map[string]T, absent T) ([]string, []string, []string) {
	var added, changed, removed []string
	for path, previous := range before {
		if previous == absent {
			continue
		}
		if value, found := after[path]; !found || value == absent {
			removed = append(removed, path)
		} else if previous != value {
			changed = append(changed, path)
		}
	}
	for path, value := range after {
		if previous, found := before[path]; value != absent && (!found || previous == absent) {
			added = append(added, path)
		}
	}
	slices.Sort(added)
	slices.Sort(changed)
	slices.Sort(removed)
	return added, changed, removed
}

func compareInputs(plan Plan, current sourceSet) error {
	packagesChanged := !slices.Equal(plan.Packages, current.packages)
	if !packagesChanged && maps.Equal(plan.SourceHashes, current.hashes) {
		return nil
	}
	d := new(InputDriftError)
	d.WorkspaceID = plan.WorkspaceID
	// Discovery probes nonexistent policy files under every package. Report
	// real paths, not new or retired absence checks, when membership changes.
	d.Added, d.Changed, d.Removed = differences(plan.SourceHashes, current.hashes, "absent")
	if packagesChanged {
		index := func(packages []Package) map[string]Package {
			out := make(map[string]Package, len(packages))
			for _, pkg := range packages {
				out[relative(plan.Root, pkg.Path)] = pkg
			}
			return out
		}
		var absent Package
		d.PackagesAdded, d.PackagesChanged, d.PackagesRemoved = differences(index(plan.Packages), index(current.packages), absent)
	}
	return d
}
