package devworkspace

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

const (
	runtimeUnverified = "unverified"
)

// RuntimeHealth keeps independent observations independent. Unknown never means ready.
type RuntimeHealth struct {
	Liveness     string `json:"liveness"`
	Build        string `json:"build"`
	Dependencies string `json:"dependencies"`
	// ServedSource remains unknown without an artifact-to-source attestation.
	ServedSource       string `json:"servedSource"`
	CheckoutSinceReady string `json:"checkoutSinceReady"`
	Readiness          string `json:"readiness"`
	HMR                string `json:"hmr"`
	SourceReload       string `json:"sourceReload"`
	UI                 string `json:"ui"`
	Publication        uint64 `json:"publication,omitempty"`
	PublicationHeld    bool   `json:"publicationHeld,omitempty"`
	PublicationMillis  int64  `json:"publicationMillis,omitempty"`
	// Populated only on an explicit, live document inspection.
	Documents []DocumentObservation `json:"documents,omitempty"`
}

// CheckoutStatus is a filesystem observation, not a served-source attestation.
type CheckoutStatus struct {
	Commit string `json:"commit"`
	Branch string `json:"branch,omitempty"`
	Dirty  bool   `json:"dirty"`
	// Dirty is raw Git status. These counts never change checkout identity.
	AttestedChanges   int    `json:"attestedChanges,omitempty"`
	AuthoredOrUnknown int    `json:"authoredOrUnknown,omitempty"`
	SourceDigest      string `json:"sourceDigest"`
	Error             string `json:"error,omitempty"`
}

// dependenciesCurrent is the dependency health of a linked install whose resolutions have no problem.
const dependenciesCurrent = "current"

func checkoutStatuses(ctx context.Context, w Workspace) map[string]CheckoutStatus {
	result := make(map[string]CheckoutStatus, len(w.Manifest.Repositories))
	var pending checkoutChanges
	for _, repository := range w.Manifest.Repositories {
		directory := filepath.Join(w.Root, repository.Directory)
		state, err := observeCheckoutChanges(ctx, directory, &pending, repository.ID)
		if err != nil {
			state.Error = "cannot inspect selected checkout"
		}
		result[repository.ID] = state
	}
	pending.classify(ctx, w, result)
	return result
}

func observeCheckout(ctx context.Context, directory string) (CheckoutStatus, error) {
	return observeCheckoutChanges(ctx, directory, nil, "")
}

func observeCheckoutChanges(ctx context.Context, directory string, pending *checkoutChanges, id string) (CheckoutStatus, error) {
	var state CheckoutStatus
	porcelain, err := git(ctx, directory, "", "status", "--porcelain=v2", "--branch", "--no-ahead-behind", "--untracked-files=all", "-z")
	if err != nil {
		return state, err
	}
	changes, untracked, err := state.parseChanges(ctx, directory, porcelain, pending, id)
	if err != nil {
		return state, err
	}
	if state.Commit == "" || state.Commit == "(initial)" {
		return CheckoutStatus{}, fmt.Errorf("selected checkout has no HEAD commit")
	}
	diff, err := git(ctx, directory, "", "diff", "HEAD", "--binary", "--no-ext-diff")
	if err != nil {
		return state, err
	}
	hash := sha256.New()
	// Status records contain NULs. Length-frame segments so record boundaries
	// cannot be confused with the boundary before the binary diff.
	for _, part := range []string{"checkout-v2", state.Commit, strings.Join(changes, "\x00"), diff} {
		fmt.Fprintf(hash, "%d\x00", len(part))
		_, _ = io.WriteString(hash, part) // A hash does not fail.
	}
	sort.Strings(untracked)
	for _, name := range untracked {
		if err := hashUntrackedPath(ctx, hash, directory, name); err != nil {
			return state, err
		}
	}
	state.SourceDigest = hex.EncodeToString(hash.Sum(nil))
	return state, nil
}

func (state *CheckoutStatus) parseChanges(ctx context.Context, directory, porcelain string, pending *checkoutChanges, id string) ([]string, []string, error) {
	var changes, untracked []string
	records := strings.Split(porcelain, "\x00")
	for i := 0; i < len(records); i++ {
		record := records[i]
		switch {
		case strings.HasPrefix(record, "# branch.oid "):
			state.Commit = strings.TrimPrefix(record, "# branch.oid ")
			continue
		case strings.HasPrefix(record, "# branch.head "):
			if err := state.readBranch(ctx, directory, record); err != nil {
				return nil, nil, err
			}
			continue
		case record == "" || strings.HasPrefix(record, "# "):
			continue
		}
		path, xy, parseErr := parseGitStatusRecord(record)
		if parseErr != nil {
			return nil, nil, parseErr
		}
		state.Dirty = true
		state.AuthoredOrUnknown++
		pending.trackChange(directory, path, id, xy, record[0] == '?')
		changes = append(changes, record)
		if record[0] == '?' {
			untracked = append(untracked, path)
		}
		if record[0] == '2' {
			// A rename/copy has a second NUL-delimited original pathname,
			// which must never be parsed as a header or untracked entry.
			i++
			if i >= len(records) || records[i] == "" {
				return nil, nil, errors.New("incomplete checkout rename record")
			}
			changes = append(changes, records[i])
		}
	}
	return changes, untracked, nil
}

func (pending *checkoutChanges) trackChange(directory, path, id, xy string, untracked bool) {
	if pending != nil && (xy == ".M" || xy == ".D" || untracked) {
		pending.add(filepath.Join(directory, path), id, xy == ".D")
	}
}

func (state *CheckoutStatus) readBranch(ctx context.Context, directory, record string) error {
	state.Branch = strings.TrimPrefix(record, "# branch.head ")
	if state.Branch == "(detached)" {
		// This is also a legal branch name; resolve the rare ambiguity.
		branch, err := git(ctx, directory, "", "branch", "--show-current")
		if err != nil {
			state.Branch = branch
			return err
		}
		state.Branch = strings.TrimSpace(branch)
	}
	return nil
}

// Hash links themselves and describe special files without opening their targets.
func hashUntrackedPath(ctx context.Context, hash io.Writer, directory, name string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	path := filepath.Join(directory, name)
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	fmt.Fprintf(hash, "\x00%s\x00%s\x00", name, info.Mode().String())
	if info.Mode()&os.ModeSymlink != 0 {
		target, err := os.Readlink(path)
		if err != nil {
			return err
		}
		_, err = io.WriteString(hash, target)
		return err
	}
	if !info.Mode().IsRegular() {
		_, err = fmt.Fprintf(hash, "%d", info.Size())
		return err
	}
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	_, err = io.Copy(hash, checkoutContextReader{ctx: ctx, reader: file})
	return err
}

type checkoutContextReader struct {
	ctx    context.Context
	reader io.Reader
}

func (r checkoutContextReader) Read(buffer []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.reader.Read(buffer)
}

// Observation starts without a publication or inspected documents.
func initialRuntimeHealth(liveness, servedSource, readiness string) RuntimeHealth {
	var health RuntimeHealth
	health.Liveness, health.ServedSource, health.Readiness = liveness, servedSource, readiness
	health.Build, health.Dependencies = observationUnknown, observationUnknown
	health.HMR, health.SourceReload = runtimeUnverified, runtimeUnverified
	return health
}

func (s *workspaceSupervisor) observeStatus(ctx context.Context, status Status) Status {
	status.Health = initialRuntimeHealth("alive", observationUnknown, observationUnknown)
	status.Health.CheckoutSinceReady = observationUnknown
	status.Health.UI = documentUnobserved
	s.feedbackMu.Lock()
	if f := s.feedback; f != nil {
		status.Health.Publication = f.sequence
		status.Health.PublicationHeld = !f.started.IsZero() || f.pending || f.hostPending
		status.Health.PublicationMillis = f.elapsed.Milliseconds()
	}
	s.feedbackMu.Unlock()
	status.Checkouts = checkoutStatuses(ctx, status.Workspace)
	if status.LastError != nil {
		status.RecoveryCommand = failureRecoveryCommand(status.Workspace, status.LastError)
	}
	if len(status.Builds) > 0 {
		status.Health.Build = buildReadyPhase
	}
	for node, build := range status.Builds {
		if build.Phase == launchErrorPhase || build.Phase == "invalidated" {
			status.Health.Build = "failed"
			status.FailedStage = node
			break
		}
		if build.Phase == "building" {
			status.Health.Build = "building"
		}
	}
	if report, err := s.manager.InspectLinks(ctx, status.Manifest.WorkspaceID); err == nil && report.Phase == linkPhaseLinked {
		status.Health.Dependencies = dependenciesCurrent
		for _, resolution := range report.Resolutions {
			if resolution.Problem != "" {
				status.Health.Dependencies = "stale"
			}
		}
	} else {
		status.Health.Dependencies = "stale"
	}
	if len(status.ReadyCheckouts) > 0 {
		status.Health.CheckoutSinceReady = "changed"
		if maps.EqualFunc(status.Checkouts, status.ReadyCheckouts, sameCheckout) {
			status.Health.CheckoutSinceReady = "unchanged"
		}
	}
	for _, checkout := range status.Checkouts {
		if checkout.Error != "" {
			status.Health.CheckoutSinceReady = observationUnknown
		}
	}
	if status.Instance != nil {
		status.Health.Readiness = "authenticated"
	}
	for _, service := range status.Services {
		if service.Ready && service.HMR != "" {
			status.Health.HMR = "connected"
		}
	}
	return status
}
