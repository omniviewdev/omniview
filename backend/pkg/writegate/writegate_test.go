package writegate_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/writegate"
	"github.com/omniviewdev/omniview/backend/pkg/writegate/writegatetest"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

func TestAPassIsGoodForOneSendOnItsConnection(t *testing.T) {
	pass, err := writegate.New().Ask(t.Context(), "owner", "prod", writegate.Write)
	require.NoError(t, err)
	copied := pass
	require.Error(t, pass.Take("borrower", "prod"))
	require.Error(t, pass.Take("owner", "test"))
	require.NoError(t, pass.Take("owner", "prod"))
	require.Error(t, pass.Take("owner", "prod"), "a second send")
	require.Error(t, copied.Take("owner", "prod"), "a second send with a copy")
	require.Error(t, writegate.Pass{}.Take("", ""), "the zero value")
}

func TestOfManyWhoTakeOnePassOneSends(t *testing.T) {
	pass, err := writegate.New().Ask(t.Context(), "owner", "prod", writegate.Write)
	require.NoError(t, err)
	var sent atomic.Int32
	var senders sync.WaitGroup
	for range 32 {
		senders.Go(func() {
			if pass.Take("owner", "prod") == nil {
				sent.Add(1)
			}
		})
	}
	senders.Wait()
	require.EqualValues(t, 1, sent.Load())
}

func TestWhatCannotBeCheckedIsRefused(t *testing.T) {
	failing := writegate.New()
	failing.Use(writegate.PortFunc(func(context.Context, writegate.Ask) error { return errors.New("disk /private/x failed") }))
	var none *writegate.Gate
	for name, gate := range map[string]*writegate.Gate{"no gate": none, "no port": {}, "a port that fails": failing} {
		pass, err := gate.Ask(t.Context(), "owner", "prod", writegate.Session)
		require.Equal(t, "Omniview could not check whether this connection may be changed. Nothing was changed.", apperror.ForResource(err, "").Detail, name)
		require.Error(t, pass.Take("owner", "prod"), name)
	}
}

// A person reads the port's reason, however often the refusal is told on. A provider's own FORBIDDEN still shows the words of its class.
func TestARefusalKeepsItsWordsAndSaysThatNothingWasChanged(t *testing.T) {
	refusal := writegate.Refuse("prod-eu is read-only.")
	told := apperror.ForResource(apperror.ForResource(refusal, "one"), "two")
	require.Equal(t, "FORBIDDEN", told.Code)
	require.Equal(t, "prod-eu is read-only. Nothing was changed.", told.Detail)
	require.True(t, resourcev2.IsWriteRefused(refusal))
	require.Equal(t, "The operation is not permitted.", apperror.ForResource(resourcev2.NewError("FORBIDDEN", "secret"), "").Detail)
}

func requireNoPass(t *testing.T, pass writegate.Pass, err error, code, detail string) {
	t.Helper()
	told := apperror.ForResource(err, "")
	require.NotNil(t, told)
	require.Equal(t, code, told.Code)
	require.Equal(t, detail, told.Detail)
	require.True(t, resourcev2.IsWriteRefused(err), "no proof that nothing was written")
	require.Error(t, pass.Take("owner", "prod"))
}

// A port may answer yes after the caller gave up. Its yes is then for nobody.
func TestACallerThatGaveUpGetsNoPass(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	gate := writegate.New()
	gate.Use(writegate.PortFunc(func(context.Context, writegate.Ask) error { cancel(); return nil }))
	pass, err := gate.Ask(ctx, "owner", "prod", writegate.Write)
	requireNoPass(t, pass, err, "CANCELLED", writegatetest.Cancelled)
}

// The port ignores its context: the host waits neither for it nor longer than the caller.
func TestAPortThatHangsHoldsNoWrite(t *testing.T) {
	for _, givesUp := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if givesUp {
				time.AfterFunc(time.Second, cancel)
			}
			gate := writegate.New()
			gate.Use(writegate.PortFunc(func(context.Context, writegate.Ask) error { time.Sleep(3 * time.Hour); return nil }))
			start := time.Now()
			pass, err := gate.Ask(ctx, "owner", "prod", writegate.Write)
			if waited := time.Since(start); givesUp {
				require.Equal(t, time.Second, waited)
				requireNoPass(t, pass, err, "CANCELLED", writegatetest.Cancelled)
			} else {
				require.LessOrEqual(t, waited, 10*time.Second)
				requireNoPass(t, pass, err, "FORBIDDEN", "Omniview could not check whether this connection may be changed. Nothing was changed.")
			}
			time.Sleep(4 * time.Hour) // The port ends.
		})
	}
}

func TestAPortThatPanicsLetsNothingThrough(t *testing.T) {
	gate := writegate.New()
	gate.Use(writegate.PortFunc(func(context.Context, writegate.Ask) error { panic("private") }))
	require.NotPanics(t, func() {
		pass, err := gate.Ask(t.Context(), "owner", "prod", writegate.Write)
		requireNoPass(t, pass, err, "FORBIDDEN", "Omniview could not check whether this connection may be changed. Nothing was changed.")
	})
}

// A read passes whatever the port does: it needs no answer.
func TestAReadNeedsNoAnswerOfThePort(t *testing.T) {
	for name, port := range map[string]writegate.PortFunc{
		"fails":   func(context.Context, writegate.Ask) error { return errors.New("no store") },
		"panics":  func(context.Context, writegate.Ask) error { panic("private") },
		"refuses": func(context.Context, writegate.Ask) error { return writegate.Refuse("prod-eu is read-only.") },
	} {
		gate := writegate.New()
		gate.Use(port)
		pass, err := gate.Ask(t.Context(), "owner", "prod", writegate.Read)
		require.NoError(t, err, name)
		require.NoError(t, pass.Take("owner", "prod"), name)
	}
}

// What a port puts around its refusal is for its own log: no lane hands it on.
func TestWhatAPortSaysAroundItsRefusalGoesNowhere(t *testing.T) {
	gate := writegate.New()
	gate.Use(writegate.PortFunc(func(context.Context, writegate.Ask) error {
		return fmt.Errorf("read /private/store: %w", writegate.Refuse("prod-eu is read-only."))
	}))
	_, err := gate.Ask(t.Context(), "owner", "prod", writegate.Write)
	require.NotContains(t, err.Error(), "/private/store")
	require.True(t, apperror.IsNotSent(err))
	require.Equal(t, "prod-eu is read-only. Nothing was changed.", apperror.ForResource(err, "").Detail)
}

// A port can take a while: what the connection was resolved for may be gone by its answer.
func TestNoPassIsGivenForAConnectionThatChangedWhileThePortWasAsked(t *testing.T) {
	for name, changed := range map[string]struct {
		configured  any
		moved, told string
		code        string
	}{
		"moved":            {moved: "North now points at another cluster.", code: "RESET_REQUIRED", told: "North now points at another cluster. Nothing was changed."},
		"configured anew":  {configured: 1, code: "RESET_REQUIRED", told: "Connection configuration changed. Nothing was changed."},
		"moved, cancelled": {moved: "North now points at another cluster.", code: "RESET_REQUIRED", told: "North now points at another cluster. Nothing was changed."},
	} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var configured any
			var moved string
			gate := writegate.New()
			gate.Follow(func(string, string) (any, string) { return configured, moved })
			gate.Use(writegate.PortFunc(func(context.Context, writegate.Ask) error {
				configured, moved = changed.configured, changed.moved
				if name == "moved, cancelled" {
					cancel() // What ends the runs of a moved connection ends this one too.
				}
				return nil
			}))
			pass, err := gate.Ask(ctx, "plugin", "north", writegate.Write)
			require.Error(t, err)
			told := apperror.ForResource(err, "")
			require.Equal(t, changed.code, told.Code)
			require.Equal(t, changed.told, told.Detail)
			require.True(t, apperror.IsNotSent(err))
			require.Error(t, pass.Take("plugin", "north"))
		})
	}
}
