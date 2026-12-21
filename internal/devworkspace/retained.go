package devworkspace

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/google/uuid"

	"github.com/omniviewdev/omniview/internal/devcontract"
	"github.com/omniviewdev/omniview/internal/devsession"
)

const (
	fallbackDevExecutable = "omniview-dev"
	retainedCommandArg    = "retained"
	workspaceMissingCode  = "missing_workspace"
)

// RetainedResources is independent of the immutable in-flight remove receipt.
// Commands are derived locally, never executed or trusted from disk.
type RetainedResources struct {
	SchemaVersion  int              `json:"schemaVersion"`
	WorkspaceID    string           `json:"workspaceID"`
	Slug           string           `json:"slug"`
	StateRoot      string           `json:"stateRoot"`
	DefaultProfile string           `json:"defaultProfile,omitempty"`
	CustomState    bool             `json:"customState,omitempty"`
	BindingSHA256  string           `json:"profileBindingSHA256,omitempty"`
	Branches       []RetainedBranch `json:"branches,omitempty"`
	ListArgv       []string         `json:"listArgv,omitempty"`
	PlanArgv       []string         `json:"planArgv,omitempty"`
	PurgeArgv      []string         `json:"purgeArgv,omitempty"`
}

type RetainedBranch struct {
	RepositoryID string `json:"repositoryID"`
	CommonDir    string `json:"commonDir"`
	Ref          string `json:"ref"`
	Marker       string `json:"marker"`
	BaseCommit   string `json:"baseCommit"`
	Deleting     bool   `json:"deleting,omitempty"`
}

func (m *Manager) retainedPath(id string) string {
	return filepath.Join(m.Root, ".omniview-dev", retainedCommandArg, id+".json")
}

func (m *Manager) retainedCommands(r *RetainedResources) {
	exe, err := os.Executable()
	if err != nil {
		exe = fallbackDevExecutable
	}
	r.ListArgv = []string{exe, workspaceCommandArg, retainedCommandArg, "list", rootArg, m.Root}
	r.PlanArgv = []string{exe, workspaceCommandArg, retainedCommandArg, "plan", r.WorkspaceID, rootArg, m.Root}
	r.PurgeArgv = []string{exe, workspaceCommandArg, retainedCommandArg, "purge", r.WorkspaceID, rootArg, m.Root}
}

func (m *Manager) saveRetained(r RetainedResources) error {
	r.ListArgv, r.PlanArgv, r.PurgeArgv = nil, nil, nil
	path := m.retainedPath(r.WorkspaceID)
	if err := retainedBoundary(path); err != nil {
		return err
	}
	return atomicOwnedJSON(path, r, r.WorkspaceID)
}

func retainedBoundary(path string) error {
	canonical, err := devcontract.CanonicalPath(path)
	if err != nil {
		return err
	}
	if canonical != path {
		return devcontract.Fail(workspaceConflictExit, "foreign_retirement", "retained resource path cannot be redirected through a symlink")
	}
	return nil
}

func (m *Manager) recordRetained(j *journal, state string) (*RetainedResources, error) {
	r := new(RetainedResources)
	r.SchemaVersion, r.WorkspaceID, r.Slug = 1, j.WorkspaceID, j.Manifest.Slug
	r.StateRoot, r.BindingSHA256 = state, j.ProfileBindingSHA256
	if !j.PurgeState {
		if err := m.recordRetainedProfile(r); err != nil {
			return nil, err
		}
	}
	if !j.DeleteBranches {
		for _, owned := range j.Resources {
			r.Branches = append(r.Branches, RetainedBranch{RepositoryID: owned.Repository.ID, CommonDir: owned.CommonDir, Ref: "refs/heads/" + owned.Repository.Branch, Marker: owned.Marker, BaseCommit: owned.Repository.BaseCommit, Deleting: false})
		}
	}
	if len(r.Branches) == 0 && !r.CustomState && r.DefaultProfile == "" {
		return nil, nil //nolint:nilnil // No resources remain, so there is no receipt to publish.
	}
	if err := m.saveRetained(*r); err != nil {
		return nil, err
	}
	m.retainedCommands(r)
	return r, nil
}

func (m *Manager) recordRetainedProfile(r *RetainedResources) error {
	profile, err := m.defaultProfileRoot(r.WorkspaceID)
	if err != nil {
		return err
	}
	if _, err = os.Lstat(profile); err == nil {
		r.DefaultProfile = profile
	} else if !os.IsNotExist(err) {
		return err
	}
	if r.StateRoot == filepath.Join(profile, "state") {
		return nil
	}
	if _, err = os.Lstat(r.StateRoot); err == nil {
		r.CustomState = true
	} else if !os.IsNotExist(err) {
		return err
	}
	return nil
}

func (m *Manager) readRetained(id string) (RetainedResources, error) {
	var r RetainedResources
	uid, err := uuid.Parse(id)
	if err != nil || uid == uuid.Nil || uid.String() != id {
		return r, devcontract.Fail(workspaceUsageExit, "invalid_identity", "retained resources require the original workspace UUID, never a slug")
	}
	path := m.retainedPath(id)
	if err = retainedBoundary(path); err != nil {
		return r, err
	}
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return r, devcontract.Fail(launchPrerequisiteExit, workspaceMissingCode, "no retained ownership record; review old resources manually")
	}
	if err != nil {
		return r, err
	}
	invalid := devcontract.Fail(workspaceConflictExit, "invalid_retirement", "retained resources do not match their ownership record")
	if !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
		return r, invalid
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return r, err
	}
	if json.Unmarshal(data, &r) != nil || r.SchemaVersion != 1 || r.WorkspaceID != id || !safeID(r.Slug) || !filepath.IsAbs(r.StateRoot) {
		return RetainedResources{}, invalid
	}
	seen := map[string]bool{}
	for _, b := range r.Branches {
		if !safeID(b.RepositoryID) || seen[b.RepositoryID] || !filepath.IsAbs(b.CommonDir) || b.Marker != "refs/omniview-dev/workspaces/"+id+"/"+b.RepositoryID || !strings.HasPrefix(b.Ref, "refs/heads/feature/") || !strings.HasSuffix(b.Ref, "-"+id[:8]) || strings.ContainsAny(b.Ref+b.Marker, " \t\r\n\x00") {
			return RetainedResources{}, invalid
		}
		if !IsPinnedRef(b.BaseCommit) || (len(b.BaseCommit) != 40 && len(b.BaseCommit) != 64) {
			return RetainedResources{}, invalid
		}
		seen[b.RepositoryID] = true
	}
	m.retainedCommands(&r)
	return r, nil
}

func (m *Manager) ListRetained(ctx context.Context) ([]RetainedResources, error) {
	items := []RetainedResources{}
	dir := filepath.Dir(m.retainedPath(""))
	if err := retainedBoundary(dir); err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return items, nil
	}
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		if err = ctx.Err(); err != nil {
			return nil, err
		}
		if strings.HasPrefix(entry.Name(), ".") || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		r, readErr := m.readRetained(strings.TrimSuffix(entry.Name(), ".json"))
		if readErr != nil {
			return nil, readErr
		}
		items = append(items, r)
	}
	return items, nil
}

func (m *Manager) validateRetainedProfile(r RetainedResources) error {
	profile, err := m.defaultProfileRoot(r.WorkspaceID)
	if err != nil {
		return err
	}
	if err = retainedBoundary(r.StateRoot); err != nil {
		return err
	}
	if r.StateRoot != filepath.Join(profile, "state") {
		if err = m.validateRetainedBinding(r); err != nil {
			return err
		}
	} else if r.CustomState || r.BindingSHA256 != "" {
		return devcontract.Fail(workspaceConflictExit, "profile_binding_changed", "retained default profile has conflicting custom binding evidence")
	}
	if r.DefaultProfile != "" && r.DefaultProfile != profile {
		return devcontract.Fail(workspaceConflictExit, "foreign_profile", "retained default profile differs from this UUID profile")
	}
	if _, err = os.Lstat(profile); os.IsNotExist(err) {
		return nil
	} else if err != nil {
		return err
	}
	if err = devcontract.ValidateDefaultProfileOwnership(m.options.Home, r.WorkspaceID); err != nil {
		return err
	}
	return devsession.ValidateUnixSocketDirectoriesRemoved(filepath.Join(profile, "runtime"))
}

func (m *Manager) validateRetainedBinding(r RetainedResources) error {
	if !IsPinnedRef(r.BindingSHA256) || len(r.BindingSHA256) != 64 {
		return devcontract.Fail(workspaceConflictExit, "profile_binding_changed", "custom state has no retired binding evidence")
	}
	if err := devcontract.ValidateCustomProfileClaim(r.StateRoot, r.WorkspaceID, m.options.Home); err != nil {
		return err
	}
	// Binding and owner are published from the same record. A valid claim
	// alone is insufficient: a workspace may have several historical claims.
	owner, err := os.ReadFile(filepath.Join(filepath.Dir(r.StateRoot), ".omniview-profile.json"))
	if err != nil {
		return err
	}
	if digestGenerated(owner) != r.BindingSHA256 {
		return devcontract.Fail(workspaceConflictExit, "profile_binding_changed", "custom owner no longer matches the retired workspace binding")
	}
	return nil
}

func (b RetainedBranch) resource() resource {
	var owned resource
	owned.CommonDir, owned.Marker = b.CommonDir, b.Marker
	owned.Repository.ID, owned.Repository.Branch, owned.Repository.BaseCommit = b.RepositoryID, strings.TrimPrefix(b.Ref, "refs/heads/"), b.BaseCommit
	return owned
}

func inspectRetainedBranches(ctx context.Context, branches []RetainedBranch) error {
	for _, b := range branches {
		if err := retainedBoundary(b.CommonDir); err != nil {
			return err
		}
		owned := b.resource()
		tip, marker, err := inspectOwnedBranch(ctx, &owned)
		if err != nil {
			return err
		}
		if tip == "" && marker == "" && b.Deleting {
			continue
		}
		if marker != b.BaseCommit || tip != b.BaseCommit {
			return devcontract.Fail(workspaceConflictExit, "user_commits", b.Ref+" or its ownership marker changed; preserve user commits and review manually")
		}
		attached, err := branchAttachments(ctx, &owned)
		if err != nil {
			return err
		}
		if attached != 0 {
			return devcontract.Fail(workspaceConflictExit, "occupied_branch", b.Ref+" remains checked out; detach that worktree before purging")
		}
	}
	return nil
}

// PurgeRetained preflights all resources before deleting any. Branch intent
// distinguishes replay after the atomic Git transaction from a lost marker.
func (m *Manager) PurgeRetained(ctx context.Context, id string, planOnly bool) (RetainedResources, error) {
	unlock, err := lockRoot(m.Root)
	if err != nil {
		return RetainedResources{}, err
	}
	defer unlock()
	r, err := m.readRetained(id)
	if err != nil {
		return r, err
	}
	if pending, pendingErr := m.findRetirement(id); pendingErr != nil {
		return r, pendingErr
	} else if pending != nil {
		return r, devcontract.Fail(workspaceConflictExit, "removal_pending", "finish removal with its original flags before purging retained resources")
	}
	var missing *devcontract.Error
	if _, err = m.workspaceRoot(id); !errors.As(err, &missing) || missing.Code != workspaceMissingCode {
		return r, devcontract.Fail(workspaceConflictExit, "foreign_workspace", "retained UUID is not safely retired")
	}
	// Never resolve the original slug: it may now be a different live workspace.
	root := filepath.Join(m.Root, "workspaces", ".retired-"+id)
	if _, err = os.Lstat(root); !os.IsNotExist(err) {
		return r, devcontract.Fail(workspaceConflictExit, "foreign_retirement", "retirement directory is still occupied; review it before purging")
	}
	if err = m.validateRetainedProfile(r); err != nil {
		return r, err
	}
	var w devcontract.ResolvedWorkspace
	w.Root, w.ManifestPath, w.StateRoot = root, filepath.Join(root, "workspace.json"), r.StateRoot
	w.Manifest.WorkspaceID, w.Manifest.Slug = id, r.Slug
	release, _, err := m.lockRemoval(ctx, w)
	if err != nil {
		return r, err
	}
	defer release()
	if err = m.validateRetainedProfile(r); err != nil {
		return r, err
	}
	if err = inspectRetainedBranches(ctx, r.Branches); err != nil || planOnly {
		return r, err
	}
	return m.deleteRetainedResources(ctx, r)
}

func (m *Manager) deleteRetainedResources(ctx context.Context, r RetainedResources) (RetainedResources, error) {
	var err error
	for len(r.Branches) != 0 {
		b := &r.Branches[0]
		b.Deleting = true
		if err = m.saveRetained(r); err != nil {
			return r, err
		}
		if err = retainedBoundary(b.CommonDir); err != nil {
			return r, err
		}
		owned := b.resource()
		if err = deleteOwnedBranch(ctx, &owned); err != nil {
			return r, err
		}
		r.Branches = r.Branches[1:]
		if err = m.saveRetained(r); err != nil {
			return r, err
		}
	}
	return m.deleteRetainedProfiles(ctx, r)
}

func (m *Manager) deleteRetainedProfiles(ctx context.Context, r RetainedResources) (RetainedResources, error) {
	var err error
	for r.CustomState || r.DefaultProfile != "" {
		if err = ctx.Err(); err != nil {
			return r, err
		}
		if err = m.validateRetainedProfile(r); err != nil {
			return r, err
		}
		path := r.DefaultProfile
		if r.CustomState {
			path = r.StateRoot
		}
		if err = os.RemoveAll(path); err != nil {
			return r, err
		}
		if err = syncDirectory(filepath.Dir(path)); err != nil {
			return r, err
		}
		if r.CustomState {
			r.CustomState = false
		} else {
			r.DefaultProfile = ""
		}
		if err = m.saveRetained(r); err != nil {
			return r, err
		}
	}
	id := r.WorkspaceID
	path := m.retainedPath(id)
	if err = os.Remove(path); err != nil {
		return r, err
	}
	r.PlanArgv, r.PurgeArgv = nil, nil
	return r, syncDirectory(filepath.Dir(path))
}
