package devdisk

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	headFile        = "HEAD"
	worktreesAreaID = "worktrees"
	checkWorkers    = 8
	gitDirName      = ".git"
	bareDirName     = ".bare"
	originRefs      = "refs/remotes/origin/"
)

// worktree is one checkout of a Git repository.
type worktree struct {
	Path string
	// Repo is the Git common directory.
	Repo   string
	Head   string
	Branch string
	Locked bool
	Main   bool
	// Managed means an omniview-dev workspace collection owns the checkout.
	Managed bool
}

// worktreeGit runs Git in dir without ambient GIT_ variables, prompts, optional
// locks or lazy fetches. Stderr is dropped because it may hold credentials.
func worktreeGit(ctx context.Context, dir, input string, args ...string) (string, error) {
	return gitWith(ctx, nil, dir, input, args...)
}

// remoteGit is worktreeGit for a command that reaches a remote: SSH must fail
// instead of asking a question.
func remoteGit(ctx context.Context, dir string, args ...string) (string, error) {
	return gitWith(ctx, []string{"GIT_SSH_COMMAND=ssh -o BatchMode=yes"}, dir, "", args...)
}

func gitWith(ctx context.Context, extra []string, dir, input string, args ...string) (string, error) {
	// Git reads the index with many threads by default. Beside the other checks
	// they only contend in the kernel.
	//nolint:gosec // Git runs without a shell on directories that Git reported.
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir, "-c", "core.preloadIndex=false"}, args...)...)
	cmd.WaitDelay = commandWaitDelay
	cmd.Stderr = io.Discard
	for _, entry := range os.Environ() {
		if !strings.HasPrefix(entry, "GIT_") {
			cmd.Env = append(cmd.Env, entry)
		}
	}
	cmd.Env = append(cmd.Env, "GIT_OPTIONAL_LOCKS=0", "GIT_TERMINAL_PROMPT=0", "GIT_NO_LAZY_FETCH=1")
	cmd.Env = append(cmd.Env, extra...)
	if input != "" {
		cmd.Stdin = strings.NewReader(input)
	}
	out, err := cmd.Output()
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", fmt.Errorf("git %s in %s: %w", args[0], dir, err)
	}
	return string(out), nil
}

// developmentRoot is the directory that holds the Omniview repositories.
func developmentRoot(env *Env) string {
	return resolved(expandHome(env.Home, env.Policy.Repositories))
}

// gitDirs reads where the Git directory and common directory of a checkout are,
// without starting a process.
func gitDirs(checkout string) (string, string, error) {
	gitDir := filepath.Join(checkout, gitDirName)
	info, err := os.Stat(gitDir)
	if err != nil {
		return "", "", err
	}
	if !info.IsDir() {
		data, readErr := os.ReadFile(gitDir)
		if readErr != nil {
			return "", "", readErr
		}
		target, ok := strings.CutPrefix(strings.TrimSpace(string(data)), "gitdir: ")
		if !ok {
			return "", "", fmt.Errorf("%s is not a Git link file", gitDir)
		}
		gitDir = resolveFrom(checkout, target)
	}
	common := gitDir
	data, err := os.ReadFile(filepath.Join(gitDir, "commondir")) //nolint:gosec // Git wrote the path.
	if err == nil {
		common = resolveFrom(gitDir, strings.TrimSpace(string(data)))
	} else if !errors.Is(err, fs.ErrNotExist) {
		return "", "", err
	}
	return gitDir, common, nil
}

func resolveFrom(base, target string) string {
	if !filepath.IsAbs(target) {
		target = filepath.Join(base, target)
	}
	return filepath.Clean(target)
}

// repositories returns each Git common directory that a direct child of the
// development root reaches.
func repositories(env *Env) ([]string, error) {
	root := developmentRoot(env)
	entries, err := os.ReadDir(root)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("list the repositories: %w", err)
	}
	seen := map[string]bool{}
	var found []string
	add := func(common string) {
		canonical, evalErr := filepath.EvalSymlinks(common)
		if evalErr == nil && !seen[canonical] {
			seen[canonical] = true
			found = append(found, canonical)
		}
	}
	isBare := func(path string) bool {
		_, headErr := os.Stat(filepath.Join(path, "HEAD"))
		_, objectsErr := os.Stat(filepath.Join(path, "objects"))
		return headErr == nil && objectsErr == nil
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		child := filepath.Join(root, entry.Name())
		if _, common, dirErr := gitDirs(child); dirErr == nil {
			add(common)
		}
		if strings.HasSuffix(entry.Name(), gitDirName) && isBare(child) {
			add(child)
		}
		if bare := filepath.Join(child, bareDirName); isBare(bare) {
			add(bare)
		}
	}
	return found, nil
}

// listWorktrees returns every checkout of every repository that still exists on disk.
func listWorktrees(ctx context.Context, env *Env) ([]worktree, error) {
	repos, err := repositories(env)
	if err != nil {
		return nil, err
	}
	return worktreesOf(ctx, repos)
}

// worktreesOf returns the checkouts of repos that exist on disk.
func worktreesOf(ctx context.Context, repos []string) ([]worktree, error) {
	lists := make([][]worktree, len(repos))
	checkEach(len(repos), func(i int) {
		// A repository that Git cannot read offers nothing to remove.
		out, listErr := worktreeGit(ctx, repos[i], "", "worktree", "list", "--porcelain", "-z")
		if listErr == nil {
			lists[i] = parseWorktrees(out, repos[i])
		}
	})
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	managed := map[string]bool{}
	var all []worktree
	for _, list := range lists {
		for _, tree := range list {
			if info, statErr := os.Stat(tree.Path); statErr != nil || !info.IsDir() {
				continue
			}
			tree.Managed = insideWorkspace(tree.Path, managed)
			all = append(all, tree)
		}
	}
	sort.Slice(all, func(i, j int) bool { return all[i].Path < all[j].Path })
	return all, nil
}

// parseWorktrees reads `git worktree list --porcelain -z`. The first record is
// the main checkout, or the bare repository itself.
func parseWorktrees(out, repo string) []worktree {
	var trees []worktree
	var current worktree
	bare, first := false, true
	for _, field := range strings.Split(out, "\x00") {
		if field == "" {
			if current.Path != "" {
				if !bare {
					current.Main = first
					trees = append(trees, current)
				}
				first = false
			}
			var none worktree
			current, bare = none, false
			continue
		}
		key, value, _ := strings.Cut(field, " ")
		switch key {
		case "worktree":
			current.Path, current.Repo = value, repo
		case headFile:
			current.Head = value
		case "branch":
			current.Branch = strings.TrimPrefix(value, "refs/heads/")
		case "locked":
			current.Locked = true
		case "bare":
			bare = true
		}
	}
	return trees
}

// insideWorkspace reports whether path lies in a workspace that omniview-dev owns.
func insideWorkspace(path string, memo map[string]bool) bool {
	if known, ok := memo[path]; ok {
		return known
	}
	result := isWorkspaceRoot(path)
	if parent := filepath.Dir(path); !result && parent != path {
		result = insideWorkspace(parent, memo)
	}
	memo[path] = result
	return result
}

func isWorkspaceRoot(path string) bool {
	if _, err := os.Stat(filepath.Join(path, "workspace.json")); err != nil {
		return false
	}
	_, err := os.Stat(filepath.Join(path, ".local", "ownership.json"))
	return err == nil
}

// checkEach runs work for each index on a bounded number of goroutines.
func checkEach(count int, work func(int)) {
	var group sync.WaitGroup
	slots := make(chan struct{}, checkWorkers)
	for i := range count {
		slots <- struct{}{}
		group.Add(1)
		go func() {
			defer func() { <-slots; group.Done() }()
			work(i)
		}()
	}
	group.Wait()
}

// repoFacts holds the ancestry answers for all heads of one repository. A nil
// set means the question could not be answered.
type repoFacts struct {
	unpushed   map[string]bool
	unmerged   map[string]bool
	unreleased map[string]bool
	// squashed maps the head of a merged pull request to its merge commit.
	squashed map[string]string
	// targets and releases name where work merges to and where it is released.
	targets  []string
	releases []string
	// needsRelease is true when the repository has a release point, or when its
	// release points could not be read.
	needsRelease bool
}

// revisionsOutside returns the commits reachable from commits and not from exclude.
func revisionsOutside(ctx context.Context, repo string, commits []string, exclude ...string) map[string]bool {
	args := append(append([]string{"rev-list", "--not"}, exclude...), "--not", "--stdin")
	out, err := worktreeGit(ctx, repo, strings.Join(commits, "\n")+"\n", args...)
	if err != nil {
		return nil
	}
	set := map[string]bool{}
	for _, line := range strings.Fields(out) {
		set[line] = true
	}
	return set
}

// presentCommits drops the commits that the repository does not have.
func presentCommits(ctx context.Context, repo string, commits []string) []string {
	out, err := worktreeGit(ctx, repo, strings.Join(commits, "\n")+"\n", "cat-file", "--batch-check=%(objectname) %(objecttype)")
	if err != nil {
		return nil
	}
	var present []string
	for _, line := range strings.Split(out, "\n") {
		if name, kind, _ := strings.Cut(line, " "); kind == "commit" {
			present = append(present, name)
		}
	}
	return present
}

func defaultBranch(ctx context.Context, repo string) string {
	if out, err := worktreeGit(ctx, repo, "", "symbolic-ref", "-q", "refs/remotes/origin/HEAD"); err == nil {
		return strings.TrimSpace(out)
	}
	for _, ref := range []string{"refs/remotes/origin/main", "refs/remotes/origin/master"} {
		if _, err := worktreeGit(ctx, repo, "", "rev-parse", "--verify", "-q", ref+"^{commit}"); err == nil {
			return ref
		}
	}
	return ""
}

func readRepoFacts(ctx context.Context, env *Env, repo string, heads, channels []string) repoFacts {
	var facts repoFacts
	// Reading the evidence may fetch, so it comes before every ancestry question.
	evidence := readRepoEvidence(ctx, env, repo, channels)
	facts.squashed = evidence.squashed
	facts.unpushed = revisionsOutside(ctx, repo, heads, "--remotes")
	commits := slices.Clone(heads)
	for _, head := range heads {
		if merge := facts.squashed[head]; merge != "" {
			commits = append(commits, merge)
		}
	}
	present := presentCommits(ctx, repo, commits)

	var targets, releases []string
	if ref := defaultBranch(ctx, repo); ref != "" {
		targets = append(targets, ref)
		facts.targets = append(facts.targets, strings.TrimPrefix(ref, originRefs))
	}
	// The last key sorts first. Tags of the same second fall back to the version.
	out, err := worktreeGit(ctx, repo, "", "for-each-ref", "--sort=-version:refname", "--sort=-creatordate", "--count=1", "--format=%(refname)", "refs/tags/v*")
	facts.needsRelease = err != nil || !evidence.releasesRead
	if tag := strings.TrimSpace(out); tag != "" {
		releases = append(releases, tag)
		facts.releases = append(facts.releases, strings.TrimPrefix(tag, "refs/tags/"))
	}
	if evidence.nightly != "" {
		releases = append(releases, evidence.nightly)
		facts.releases = append(facts.releases, "nightly")
	}
	for _, branch := range evidence.channels {
		if !slices.Contains(facts.targets, branch) {
			targets = append(targets, originRefs+branch)
			facts.targets = append(facts.targets, branch)
		}
		if head := evidence.published[branch]; head != "" {
			releases = append(releases, head)
			facts.releases = append(facts.releases, "a "+branch+" build")
		}
	}
	facts.needsRelease = facts.needsRelease || len(releases) > 0
	facts.unmerged = commitsOutside(ctx, repo, commits, present, targets...)
	facts.unreleased = commitsOutside(ctx, repo, commits, present, releases...)
	return facts
}

// commitsOutside is revisionsOutside for commits of which only present exist here,
// excluding the points that exist here. A commit that is absent cannot be shown
// to be in a point, so it counts as outside.
func commitsOutside(ctx context.Context, repo string, commits, present []string, points ...string) map[string]bool {
	for i := range points {
		points[i] += "^{commit}"
	}
	if len(present) == 0 || len(points) == 0 {
		return nil
	}
	exclude := presentCommits(ctx, repo, points)
	if len(exclude) == 0 {
		return nil
	}
	outside := revisionsOutside(ctx, repo, present, exclude...)
	if outside == nil {
		return nil
	}
	have := make(map[string]bool, len(present))
	for _, commit := range present {
		have[commit] = true
	}
	for _, commit := range commits {
		if !have[commit] {
			outside[commit] = true
		}
	}
	return outside
}

// orList joins names as "a", "a or b" or "a, b or c".
func orList(names []string) string {
	if len(names) <= 1 {
		return strings.Join(names, "")
	}
	return strings.Join(names[:len(names)-1], ", ") + " or " + names[len(names)-1]
}

// verdict is the evidence about one checkout.
type verdict struct {
	reasons []Reason
	// clean is true when git status shows nothing that only this checkout has.
	clean, pushed, merged   bool
	locked, busy, operation bool
	// submodule is true when the checkout holds Git data of a submodule.
	submodule bool
	safe      bool
	lastUsed  time.Time
}

// preserved reports whether the commits and tracked files also exist elsewhere.
// A submodule has its own branches and ignored files, which are not checked.
func (v verdict) preserved() bool { return v.clean && !v.submodule && (v.pushed || v.merged) }

// removable reports whether a person may choose to remove the checkout.
func (v verdict) removable() bool {
	return v.preserved() && !v.locked && !v.busy && !v.operation
}

func (v verdict) tier() Tier {
	switch {
	case v.safe:
		return TierSafe
	case v.preserved():
		return TierReview
	default:
		return TierKeep
	}
}

// checkWorktrees checks each checkout. Ancestry is asked once for each repository.
func checkWorktrees(ctx context.Context, env *Env, trees []worktree) []verdict {
	heads := map[string][]string{}
	for _, tree := range trees {
		if strings.Trim(tree.Head, "0") != "" {
			heads[tree.Repo] = append(heads[tree.Repo], tree.Head)
		}
	}
	repos := make([]string, 0, len(heads))
	for repo := range heads {
		repos = append(repos, repo)
	}
	channels := activeChannels(ctx, env)
	read := make([]repoFacts, len(repos))
	checkEach(len(repos), func(i int) { read[i] = readRepoFacts(ctx, env, repos[i], heads[repos[i]], channels) })
	facts := make(map[string]repoFacts, len(repos))
	for i, repo := range repos {
		facts[repo] = read[i]
	}
	verdicts := make([]verdict, len(trees))
	checkEach(len(trees), func(i int) {
		verdicts[i] = checkWorktree(ctx, env, trees[i], facts[trees[i].Repo])
	})
	return verdicts
}

func checkWorktree(ctx context.Context, env *Env, tree worktree, facts repoFacts) verdict {
	v := verdict{
		safe: true, reasons: nil, clean: false, pushed: false, merged: false,
		locked: false, busy: false, operation: false, submodule: false, lastUsed: time.Time{},
	}
	note := func(code string, ok bool, pass, fail string) {
		message := pass
		if !ok {
			message, v.safe = fail, false
		}
		v.reasons = append(v.reasons, Reason{Code: code, Message: message, OK: ok})
	}

	v.locked = tree.Locked
	note("locked", !v.locked, "Not locked", "Git locked this worktree")
	v.busy = env.Busy(tree.Path)
	note("in-use", !v.busy, "No process uses it", "A running process uses it")

	clean, submodule, unknown, err := inspectStatus(ctx, tree.Path)
	v.clean = err == nil && clean
	note("clean", v.clean, "No uncommitted or untracked files", "It has uncommitted or untracked files, or Git could not read them")
	note("ignored", err == nil && unknown == "", "Ignored files can be rebuilt", "Ignored files that may not be rebuildable: "+unknown)

	gitDir, _, dirErr := gitDirs(tree.Path)
	// Git keeps the repositories of initialized submodules in the Git directory of
	// the worktree, so removing the worktree removes them.
	v.submodule = submodule || dirErr == nil && fileExists(filepath.Join(gitDir, "modules"))
	note("submodules", !v.submodule, "No initialized submodules", "It has an initialized submodule, whose local work a removal would delete")
	v.operation = dirErr != nil || operationInProgress(gitDir)
	note("operation", !v.operation, "No Git operation in progress", "A Git operation is in progress or could not be ruled out")

	released := tree.Head
	ancestor := facts.unmerged != nil && !facts.unmerged[tree.Head] && strings.Trim(tree.Head, "0") != ""
	// A stacked pull request can merge into a branch that never reaches the default one.
	merge := facts.squashed[tree.Head]
	v.merged = ancestor || merge != "" && facts.unmerged != nil && !facts.unmerged[merge]
	if !ancestor {
		released = merge
	}
	v.pushed = facts.unpushed != nil && !facts.unpushed[tree.Head] && strings.Trim(tree.Head, "0") != ""
	targets := orList(facts.targets)
	if targets == "" {
		targets = "a merge target"
	}
	note("merged", v.merged, "Merged into "+targets, "Not known to be merged into "+targets)
	if !v.merged {
		note("pushed", v.pushed, "A remote branch contains the commits", "Commits exist only on this machine")
	}
	if env.Policy.RequireRelease && facts.needsRelease {
		points := orList(facts.releases)
		if points == "" {
			points = "a release"
		}
		ok := v.merged && released != "" && facts.unreleased != nil && !facts.unreleased[released]
		note("released", ok, "Contained in "+points, "Not known to be contained in "+points)
	}

	v.lastUsed = lastGitUse(gitDir)
	idle := dirErr == nil && !v.lastUsed.IsZero() &&
		env.Now.Sub(v.lastUsed) >= time.Duration(env.Policy.WorktreeIdleHours)*time.Hour
	note("idle", idle, "Not used recently", fmt.Sprintf("Used in the last %d hours", env.Policy.WorktreeIdleHours))
	return v
}

// inspectStatus reports whether the checkout holds only committed content and
// whether it has a submodule checkout, and names one ignored path that is not
// known to be rebuildable.
func inspectStatus(ctx context.Context, path string) (bool, bool, string, error) {
	// Git status walks the whole tree, so it takes a walker slot.
	walkers <- struct{}{}
	defer func() { <-walkers }()
	var unknown string
	out, err := worktreeGit(ctx, path, "", "status", "--porcelain=v1", "-z", "--untracked-files=all", "--ignored=matching", "--ignore-submodules=none")
	if err != nil {
		return false, false, "", err
	}
	for _, entry := range strings.Split(out, "\x00") {
		switch {
		case entry == "" || strings.HasPrefix(entry, " D "):
		case strings.HasPrefix(entry, "!! "):
			if name := entry[3:]; unknown == "" && !rebuildable(path, name) {
				unknown = name
			}
		default:
			return false, false, unknown, nil
		}
	}
	clean, submodule, err := inspectIndex(ctx, path)
	if err != nil {
		return false, false, "", err
	}
	return clean, submodule, unknown, nil
}

// inspectIndex reports whether no tracked file hides an edit from Git status, and
// whether the checkout has a submodule checkout.
func inspectIndex(ctx context.Context, path string) (bool, bool, error) {
	// Each entry is a tag, the mode, the object and, after a tab, the path.
	out, err := worktreeGit(ctx, path, "", "ls-files", "-v", "-s", "-z")
	if err != nil {
		return false, false, err
	}
	submodule := false
	for _, entry := range strings.Split(out, "\x00") {
		info, name, ok := strings.Cut(entry, "\t")
		if !ok {
			continue
		}
		switch tag := info[0]; {
		case tag >= 'a' && tag <= 'z':
			return false, submodule, nil
		case tag == 'S':
			if _, statErr := os.Lstat(filepath.Join(path, name)); !errors.Is(statErr, fs.ErrNotExist) {
				return false, submodule, nil
			}
		}
		// Mode 160000 is a submodule. Its checkout has a .git entry once initialized.
		if strings.HasPrefix(info[len("H "):], "160000 ") && fileExists(filepath.Join(path, name, gitDirName)) {
			submodule = true
		}
	}
	return true, submodule, nil
}

// rebuildable reports whether an ignored path of a checkout can be made again.
func rebuildable(root, name string) bool {
	parts := strings.Split(strings.TrimSuffix(name, "/"), "/")
	for i, part := range parts {
		switch part {
		case ".local":
			return onlyLocalCaches(filepath.Join(root, filepath.Join(parts[:i+1]...)))
		case "node_modules", "dist", "bin", ".task", ".tool-cache", "coverage", ".DS_Store", "go.work", "go.work.sum":
			return true
		}
		if strings.HasSuffix(part, ".tsbuildinfo") && i == len(parts)-1 {
			return true
		}
	}
	joined := "/" + strings.Join(parts, "/") + "/"
	return strings.Contains(joined, "/build/bin/") ||
		strings.Contains(joined, "/packages/kit-docs/public/") ||
		strings.Contains(joined, "/packages/kit-docs/stories/generated/")
}

func onlyLocalCaches(dir string) bool {
	if info, err := os.Lstat(dir); err != nil || !info.IsDir() {
		return false
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, entry := range entries {
		switch entry.Name() {
		case "cache", "check-cache", "hostmod", "telemetry-tools":
		default:
			return false
		}
	}
	return true
}

func operationInProgress(gitDir string) bool {
	for _, name := range []string{"MERGE_HEAD", "rebase-merge", "rebase-apply", "CHERRY_PICK_HEAD", "REVERT_HEAD", "sequencer", "BISECT_LOG"} {
		if _, err := os.Lstat(filepath.Join(gitDir, name)); !errors.Is(err, fs.ErrNotExist) {
			return true
		}
	}
	return false
}

// lastGitUse is the newest of the last changes to HEAD and the index and the last
// entry of the HEAD log. It is zero when HEAD cannot be read.
func lastGitUse(gitDir string) time.Time {
	head, err := os.Stat(filepath.Join(gitDir, headFile))
	if err != nil {
		return time.Time{}
	}
	newest := head.ModTime()
	if index, indexErr := os.Stat(filepath.Join(gitDir, "index")); indexErr == nil && index.ModTime().After(newest) {
		newest = index.ModTime()
	}
	if logged := lastLogEntry(filepath.Join(gitDir, "logs", headFile)); logged.After(newest) {
		newest = logged
	}
	return newest
}

// lastLogEntry is the date of the last entry of a Git log. The modification time
// of the file does not show use: `git gc` rewrites the logs of every worktree. It
// is only the answer when the last entry has no readable date.
func lastLogEntry(path string) time.Time {
	info, err := os.Stat(path)
	if err != nil {
		return time.Time{}
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return info.ModTime()
	}
	log := strings.TrimRight(string(data), "\n")
	if log == "" {
		return time.Time{}
	}
	// An entry is "<old> <new> <name> <email> <seconds> <zone>", then a tab and a message.
	entry, _, _ := strings.Cut(log[strings.LastIndexByte(log, '\n')+1:], "\t")
	_, date, _ := strings.Cut(entry, "> ")
	seconds, _, _ := strings.Cut(date, " ")
	unix, err := strconv.ParseInt(seconds, 10, 64)
	if err != nil {
		return info.ModTime()
	}
	return time.Unix(unix, 0)
}

// measureCheckouts is the scan-time size of root, reused while root and the HEAD
// and index of its checkouts are unchanged.
func (env *Env) measureCheckouts(ctx context.Context, root string, checkouts ...string) (Usage, error) {
	paths := []string{root}
	for _, checkout := range checkouts {
		gitDir, _, err := gitDirs(checkout)
		if err != nil {
			return env.Sizes.Measure(ctx, root)
		}
		paths = append(paths, filepath.Join(gitDir, "HEAD"), filepath.Join(gitDir, "index"))
	}
	var fingerprint strings.Builder
	for _, path := range paths {
		info, err := os.Stat(path)
		if err != nil {
			return env.Sizes.Measure(ctx, root)
		}
		fmt.Fprintf(&fingerprint, "%d ", info.ModTime().UnixNano())
	}
	return env.Sizes.MeasureUnchanged(ctx, root, fingerprint.String(), env.Now)
}

func repositoryName(common string) string {
	if base := filepath.Base(common); base != gitDirName && base != bareDirName {
		return strings.TrimSuffix(base, gitDirName)
	}
	return filepath.Base(filepath.Dir(common))
}

type worktreesProvider struct{}

func newWorktrees() Provider { return worktreesProvider{} }

func (worktreesProvider) Area() Area {
	return Area{
		ID: worktreesAreaID, Title: "Worktrees", Symbol: "arrow.triangle.branch",
		Description: "Git worktrees of the Omniview repositories. Branches are always kept.",
	}
}

func (worktreesProvider) Scan(ctx context.Context, env *Env) ([]Item, error) {
	all, err := listWorktrees(ctx, env)
	if err != nil {
		return nil, err
	}
	trees := slices.DeleteFunc(all, func(tree worktree) bool { return tree.Main || tree.Managed })
	items := make([]Item, len(trees))
	verdicts := checkWorktrees(ctx, env, trees)
	var mutex sync.Mutex
	var failures []error
	done, total := 0, int64(0)
	checkEach(len(trees), func(i int) {
		tree, v := trees[i], verdicts[i]
		usage, measureErr := env.measureCheckouts(ctx, tree.Path, tree.Path)
		branch := tree.Branch
		if branch == "" {
			branch = "detached"
		}
		item := Item{
			ID: worktreesAreaID + ":" + tree.Path, Area: worktreesAreaID, Title: filepath.Base(tree.Path),
			Detail: repositoryName(tree.Repo) + " · " + branch, Path: tree.Path, Tier: v.tier(),
			Action: ActionRemoveWorktree, Bytes: usage.Bytes, Reclaimable: usage.Bytes, Files: usage.Files,
			LastUsed: v.lastUsed, Reasons: v.reasons, Hint: "",
		}
		if item.Tier == TierKeep {
			item.Action, item.Reclaimable = ActionNone, 0
		}
		items[i] = item
		mutex.Lock()
		defer mutex.Unlock()
		if measureErr != nil {
			failures = append(failures, fmt.Errorf("measure %s: %w", tree.Path, measureErr))
		}
		done++
		total += usage.Bytes
		if env.Progress != nil {
			env.Progress(Event{Phase: phaseScan, Area: worktreesAreaID, Done: done, Total: len(trees), Bytes: total, Message: ""})
		}
	})
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	return items, errors.Join(failures...)
}

func (worktreesProvider) Prune(ctx context.Context, env *Env, item Item) (int64, error) {
	// List only the repository of the item, which keeps a long prune quick.
	_, common, err := gitDirs(item.Path)
	if err == nil {
		common, err = filepath.EvalSymlinks(common)
	}
	if err != nil {
		return 0, errors.Join(ErrChanged, err)
	}
	repos, err := repositories(env)
	if err != nil {
		return 0, err
	}
	if !slices.Contains(repos, common) {
		return 0, ErrChanged
	}
	all, err := worktreesOf(ctx, []string{common})
	if err != nil {
		return 0, err
	}
	index := slices.IndexFunc(all, func(tree worktree) bool { return tree.Path == item.Path })
	if index < 0 || all[index].Main || all[index].Managed {
		return 0, ErrChanged
	}
	tree := all[index]
	usage, err := Measure(ctx, tree.Path)
	if err != nil {
		return 0, fmt.Errorf("measure %s: %w", tree.Path, err)
	}
	// The checks come last so that little time passes before the removal.
	v := checkWorktrees(ctx, env, all[index:index+1])[0]
	if err = ctx.Err(); err != nil {
		return 0, err
	}
	allowed := item.Tier == TierSafe && v.safe || item.Tier == TierReview && v.removable()
	if !allowed {
		return 0, ErrChanged
	}
	// One --force removes ignored files and still refuses a locked worktree.
	if _, err = worktreeGit(ctx, tree.Repo, "", "worktree", "remove", "--force", "--", tree.Path); err != nil {
		return 0, fmt.Errorf("remove the worktree: %w", err)
	}
	return usage.Bytes, nil
}
