package devdisk

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/omniviewdev/omniview/internal/devsdk"
	"github.com/omniviewdev/omniview/internal/devworkspace"
)

const (
	workspacesAreaID = "workspaces"
	completePhase    = "complete"
)

type managedWorkspace struct {
	manager *devworkspace.Manager
	devworkspace.Workspace
}

// discoverWorkspaces lists the workspaces of every collection. It returns what it
// could read together with every error.
func discoverWorkspaces(ctx context.Context, env *Env) ([]managedWorkspace, error) {
	collections, err := devworkspace.DiscoverCollections(ctx, filepath.Join(developmentRoot(env), "omniview"))
	if err != nil {
		return nil, fmt.Errorf("find the workspace collections: %w", err)
	}
	var found []managedWorkspace
	var failures []error
	for _, root := range collections {
		manager, openErr := devworkspace.Open(root, devworkspace.Options{
			Home: env.Home, Stopped: devworkspace.RequireStopped, SDKPolicy: devsdk.ReleasePolicy(), Executable: nil,
		})
		if openErr != nil {
			failures = append(failures, fmt.Errorf("open the collection %s: %w", root, openErr))
			continue
		}
		list, listErr := manager.List(ctx)
		if listErr != nil {
			failures = append(failures, fmt.Errorf("list the collection %s: %w", root, listErr))
			continue
		}
		for _, workspace := range list {
			found = append(found, managedWorkspace{manager: manager, Workspace: workspace})
		}
	}
	return found, errors.Join(failures...)
}

// readCheckout describes one repository checkout of a workspace.
func readCheckout(ctx context.Context, path string) (worktree, error) {
	gitDir, common, err := gitDirs(path)
	if err != nil {
		return worktree{}, err
	}
	head, err := worktreeGit(ctx, path, "", "rev-parse", "--verify", "HEAD")
	if err != nil {
		return worktree{}, err
	}
	// A detached HEAD has no branch name.
	branch, err := worktreeGit(ctx, path, "", "branch", "--show-current")
	if err != nil {
		return worktree{}, err
	}
	return worktree{
		Path: path, Repo: common, Head: strings.TrimSpace(head), Branch: strings.TrimSpace(branch),
		Locked: fileExists(filepath.Join(gitDir, "locked")), Managed: true, Main: false,
	}, nil
}

// assessment is the combined evidence about every checkout of a workspace.
type assessment struct {
	item Item
	// removable means that nothing forbids a person from removing the workspace.
	removable bool
}

func assessWorkspace(ctx context.Context, env *Env, workspace devworkspace.Workspace) assessment {
	root := workspace.Root
	var repositories []string
	for _, repository := range workspace.Manifest.Repositories {
		repositories = append(repositories, repository.ID)
	}
	result := assessment{removable: false, item: Item{ //nolint:exhaustruct // The sizes are filled by the scan.
		ID: workspacesAreaID + ":" + root, Area: workspacesAreaID, Title: workspace.Manifest.Slug,
		Detail: strings.Join(repositories, ", "), Path: root, Tier: TierKeep, Action: ActionNone,
	}}
	keep := func(code, message string) assessment {
		result.item.Reasons = append(result.item.Reasons, Reason{Code: code, Message: message, OK: false})
		return result
	}
	if workspace.InspectionError != "" || workspace.Phase != completePhase {
		return keep("incomplete", "The workspace is not complete; recover it with omniview-dev first")
	}
	var trees []worktree
	for _, repository := range workspace.Manifest.Repositories {
		tree, err := readCheckout(ctx, filepath.Join(root, repository.Directory))
		if err != nil {
			return keep("unreadable", "Git could not read the checkout "+repository.Directory)
		}
		trees = append(trees, tree)
	}
	if len(trees) == 0 {
		return keep("unreadable", "The workspace lists no checkouts")
	}
	safe, preserved, removable := true, true, true
	busy := env.Busy(root)
	if busy {
		result.item.Reasons = append(result.item.Reasons, Reason{Code: "in-use", Message: "A running process uses the workspace", OK: false})
		safe, removable = false, false
	}
	for i, v := range checkWorktrees(ctx, env, trees) {
		name := filepath.Base(trees[i].Path)
		for _, reason := range v.reasons {
			reason.Message = name + ": " + reason.Message
			result.item.Reasons = append(result.item.Reasons, reason)
		}
		if v.lastUsed.After(result.item.LastUsed) {
			result.item.LastUsed = v.lastUsed
		}
		safe = safe && v.safe
		// The manager refuses to discard changed files, so only a checkout whose
		// content is preserved can be offered.
		preserved = preserved && v.preserved()
		removable = removable && !v.locked && !v.busy && !v.operation
	}
	switch {
	case safe:
		result.item.Tier = TierSafe
	case preserved:
		result.item.Tier = TierReview
	default:
		return result
	}
	result.item.Action = ActionRemoveWorkspace
	result.removable = removable
	return result
}

func fileExists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

type workspacesProvider struct{}

func newWorkspaces() Provider { return workspacesProvider{} }

func (workspacesProvider) Area() Area {
	return Area{
		ID: workspacesAreaID, Title: "Dev workspaces", Symbol: "shippingbox.fill",
		Description: "omniview-dev workspaces. Removal keeps branches and profile state.",
	}
}

func (workspacesProvider) Scan(ctx context.Context, env *Env) ([]Item, error) {
	workspaces, discoverErr := discoverWorkspaces(ctx, env)
	items := make([]Item, len(workspaces))
	var mutex sync.Mutex
	var failures []error
	done, total := 0, int64(0)
	checkEach(len(workspaces), func(i int) {
		item := assessWorkspace(ctx, env, workspaces[i].Workspace).item
		var checkouts []string
		for _, repository := range workspaces[i].Manifest.Repositories {
			checkouts = append(checkouts, filepath.Join(item.Path, repository.Directory))
		}
		usage, err := env.measureCheckouts(ctx, item.Path, checkouts...)
		item.Bytes, item.Files = usage.Bytes, usage.Files
		if item.Action != ActionNone {
			item.Reclaimable = usage.Bytes
		}
		items[i] = item
		mutex.Lock()
		defer mutex.Unlock()
		if err != nil {
			failures = append(failures, fmt.Errorf("measure %s: %w", item.Path, err))
		}
		done++
		total += usage.Bytes
		if env.Progress != nil {
			env.Progress(Event{Phase: phaseScan, Area: workspacesAreaID, Done: done, Total: len(workspaces), Bytes: total, Message: ""})
		}
	})
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return items, errors.Join(append(failures, discoverErr)...)
}

func (workspacesProvider) Prune(ctx context.Context, env *Env, item Item) (int64, error) {
	// A collection that cannot be read does not affect the others.
	workspaces, discoverErr := discoverWorkspaces(ctx, env)
	index := slices.IndexFunc(workspaces, func(w managedWorkspace) bool { return w.Root == item.Path })
	if index < 0 {
		return 0, errors.Join(ErrChanged, discoverErr)
	}
	workspace := workspaces[index]
	usage, err := Measure(ctx, item.Path)
	if err != nil {
		return 0, fmt.Errorf("measure %s: %w", item.Path, err)
	}
	current := assessWorkspace(ctx, env, workspace.Workspace)
	if err = ctx.Err(); err != nil {
		return 0, err
	}
	allowed := current.removable && (item.Tier == TierSafe && current.item.Tier == TierSafe || item.Tier == TierReview)
	if !allowed {
		return 0, ErrChanged
	}
	if _, err = workspace.manager.RemoveWorkspace(ctx, workspace.Manifest.WorkspaceID, devworkspace.RemoveOptions{
		PurgeState: false, DeleteBranches: false, ValidateGenerated: nil, BeforeRemove: nil,
	}, io.Discard); err != nil {
		return 0, fmt.Errorf("remove the workspace %s: %w", workspace.Manifest.Slug, err)
	}
	return usage.Bytes, nil
}
