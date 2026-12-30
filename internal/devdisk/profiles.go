package devdisk

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync"

	"github.com/gofrs/flock"
	"github.com/google/uuid"

	"github.com/omniviewdev/omniview/internal/devcontract"
	"github.com/omniviewdev/omniview/internal/devsession"
)

const profilesAreaID = "profiles"

func profilesDirectory(env *Env) string {
	return resolved(filepath.Join(env.Home, ".omniview-dev", "profiles"))
}

// workspaceProfiles returns the workspace IDs that own a profile. Any error
// means the set may be incomplete.
func workspaceProfiles(ctx context.Context, env *Env) (map[string]bool, error) {
	owned := map[string]bool{}
	workspaces, err := discoverWorkspaces(ctx, env)
	for _, workspace := range workspaces {
		owned[workspace.Manifest.WorkspaceID] = true
	}
	// Discovery passes over a collection whose registry it cannot read, so also
	// take the manifests above every checkout.
	trees, treeErr := listWorktrees(ctx, env)
	memo := map[string]bool{}
	for _, tree := range trees {
		if !tree.Managed {
			continue
		}
		for dir := tree.Path; insideWorkspace(dir, memo); dir = filepath.Dir(dir) {
			if !isWorkspaceRoot(dir) {
				continue
			}
			var manifest struct {
				WorkspaceID string `json:"workspaceID"`
			}
			data, readErr := os.ReadFile(filepath.Join(dir, "workspace.json"))
			if readErr == nil {
				readErr = json.Unmarshal(data, &manifest)
			}
			if readErr != nil {
				err = errors.Join(err, fmt.Errorf("read the workspace at %s: %w", dir, readErr))
			}
			owned[manifest.WorkspaceID] = true
			break
		}
	}
	return owned, errors.Join(err, treeErr)
}

// assessProfile returns the tier of a profile without measuring it.
func assessProfile(env *Env, path string, owned map[string]bool, discoverErr error) (Tier, []Reason) {
	id := filepath.Base(path)
	switch {
	case discoverErr != nil:
		return TierKeep, []Reason{{Code: "unknown-owner", Message: "Not all workspaces could be read", OK: false}}
	case owned[id]:
		return TierKeep, []Reason{{Code: "workspace", Message: "A workspace uses it", OK: false}}
	case env.Busy(path):
		return TierKeep, []Reason{{Code: "in-use", Message: "A running process uses it", OK: false}}
	}
	if err := devcontract.ValidateDefaultProfileOwnership(env.Home, id); err != nil {
		return TierKeep, []Reason{{Code: "unmarked", Message: "It has no valid ownership marker", OK: false}}
	}
	return TierReview, []Reason{{
		Code: "unused", Message: "No workspace uses it. It has app state: settings and credential references", OK: false,
	}}
}

type profilesProvider struct{}

func newProfiles() Provider { return profilesProvider{} }

func (profilesProvider) Area() Area {
	return Area{
		ID: profilesAreaID, Title: "Dev profiles", Symbol: "person.crop.square.stack",
		Description: "App state of omniview-dev profiles, without their Go build caches.",
	}
}

func (profilesProvider) Scan(ctx context.Context, env *Env) ([]Item, error) {
	root := profilesDirectory(env)
	entries, err := os.ReadDir(root)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("list the profiles: %w", err)
	}
	var ids []string
	for _, entry := range entries {
		if id, parseErr := uuid.Parse(entry.Name()); parseErr == nil && id.String() == entry.Name() && entry.IsDir() {
			ids = append(ids, entry.Name())
		}
	}
	owned, discoverErr := workspaceProfiles(ctx, env)
	items := make([]Item, len(ids))
	failures := make([]error, len(ids))
	var mutex sync.Mutex
	done, total := 0, int64(0)
	checkEach(len(ids), func(i int) {
		path := filepath.Join(root, ids[i])
		tier, reasons := assessProfile(env, path, owned, discoverErr)
		usage, measureErr := env.Sizes.Measure(ctx, path)
		failures[i] = measureErr
		items[i] = Item{
			ID: profilesAreaID + ":" + path, Area: profilesAreaID, Title: ids[i], Path: path,
			Tier: tier, Action: ActionNone, Bytes: usage.Bytes, Files: usage.Files,
			LastUsed: usage.Newest, Reasons: reasons, Detail: "", Reclaimable: 0, Hint: "",
		}
		if tier == TierReview {
			items[i].Action, items[i].Reclaimable = ActionDelete, usage.Bytes
		}
		mutex.Lock()
		defer mutex.Unlock()
		done++
		total += usage.Bytes
		if env.Progress != nil {
			env.Progress(Event{Phase: phaseScan, Area: profilesAreaID, Done: done, Total: len(ids), Bytes: total, Message: ""})
		}
	})
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	return items, errors.Join(errors.Join(failures...), discoverErr)
}

func (profilesProvider) Prune(ctx context.Context, env *Env, item Item) (int64, error) {
	root := profilesDirectory(env)
	id := filepath.Base(item.Path)
	if item.Tier != TierReview || item.Path != filepath.Join(root, id) {
		return 0, ErrChanged
	}
	// The lock keeps a starting app away from the profile until it is gone.
	release, err := devcontract.LockProfile(ctx, env.Home, id)
	if err != nil {
		return 0, fmt.Errorf("lock the profile: %w", err)
	}
	defer func() { _ = release() }()
	state := filepath.Join(item.Path, "state", ".lock")
	if _, statErr := os.Lstat(state); statErr == nil {
		guard := flock.New(state)
		locked, lockErr := guard.TryLock()
		if lockErr != nil || !locked {
			return 0, errors.Join(ErrChanged, lockErr)
		}
		defer func() { _ = guard.Unlock() }()
	} else if !errors.Is(statErr, fs.ErrNotExist) {
		return 0, fmt.Errorf("lock the profile state: %w", statErr)
	}
	// The build cache goes with the profile, so count it as freed.
	usage, err := Measure(ctx, item.Path)
	if err != nil {
		return 0, err
	}
	owned, discoverErr := workspaceProfiles(ctx, env)
	if tier, _ := assessProfile(env, item.Path, owned, discoverErr); tier != TierReview {
		return 0, errors.Join(ErrChanged, discoverErr)
	}
	if err = devcontract.ValidateDefaultProfileOwnership(env.Home, id); err != nil {
		return 0, fmt.Errorf("check the profile owner: %w", err)
	}
	if err = devsession.ValidateUnixSocketDirectoriesRemoved(filepath.Join(item.Path, "runtime")); err != nil {
		return 0, fmt.Errorf("check the profile sockets: %w", err)
	}
	if err = removeTree(ctx, item.Path); err != nil {
		return 0, fmt.Errorf("remove the profile: %w", err)
	}
	return usage.Bytes, nil
}
