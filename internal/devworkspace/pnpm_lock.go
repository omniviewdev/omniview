package devworkspace

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/omniviewdev/omniview/internal/devcompose"
	"github.com/omniviewdev/omniview/internal/devcontract"
	"github.com/omniviewdev/omniview/internal/devsession"
)

const canonicalLockName = "pnpm-lock.yaml"
const canonicalLockTimeout = 5 * time.Minute

// PNPMLockResult reports only metadata. Neither registry records nor manifest
// contents belong in diagnostics or in an approval token.
type PNPMLockResult struct {
	Lock            string   `json:"lock"`
	Before          string   `json:"before"`
	After           string   `json:"after"`
	ManifestChanges []string `json:"manifestChanges"`
	PackageChanges  []string `json:"packageChanges,omitempty"`
	Approval        string   `json:"approval,omitempty"`
	Applied         bool     `json:"applied"`
}

// PNPMLock replays previews on apply rather than retaining trusted temporary
// files. The only publishable output is the selected existing source lock.
func (m *Manager) PNPMLock(ctx context.Context, name, consumer, approval string) (PNPMLockResult, error) {
	var result PNPMLockResult
	w, unlock, err := m.linkWorkspace(ctx, name)
	if err != nil {
		return result, err
	}
	defer unlock()
	journal, err := loadLinkJournal(w)
	if err == nil {
		if journal.Phase != linkPhaseLinked || !sameManifest(journal.Manifest, w.Manifest) || journal.Plan.Composition == nil {
			return result, devcontract.Fail(managedConflictExit, "link_interrupted", "resolve the incomplete dependency transaction before changing canonical locks")
		}
		if err = checkLinkFiles(w.Root, journal); err != nil {
			return result, err
		}
	} else if !os.IsNotExist(err) {
		return result, err
	}
	plan, err := makeLinkPlan(w)
	if err != nil {
		return result, err
	}
	ctx, cancel := context.WithTimeout(ctx, canonicalLockTimeout)
	defer cancel()
	return canonicalLock(ctx, w, *plan.Composition, consumer, approval, runLockPNPM)
}

func canonicalLock(ctx context.Context, w Workspace, plan devcompose.Plan, consumer, approval string, run func(context.Context, Workspace, string, string) error) (PNPMLockResult, error) {
	var result PNPMLockResult
	if !filepath.IsLocal(consumer) || filepath.Clean(consumer) != consumer {
		return result, devcontract.Fail(managedUsageExit, "usage", "--consumer must be a clean workspace-relative canonical pnpm root")
	}
	root := filepath.Join(w.Root, consumer)
	lock := filepath.Join(consumer, canonicalLockName)
	result.Lock = filepath.ToSlash(lock)
	result.Before = plan.SourceHashes[result.Lock]
	if len(result.Before) != 64 || !slices.ContainsFunc(plan.Roots, func(r devcompose.Root) bool { return r.Path == root }) {
		return result, devcontract.Fail(managedConflictExit, "canonical_lock_required", "--consumer must select a planned pnpm root with its own existing canonical pnpm-lock.yaml")
	}
	if _, err := pinnedLinkVersion(root); err != nil {
		return result, err
	}
	err := result.resolveCanonicalLock(ctx, w, plan, root, consumer, approval, run)
	return result, err
}

func (result *PNPMLockResult) resolveCanonicalLock(ctx context.Context, w Workspace, plan devcompose.Plan, root, consumer, approval string, run func(context.Context, Workspace, string, string) error) (err error) {
	tmp, err := filepath.EvalSymlinks(os.TempDir())
	if err != nil || !filepath.IsAbs(tmp) || tmp == w.Root || inside(w.Root, tmp) {
		return errors.New("pnpm-lock requires a system temporary directory outside the workspace")
	}
	scratch, err := os.MkdirTemp(tmp, "omniview-lock-*")
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, os.RemoveAll(scratch)) }()
	lock := filepath.FromSlash(result.Lock)

	stage := filepath.Join(scratch, "source")
	inputs, err := stageLockInputs(w, plan, root, consumer, stage)
	if err != nil {
		return err
	}
	if err = run(ctx, w, scratch, stage); err != nil {
		return err
	}
	result.ManifestChanges = []string{}
	if err = verifyLockInputs(stage, inputs); err != nil {
		return err
	}
	proposed, err := readLockInput(filepath.Join(stage, canonicalLockName))
	if err != nil {
		return err
	}
	result.PackageChanges, err = devcompose.ValidateCanonicalLock(w.ResolvedWorkspace, plan, filepath.Join(w.Root, lock), proposed)
	if err != nil {
		return err
	}
	result.After = linkHash(proposed, true)
	if result.Before != result.After {
		// encoding/json orders string map keys deterministically.
		binding, e := json.Marshal([]any{w.Manifest.WorkspaceID, result.Lock, plan.SourceHashes, result.After})
		if e != nil {
			return e
		}
		result.Approval = linkHash(binding, true)
	}
	*result, err = publishCanonicalLock(ctx, w, lock, approval, *result, proposed)
	return err
}

func stageLockInputs(w Workspace, plan devcompose.Plan, root, consumer, stage string) (map[string]string, error) {
	inputs := map[string]string{}
	for _, rel := range slices.Sorted(maps.Keys(plan.SourceHashes)) {
		digest := plan.SourceHashes[rel]
		if len(digest) != 64 || !strings.HasPrefix(rel, filepath.ToSlash(consumer)+"/") {
			continue
		}
		path, e := safeLinkPath(w.Root, filepath.FromSlash(rel))
		if e != nil {
			return nil, e
		}
		member, e := filepath.Rel(root, path)
		if e != nil || !filepath.IsLocal(member) || (filepath.Base(member) == canonicalLockName && member != canonicalLockName) {
			return nil, fmt.Errorf("cannot isolate nested or redirected lock input %q", rel)
		}
		data, e := readLockInput(path)
		if e != nil || linkHash(data, true) != digest {
			return nil, fmt.Errorf("canonical source input %q changed before staging", rel)
		}
		if e = devcompose.CheckCanonicalInput(plan, root, path, data); e != nil {
			return nil, e
		}
		target := filepath.Join(stage, member)
		if e = os.MkdirAll(filepath.Dir(target), 0700); e != nil {
			return nil, e
		}
		if e = os.WriteFile(target, data, 0600); e != nil {
			return nil, e
		}
		inputs[member] = digest
	}
	return inputs, nil
}

func verifyLockInputs(stage string, inputs map[string]string) error {
	for _, member := range slices.Sorted(maps.Keys(inputs)) {
		if member == canonicalLockName {
			continue
		}
		data, e := readLockInput(filepath.Join(stage, member))
		if e != nil || linkHash(data, true) != inputs[member] {
			return fmt.Errorf("pnpm changed staged input %q; only the canonical lock may change", member)
		}
	}
	return nil
}

func publishCanonicalLock(ctx context.Context, w Workspace, lock, approval string, result PNPMLockResult, proposed []byte) (PNPMLockResult, error) {
	if approval == "" {
		return result, nil
	}
	if approval != result.Approval {
		return result, devcontract.Fail(managedConflictExit, "stale_lock_preview", "canonical inputs or proposed lock differ from the approval; preview again without --apply")
	}
	original, err := snapshotLinkFile(w.Root, filepath.Join(w.Root, lock))
	if err != nil || original.OriginalHash != result.Before {
		return result, errors.New("canonical lock changed before publication; preview again")
	}
	if err = ctx.Err(); err != nil {
		return result, err
	}
	if err = writeLinkFile(w.Root, original, proposed, true); err != nil {
		return result, err
	}
	result.Applied = true
	return result, nil
}

func readLockInput(path string) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return nil, fmt.Errorf("expected a regular canonical metadata file at %q", path)
	}
	return os.ReadFile(path)
}

func runLockPNPM(ctx context.Context, w Workspace, scratch, stage string) error {
	executable, err := nativePNPMExecutable(devcompose.Version)
	if err != nil {
		return err
	}
	// Start from an allowlist: no workspace overrides, user config, NODE_OPTIONS,
	// managed launcher authorization, ambient script hooks or global cache paths.
	env := []string{"HOME=" + scratch, "USERPROFILE=" + scratch, "TMPDIR=" + scratch, "TMP=" + scratch, "TEMP=" + scratch, "XDG_CONFIG_HOME=" + scratch, "XDG_CACHE_HOME=" + scratch, "XDG_DATA_HOME=" + scratch, "pnpm_config_pm_on_fail=error", "pnpm_config_ignore_scripts=true", "pnpm_config_ignore_pnpmfile=true"}
	for _, key := range []string{"SystemRoot", "WINDIR", "SSL_CERT_FILE", "SSL_CERT_DIR"} {
		if value, ok := os.LookupEnv(key); ok {
			env = append(env, key+"="+value)
		}
	}
	owner := devsession.ProcessOwner{WorkspaceID: w.Manifest.WorkspaceID, Generation: uuid.NewString(), Role: "pnpm-lock", Source: stage}
	run := func(dir string, out *bytes.Buffer, args ...string) error {
		cmd := exec.Command(executable, args...) //nolint:noctx // RunRepositoryCommand must be the only canceller of the owned process tree.
		cmd.Dir, cmd.Env = dir, env
		if out != nil {
			cmd.Stdout = out
		}
		return RunRepositoryCommand(ctx, cmd, owner)
	}
	var version bytes.Buffer
	if err = run(scratch, &version, "--version"); err != nil {
		return fmt.Errorf("cannot attest native pnpm: %w", err)
	}
	if strings.TrimSpace(version.String()) != devcompose.Version {
		return fmt.Errorf("canonical lock requires native pnpm@%s", devcompose.Version)
	}
	if err = run(stage, nil, "install", "--lockfile-only", "--ignore-scripts", "--no-frozen-lockfile", "--config.ignore-pnpmfile=true", "--config.pm-on-fail=error"); err != nil {
		return fmt.Errorf("isolated native pnpm lock resolution failed; check registry access, dependency versions and peer constraints: %w", err)
	}
	return nil
}
