package exec

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/log/logtest"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
	sdkexec "github.com/omniviewdev/plugin-sdk/pkg/v1/exec"
)

// What a person is told when the launch of a shell fails after the provider made a process for it is decided by two things: the cause of the failure, and what the provider says of the process.
// The provider's own account of why it ended the shell replaces a loss (the call was cancelled, the process or the session is gone) and never a decision of the host, and a launch waits for that
// account only when the provider says the process is gone. These tests run the controller's launch against doubles that say exactly that, and read the launch's own error.

// aDebugLogger is a logger that keeps everything logged for the test to read.
func aDebugLogger(sink *logtest.RecordingSink) logging.Logger {
	return logging.New(logging.Config{Name: "test", Level: logging.NewLevelController(logging.LevelDebug), Backend: logging.NewSinkBackend(sink)})
}

// launchWaited says whether the launch said it waits for the provider's frames, as it does when it is told the process is gone and never otherwise.
func launchWaited(sink *logtest.RecordingSink) bool {
	for _, record := range sink.Records() {
		if strings.Contains(record.Message, "waiting for the provider to say why a shell ended") {
			return true
		}
	}
	return false
}

// aRefusalFrame is the final error of a process whose command the runtime refused, as the SDK sends it: the provider's title and suggestion, and its diagnostic as bytes.
func aRefusalFrame(process string) sdkexec.StreamOutput {
	return sdkexec.StreamOutput{
		SessionID: process, Target: sdkexec.StreamTargetStdErr, Signal: sdkexec.StreamSignalError, Data: []byte("exec session failed"),
		Error: &sdkexec.StreamError{Title: refusedTitle, Suggestion: refusedSuggestion},
	}
}

// requireNoReason says the launch's error holds nothing of why the provider ended the shell.
func requireNoReason(t *testing.T, err error) {
	t.Helper()
	require.Error(t, err)
	var app *apperror.AppError
	if errors.As(err, &app) {
		require.NotEqual(t, apperror.TypeSessionFailed, app.Type, "the provider's reason is not the answer")
	}
	require.NotContains(t, err.Error(), refusedTitle)
	require.NotContains(t, err.Error(), refusedSuggestion)
}

// launchError is the error of a launch on the fake provider that is expected to fail.
func (s *shellTest) launchError() error {
	s.t.Helper()
	attachment, err := s.w.CreateResourceShell(s.ctx, endedFixturePlugin, s.encoded(map[string]string{"target": "a"}))
	require.Nil(s.t, attachment)
	require.Error(s.t, err)
	return err
}

// theProviderIs replaces the provider the launch finds for the plugin.
func (s *shellTest) theProviderIs(provider Provider) {
	s.t.Helper()
	s.ctrl.mu.Lock()
	defer s.ctrl.mu.Unlock()
	s.ctrl.clients[endedFixturePlugin] = provider
}

// aProviderThatCannotMakeTheProcess fails the create call as it is told to.
type aProviderThatCannotMakeTheProcess struct {
	*shellTestProvider
	failure error
}

func (p aProviderThatCannotMakeTheProcess) CreateSession(*sdktypes.PluginContext, sdkexec.SessionOptions) (*sdkexec.Session, error) {
	return nil, p.failure
}

// aProviderThatLostTheProcess answers the attach as the SDK does for a process it no longer has: the session is not found.
type aProviderThatLostTheProcess struct{ *shellTestProvider }

func (aProviderThatLostTheProcess) AttachSession(_ *sdktypes.PluginContext, id string) (*sdkexec.Session, []byte, error) {
	return nil, nil, sdkexec.NewSessionNotFoundError(id)
}

// aProviderOfASilentShell attaches to a process that has written nothing: its attach replays nothing.
type aProviderOfASilentShell struct{ *shellTestProvider }

func (p aProviderOfASilentShell) AttachSession(pc *sdktypes.PluginContext, id string) (*sdkexec.Session, []byte, error) {
	session, _, err := p.shellTestProvider.AttachSession(pc, id)
	return session, nil, err
}

// The refusal can reach the host while the provider's call that made the process is still in flight: the frames end the shell, and that cancels the call. A provider in the host's process answers
// the context's error, one across gRPC the status Canceled; the person is told why the provider ended the shell, and not that a call was cancelled.
func TestAShellTheRefusalFramesCancelWhileTheProviderMakesItSaysWhy(t *testing.T) {
	for _, tc := range []struct {
		name      string
		cancelled error
	}{
		{"a provider in the host's process answers the context's error", context.Canceled},
		{"a provider across gRPC answers the status Canceled", status.Error(codes.Canceled, "context canceled")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := newManagerShell(t, managerOptions{failure: refusal(refusedTitle, refusedSuggestion)})
			m.inFlight = tc.cancelled
			m.afterCreate = func(string) { m.refuse() }
			attachment, err := m.create()
			require.Nil(t, attachment)
			requireRefusedWith(t, err, refusedTitle, refusedSuggestion)
			m.ctrl.mu.RLock()
			defer m.ctrl.mu.RUnlock()
			require.Empty(t, m.ctrl.resourceShells, "a shell that did not start is not kept")
		})
	}
}

// A create that fails in the provider's own words, with nothing said of the process, is answered in them: the host adds no sentence of its own.
func TestACreateThatTheProviderFailsInItsOwnWordsIsAnsweredInThem(t *testing.T) {
	for _, failure := range []error{
		resourcev2.NewError("FORBIDDEN", "The command is not permitted."),
		status.Error(codes.Unavailable, "the plugin is restarting"),
	} {
		t.Run(failure.Error(), func(t *testing.T) {
			s := newShellTest(t)
			s.theProviderIs(aProviderThatCannotMakeTheProcess{shellTestProvider: s.p, failure: failure})
			require.Equal(t, failure, s.launchError())
		})
	}
}

// A launch waits for the provider's frames only when the provider says the process is gone. A row that is gone is another answer: the provider's Get of the row, which the witness asks again after the
// attach, says NOT_FOUND while the process lives. The launch answers that at once, and closes the process.
func TestALaunchDoesNotWaitForFramesWhenTheRowIsGoneAndTheProcessIsNot(t *testing.T) {
	sink := &logtest.RecordingSink{}
	s := newShellTest(t)
	s.theProviderIs(aProviderOfASilentShell{s.p}) // a shell that wrote nothing: only the cause of the failure can keep the launch from waiting
	s.ctrl.logger = aDebugLogger(sink)
	s.ctrl.shellEndWait = time.Millisecond // a launch that waits anyway says so in the log; what it answers does not depend on the time
	rowGone := resourcev2.NewError("NOT_FOUND", "The object is gone.")
	s.p.attachHook = func(*sdkexec.Session) { s.r.rootError = rowGone }
	require.Equal(t, rowGone, s.launchError())
	require.False(t, launchWaited(sink), "the process is alive: no frames are coming")
	require.Equal(t, []string{s.p.opts.ID}, s.p.closes, "the live process of a launch that failed is closed")
}

// A provider that says at the attach that it has no such process says the process is gone: the launch waits for the frames in which the provider says why, and then says it.
func TestALaunchWaitsForTheFramesWhenTheProviderSaysAtTheAttachThatTheProcessIsGone(t *testing.T) {
	sink := &logtest.RecordingSink{}
	s := newShellTest(t)
	s.ctrl.logger = aDebugLogger(sink)
	s.ctrl.shellEndWait = time.Hour // only the frames, or the end of the call, end the wait
	s.theProviderIs(aProviderThatLostTheProcess{s.p})
	request := s.encoded(map[string]string{"target": "a"})
	type launched struct {
		attachment *ResourceShellAttachment
		err        error
	}
	answered := make(chan launched, 1)
	go func() {
		attachment, err := s.w.CreateResourceShell(s.ctx, endedFixturePlugin, request)
		answered <- launched{attachment, err}
	}()
	require.Eventually(t, func() bool { return launchWaited(sink) }, 10*time.Second, time.Millisecond, "the launch waits for the provider's frames, and says that it does")
	s.frame(endedFixturePlugin, aRefusalFrame(s.p.opts.ID))
	got := <-answered
	require.Nil(t, got.attachment)
	requireRefusedWith(t, got.err, refusedTitle, refusedSuggestion)
}

// The provider's account of why it ended a shell replaces only what the loss of the shell did to the launch: the cancellation of its call, the process or the session being gone. It never replaces a decision
// of the host (the person may no longer run a shell, the launch row was retired): provider text is no reason for a refusal that is not the provider's.
func TestAProvidersReasonReplacesTheLossOfTheShellAndNeverADecisionOfTheHost(t *testing.T) {
	for _, tc := range []struct {
		name  string
		cause error
		// refused is whether the person reads the provider's reason; if not, the cause itself.
		refused bool
	}{
		{"the person may no longer run a shell", resourcev2.NewError("FORBIDDEN", "Exec not permitted."), false},
		{"the launch row was retired", resourcev2.NewError("RESET_REQUIRED", "Launch row retired."), false},
		{"the call was cancelled", context.Canceled, true},
		{"the call was cancelled, across gRPC", status.Error(codes.Canceled, "context canceled"), true},
		{"the call timed out", context.DeadlineExceeded, true},
		{"the call timed out, across gRPC", status.Error(codes.DeadlineExceeded, "context deadline exceeded"), true},
		{"the provider has no such session", sdkexec.NewSessionNotFoundError("process"), true},
		{"the host has no such session", apperror.SessionNotFound(""), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newShellTest(t)
			s.theProviderIs(aProviderOfASilentShell{s.p}) // the shell wrote nothing, so the provider's frames can say why it ended
			s.p.attachHook = func(*sdkexec.Session) {
				s.frame(endedFixturePlugin, aRefusalFrame(s.p.session.ID)) // the provider's frames are in when the witness is asked again after the attach
				s.r.rootError = tc.cause
			}
			err := s.launchError()
			if tc.refused {
				requireRefusedWith(t, err, refusedTitle, refusedSuggestion)
				return
			}
			require.Equal(t, tc.cause, err)
			requireNoReason(t, err)
		})
	}
}

// A shell that wrote something before the provider said the process is gone is no shell that did not start, and no frame will say why it did not: the launch has nothing to wait for.
func TestALaunchDoesNotWaitForFramesOfAShellThatAlreadyWrote(t *testing.T) {
	sink := &logtest.RecordingSink{}
	s := newShellTest(t) // the attach replays what the process wrote
	s.ctrl.logger = aDebugLogger(sink)
	s.ctrl.shellEndWait = time.Millisecond // a launch that waits anyway says so in the log; what it answers does not depend on the time
	// The process ends at once: the attach still gives its retained output, and GetSession no longer has it.
	s.p.attachHook = func(*sdkexec.Session) { s.p.session = sdkexec.Session{} }
	requireSessionNotFound(t, s.launchError(), "")
	require.False(t, launchWaited(sink), "the shell wrote: it did not fail to start, and nothing says why it ended")
}

// The host has seen what a shell wrote only when it has the replay of the attach. An error frame that comes before that is not the account of a shell that never wrote: the replay says it did.
func TestAShellThatWroteBeforeTheProviderEndedItIsNotSaidToHaveFailedToStart(t *testing.T) {
	s := newShellTest(t) // the attach replays what the process wrote
	s.p.attachHook = func(*sdkexec.Session) {
		s.frame(endedFixturePlugin, aRefusalFrame(s.p.session.ID)) // the frames reach the host while the replay is on its way back to it
	}
	requireNoReason(t, s.launchError())
}
