package devdisk

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type gitFixture struct {
	t    *testing.T
	env  *Env
	host string
}

func newGitFixture(t *testing.T) gitFixture {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	// Keep the machine's Git configuration and global excludes out of the test.
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	state := filepath.Join(home, "state")
	f := gitFixture{t: t, host: filepath.Join(home, "Repos", "omniviewdev", "host"), env: &Env{
		Home: home, Now: time.Now().Add(1000 * time.Hour), Policy: DefaultPolicy(), Offline: true,
		StateDir: state, Busy: func(string) bool { return false }, Sizes: OpenSizeCache(state),
	}}
	origin := filepath.Join(home, "origin.git")
	f.git(home, "init", "-q", "--bare", "-b", "main", origin)
	f.git(home, "clone", "-q", origin, f.host)
	f.git(f.host, "checkout", "-q", "-b", "main")
	f.write(filepath.Join(f.host, ".gitignore"), "node_modules/\nsecret.env\n")
	f.write(filepath.Join(f.host, "tracked"), "one\n")
	f.commit(f.host, "base")
	f.git(f.host, "tag", "v1.0.0")
	f.git(f.host, "push", "-q", "origin", "main", "v1.0.0")
	f.git(f.host, "remote", "set-head", "origin", "main")
	return f
}

func (f gitFixture) git(dir string, args ...string) string {
	f.t.Helper()
	cmd := exec.Command("git", append([]string{
		"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.com",
		"-c", "commit.gpgsign=false", "-c", "tag.gpgsign=false",
	}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		f.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func (f gitFixture) write(path, content string) {
	f.t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		f.t.Fatal(err)
	}
}

func (f gitFixture) commit(dir, message string) string {
	f.t.Helper()
	f.git(dir, "add", "-A")
	f.git(dir, "commit", "-q", "--allow-empty", "-m", message)
	return f.git(dir, "rev-parse", "HEAD")
}

func (f gitFixture) worktree(name string) string {
	f.t.Helper()
	path := filepath.Join(f.env.Home, "trees", name)
	f.git(f.host, "worktree", "add", "-q", "-b", name, path, "main")
	return path
}

func (f gitFixture) scan() map[string]Item {
	f.t.Helper()
	items, err := newWorktrees().Scan(context.Background(), f.env)
	if err != nil {
		f.t.Fatal(err)
	}
	byName := map[string]Item{}
	for _, item := range items {
		byName[item.Title] = item
	}
	return byName
}

func failedCodes(item Item) string {
	var codes []string
	for _, reason := range item.Reasons {
		if !reason.OK {
			codes = append(codes, reason.Code)
		}
	}
	return strings.Join(codes, ",")
}

func TestWorktreeTiers(t *testing.T) {
	f := newGitFixture(t)

	merged := f.worktree("merged")
	f.write(filepath.Join(merged, "node_modules", "x"), "x")
	if err := os.Remove(filepath.Join(merged, "tracked")); err != nil {
		t.Fatal(err)
	}
	f.write(filepath.Join(f.worktree("dirty"), "tracked"), "two\n")
	f.write(filepath.Join(f.worktree("untracked"), "notes"), "x")
	f.write(filepath.Join(f.worktree("ignored"), "secret.env"), "x")
	f.git(f.host, "worktree", "lock", f.worktree("locked"))
	f.commit(f.worktree("unpushed"), "local only")
	busy := f.worktree("busy")
	f.env.Busy = func(path string) bool { return path == busy }

	unreleased := f.worktree("unreleased")
	f.commit(unreleased, "after the release")
	f.git(unreleased, "push", "-q", "origin", "HEAD:main")

	got := f.scan()
	want := map[string]struct {
		tier   Tier
		failed string
	}{
		"merged":     {TierSafe, ""},
		"dirty":      {TierKeep, "clean"},
		"untracked":  {TierKeep, "clean"},
		"ignored":    {TierReview, "ignored"},
		"locked":     {TierReview, "locked"},
		"unpushed":   {TierKeep, "merged,pushed,released"},
		"busy":       {TierReview, "in-use"},
		"unreleased": {TierReview, "released"},
	}
	for name, expected := range want {
		if item := got[name]; item.Tier != expected.tier || failedCodes(item) != expected.failed {
			t.Errorf("%s: tier %q failed %q, want %q %q", name, item.Tier, failedCodes(item), expected.tier, expected.failed)
		}
	}

	f.env.Now = time.Now()
	if item := f.scan()["merged"]; item.Tier == TierSafe {
		t.Error("a recently used worktree is safe")
	}
}

func TestGitMaintenanceIsNotUse(t *testing.T) {
	f := newGitFixture(t)
	tree := f.worktree("finished")
	gitDir := f.git(tree, "rev-parse", "--absolute-git-dir")
	f.env.Now = time.Now()
	old := f.env.Now.Add(-48 * time.Hour)
	log := filepath.Join(gitDir, "logs", "HEAD")
	zero := strings.Repeat("0", 40)
	f.write(log, fmt.Sprintf("%s %s T <t@example.com> %d +0000\tcheckout\n", zero, f.git(tree, "rev-parse", "HEAD"), old.Unix()))
	for _, name := range []string{"HEAD", "index", filepath.Join("logs", "HEAD")} {
		if err := os.Chtimes(filepath.Join(gitDir, name), old, old); err != nil {
			t.Fatal(err)
		}
	}

	f.git(f.host, "gc", "-q")
	if info, err := os.Stat(log); err != nil || !info.ModTime().After(old) {
		t.Fatalf("git gc did not rewrite the log: %v", err)
	}
	if item := f.scan()["finished"]; item.Tier != TierSafe {
		t.Errorf("after gc: tier %q failed %q, want safe", item.Tier, failedCodes(item))
	}

	// A soft reset writes only a log entry.
	f.git(tree, "reset", "-q", "--soft", "HEAD")
	if item := f.scan()["finished"]; failedCodes(item) != "idle" {
		t.Errorf("after a reset: failed %q, want idle", failedCodes(item))
	}
}

func TestWorktreeSquashMergeMatchesOnlyThePullRequestHead(t *testing.T) {
	f := newGitFixture(t)
	squashed, moved := f.worktree("squashed"), f.worktree("moved")
	f.write(filepath.Join(squashed, "feature"), "x")
	head := f.commit(squashed, "feature")
	f.git(squashed, "push", "-q", "origin", "squashed")
	f.git(moved, "merge", "-q", "--ff-only", "squashed")
	f.commit(moved, "more work")
	// This pull request was merged into the branch "base", which never reached main.
	stacked, base := f.worktree("stacked"), f.worktree("base")
	f.write(filepath.Join(stacked, "part"), "x")
	stackedHead := f.commit(stacked, "part")
	f.git(stacked, "push", "-q", "origin", "stacked")
	f.write(filepath.Join(base, "part"), "x")
	stackedMerge := f.commit(base, "part (#2)")

	f.write(filepath.Join(f.host, "feature"), "x")
	merge := f.commit(f.host, "feature (#1)")
	f.git(f.host, "tag", "v1.1.0")
	f.git(f.host, "push", "-q", "origin", "main")
	f.git(f.host, "remote", "set-url", "origin", "https://github.com/o/r.git")
	f.write(filepath.Join(f.env.StateDir, "pulls-o-r.json"),
		`{"pulls":[{"number":1,"headRefOid":"`+head+`","mergeCommit":{"oid":"`+merge+`"}},`+
			`{"number":2,"headRefOid":"`+stackedHead+`","mergeCommit":{"oid":"`+stackedMerge+`"}}]}`)

	got := f.scan()
	if item := got["squashed"]; item.Tier != TierSafe {
		t.Errorf("squashed: tier %q failed %q", item.Tier, failedCodes(item))
	}
	if item := got["stacked"]; item.Tier != TierReview || !strings.Contains(failedCodes(item), "merged") {
		t.Errorf("stacked: tier %q failed %q", item.Tier, failedCodes(item))
	}
	if item := got["moved"]; item.Tier != TierKeep {
		t.Errorf("moved: tier %q failed %q", item.Tier, failedCodes(item))
	}
}

func TestWorktreeWithInitializedSubmoduleIsKept(t *testing.T) {
	f := newGitFixture(t)
	library := filepath.Join(f.env.Home, "library")
	f.git(f.env.Home, "init", "-q", "-b", "main", library)
	f.commit(library, "library")
	f.git(f.host, "-c", "protocol.file.allow=always", "submodule", "add", "-q", library, "library")
	f.commit(f.host, "add the library")
	f.git(f.host, "tag", "v1.1.0")
	f.git(f.host, "push", "-q", "origin", "main", "v1.1.0")
	f.git(f.worktree("initialized"), "-c", "protocol.file.allow=always", "submodule", "update", "-q", "--init")

	if item := f.scan()["initialized"]; item.Tier != TierKeep || failedCodes(item) != "submodules" {
		t.Errorf("tier %q failed %q", item.Tier, failedCodes(item))
	}
}

func TestWorktreeChannelAndNightlyReleases(t *testing.T) {
	f := newGitFixture(t)
	branchOff := func(name string) (string, string) {
		path := f.worktree(name)
		f.write(filepath.Join(path, name), "x")
		head := f.commit(path, name)
		f.git(path, "push", "-q", "origin", name)
		return path, head
	}
	_, shippedHead := branchOff("shipped")
	_, lateHead := branchOff("late")
	_, stackedHead := branchOff("stacked")

	// Squash merges into the channel branch, in the order shipped, then late.
	f.git(f.host, "checkout", "-q", "-b", "feature/ui-next")
	f.write(filepath.Join(f.host, "shipped"), "x")
	published := f.commit(f.host, "shipped (#1)")
	f.write(filepath.Join(f.host, "late"), "x")
	late := f.commit(f.host, "late (#2)")
	f.git(f.host, "push", "-q", "origin", "feature/ui-next")
	f.git(f.host, "checkout", "-q", "-b", "feature/stack")
	stacked := f.commit(f.host, "stacked (#3)")
	f.git(f.host, "push", "-q", "origin", "feature/stack")

	f.git(f.host, "checkout", "-q", "main")
	nightly := f.worktree("nightly")
	nightlyHead := f.commit(nightly, "after the release")
	f.git(nightly, "push", "-q", "origin", "HEAD:main")
	f.git(f.host, "remote", "set-url", "origin", "https://github.com/o/r.git")

	pull := func(head, merge string) string {
		return `{"headRefOid":"` + head + `","mergeCommit":{"oid":"` + merge + `"}}`
	}
	f.write(filepath.Join(f.env.StateDir, "pulls-o-r.json"), `{"releasesRead":true,"nightly":"`+nightlyHead+
		`","published":{"feature/ui-next":"`+published+`"},"pulls":[`+
		pull(shippedHead, published)+","+pull(lateHead, late)+","+pull(stackedHead, stacked)+"]}")
	channel := func(status string) {
		f.write(filepath.Join(f.env.StateDir, "channels.json"), `{"index":{"schema":"omniview-channel-index/v1",`+
			`"channels":[{"branch":"feature/ui-next","status":"`+status+`"}]}}`)
	}
	check := func(got map[string]Item, name string, tier Tier, failed string) {
		t.Helper()
		if item := got[name]; item.Tier != tier || failedCodes(item) != failed {
			t.Errorf("%s: tier %q failed %q, want %q %q", name, item.Tier, failedCodes(item), tier, failed)
		}
	}

	channel("active")
	got := f.scan()
	check(got, "shipped", TierSafe, "")
	check(got, "late", TierReview, "released")
	check(got, "stacked", TierReview, "merged,released")
	check(got, "nightly", TierSafe, "")

	channel("archived")
	check(f.scan(), "shipped", TierReview, "merged,released")
}

func TestWorktreePruneChecksAgainAndKeepsTheBranch(t *testing.T) {
	f := newGitFixture(t)
	changed, removed := f.worktree("changed"), f.worktree("removed")
	items := f.scan()

	f.write(filepath.Join(changed, "late"), "x")
	if _, err := newWorktrees().Prune(context.Background(), f.env, items["changed"]); !errors.Is(err, ErrChanged) {
		t.Fatalf("prune of a changed worktree: %v", err)
	}
	if _, err := os.Stat(filepath.Join(changed, "late")); err != nil {
		t.Fatal(err)
	}
	if _, err := newWorktrees().Prune(context.Background(), f.env, items["removed"]); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(removed); !os.IsNotExist(err) {
		t.Fatalf("worktree still exists: %v", err)
	}
	f.git(f.host, "rev-parse", "--verify", "refs/heads/removed")
}
