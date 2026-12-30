package devdisk

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	channelTimeout = 10 * time.Second
	githubTimeout  = 30 * time.Second
	// pullsTimeout is longer because a first read takes many pages.
	pullsTimeout = 5 * time.Minute
	// commandWaitDelay is how long a canceled command may keep its pipes open.
	commandWaitDelay = 2 * time.Second

	evidenceReuse = 15 * time.Minute
	channelsURL   = "https://updates.omniview.dev/channels/index.json"
	channelSchema = "omniview-channel-index/v1"
	channelsLimit = 1 << 20
	// pullsOverlap covers a clock that differs from the GitHub clock.
	pullsOverlap = time.Hour
	pullsQuery   = `query($owner:String!,$name:String!,$endCursor:String){repository(owner:$owner,name:$name){` +
		`pullRequests(first:100,states:MERGED,orderBy:{field:UPDATED_AT,direction:DESC},after:$endCursor){` +
		`pageInfo{hasNextPage endCursor} nodes{number headRefName headRefOid mergedAt updatedAt mergeCommit{oid}}}}}`
)

// evidenceLocks holds one lock for each cache file.
var evidenceLocks sync.Map //nolint:gochecknoglobals // The locks must be shared by every caller in the process.

type mergedPull struct {
	Number      int       `json:"number"`
	HeadRefName string    `json:"headRefName"`
	HeadRefOid  string    `json:"headRefOid"`
	MergedAt    time.Time `json:"mergedAt"`
	UpdatedAt   time.Time `json:"updatedAt"`
	MergeCommit *struct {
		OID string `json:"oid"`
	} `json:"mergeCommit"`
}

// repoCache is the saved GitHub evidence of one repository.
type repoCache struct {
	// FetchedAt is when the pull requests were last read.
	FetchedAt time.Time `json:"fetchedAt"`
	// CheckedAt is the last attempt, so that a failure is not repeated at once.
	CheckedAt time.Time    `json:"checkedAt"`
	Pulls     []mergedPull `json:"pulls"`
	// Nightly is the commit of the remote nightly tag.
	Nightly string `json:"nightly,omitempty"`
	// Published maps a channel branch to the commit of its newest successful build.
	Published map[string]string `json:"published,omitempty"`
	// ReleasesRead is true when Nightly and Published have been read once.
	ReleasesRead bool `json:"releasesRead"`
}

type channelIndex struct {
	Schema   string `json:"schema"`
	Channels []struct {
		Channel        string `json:"channel"`
		Branch         string `json:"branch"`
		Status         string `json:"status"`
		DesktopVersion string `json:"desktopVersion"`
	} `json:"channels"`
}

type channelCache struct {
	CheckedAt time.Time    `json:"checkedAt"`
	Index     channelIndex `json:"index"`
}

// lockEvidence lets one caller at a time refresh a cache file, so that parallel
// checks share one request.
func lockEvidence(path string) func() {
	lock, _ := evidenceLocks.LoadOrStore(path, &sync.Mutex{})
	mutex := lock.(*sync.Mutex) //nolint:errcheck,forcetypeassert // Only this function stores values.
	mutex.Lock()
	return mutex.Unlock
}

func readCache(path string, value any) bool {
	data, err := os.ReadFile(path)
	return err == nil && json.Unmarshal(data, value) == nil
}

// activeChannels returns the branches of the active release channels. A new index
// replaces the saved one, so an archived channel stops counting.
func activeChannels(ctx context.Context, env *Env) []string {
	path := filepath.Join(env.StateDir, "channels.json")
	defer lockEvidence(path)()
	var saved channelCache
	if !readCache(path, &saved) {
		saved = channelCache{CheckedAt: time.Time{}, Index: channelIndex{}} //nolint:exhaustruct // An empty index.
	}
	if !env.Offline && env.Now.Sub(saved.CheckedAt) >= evidenceReuse {
		if index, err := fetchChannels(ctx); err == nil {
			saved.Index = index
		}
		if ctx.Err() == nil {
			saved.CheckedAt = env.Now
			// An unsaved cache only costs another request.
			_ = writeJSON(path, saved)
		}
	}
	if saved.Index.Schema != channelSchema {
		return nil
	}
	valid := regexp.MustCompile(`^feature/[a-z][a-z0-9-]*$`)
	var branches []string
	for _, channel := range saved.Index.Channels {
		if channel.Status == "active" && valid.MatchString(channel.Branch) && !slices.Contains(branches, channel.Branch) {
			branches = append(branches, channel.Branch)
		}
	}
	return branches
}

func fetchChannels(ctx context.Context) (channelIndex, error) {
	var index channelIndex
	ctx, cancel := context.WithTimeout(ctx, channelTimeout)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, channelsURL, http.NoBody)
	if err != nil {
		return index, err
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return index, fmt.Errorf("read the release channels: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return index, fmt.Errorf("read the release channels: status %d", response.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, channelsLimit+1))
	if err != nil {
		return index, fmt.Errorf("read the release channels: %w", err)
	}
	if len(data) > channelsLimit {
		return index, errors.New("read the release channels: the index is too large")
	}
	if err = json.Unmarshal(data, &index); err != nil {
		return index, fmt.Errorf("read the release channels: %w", err)
	}
	if index.Schema != channelSchema {
		return index, fmt.Errorf("read the release channels: unknown schema %q", index.Schema)
	}
	return index, nil
}

// githubSlug returns the owner and name of a github.com remote URL.
func githubSlug(remote string) (string, string, bool) {
	match := regexp.MustCompile(`^(?:https://(?:[^/@]*@)?github\.com/|git@github\.com:|ssh://git@github\.com/)([A-Za-z0-9_.-]+)/([A-Za-z0-9_.-]+?)(?:\.git)?/?$`).FindStringSubmatch(remote)
	if match == nil {
		return "", "", false
	}
	return match[1], match[2], true
}

// repoEvidence is what GitHub and the release channels say about one repository.
type repoEvidence struct {
	// squashed maps the head commit of each merged pull request to its merge commit.
	squashed map[string]string
	// channels are the active channel branches that the repository has.
	channels     []string
	nightly      string
	published    map[string]string
	releasesRead bool
}

// readRepoEvidence returns the saved evidence, refreshing it when it is old.
// Without evidence a field stays empty, which never makes an item safer.
func readRepoEvidence(ctx context.Context, env *Env, repo string, channels []string) repoEvidence {
	var evidence repoEvidence
	for _, branch := range channels {
		if _, err := worktreeGit(ctx, repo, "", "rev-parse", "--verify", "-q", originRefs+branch+"^{commit}"); err == nil {
			evidence.channels = append(evidence.channels, branch)
		}
	}
	remote, err := worktreeGit(ctx, repo, "", "config", "--get", "remote.origin.url")
	owner, name, ok := githubSlug(strings.TrimSpace(remote))
	if err != nil || !ok {
		// Only GitHub publishes builds, so local tags are the whole answer.
		evidence.releasesRead = true
		return evidence
	}
	path := filepath.Join(env.StateDir, "pulls-"+strings.ToLower(owner+"-"+name)+".json")
	defer lockEvidence(path)()
	var saved repoCache
	if !readCache(path, &saved) {
		saved = repoCache{
			FetchedAt: time.Time{}, CheckedAt: time.Time{}, Pulls: nil, Nightly: "", Published: nil, ReleasesRead: false,
		}
	}
	if !env.Offline && env.Now.Sub(saved.CheckedAt) >= evidenceReuse {
		refreshRepo(ctx, env, repo, owner, name, evidence.channels, &saved)
		if ctx.Err() == nil {
			saved.CheckedAt = env.Now
			// An unsaved cache only costs another request.
			_ = writeJSON(path, saved)
		}
	}
	evidence.nightly, evidence.published, evidence.releasesRead = saved.Nightly, saved.Published, saved.ReleasesRead
	evidence.squashed = make(map[string]string, len(saved.Pulls))
	for _, pull := range saved.Pulls {
		evidence.squashed[pull.HeadRefOid] = ""
		if pull.MergeCommit != nil {
			evidence.squashed[pull.HeadRefOid] = pull.MergeCommit.OID
		}
	}
	return evidence
}

// refreshRepo updates saved from the remote. What cannot be read stays as it was.
func refreshRepo(ctx context.Context, env *Env, repo, owner, name string, channels []string, saved *repoCache) {
	fetchRefs(ctx, repo, channels)
	if pulls, err := fetchPulls(ctx, owner, name, *saved); err == nil {
		saved.FetchedAt, saved.Pulls = env.Now, pulls
	}
	read := true
	if nightly, err := remoteNightly(ctx, repo); err == nil {
		saved.Nightly = nightly
	} else {
		read = false
	}
	if saved.Published == nil {
		saved.Published = map[string]string{}
	}
	for _, branch := range channels {
		head, err := publishedHead(ctx, owner, name, branch)
		if err != nil {
			read = false
			continue
		}
		saved.Published[branch] = head
	}
	saved.ReleasesRead = saved.ReleasesRead || read
}

// fetchRefs updates the remote refs that the ancestry questions use, and nothing
// else. A failure leaves older refs, which only hold fewer commits.
func fetchRefs(ctx context.Context, repo string, channels []string) {
	branches := slices.Clone(channels)
	if ref := defaultBranch(ctx, repo); ref != "" {
		if branch := strings.TrimPrefix(ref, originRefs); !slices.Contains(branches, branch) {
			branches = append(branches, branch)
		}
	}
	args := []string{
		"-c", "fetch.prune=false", "-c", "fetch.pruneTags=false", "-c", "gc.auto=0", "-c", "maintenance.auto=false",
		"fetch", "--quiet", "--no-tags", "--no-prune", "--no-write-fetch-head", "--no-recurse-submodules", "origin",
	}
	for _, branch := range branches {
		args = append(args, "+refs/heads/"+branch+":"+originRefs+branch)
	}
	args = append(args, "refs/tags/v*:refs/tags/v*")
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	_, _ = remoteGit(ctx, repo, args...)
}

// remoteNightly returns the commit of the nightly tag on the remote, or nothing
// when the remote has none. The local tag is never current.
func remoteNightly(ctx context.Context, repo string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	out, err := remoteGit(ctx, repo, "ls-remote", "origin", "refs/tags/nightly", "refs/tags/nightly^{}")
	if err != nil {
		return "", err
	}
	commit := ""
	for _, line := range strings.Split(out, "\n") {
		// The peeled line of an annotated tag names the commit.
		if oid, ref, ok := strings.Cut(line, "\t"); ok && (commit == "" || strings.HasSuffix(ref, "^{}")) {
			commit = oid
		}
	}
	return commit, nil
}

// publishedHead returns the commit of the newest successful channel build of
// branch, or nothing when there is none.
func publishedHead(ctx context.Context, owner, name, branch string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, githubTimeout)
	defer cancel()
	//nolint:gosec // The owner and name matched githubSlug; no shell is involved.
	cmd := exec.CommandContext(ctx, "gh", "api", "repos/"+owner+"/"+name+
		"/actions/workflows/feature-channel.yaml/runs?branch="+url.QueryEscape(branch)+"&status=success&per_page=1")
	cmd.WaitDelay = commandWaitDelay
	cmd.Stderr = io.Discard
	out, runErr := cmd.Output()
	var result struct {
		Status string `json:"status"`
		Runs   []struct {
			HeadSHA string `json:"head_sha"`
		} `json:"workflow_runs"`
	}
	if err := json.Unmarshal(out, &result); err != nil {
		return "", errors.Join(errors.New("read the channel builds"), runErr, err)
	}
	// gh prints the error body of a repository without this workflow.
	if result.Status == "404" {
		return "", nil
	}
	if runErr != nil {
		return "", fmt.Errorf("read the channel builds: %w", runErr)
	}
	if len(result.Runs) == 0 {
		return "", nil
	}
	return result.Runs[0].HeadSHA, nil
}

// fetchPulls reads pages, newest update first, until it reaches entries that the
// saved cache already has. It returns the saved and new entries together.
func fetchPulls(ctx context.Context, owner, name string, saved repoCache) ([]mergedPull, error) {
	ctx, cancel := context.WithTimeout(ctx, pullsTimeout)
	defer cancel()
	//nolint:gosec // The arguments are fixed or matched githubSlug; no shell is involved.
	cmd := exec.CommandContext(ctx, "gh", "api", "graphql", "--paginate",
		"-f", "owner="+owner, "-f", "name="+name, "-f", "query="+pullsQuery)
	cmd.WaitDelay = commandWaitDelay
	cmd.Stderr = io.Discard
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err = cmd.Start(); err != nil {
		return nil, err
	}
	known := make(map[int]bool, len(saved.Pulls))
	for _, pull := range saved.Pulls {
		known[pull.Number] = true
	}
	found := map[int]bool{}
	var pulls []mergedPull
	decoder := json.NewDecoder(out)
	stopped, complete := false, false
	for !stopped {
		var page struct {
			Data struct {
				Repository *struct {
					PullRequests struct {
						PageInfo struct {
							HasNextPage bool `json:"hasNextPage"`
						} `json:"pageInfo"`
						Nodes []mergedPull `json:"nodes"`
					} `json:"pullRequests"`
				} `json:"repository"`
			} `json:"data"`
		}
		if err = decoder.Decode(&page); err != nil || page.Data.Repository == nil {
			break
		}
		for _, pull := range page.Data.Repository.PullRequests.Nodes {
			if known[pull.Number] && pull.UpdatedAt.Before(saved.FetchedAt.Add(-pullsOverlap)) {
				stopped = true
			}
			found[pull.Number] = true
			pulls = append(pulls, pull)
		}
		complete = !page.Data.Repository.PullRequests.PageInfo.HasNextPage
	}
	// Unread output would block gh, and Wait with it.
	if !errors.Is(err, io.EOF) {
		cancel()
	}
	if stopped {
		_ = cmd.Wait()
	} else if waitErr := cmd.Wait(); waitErr != nil || !complete {
		return nil, errors.Join(errors.New("read the merged pull requests"), waitErr)
	}
	for _, pull := range saved.Pulls {
		if !found[pull.Number] {
			pulls = append(pulls, pull)
		}
	}
	return pulls, nil
}
