package plugin

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/log/logtest"
	sdkactivity "github.com/omniviewdev/plugin-sdk/pkg/activity"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	grpcplugin "github.com/omniviewdev/plugin-sdk/pkg/resource/v2/plugin"
)

// A provider error can reach the activity store or a host observation notice.
// Neither path may expose the provider's private error sentence.

const activityHostileSentence = "ACTIVITY-HOSTILE \x1b[31mlogin failed: password=hunter2 reading /Users/x/.kube/config\x1b[0m"

// restoredProviderFailure is what the SDK's client returns for a provider's typed error whose
// sentence is activityHostileSentence: a status with the class and the sentence, decoded.
func restoredProviderFailure(t *testing.T) error {
	t.Helper()
	wire, err := status.New(codes.NotFound, "resource operation failed").WithDetails(
		&errdetails.ErrorInfo{Reason: "NOT_FOUND", Domain: "omniview.resource.v2"},
		&errdetails.LocalizedMessage{Locale: "en", Message: activityHostileSentence},
	)
	require.NoError(t, err)
	return grpcplugin.ResourceDomainError(wire.Err())
}

func holdsActivityHostileText(text string) bool {
	for _, part := range []string{"ACTIVITY-HOSTILE", "hunter2", "/Users/x", "\x1b", `\u001b`} {
		if strings.Contains(text, part) {
			return true
		}
	}
	return false
}

func TestConfigureActivitiesRecordsNativeOutcomes(t *testing.T) {
	for _, tc := range []struct {
		name  string
		state string
		err   func(*testing.T) error
	}{
		{name: "complete", state: "succeeded"},
		{name: "provider error", state: "failed", err: restoredProviderFailure},
		{name: "gated error", state: "failed", err: func(t *testing.T) error {
			return apperror.ForResource(restoredProviderFailure(t), "req-1")
		}},
		{name: "observation lost", state: "unknown"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var providerErr error
			if tc.err != nil {
				providerErr = tc.err(t)
			}
			f := newWiredActivityAction(t, providerErr, nil)
			accepted, err := f.start(t)
			require.NoError(t, err)
			dispatch := activityTestReceive(t, f.dispatched)
			require.NoError(t, dispatch.err)
			require.Equal(t, wiredActivityArgument, dispatch.request.Input.String)
			require.Empty(t, dispatch.request.OperationID, "provider has no cancellation trait")

			var atDispatch struct {
				Records map[string]struct {
					Record sdkactivity.Record `json:"record"`
					Owner  string             `json:"owner"`
				} `json:"records"`
			}
			require.NoError(t, json.Unmarshal(dispatch.file, &atDispatch))
			require.Len(t, atDispatch.Records, 1, "one durable activity must precede dispatch")
			require.Contains(t, atDispatch.Records, accepted.ID)
			started := atDispatch.Records[accepted.ID]
			require.Equal(t, "native:alpha", started.Owner)
			require.Equal(t, sdkactivity.Source{PluginID: "alpha", ConnectionID: "connection"}, started.Record.Source)
			require.Empty(t, started.Record.FinishedAt)
			require.NotContains(t, string(dispatch.file), wiredActivityArgument)

			if tc.state == "unknown" {
				f.retire()
			} else {
				close(f.release)
			}
			finished := activityTestReceive(t, f.finished)
			require.Equal(t, accepted.ID, finished.ID)
			require.Equal(t, tc.state, finished.Task.State)
			require.Equal(t, started.Record.Presentation.Actions, finished.Presentation.Actions)
			require.Nil(t, finished.Data)
			if tc.state == "unknown" {
				require.Equal(t, "observation-lost", finished.Task.UnknownReason)
			}
			if tc.state == "failed" {
				require.Equal(t, apperror.ForResource(resourcev2.NewError("NOT_FOUND", ""), "").Detail, finished.Presentation.Details)
			}
			records := f.service.Snapshot().Records
			require.Len(t, records, 1)
			require.Equal(t, finished, records[0].Record)
			require.Nil(t, records[0].Actor, "native maintenance does not imply a user actor")
			file, err := f.root.ReadFile("activity-history.json")
			require.NoError(t, err)
			require.False(t, holdsActivityHostileText(string(file)), "activity retained private provider diagnostics")
			require.NotContains(t, string(file), wiredActivityArgument)
			require.NotContains(t, string(file), wiredActivityResult)
		})
	}
}

func TestConfiguredActivityDoesNotDispatchWhenBeginCannotPersist(t *testing.T) {
	f := newWiredActivityAction(t, nil, nil)
	// The activity store cannot replace a directory with its commit file.
	require.NoError(t, f.root.Remove("activity-history.json"))
	require.NoError(t, f.root.MkdirAll("activity-history.json", 0700))
	t.Cleanup(func() { require.NoError(t, f.root.Remove("activity-history.json")) })

	accepted, err := f.start(t)
	require.Error(t, err)
	require.Empty(t, accepted.ID)
	require.Empty(t, f.service.Snapshot().Records)
	require.Empty(t, f.dispatched)
}

type noticeEmitter chan string

func (e noticeEmitter) Emit(key string, data ...any) {
	encoded, err := json.Marshal(data)
	if err != nil {
		encoded = []byte(fmt.Sprintf("%v", data))
	}
	e <- key + " " + string(encoded)
}

func TestTheActivityObservationNoticeIsTheHostsFixedText(t *testing.T) {
	const fixed = "Activity updates could not be recorded. The remote action may still be running; do not retry it without checking its outcome."
	f := newWiredActivityAction(t, restoredProviderFailure(t), nil)
	emitter := make(noticeEmitter, 4)
	sink := &logtest.RecordingSink{}
	f.manager.emitter = emitter
	f.manager.logger = logging.New(logging.Config{Name: "activities", Backend: logging.NewSinkBackend(sink), Level: logging.NewLevelController(logging.LevelDebug)})

	accepted, err := f.start(t)
	require.NoError(t, err)
	dispatch := activityTestReceive(t, f.dispatched)
	require.NoError(t, dispatch.err)
	// Fail the terminal commit, not the initial task registration.
	require.NoError(t, f.root.Remove("activity-history.json"))
	require.NoError(t, f.root.MkdirAll("activity-history.json", 0700))
	t.Cleanup(func() { require.NoError(t, f.root.Remove("activity-history.json")) })
	close(f.release)

	event := activityTestReceive(t, emitter)
	require.Contains(t, event, "activity/observation-error")
	require.Contains(t, event, accepted.ID)
	require.Contains(t, event, fixed)
	require.False(t, holdsActivityHostileText(event))
	require.Len(t, f.service.Snapshot().Records, 1)
	require.Empty(t, f.finished, "a failed storage commit cannot publish a terminal state")

	var logged strings.Builder
	for _, record := range sink.Records() {
		logged.WriteString("\n" + record.Message)
		for _, field := range record.Fields {
			fmt.Fprintf(&logged, " %s=%v", field.Key, field.Value)
		}
	}
	require.Contains(t, logged.String(), "activity observation could not be recorded")
	require.False(t, holdsActivityHostileText(logged.String()), "the log holds the provider's sentence")
}
