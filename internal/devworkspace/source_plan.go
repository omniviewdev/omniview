package devworkspace

import (
	"context"
	"fmt"
	"strings"

	"github.com/omniviewdev/omniview/internal/devcontract"
	sdkconfig "github.com/omniviewdev/plugin-sdk/pkg/config"
	"gopkg.in/yaml.v3"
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
		err = devcontract.Fail(4, "source_mismatch", "registered Git common directory or checkout changed")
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
	failure, ok := err.(*devcontract.Error)
	if !ok {
		return err
	}
	if strings.Contains(ref, "://") || strings.ContainsAny(ref, "\x00\r\n") {
		ref = "[invalid ref]"
	}
	failure.Message = fmt.Sprintf("repository %q ref %q at %q (%s): %s", id, ref, path, stage, failure.Message)
	failure.Details = map[string]any{"repository": id, "source": path, "ref": ref, "stage": stage}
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
	if IsPinnedRef(ref) {
		err = devcontract.Fail(3, "local_ref_missing", "cannot resolve pinned ref locally; verify source access and explicitly fetch the containing branch, then retry; pinned refs are never fetched automatically")
	} else if failure, ok := err.(*devcontract.Error); ok && failure.Code == "git_failed" {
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
	commits := make(map[string]string, len(selected))
	providers := make(map[string]string, len(plugins))
	if opts.assessed != nil {
		// A successful launch assessment already validated plugin blobs at
		// immutable commits. Recheck only local availability and source identity.
		for _, plugin := range opts.assessed.Plugins {
			if !plugins[plugin.ID] {
				return nil, nil, devcontract.Fail(4, "source_changed", "plugin selection changed since assessment")
			}
			selected[plugin.RepositoryID] = true
			providers[plugin.ID] = plugin.RepositoryID
		}
		if len(plugins) != len(providers) || len(selected) != len(opts.assessed.Repositories) {
			return nil, nil, devcontract.Fail(4, "source_changed", "selection changed since assessment")
		}
		for _, repository := range opts.assessed.Repositories {
			if !selected[repository.ID] {
				return nil, nil, devcontract.Fail(4, "source_changed", "repository selection changed since assessment")
			}
			commits[repository.ID] = repository.BaseCommit
		}
		verified := 0
		for _, s := range reg.Repositories {
			if commit := commits[s.ID]; commit != "" {
				if s != opts.assessedSources[s.ID] {
					return nil, nil, devcontract.Fail(4, "source_changed", "registered source changed since launch assessment: "+s.ID)
				}
				verified++
				if err := verifySource(ctx, s, commit); err != nil {
					return nil, nil, err
				}
				if _, err := s.resolve(ctx, commit, false); err != nil {
					return nil, nil, err
				}
			}
		}
		if verified != len(commits) {
			return nil, nil, devcontract.Fail(4, "source_changed", "selected source was unregistered after launch assessment")
		}
		return commits, providers, checkPlanOrigins(ctx, reg, commits)
	}
	for _, explicit := range []bool{true, false} {
		if !explicit && len(providers) == len(plugins) {
			break
		}
		var problems []*devcontract.Error
		for _, s := range reg.Repositories {
			if selected[s.ID] != explicit {
				continue
			}
			ref := selectionRef(s, opts)
			if err := verifySource(ctx, s, ref); err != nil {
				return nil, nil, discoveryError(err, explicit)
			}
			commit, err := s.resolve(ctx, ref, explicit)
			if err != nil {
				return nil, nil, discoveryError(err, explicit)
			}
			if explicit {
				commits[s.ID] = commit
			}
			if len(plugins) == 0 {
				continue
			}
			expected := opts.pluginIdentities[s.ID]
			id, problem := committedPlugin(ctx, s.CommonDir, s.ID, commit, expected, func(id string) bool {
				return plugins[id] && (explicit || !selected[providers[id]])
			})
			if ctx.Err() != nil {
				return nil, nil, ctx.Err()
			}
			if problem != nil {
				problems = append(problems, problem)
				continue
			}
			if id == "" {
				continue
			}
			if other := providers[id]; other != "" {
				return nil, nil, devcontract.Fail(3, "ambiguous_plugin", fmt.Sprintf("plugin %q belongs to both %q and %q; explicitly select one provider repository", id, other, s.ID))
			}
			providers[id], commits[s.ID] = s.ID, commit
		}
		if len(problems) > 0 {
			return nil, nil, discoveryError(combineSourceProblems(problems), explicit)
		}
		if explicit {
			for id := range selected {
				if commits[id] == "" {
					return nil, nil, devcontract.Fail(3, "missing_repository", "selected repository is not registered: "+id)
				}
			}
		}
	}
	for _, id := range opts.Plugins {
		if providers[id] == "" {
			return nil, nil, devcontract.Fail(3, "missing_plugin", fmt.Sprintf("plugin ID %q is not present in registered source metadata", id))
		}
	}
	if err := checkPlanOrigins(ctx, reg, commits); err != nil {
		return nil, nil, err
	}
	// Only remote-tracking selections can change after discovery. Local names
	// stay bound to the captured SHA, even if HEAD moves during the plan.
	for _, s := range reg.Repositories {
		if selected[s.ID] || commits[s.ID] == "" {
			continue
		}
		ref := selectionRef(s, opts)
		if !strings.Contains(ref, "/") || strings.HasPrefix(ref, "refs/heads/") || strings.HasPrefix(ref, "refs/tags/") {
			continue
		}
		commit, fetched, err := refreshRemoteSelection(ctx, s.checkout(), ref)
		if err != nil {
			return nil, nil, sourceFailure(ctx, s.ID, s.checkout(), ref, "fetch selected provider", err)
		}
		if !fetched || commit == commits[s.ID] {
			continue
		}
		for id, provider := range providers {
			if provider == s.ID {
				if _, problem := committedPlugin(ctx, s.CommonDir, s.ID, commit, id, nil); problem != nil {
					if ctx.Err() != nil {
						return nil, nil, ctx.Err()
					}
					return nil, nil, problem
				}
			}
		}
		commits[s.ID] = commit
	}
	return commits, providers, ctx.Err()
}

func checkPlanOrigins(ctx context.Context, reg Registry, commits map[string]string) error {
	if len(commits) < 2 {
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
			return devcontract.Fail(4, "ambiguous_origin", "multiple selected repositories share an origin; register only the intended source")
		}
		origins[origin] = true
	}
	return nil
}

func discoveryError(err error, explicit bool) error {
	if failure, ok := err.(*devcontract.Error); ok && !explicit {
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
		failure.Details = map[string]any{"repository": repo, "commit": commit, "path": "plugin.yaml", "reason": reason}
		return "", failure
	}
	entry, err := git(ctx, common, "", "ls-tree", commit, "--", "plugin.yaml")
	if err != nil {
		return fail(devcontract.Fail(5, "plugin_metadata_unreadable", "cannot inspect committed tree"))
	}
	if entry == "" {
		if expected != "" {
			return fail(devcontract.Fail(3, "missing_plugin_metadata", "committed plugin metadata is missing"))
		}
		return "", nil
	}
	raw, err := git(ctx, common, "", "cat-file", "blob", commit+":plugin.yaml")
	if err != nil {
		return fail(devcontract.Fail(5, "plugin_metadata_unreadable", "cannot read committed blob"))
	}
	var identity struct {
		ID string `yaml:"id"`
	}
	if yaml.Unmarshal([]byte(raw), &identity) != nil || !safeID(identity.ID) {
		return fail(devcontract.Fail(invalidPluginMetadataExitCode, "invalid_plugin_metadata", "invalid YAML or missing plugin ID"))
	}
	if expected != "" && identity.ID != expected {
		return fail(devcontract.Fail(4, "plugin_identity_changed", "selected source changed committed plugin identity"))
	}
	if wanted != nil && !wanted(identity.ID) {
		return "", nil
	}
	var meta sdkconfig.PluginMeta
	if err := meta.Load(strings.NewReader(raw)); err != nil {
		reason := "SDK rejected committed metadata; check plugin schema and data declarations"
		if err.Error() == `plugin manifest key "theme" has been renamed to "accent"` {
			reason = err.Error()
		}
		return fail(devcontract.Fail(invalidPluginMetadataExitCode, "invalid_plugin_metadata", reason))
	}
	if meta.ID != identity.ID {
		return fail(devcontract.Fail(invalidPluginMetadataExitCode, "invalid_plugin_metadata", "SDK decoded a different plugin ID"))
	}
	return identity.ID, nil
}
