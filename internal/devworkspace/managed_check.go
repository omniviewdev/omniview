package devworkspace

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/google/uuid"

	"github.com/omniviewdev/omniview/internal/devcompose"
	"github.com/omniviewdev/omniview/internal/devcontract"
	"github.com/omniviewdev/omniview/internal/devoutputs"
	"github.com/omniviewdev/omniview/internal/devsession"
)

const managedUsageExit = 2
const managedConflictExit = 4
const managedTest = "test"
const managedCSSLint = "lint:css"
const managedHostTarget = "host"

// RunManagedCheck holds the same stopped-workspace guards as linking until all
// descendants exit. This is a reader, never a cache writer: even failed checks
// leave the ownership receipts untouched.
func (m *Manager) RunManagedCheck(ctx context.Context, name, target, kind, filter string, output io.Writer) error {
	commands, err := managedCheckArguments(target, kind, filter)
	if err != nil {
		return err
	}
	w, unlock, err := m.linkWorkspace(ctx, name)
	if err != nil {
		return err
	}
	defer unlock()
	return runManagedCheckLocked(ctx, w, target, kind, commands, output)
}

func runManagedCheckLocked(ctx context.Context, w Workspace, target, kind string, commands [][]string, output io.Writer) (result error) {
	j, err := loadLinkJournal(w)
	if os.IsNotExist(err) {
		return devcontract.Fail(managedConflictExit, "link_required", "managed checks require an existing completed workspace link")
	}
	if err != nil {
		return err
	}
	if j.Phase != linkPhaseLinked || !sameManifest(j.Manifest, w.Manifest) || j.Plan.Composition == nil {
		return devcontract.Fail(managedConflictExit, "link_interrupted", "managed checks require a completed link for the current workspace selection")
	}
	if err = j.Evidence.validateRoots(j.Plan.Roots); err != nil {
		return err
	}
	plan := j.Plan.Composition
	if err = checkLinkFiles(w.Root, j); err != nil {
		return err
	}
	if err = devcompose.CheckInputs(*plan); err != nil {
		return err
	}
	dir, err := managedCheckDirectory(w, target)
	if err != nil {
		return err
	}
	requests := make([]devoutputs.Request, 1, len(plan.Packages)+1)
	requests[0] = devoutputs.ModuleRequest(w.Root)
	for _, pkg := range plan.Packages {
		requests = append(requests, devoutputs.ModuleRequest(pkg.Path))
	}
	admit := func(ctx context.Context) error { return admitManagedCheck(ctx, w, requests) }
	if err = admit(ctx); err != nil {
		return err
	}
	script, err := managedCheckTool(w.Root, dir, kind)
	if err != nil {
		return err
	}
	node, err := exec.LookPath("node")
	if err != nil {
		return err
	}
	temp, err := filepath.EvalSymlinks(os.TempDir())
	if err != nil {
		return err
	}
	if !filepath.IsAbs(temp) || checkContains(w.Root, temp) || checkContains(w.StateRoot, temp) {
		return errors.New("managed checks need a temporary directory outside the workspace and profile")
	}
	cache, err := os.MkdirTemp(temp, "omniview-check-")
	if err != nil {
		return err
	}
	defer func() {
		result = errors.Join(result, os.RemoveAll(cache), checkLinkFiles(w.Root, j), devcompose.CheckInputs(*plan), admit(context.WithoutCancel(ctx)))
	}()
	owner := devsession.ProcessOwner{WorkspaceID: w.Manifest.WorkspaceID, Generation: uuid.NewString(), Role: "build-command", Source: dir}
	for _, args := range commands {
		cmd := exec.Command(node, managedCheckInvocation(script, kind, cache, args)...) //nolint:noctx // RunRepositoryCommand must be the only canceller of the owned process tree.
		cmd.Dir = dir
		cmd.Stdout, cmd.Stderr = output, output
		cmd.Env = managedCheckEnvironment(cmd.Environ(), cache)
		if err = RunRepositoryCommand(ctx, cmd, owner); err != nil {
			return fmt.Errorf("%s %s: %w", target, kind, err)
		}
	}
	return nil
}

func managedCheckDirectory(w Workspace, target string) (string, error) {
	nodes, err := planBuildNodes(w)
	if err != nil {
		return "", err
	}
	var dir string
	for _, node := range nodes {
		if node.ID == target || target == managedHostTarget && node.ID == hostFrontendNode {
			dir = node.Directory
			break
		}
	}
	if dir == "" {
		return "", devcontract.Fail(managedConflictExit, "package_not_selected", "check package is not in the selected build graph")
	}
	return dir, nil
}

func admitManagedCheck(ctx context.Context, w Workspace, requests []devoutputs.Request) error {
	report, e := devoutputs.Inspect(ctx, w.ResolvedWorkspace, requests)
	if e != nil {
		return e
	}
	for _, entry := range report.Entries {
		if entry.Conflict != nil {
			return entry.Conflict
		}
		if entry.Ownership != "owned" || entry.Phase != sourceUpdateStopped {
			return devcontract.Fail(managedConflictExit, "check_not_ready", "managed checks require stopped, owned outputs: "+entry.Target)
		}
	}
	if !report.Ready || report.Restoring {
		return devcontract.Fail(managedConflictExit, "check_not_ready", "workspace output restoration or recovery is incomplete")
	}
	return nil
}

func managedCheckArguments(target, kind, filter string) ([][]string, error) {
	if target != managedHostTarget && target != kitNode && target != runtimeNode {
		return nil, devcontract.Fail(managedUsageExit, "usage", "--package must be host, runtime or kit")
	}
	if kind != managedTest && filter != "" {
		return nil, devcontract.Fail(managedUsageExit, "usage", "--filter requires --kind test")
	}
	switch kind {
	case managedTest:
		args := []string{runScriptCommand, "--configLoader", "runner", "--no-cache", "--no-fsModuleCache"}
		if filter != "" {
			if !filepath.IsLocal(filter) || strings.HasPrefix(strings.TrimSpace(filter), "-") || strings.TrimSpace(filter) == "" {
				return nil, devcontract.Fail(managedUsageExit, "usage", "--filter requires a package-relative Vitest file filter, not a flag")
			}
			args = append(args, filter)
		}
		return [][]string{args}, nil
	case managedCSSLint:
		if target != kitNode {
			return nil, devcontract.Fail(managedUsageExit, "usage", "--kind lint:css requires --package kit")
		}
		return [][]string{{"--config", "stylelint.config.mjs", "src/**/*.css", "../../ui-next/**/*.css"}}, nil
	case "typecheck":
		projects := []string{"tsconfig.app.json"}
		switch target {
		case kitNode:
			projects[0] = "tsconfig.json"
		case managedHostTarget:
			projects = append(projects, "tsconfig.test.json")
		}
		commands := make([][]string, len(projects))
		for i, project := range projects {
			commands[i] = []string{"-p", project, "--noEmit", "--incremental", "false"}
		}
		return commands, nil
	default:
		return nil, devcontract.Fail(managedUsageExit, "usage", "--kind must be typecheck, test or lint:css; use a separate checkout for Storybook or other tools without verified cache isolation")
	}
}

func managedCheckInvocation(script, kind, cache string, args []string) []string {
	cmd := []string{script}
	switch kind {
	case "typecheck":
		// Override the project's build-mode destination even for older linked
		// checkouts that point it into managed dependencies.
		cmd = append(cmd, "--tsBuildInfoFile", filepath.Join(cache, filepath.Base(args[1])+".tsbuildinfo"))
	case managedCSSLint:
		// Stylelint without --cache can remove an existing cache.
		cmd = append(cmd, "--cache", "--cache-strategy", "content", "--cache-location", filepath.Join(cache, "stylelint"))
	}
	return append(cmd, args...)
}

func checkContains(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && filepath.IsLocal(rel)
}

// Resolve the installed package itself, not a .bin wrapper, ancestor, global
// PATH entry or a package-manager fallback. Only the selected package and the
// aggregate virtual store are permitted to supply the executable.
func managedCheckTool(root, dir, kind string) (string, error) {
	// The JS API is TypeScript 6. Package scripts run the native tsc instead.
	dep, name, version, bin := "@typescript/native", "typescript", "7.0.2", "bin/tsc"
	switch kind {
	case managedTest:
		dep, name, version, bin = "vitest", "vitest", "5.1.2", "vitest.mjs"
	case managedCSSLint:
		dep, name, version, bin = "stylelint", "stylelint", "18.0.0", "bin/stylelint.mjs"
	}
	modules := filepath.Join(dir, "node_modules")
	installed, err := filepath.EvalSymlinks(filepath.Join(modules, dep))
	if err != nil {
		return "", fmt.Errorf("managed check requires installed %s@%s; no installation attempted: %w", name, version, err)
	}
	if !checkContains(modules, installed) && !checkContains(filepath.Join(root, "node_modules"), installed) {
		return "", fmt.Errorf("installed %s resolves outside managed dependencies", dep)
	}
	manifest, err := os.ReadFile(filepath.Join(installed, packageManifestFile))
	if err != nil {
		return "", err
	}
	var pkg struct {
		Name    string `json:"name"`
		Version string `json:"version"`
	}
	if err = json.Unmarshal(manifest, &pkg); err != nil || pkg.Name != name || pkg.Version != version {
		return "", fmt.Errorf("managed checks require %s@%s; use a separate checkout for other versions", name, version)
	}
	script, err := filepath.EvalSymlinks(filepath.Join(installed, bin))
	if err != nil {
		return "", err
	}
	if !checkContains(installed, script) {
		return "", fmt.Errorf("installed %s entry point leaves its package", dep)
	}
	return script, nil
}

func managedCheckEnvironment(env []string, cache string) []string {
	clean := env[:0]
	for _, entry := range env {
		key, _, _ := strings.Cut(entry, "=")
		key = strings.ToUpper(key)
		if strings.HasPrefix(key, "VITEST") || strings.HasPrefix(key, "NODE_") || strings.HasPrefix(key, "OMNIVIEW_") || strings.HasPrefix(key, "PNPM_") || strings.HasPrefix(key, "NPM_") {
			continue
		}
		switch key {
		case "TMPDIR", "TEMP", "TMP", "CI", "XDG_CACHE_HOME", "CACHE_DIR", "WAILS_VITE_PORT":
			continue
		}
		clean = append(clean, entry)
	}
	return append(clean, "CI=true", "VITEST_SKIP_INSTALL_CHECKS=1", "TMPDIR="+cache, "TEMP="+cache, "TMP="+cache,
		"XDG_CACHE_HOME="+cache, "CACHE_DIR="+cache, "OMNIVIEW_VITE_CACHE_DIRECTORY="+cache)
}
