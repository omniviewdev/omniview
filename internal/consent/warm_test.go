//go:build !server && !mcp && ((darwin && !ios && cgo && !purego && !private_mac_apis) || (linux && !android && cgo && !purego) || windows)

package consent

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/access"
)

// The fake child speaks the child's pipe protocol without a window: the test
// executable, started with fakeChildArgument + mode + ":" + directory. Every
// child leaves <profile name>.started there, and <profile name>.served with the
// frame it took, so a test can tell which child served which prompt.
//
//	serve:     take one frame, approve it
//	freeze:    take one frame, then nothing more
//	show:      show it, approve it once a change raised the window
//	show-then-freeze, crash: show it, then hang, or lose the page
//	raise:     take one frame, approve it once its window is asked for
//	hold:      take one frame, then wait for EOF and leave without a proof
//	die:       leave at once
//	die-first: the first child ever started leaves at once; the others serve
const fakeChildArgument = "--test-consent-fake="

type servedFrame struct {
	Profile   string            `json:"profile"`
	Request   string            `json:"request"`
	Challenge string            `json:"challenge"`
	Anchor    *application.Rect `json:"anchor"`
	// Said is what the child can say under the title.
	Said string `json:"said"`
}

func runFakeChild(rest string) int {
	mode, dir, _ := strings.Cut(rest, ":")
	profile, err := childProfile()
	if err != nil || !pipe(os.Stdin) || !pipe(os.Stdout) {
		return exitFailure
	}
	name := filepath.Join(dir, filepath.Base(profile))
	if os.WriteFile(name+".started", nil, 0o600) != nil {
		return exitFailure
	}
	switch mode {
	case "die":
		return exitFailure
	case "die-first":
		if first, openErr := os.OpenFile(filepath.Join(dir, "first"), os.O_CREATE|os.O_EXCL, 0o600); openErr == nil {
			_ = first.Close()
			return exitFailure
		}
	}
	var frame promptFrame
	if readPacket(os.Stdin, maxPromptBytes, &frame) != nil || !frame.valid() {
		return exitFailure
	}
	served, marshalErr := json.Marshal(servedFrame{
		Profile: profile, Request: frame.Request.ID, Challenge: frame.Challenge, Anchor: frame.Anchor,
		Said: systemWords(&frame.Request),
	})
	if marshalErr != nil || os.WriteFile(name+".served", served, 0o600) != nil {
		return exitFailure
	}
	switch mode {
	case "freeze":
		select {}
	case "show-then-freeze", "show", "crash":
		_, _ = os.Stdout.Write(beat[:])
		if mode == "show-then-freeze" {
			select {}
		}
		if mode == "crash" {
			return 0
		}
		var change access.EndChange
		if readPacket(os.Stdin, maxPromptBytes, &change) != nil || !change.Raise || change.Title != "two" {
			return exitFailure
		}
	}
	if mode == "raise" {
		var asked [1]byte
		if n, _ := os.Stdin.Read(asked[:]); n != 1 || asked[0] != raise {
			return exitFailure
		}
		if isMeant, readErr := readRaise(os.Stdin, frame.Request.ID); readErr != nil || !isMeant {
			return exitFailure
		}
	}
	if mode == "hold" {
		_, _ = io.Copy(io.Discard, os.Stdin)
		return 0
	}
	approved := true
	proof, err := encodePayload(decisionProof{
		ID: frame.Request.ID, Answer: pageAnswer{Challenge: frame.Challenge, Approved: &approved},
	}, maxProofBytes)
	if err != nil || writePacket(os.Stdout, proof) != nil {
		return exitFailure
	}
	return 0
}

func fakePresenter(t *testing.T, mode string, frame func() (application.Rect, bool)) (*presenter, string) {
	t.Helper()
	dir := t.TempDir()
	p := newPresenter(fakeChildArgument+mode+":"+dir, frame)
	t.Cleanup(p.close)
	return p, dir
}

func (p *presenter) warmChild() *child {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.warm
}

func (p *presenter) warmFailures() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.failures
}

func askFor(t *testing.T, p *presenter, id string) (bool, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	return p.Approve(ctx, access.Confirmation{ID: id, Kind: "window", ArgumentsJSON: testArguments})
}

// The window shows a person's own question and an agent's, and nothing else. A question of any other kind, the automation's above all, which is its grant's to
// answer, is a no before any child is started or asked.
func TestPresenterShowsOnlyAPersonsQuestionAndAnAgents(t *testing.T) {
	for _, tc := range []struct {
		kind  string
		shown bool
	}{
		{"window", true}, {"agent", true},
		{"automation", false}, {"host", false}, {"plugin", false}, {"plugin-ui", false}, {"", false}, {"Window", false}, {"agent ", false}, {"window/automation", false},
	} {
		t.Run("kind "+tc.kind, func(t *testing.T) {
			p, dir := fakePresenter(t, "serve", nil)
			ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
			defer cancel()

			allowed, err := p.Approve(ctx, access.Confirmation{ID: "request", Kind: tc.kind, ArgumentsJSON: testArguments})

			started, globErr := filepath.Glob(filepath.Join(dir, "*.started"))
			require.NoError(t, globErr)
			if tc.shown {
				require.NoError(t, err)
				require.True(t, allowed)
				require.NotEmpty(t, started, "a child took the question")
				return
			}
			require.ErrorIs(t, err, errNotShown)
			require.False(t, allowed)
			require.Empty(t, started, "no child was started for a question the window never shows")
			require.Nil(t, p.warmChild())
		})
	}
}

func served(t *testing.T, dir string) map[string]servedFrame {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(dir, "*.served"))
	require.NoError(t, err)
	result := make(map[string]servedFrame, len(files))
	for _, file := range files {
		body, readErr := os.ReadFile(file)
		require.NoError(t, readErr)
		var frame servedFrame
		require.NoError(t, json.Unmarshal(body, &frame))
		result[filepath.Base(frame.Profile)] = frame
	}
	return result
}

func started(t *testing.T, dir string) int {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(dir, "*.started"))
	require.NoError(t, err)
	return len(files)
}

func requireGone(t *testing.T, c *child) {
	t.Helper()
	select {
	case <-c.done:
	default:
		t.Fatal("the child is still running")
	}
	_, err := os.Stat(c.profile)
	require.ErrorIs(t, err, os.ErrNotExist, "the child's profile must not outlive it")
}

func TestPromptGoesToTheWarmChildAndTheNextOneStarts(t *testing.T) {
	p, dir := fakePresenter(t, "serve", nil)
	p.replenish()
	warm := p.warmChild()
	require.NotNil(t, warm)

	allowed, err := askFor(t, p, "first")
	require.NoError(t, err)
	require.True(t, allowed)

	// The child that was already running took the prompt; none was started for it.
	frames := served(t, dir)
	require.Len(t, frames, 1)
	require.Equal(t, "first", frames[filepath.Base(warm.profile)].Request)
	requireGone(t, warm)

	// The replacement is up, unused, and a different process and profile.
	next := p.warmChild()
	require.NotNil(t, next)
	require.NotSame(t, warm, next)
	require.NotEqual(t, warm.profile, next.profile)
	require.False(t, next.exited())
	require.NoError(t, waitForFile(t.Context(), filepath.Join(dir, filepath.Base(next.profile)+".started")))

	allowed, err = askFor(t, p, "second")
	require.NoError(t, err)
	require.True(t, allowed)
	frames = served(t, dir)
	require.Len(t, frames, 2)
	require.Equal(t, "second", frames[filepath.Base(next.profile)].Request)
	requireGone(t, next)
}

func TestPromptStartsAChildWhenNoneIsWarm(t *testing.T) {
	p, dir := fakePresenter(t, "serve", nil)
	require.Nil(t, p.warmChild())

	allowed, err := askFor(t, p, "cold")
	require.NoError(t, err)
	require.True(t, allowed)

	require.Len(t, served(t, dir), 1)
	// Even a cold start leaves the next prompt a warm child.
	next := p.warmChild()
	require.NotNil(t, next)
	require.NoError(t, waitForFile(t.Context(), filepath.Join(dir, filepath.Base(next.profile)+".started")))
	require.NotContains(t, served(t, dir), filepath.Base(next.profile))
}

func TestPromptIsNotServedByAWarmChildThatIsGone(t *testing.T) {
	p, dir := fakePresenter(t, "serve", nil)
	gone := &child{profile: "", send: nil, output: nil, stop: func() {}, done: make(chan struct{}), waitErr: nil}
	close(gone.done)
	p.warm = gone

	allowed, err := askFor(t, p, "after-death")
	require.NoError(t, err)
	require.True(t, allowed)
	require.Len(t, served(t, dir), 1)
	require.NotSame(t, gone, p.warmChild())
	require.NotNil(t, p.warmChild())
}

func TestPromptIsRetriedOnANewChildWhenTheWarmOneCannotTakeIt(t *testing.T) {
	p, dir := fakePresenter(t, "serve", nil)
	// A warm child that is still running but whose pipe is closed: its reader
	// is gone, so it can never have seen a prompt.
	input, send, err := os.Pipe()
	require.NoError(t, err)
	require.NoError(t, input.Close())
	var once sync.Once
	done := make(chan struct{})
	deaf := &child{
		profile: "", send: send, output: new(proofBuffer), done: done, waitErr: nil,
		stop: func() { _ = send.Close(); once.Do(func() { close(done) }) },
	}
	p.warm = deaf

	allowed, err := askFor(t, p, "retry")
	require.NoError(t, err)
	require.True(t, allowed)

	require.True(t, deaf.exited(), "the child that could not take the prompt must be stopped")
	frames := served(t, dir)
	require.Len(t, frames, 1)
	for _, frame := range frames {
		require.Equal(t, "retry", frame.Request)
	}
}

func TestWarmChildThatDiesIdleIsReplaced(t *testing.T) {
	p, dir := fakePresenter(t, "die-first", nil)
	p.replenish()
	dead := p.warmChild()
	require.NotNil(t, dead)
	<-dead.done

	require.Eventually(t, func() bool {
		next := p.warmChild()
		return next != nil && next != dead
	}, time.Minute, 5*time.Millisecond)
	require.Equal(t, 1, p.warmFailures())

	allowed, err := askFor(t, p, "after-respawn")
	require.NoError(t, err)
	require.True(t, allowed)
	require.Len(t, served(t, dir), 1)
	// A completed prompt shows children can run here.
	require.Zero(t, p.warmFailures())
}

func TestWarmChildrenThatKeepDyingStopBeingStarted(t *testing.T) {
	p, dir := fakePresenter(t, "die", nil)
	p.replenish()
	require.Eventually(t, func() bool {
		return p.warmFailures() == warmFailureLimit && p.warmChild() == nil
	}, time.Minute, 5*time.Millisecond)
	require.Equal(t, warmFailureLimit, started(t, dir), "no child may be started after the limit")

	// The prompt still tries a child of its own, and fails closed with it.
	allowed, err := askFor(t, p, "no-display")
	require.ErrorIs(t, err, errUnavailable)
	require.False(t, allowed)
	require.Nil(t, p.warmChild())
	require.Equal(t, warmFailureLimit+1, started(t, dir))
}

func TestHostFrameReachesTheChildOnlyWhenThereIsOne(t *testing.T) {
	host := application.Rect{X: 40, Y: 60, Width: 900, Height: 700}
	visible := true
	p, dir := fakePresenter(t, "serve", func() (application.Rect, bool) { return host, visible })

	_, err := askFor(t, p, "anchored")
	require.NoError(t, err)
	visible = false
	_, err = askFor(t, p, "unanchored")
	require.NoError(t, err)

	byRequest := map[string]servedFrame{}
	for _, frame := range served(t, dir) {
		byRequest[frame.Request] = frame
	}
	require.Equal(t, &host, byRequest["anchored"].Anchor)
	require.Nil(t, byRequest["unanchored"].Anchor)
}

func TestTheWindowIsSentTheEnvironmentOfItsConnection(t *testing.T) {
	p, dir := fakePresenter(t, "serve", nil)
	p.connections = Connections{Tile: nil, Environment: func(connection access.ConnectionRef) *access.ConnectionEnvironment {
		return &access.ConnectionEnvironment{Word: connection.Connection, Production: nil, Doubt: ""}
	}}
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	allowed, err := p.Approve(ctx, access.Confirmation{ID: "one", Kind: "window", PluginID: "p", ConnectionID: "Production"})
	require.NoError(t, err)
	require.True(t, allowed)
	asked := served(t, dir)
	require.Len(t, asked, 1)
	for _, frame := range asked {
		require.Equal(t, "Production", frame.Said)
	}
}

func TestEachPromptGetsItsOwnChallenge(t *testing.T) {
	p, dir := fakePresenter(t, "serve", nil)
	_, err := askFor(t, p, "one")
	require.NoError(t, err)
	_, err = askFor(t, p, "two")
	require.NoError(t, err)
	challenges := map[string]bool{}
	for _, frame := range served(t, dir) {
		require.NotEmpty(t, frame.Challenge)
		challenges[frame.Challenge] = true
	}
	require.Len(t, challenges, 2)
}

func TestCancellingAPromptRevokesItsChildAndRemovesItsProfile(t *testing.T) {
	p, dir := fakePresenter(t, "hold", nil)
	p.replenish()
	warm := p.warmChild()
	require.NotNil(t, warm)

	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	result := make(chan error, 1)
	go func() {
		_, err := p.Approve(ctx, access.Confirmation{ID: "cancelled", Kind: "window", ArgumentsJSON: testArguments})
		result <- err
	}()
	// The child holds the prompt now. Only the parent can end it.
	require.NoError(t, waitForFile(t.Context(), filepath.Join(dir, filepath.Base(warm.profile)+".served")))
	cancel()
	require.ErrorIs(t, <-result, context.Canceled)
	requireGone(t, warm)
}

func TestHostShutdownEndsEveryChild(t *testing.T) {
	p, dir := fakePresenter(t, "hold", nil)
	p.replenish()
	warm := p.warmChild()
	require.NotNil(t, warm)

	result := make(chan error, 1)
	go func() {
		_, err := askFor(t, p, "in-flight")
		result <- err
	}()
	require.NoError(t, waitForFile(t.Context(), filepath.Join(dir, filepath.Base(warm.profile)+".served")))
	// The prompt started the next warm child.
	require.Eventually(t, func() bool { return p.warmChild() != nil && p.warmChild() != warm }, time.Minute, 5*time.Millisecond)
	next := p.warmChild()

	p.close()
	requireGone(t, warm)
	requireGone(t, next)
	err := <-result
	require.Error(t, err)
	require.NotErrorIs(t, err, context.Canceled, "shutdown is the host's, not the caller's cancel")

	allowed, err := askFor(t, p, "after-shutdown")
	require.ErrorIs(t, err, errUnavailable)
	require.False(t, allowed)
}

func askEnd(t *testing.T, web, system string, stopping bool, changes chan access.EndChange) (bool, map[string]servedFrame, error) {
	t.Helper()
	p, dir := fakePresenter(t, web, nil)
	if web != "show" {
		p.silenceLimit = 500 * time.Millisecond
	}
	systemDir := t.TempDir()
	if system != "" {
		p.system = fakeChildArgument + system + ":" + systemDir
	}
	p.connections = Connections{Tile: nil, Environment: func(connection access.ConnectionRef) *access.ConnectionEnvironment {
		return &access.ConnectionEnvironment{Word: connection.Connection, Production: nil, Doubt: ""}
	}}
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	begun := time.Now()
	allowed, err := p.ApproveEnd(ctx, access.Confirmation{ID: "end", Kind: "window", Title: "one", Stopping: stopping, PluginID: "p", ConnectionID: "Production"}, changes)
	require.Less(t, time.Since(begun), 30*time.Second)
	require.Len(t, served(t, dir), 1)
	for _, frame := range served(t, dir) {
		require.Equal(t, "Production", frame.Said)
	}
	return allowed, served(t, systemDir), err
}

func TestAnEndIsAskedInTheSystemsDialogWhereTheWindowShowsNothing(t *testing.T) {
	for _, web := range []string{"freeze", "show-then-freeze", "crash"} {
		t.Run(web, func(t *testing.T) {
			allowed, asked, err := askEnd(t, web, "serve", false, nil)
			require.NoError(t, err)
			require.True(t, allowed)
			require.Len(t, asked, 1)
			for _, frame := range asked {
				require.Equal(t, "Production", frame.Said, "as the window says it")
			}

			allowed, _, err = askEnd(t, web, "die", false, nil)
			require.Error(t, err, "nobody could be asked, which is no answer")
			require.False(t, allowed)
		})
	}
}

func TestAWaitThatLostItsWindowAsksNothing(t *testing.T) {
	_, asked, err := askEnd(t, "freeze", "serve", true, nil)
	require.Error(t, err)
	require.Empty(t, asked)
}

func TestAnOpenQuestionHearsWhatChanged(t *testing.T) {
	changes := make(chan access.EndChange, 1)
	changes <- access.EndChange{Raise: true, Title: "two", Operations: nil}
	allowed, asked, err := askEnd(t, "show", "die", false, changes)
	require.NoError(t, err)
	require.True(t, allowed)
	require.Empty(t, asked)
}

func TestTheOpenQuestionComesToTheFront(t *testing.T) {
	p, _ := fakePresenter(t, "raise", nil)
	front := func(question string) [2]bool {
		shown, another := p.Front(question)
		return [2]bool{shown, another}
	}
	require.Equal(t, [2]bool{false, false}, front("one"), "nothing is asked")
	answered := make(chan bool, 1)
	go func() {
		allowed, err := askFor(t, p, "one")
		answered <- allowed && err == nil
	}()
	require.Eventually(t, func() bool { return front("two") == [2]bool{false, true} }, time.Minute, time.Millisecond, "another one is open, and stays where it is")
	require.Equal(t, [2]bool{true, false}, front("one"))
	require.True(t, <-answered)
	require.Equal(t, [2]bool{false, false}, front("one"), "it is answered")
}

// A page of the app can ask for it without end: that would keep the keyboard from the person, and hold every answer back.
func TestAQuestionIsRaisedOnceInAWhile(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		read, write, err := os.Pipe()
		require.NoError(t, err)
		defer func() { _ = read.Close() }()
		p := &presenter{asking: &child{send: write}, question: "one"}
		for range 5 {
			shown, another := p.Front("one")
			require.True(t, shown)
			require.False(t, another)
		}
		time.Sleep(raiseEvery)
		shown, _ := p.Front("one")
		require.True(t, shown)
		require.NoError(t, write.Close())
		sent, err := io.ReadAll(read)
		require.NoError(t, err)
		require.Equal(t, string(raiseOf("one"))+string(raiseOf("one")), string(sent))
	})
}
