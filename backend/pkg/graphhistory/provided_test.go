package graphhistory

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// graph-history: remove at publication
// withoutProvider clears the registration for one test and restores what it found.
func withoutProvider(t *testing.T) {
	t.Helper()
	provided.mu.Lock()
	previous := provided.open
	provided.open = nil
	provided.mu.Unlock()
	t.Cleanup(func() {
		provided.mu.Lock()
		provided.open = previous
		provided.mu.Unlock()
	})
}

// graph-history: remove at publication
// recordingBackend is a backend that has nothing but an Info.
type recordingBackend struct {
	Backend
}

func (r recordingBackend) Info(context.Context) (Info, error) {
	return Info{Available: true, Version: "recording", Usage: Usage{}, Horizons: nil, Settings: nil, Reason: ""}, nil
}

// graph-history: remove at publication
func TestOpenWithoutAProviderIsTheBackendThatIsNotInThisBuild(t *testing.T) {
	withoutProvider(t)
	ctx := context.Background()

	backend, err := Open(Config{Directory: nil, Options: Options{Now: nil}, Logger: nil})

	require.NoError(t, err)
	info, err := backend.Info(ctx)
	require.NoError(t, err)
	assert.False(t, info.Available)
	assert.Equal(t, ReasonNotInBuild, info.Reason)
	_, err = backend.History(ctx, HistoryQuery{Allow: []Population{{Environment: "e", Type: "t", Scope: ""}}})
	require.ErrorIs(t, err, ErrUnavailable)
	reason, said := ReasonOf(err)
	assert.True(t, said)
	assert.Equal(t, ReasonNotInBuild, reason)
	require.ErrorIs(t, backend.Update(Population{Environment: "e", Type: "t", Scope: ""}, nil, nil), ErrUnavailable, "the sink discards and says so")

	page, err := backend.ActionRuns(ctx, ActionRunsQuery{Node: Ref{Environment: "e", Type: "t", Name: "n"}, Allow: []Population{{Environment: "e", Type: "t"}}})
	require.ErrorIs(t, err, ErrUnavailable)
	assert.Empty(t, page.Runs)
	assert.Empty(t, page.Next)
	require.ErrorIs(t, backend.RecordActionRun(ctx, ActionRun{Environment: "e"}), ErrUnavailable)
}

// graph-history: remove at publication
func TestInBuildSaysWhetherAnOpenerWasProvided(t *testing.T) {
	withoutProvider(t)
	assert.False(t, InBuild(), "no opener: Open says the history is not in this build")

	Provide(func(Config) (Backend, error) { return recordingBackend{Backend: NewUnavailable(ReasonFile)}, nil })

	assert.True(t, InBuild())
	backend, err := Open(Config{Directory: nil, Options: Options{Now: nil}, Logger: nil})
	require.NoError(t, err)
	info, err := backend.Info(context.Background())
	require.NoError(t, err)
	assert.True(t, info.Available, "a provided opener is what Open serves")
}

// graph-history: remove at publication
func TestOpenGivesTheProvidedOpenerTheConfigurationAsItIs(t *testing.T) {
	withoutProvider(t)
	now := time.Date(2026, time.December, 7, 9, 0, 0, 0, time.UTC)
	var received Config
	Provide(func(config Config) (Backend, error) {
		received = config
		return recordingBackend{Backend: nil}, nil
	})

	backend, err := Open(Config{
		Directory: func() (string, error) { return "/state/graph-history", nil },
		Options:   Options{Now: func() time.Time { return now }},
		Logger:    nil,
	})

	require.NoError(t, err)
	info, err := backend.Info(context.Background())
	require.NoError(t, err)
	assert.True(t, info.Available, "a provided backend is the backend that is opened")
	assert.Equal(t, "recording", info.Version)
	directory, err := received.Directory()
	require.NoError(t, err)
	assert.Equal(t, "/state/graph-history", directory)
	assert.Equal(t, now, received.Options.Now())
}

// graph-history: remove at publication
func TestOpenWithAFailingProviderIsUnavailableForTheFileAndReturnsTheError(t *testing.T) {
	withoutProvider(t)
	refusal := errors.New("the file cannot be used")
	Provide(func(Config) (Backend, error) { return nil, refusal })

	backend, err := Open(Config{Directory: nil, Options: Options{Now: nil}, Logger: nil})

	require.ErrorIs(t, err, refusal, "the host logs the class of the error")
	require.NotNil(t, backend, "a failed open still gives the host a backend to answer with")
	info, infoErr := backend.Info(context.Background())
	require.NoError(t, infoErr)
	assert.False(t, info.Available)
	assert.Equal(t, ReasonFile, info.Reason)
}

// graph-history: remove at publication
func TestProvideRefusesNilAndASecondRegistration(t *testing.T) {
	withoutProvider(t)

	assert.PanicsWithValue(t, "graphhistory: Provide needs an opener", func() { Provide(nil) })
	Provide(func(Config) (Backend, error) { return NewUnavailable(ReasonFile), nil })
	assert.PanicsWithValue(t, "graphhistory: Provide called twice", func() {
		Provide(func(Config) (Backend, error) { return NewUnavailable(ReasonFile), nil })
	})
}
