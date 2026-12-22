package devdisk

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	gibibyte         = int64(1) << 30
	policyFile       = "policy.json"
	privateDirectory = 0o700

	// cacheFloor protects entries a running build may still use. Go refreshes the
	// time of an entry it reads at most once an hour, so a shorter floor could
	// delete an entry in use.
	cacheFloor = 2 * time.Hour

	defaultScanMinutes       = 60
	minimumScanMinutes       = 5
	defaultLowSpaceBytes     = 250 * gibibyte
	defaultCacheMaxAgeHours  = 24
	defaultCacheMaxBytes     = 100 * gibibyte
	defaultWorktreeIdleHours = 24
	defaultSessionMaxAgeDays = 30
)

// Policy decides what is safe and what automatic pruning (`prune --auto`) takes.
type Policy struct {
	SchemaVersion int `json:"schemaVersion"`
	// Repositories is the directory whose children are the Omniview repositories.
	// It is absolute or starts with ~/.
	Repositories string `json:"repositories"`
	// AutoPrune allows automatic pruning (`prune --auto`). It starts off.
	AutoPrune bool `json:"autoPrune"`
	// AutoAreas limits automatic pruning. Empty means every area.
	AutoAreas []string `json:"autoAreas"`
	// ScanMinutes is for clients that scan on their own.
	ScanMinutes int `json:"scanMinutes"`
	// LowSpaceBytes is for clients that warn on their own.
	LowSpaceBytes int64 `json:"lowSpaceBytes"`
	// CacheMaxAgeHours trims build cache entries that nothing used for this long.
	CacheMaxAgeHours int `json:"cacheMaxAgeHours"`
	// CacheMaxBytes then trims each cache, oldest entry first, to this size.
	CacheMaxBytes int64 `json:"cacheMaxBytes"`
	// WorktreeIdleHours is how long a finished worktree must be untouched.
	WorktreeIdleHours int `json:"worktreeIdleHours"`
	// RequireRelease keeps merged work in review until a release tag contains it.
	RequireRelease bool `json:"requireRelease"`
	// SessionMaxAgeDays offers omp sessions for review when idle this long.
	SessionMaxAgeDays int `json:"sessionMaxAgeDays"`
	// Areas adds places without a code change. See CustomArea.
	Areas []CustomArea `json:"areas"`
}

// CustomArea describes a new place to watch, so a new writer needs only config.
type CustomArea struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	// Glob is absolute or starts with ~/. Each match is one item.
	Glob string `json:"glob"`
	// Tier is safe only for data that a tool rebuilds without help.
	Tier Tier `json:"tier"`
	// IdleHours is how long a match must be untouched before it is offered.
	IdleHours int `json:"idleHours"`
}

// DefaultPolicy is the policy without a policy file.
func DefaultPolicy() Policy {
	return Policy{
		SchemaVersion: SchemaVersion, Repositories: "~/Repos/omniviewdev",
		AutoPrune: false, AutoAreas: []string{}, ScanMinutes: defaultScanMinutes,
		LowSpaceBytes: defaultLowSpaceBytes, CacheMaxAgeHours: defaultCacheMaxAgeHours, CacheMaxBytes: defaultCacheMaxBytes,
		WorktreeIdleHours: defaultWorktreeIdleHours, RequireRelease: true, SessionMaxAgeDays: defaultSessionMaxAgeDays, Areas: []CustomArea{},
	}
}

// Validate refuses values that would make pruning unsafe or useless.
func (p Policy) Validate() error {
	switch {
	case p.SchemaVersion != SchemaVersion:
		return fmt.Errorf("policy schema %d is not supported", p.SchemaVersion)
	case !filepath.IsAbs(p.Repositories) && !strings.HasPrefix(p.Repositories, "~/"):
		return errors.New("repositories must be absolute or start with ~/")
	case p.ScanMinutes < minimumScanMinutes:
		return errors.New("scanMinutes must be at least 5")
	case p.LowSpaceBytes < 0:
		return errors.New("lowSpaceBytes must not be negative")
	case time.Duration(p.CacheMaxAgeHours)*time.Hour < cacheFloor:
		return errors.New("cacheMaxAgeHours must be at least 2")
	case p.CacheMaxBytes < gibibyte:
		return errors.New("cacheMaxBytes must be at least 1 GiB")
	case p.WorktreeIdleHours < 1:
		return errors.New("worktreeIdleHours must be at least 1")
	case p.SessionMaxAgeDays < 1:
		return errors.New("sessionMaxAgeDays must be at least 1")
	}
	seen := map[string]bool{}
	for _, area := range p.Areas {
		if area.ID == "" || area.Title == "" || area.Glob == "" || seen[area.ID] {
			return errors.New("each custom area needs a unique id, a title and a glob")
		}
		if area.Tier != TierSafe && area.Tier != TierReview && area.Tier != TierKeep {
			return fmt.Errorf("custom area %s: tier must be safe, review or keep", area.ID)
		}
		if area.IdleHours < 0 {
			return fmt.Errorf("custom area %s: idleHours must not be negative", area.ID)
		}
		seen[area.ID] = true
	}
	return nil
}

// LoadPolicy reads the policy file. Fields that the file omits keep their default.
func LoadPolicy(stateDir string) (Policy, error) {
	policy := DefaultPolicy()
	data, err := os.ReadFile(filepath.Join(stateDir, policyFile))
	if errors.Is(err, os.ErrNotExist) {
		return policy, nil
	}
	if err != nil {
		return policy, fmt.Errorf("read the disk policy: %w", err)
	}
	if err = json.Unmarshal(data, &policy); err != nil {
		return DefaultPolicy(), fmt.Errorf("read the disk policy: %w", err)
	}
	if err = policy.Validate(); err != nil {
		return DefaultPolicy(), fmt.Errorf("read the disk policy: %w", err)
	}
	return policy, nil
}

// SavePolicy validates and replaces the policy file.
func SavePolicy(stateDir string, policy Policy) error {
	if err := policy.Validate(); err != nil {
		return err
	}
	return writeJSON(filepath.Join(stateDir, policyFile), policy)
}

// writeJSON replaces path in one step, so a reader never sees half a file.
func writeJSON(path string, value any) error {
	if err := os.MkdirAll(filepath.Dir(path), privateDirectory); err != nil {
		return err
	}
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	file, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+"-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, err = file.Write(data)
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}
