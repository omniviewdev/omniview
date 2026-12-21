package devworkspace

import (
	"context"
	"errors"

	"github.com/omniviewdev/omniview/internal/devcontract"
)

// PreflightCreateLaunch rejects missing launch inputs before Create publishes
// intent, branches, worktrees or a profile. It reads the selected committed
// module files, never a checkout. Launch verifies materialized source.
func (m *Manager) PreflightCreateLaunch(ctx context.Context, create CreateOptions, options LaunchOptions) error {
	report, err := m.AssessCreateLaunch(ctx, &create, options)
	if err != nil {
		return err
	}
	return report.Failure()
}

// AssessCreateLaunch resolves selected refs (including requested fetches) and
// binds creation to those commits before the caller acquires implicit proof.
// Pass the same CreateOptions to Create only after all findings are resolved.
func (m *Manager) AssessCreateLaunch(ctx context.Context, create *CreateOptions, options LaunchOptions) (LaunchPreflight, error) {
	var report LaunchPreflight
	create.assessed = nil
	create.assessedSources = nil
	if err := m.PreflightCreateProfile(create); err != nil {
		return report, err
	}
	registry, err := readRegistry(ctx, m.Root)
	if err != nil {
		return report, err
	}
	manifest, err := m.plan(ctx, registry, *create)
	if err != nil {
		var issue *devcontract.Error
		if !errors.As(err, &issue) {
			return report, err
		}
		report.Issues = append(report.Issues, issue)
		report.BlockedChecks = []string{"selected SDK declarations", "published SDK compatibility"}
		report.checkOptions(options, false)
		return report, nil
	}
	_, destinationErr := m.checkCreateDestination(manifest)
	sources := make(map[string]Source, len(manifest.Repositories))
	var missing Source
	for _, repo := range manifest.Repositories {
		sources[repo.ID] = missing
	}
	for _, s := range registry.Repositories {
		if _, selected := sources[s.ID]; selected {
			sources[s.ID] = s
		}
	}
	report = preflightLaunch(ctx, manifest, options, committedModuleFiles(manifest, sources), m.options.SDKPolicy)
	if destinationErr != nil {
		var issue *devcontract.Error
		if !errors.As(destinationErr, &issue) {
			return report, destinationErr
		}
		report.Issues = append(report.Issues, issue)
		report.Ready = false
	}
	create.assessed = &manifest
	create.assessedSources = sources
	return report, nil
}
