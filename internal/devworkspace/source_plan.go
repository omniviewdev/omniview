package devworkspace

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/omniviewdev/omniview/internal/devcontract"
	sdkconfig "github.com/omniviewdev/plugin-sdk/pkg/config"
)

const (
	pluginMetadataFile    = "plugin.yaml"
	sourceUnavailableExit = 3
	sourceReadExit        = 5
	diagnosticRepository  = "repository"
	diagnosticPath        = "path"
)

func (s Source) checkout() string {
	if s.Worktree != "" {
		return s.Worktree
	}
	return s.CommonDir
}

// Verify both roots. Git otherwise searches parent directories when a checkout
// disappears, and the common directory has a different HEAD for linked trees.
func verifySource(ctx context.Context, s Source, ref string) error {
	field, want := "--show-toplevel", s.Worktree
	if want == "" {
		field, want = "--is-bare-repository", "true"
	}
	identity, err := git(ctx, s.checkout(), "", "rev-parse", "--path-format=absolute", "--git-common-dir", field)
	if err == nil && identity != s.CommonDir+"\n"+want {
		err = devcontract.Fail(sourceUpdateConflictExitCode, "source_mismatch", "registered Git common directory or checkout changed")
	}
	if err != nil {
		return sourceFailure(ctx, s.ID, s.checkout(), ref, "source identity", err)
	}
	return nil
}

func sourceFailure(ctx context.Context, id, path, ref, stage string, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var failure *devcontract.Error
	if !errors.As(err, &failure) {
		return err
	}
	if strings.Contains(ref, "://") || strings.ContainsAny(ref, "\x00\r\n") {
		ref = "[invalid ref]"
	}
	failure.Message = fmt.Sprintf("repository %q ref %q at %q (%s): %s", id, ref, path, stage, failure.Message)
	failure.Details = map[string]any{diagnosticRepository: id, "source": path, "ref": ref, "stage": stage}
	if IsPinnedRef(ref) {
		failure.Details["automaticFetch"] = false
	}
	return failure
}

func (s Source) resolve(ctx context.Context, ref string, selected bool) (string, error) {
	resolve := resolveCommit
	if selected {
		resolve = resolveSelectedCommit
	}
	commit, err := resolve(ctx, s.checkout(), ref)
	if err == nil {
		return commit, nil
	}
	var failure *devcontract.Error
	if IsPinnedRef(ref) {
		err = devcontract.Fail(sourceUnavailableExit, "local_ref_missing", "cannot resolve pinned ref locally; verify source access and explicitly fetch the containing branch, then retry; pinned refs are never fetched automatically")
	} else if errors.As(err, &failure) && failure.Code == "git_failed" {
		failure.Message += "; check source access and local refs; for a tag, explicitly fetch the intended tag from a verified remote"
	}
	return "", sourceFailure(ctx, s.ID, s.checkout(), ref, "resolve commit", err)
}

func selectionRef(s Source, opts CreateOptions) string {
	if ref, ok := opts.Refs[s.ID]; ok {
		return ref
	}
	if pin := opts.pinnedCommits[s.ID]; pin != "" {
		return pin
	}
	return s.DefaultRef
}

// Explicit repositories define provider scope. Search the remaining catalog
// offline only for unresolved IDs, and never choose among unknown candidates.
func planSources(ctx context.Context, reg Registry, opts CreateOptions, selected, plugins map[string]bool) (map[string]string, map[string]string, error) {
	p := sourcePlan{selected: selected, plugins: plugins, commits: make(map[string]string, len(selected)), providers: make(map[string]string, len(plugins))}
	if opts.assessed != nil {
		if err := p.verifyAssessment(ctx, reg, opts); err != nil {
			return nil, nil, err
		}
		return p.commits, p.providers, checkPlanOrigins(ctx, reg, p.commits)
	}
	if err := p.discover(ctx, reg, opts, true); err != nil {
		return nil, nil, err
	}
	for id := range selected {
		if p.commits[id] == "" {
			return nil, nil, devcontract.Fail(sourceUnavailableExit, "missing_repository", "selected repository is not registered: "+id)
		}
	}
	if len(p.providers) != len(plugins) {
		if err := p.discover(ctx, reg, opts, false); err != nil {
			return nil, nil, err
		}
	}
	for _, id := range opts.Plugins {
		if p.providers[id] == "" {
			return nil, nil, devcontract.Fail(sourceUnavailableExit, "missing_plugin", fmt.Sprintf("plugin ID %q is not present in registered source metadata", id))
		}
	}
	if err := checkPlanOrigins(ctx, reg, p.commits); err != nil {
		return nil, nil, err
	}
	if err := p.refreshProviders(ctx, reg, opts); err != nil {
		return nil, nil, err
	}
	return p.commits, p.providers, ctx.Err()
}

type sourcePlan struct {
	selected, plugins  map[string]bool
	commits, providers map[string]string
}

func (p sourcePlan) verifyAssessment(ctx context.Context, reg Registry, opts CreateOptions) error {
	// A successful launch assessment already validated plugin blobs at
	// immutable commits. Recheck only local availability and source identity.
	for _, plugin := range opts.assessed.Plugins {
		if !p.plugins[plugin.ID] {
			return devcontract.Fail(sourceUpdateConflictExitCode, "source_changed", "plugin selection changed since assessment")
		}
		p.selected[plugin.RepositoryID] = true
		p.providers[plugin.ID] = plugin.RepositoryID
	}
	if len(p.plugins) != len(p.providers) || len(p.selected) != len(opts.assessed.Repositories) {
		return devcontract.Fail(sourceUpdateConflictExitCode, "source_changed", "selection changed since assessment")
	}
	for _, repository := range opts.assessed.Repositories {
		if !p.selected[repository.ID] {
			return devcontract.Fail(sourceUpdateConflictExitCode, "source_changed", "repository selection changed since assessment")
		}
		p.commits[repository.ID] = repository.BaseCommit
	}
	verified := 0
	for _, s := range reg.Repositories {
		commit := p.commits[s.ID]
		if commit == "" {
			continue
		}
		if s != opts.assessedSources[s.ID] {
			return devcontract.Fail(sourceUpdateConflictExitCode, "source_changed", "registered source changed since launch assessment: "+s.ID)
		}
		verified++
		if err := verifySource(ctx, s, commit); err != nil {
			return err
		}
		if _, err := s.resolve(ctx, commit, false); err != nil {
			return err
		}
	}
	if verified != len(p.commits) {
		return devcontract.Fail(sourceUpdateConflictExitCode, "source_changed", "selected source was unregistered after launch assessment")
	}
	return nil
}

func (s Source) discoverCommit(ctx context.Context, ref string, explicit bool) (string, error) {
	if err := verifySource(ctx, s, ref); err != nil {
		return "", err
	}
	return s.resolve(ctx, ref, explicit)
}

func (p sourcePlan) discover(ctx context.Context, reg Registry, opts CreateOptions, explicit bool) error {
	var problems []*devcontract.Error
	for _, s := range reg.Repositories {
		if p.selected[s.ID] != explicit {
			continue
		}
		commit, err := s.discoverCommit(ctx, selectionRef(s, opts), explicit)
		if err != nil {
			return discoveryError(err, explicit)
		}
		if explicit {
			p.commits[s.ID] = commit
		}
		if len(p.plugins) == 0 {
			continue
		}
		expected := opts.pluginIdentities[s.ID]
		id, problem := committedPlugin(ctx, s.CommonDir, s.ID, commit, expected, func(id string) bool {
			return p.plugins[id] && (explicit || !p.selected[p.providers[id]])
		})
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if problem != nil {
			problems = append(problems, problem)
			continue
		}
		if id == "" {
			continue
		}
		if other := p.providers[id]; other != "" {
			return devcontract.Fail(sourceUnavailableExit, "ambiguous_plugin", fmt.Sprintf("plugin %q belongs to both %q and %q; explicitly select one provider repository", id, other, s.ID))
		}
		p.providers[id], p.commits[s.ID] = s.ID, commit
	}
	if len(problems) > 0 {
		return discoveryError(combineSourceProblems(problems), explicit)
	}
	return nil
}

func (p sourcePlan) refreshProviders(ctx context.Context, reg Registry, opts CreateOptions) error {
	// Only remote-tracking selections can change after discovery. Local names
	// stay bound to the captured SHA, even if HEAD moves during the plan.
	for _, s := range reg.Repositories {
		if p.selected[s.ID] || p.commits[s.ID] == "" {
			continue
		}
		ref := selectionRef(s, opts)
		if !strings.Contains(ref, "/") || strings.HasPrefix(ref, "refs/heads/") || strings.HasPrefix(ref, "refs/tags/") {
			continue
		}
		commit, fetched, err := refreshRemoteSelection(ctx, s.checkout(), ref)
		if err != nil {
			return sourceFailure(ctx, s.ID, s.checkout(), ref, "fetch selected provider", err)
		}
		if !fetched || commit == p.commits[s.ID] {
			continue
		}
		if err = verifyProviderCommit(ctx, s, commit, p.providers); err != nil {
			return err
		}
		p.commits[s.ID] = commit
	}
	return nil
}

func verifyProviderCommit(ctx context.Context, s Source, commit string, providers map[string]string) error {
	for id, provider := range providers {
		if provider == s.ID {
			if _, problem := committedPlugin(ctx, s.CommonDir, s.ID, commit, id, nil); problem != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				return problem
			}
		}
	}
	return nil
}

func checkPlanOrigins(ctx context.Context, reg Registry, commits map[string]string) error {
	if len(commits) <= 1 {
		return ctx.Err()
	}
	origins := map[string]bool{}
	for _, s := range reg.Repositories {
		if commits[s.ID] == "" {
			continue
		}
		origin := originFingerprint(ctx, s.CommonDir)
		if err := ctx.Err(); err != nil {
			return err
		}
		if origin != "" && origins[origin] {
			return devcontract.Fail(sourceUpdateConflictExitCode, "ambiguous_origin", "multiple selected repositories share an origin; register only the intended source")
		}
		origins[origin] = true
	}
	return nil
}

func discoveryError(err error, explicit bool) error {
	var failure *devcontract.Error
	if !explicit && errors.As(err, &failure) {
		failure.Message += "; discovery is incomplete; explicitly select the provider repository to scope plugin resolution"
	}
	return err
}

func combineSourceProblems(problems []*devcontract.Error) error {
	if len(problems) == 1 {
		return problems[0]
	}
	messages := make([]string, len(problems))
	for i, p := range problems {
		messages[i] = p.Message
	}
	failure := *problems[0]
	failure.Message = strings.Join(messages, "; ")
	failure.Details = map[string]any{"blockers": problems}
	return &failure
}

// Read identity before SDK decoding. Unrelated plugin schemas may intentionally
// target a different SDK. Never expose YAML values or Git stderr in errors.
func committedPlugin(ctx context.Context, common, repo, commit, expected string, wanted func(string) bool) (string, *devcontract.Error) {
	fail := func(failure *devcontract.Error) (string, *devcontract.Error) {
		reason := failure.Message
		failure.Message = fmt.Sprintf("repository %q at %s plugin.yaml: %s; review committed metadata and select valid descendant commits together with workspace edit --ref for each affected repository; checkout edits do not change pins", repo, commit, reason)
		failure.Details = map[string]any{diagnosticRepository: repo, "commit": commit, diagnosticPath: pluginMetadataFile, "reason": reason}
		return "", failure
	}
	entry, err := git(ctx, common, "", "ls-tree", commit, "--", pluginMetadataFile)
	if err != nil {
		return fail(devcontract.Fail(sourceReadExit, "plugin_metadata_unreadable", "cannot inspect committed tree"))
	}
	if entry == "" {
		if expected != "" {
			return fail(devcontract.Fail(sourceUnavailableExit, "missing_plugin_metadata", "committed plugin metadata is missing"))
		}
		return "", nil
	}
	raw, err := git(ctx, common, "", "cat-file", "blob", commit+":"+pluginMetadataFile)
	if err != nil {
		return fail(devcontract.Fail(sourceReadExit, "plugin_metadata_unreadable", "cannot read committed blob"))
	}
	var identity struct {
		ID string `yaml:"id"`
	}
	if yaml.Unmarshal([]byte(raw), &identity) != nil || !safeID(identity.ID) {
		return fail(devcontract.Fail(workspaceUsageExit, "invalid_plugin_metadata", "invalid YAML or missing plugin ID"))
	}
	if expected != "" && identity.ID != expected {
		return fail(devcontract.Fail(sourceUpdateConflictExitCode, "plugin_identity_changed", "selected source changed committed plugin identity"))
	}
	if wanted != nil && !wanted(identity.ID) {
		return "", nil
	}
	var meta sdkconfig.PluginMeta
	if err = meta.Load(strings.NewReader(raw)); err != nil {
		reason := "SDK rejected committed metadata; check plugin schema and data declarations"
		if err.Error() == `plugin manifest key "theme" has been renamed to "accent"` {
			reason = err.Error()
		}
		return fail(devcontract.Fail(workspaceUsageExit, "invalid_plugin_metadata", reason))
	}
	if meta.ID != identity.ID {
		return fail(devcontract.Fail(workspaceUsageExit, "invalid_plugin_metadata", "SDK decoded a different plugin ID"))
	}
	return identity.ID, nil
}
