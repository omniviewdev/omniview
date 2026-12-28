package resource

import (
	"context"
	"sync"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

type connectionKey struct{ plugin, connection string }

// signIns has one sign-in for each connection at a time: a stop and a start, with the question about what the stop ends.
type signIns struct {
	mu   sync.Mutex
	open map[connectionKey]*signIn
	// made counts the starts after a stop. Who heard before one that the login is refused heard it of the client that the stop ended.
	made map[connectionKey]uint64
	// calls are the starts that windows wait for, with what cancels each (CancelConnection).
	calls map[connectionKey]map[*context.CancelFunc]struct{}
}

// called registers a start that a window asks for. Its context is not cancelled when it ends: what the start made of it can live on.
func (a *signIns) called(ctx context.Context, key connectionKey) (context.Context, func()) {
	ctx, cancel := context.WithCancel(ctx)
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.calls == nil {
		a.calls = make(map[connectionKey]map[*context.CancelFunc]struct{})
	}
	if a.calls[key] == nil {
		a.calls[key] = make(map[*context.CancelFunc]struct{})
	}
	a.calls[key][&cancel] = struct{}{}
	return ctx, func() {
		a.mu.Lock()
		defer a.mu.Unlock()
		if delete(a.calls[key], &cancel); len(a.calls[key]) == 0 {
			delete(a.calls, key)
		}
	}
}

// takeBack ends the starts of the connection that did not begin yet, which counts as a no to the question that stands, and says whether there were any.
// agreed: a yes was given, and nothing is taken back: the start is made in any case.
//
//nolint:nonamedreturns // Two booleans need their names.
func (a *signIns) takeBack(key connectionKey) (took, agreed bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if run := a.open[key]; run != nil {
		if run.kept {
			return false, true
		}
		clear(run.waiting)
		run.cancel()
	}
	for cancel := range a.calls[key] {
		(*cancel)()
	}
	return len(a.calls[key]) > 0, false
}

// signIn is one of them. It is let go with the last window that waits for it, until the person said yes: from then on the start is made in any case.
type signIn struct {
	done   chan struct{}
	cancel context.CancelFunc
	// waiting are the calls of the windows that wait. After the yes the stop and the start are made for one of them: the first can be closed by then.
	waiting map[*context.Context]struct{}
	kept    bool

	status types.ConnectionStatus
	err    error
}

// startFresh starts a connection. A start joins the client that a started connection has, and that one keeps the login it was made with. So where the
// server refuses that login the connection is stopped first. The person is asked about what that ends, once, and a no leaves it all as it is.
// A login that is not done yet is ended as well where a person asked for it by name, which over says, and at any press after its start gave up: a
// start would only wait for the same login again.
func (s *ServiceWrapper) startFresh(ctx context.Context, pluginID string, connectionID string, over bool) (types.ConnectionStatus, error) {
	key := connectionKey{pluginID, connectionID}
	ctx, left := s.signIns.called(ctx, key)
	defer left()
	s.signIns.mu.Lock()
	made := s.signIns.made[key]
	s.signIns.mu.Unlock()
	// A connection that is not started says so without asking its server.
	status := types.ConnectionStatus{Connection: nil, Status: types.ConnectionStatusPending, Error: "", Details: ""}
	var err error
	// A check would wait for the login.
	ends := (over || startsByPress(ctx) && !s.Ctrl.StartRuns(pluginID, connectionID) && !s.Ctrl.ConnectionStarted(pluginID, connectionID)) && s.Ctrl.LoginPending(pluginID, connectionID)
	if !ends {
		status, err = s.Ctrl.CheckConnection(s.realmContext(ctx), pluginID, connectionID)
		ends = err == nil && status.Status == types.ConnectionStatusUnauthorized
		if ends && !startsByPress(ctx) {
			return status, nil
		}
	}
	if ctx.Err() != nil {
		return types.ConnectionStatus{}, apperror.ForResource(ctx.Err(), "") // A start that was taken back is not made.
	}
	if !ends {
		return s.Ctrl.StartConnection(s.realmContext(ctx), pluginID, connectionID)
	}
	s.signIns.mu.Lock()
	run := s.signIns.open[key]
	if run == nil && s.signIns.made[key] != made {
		s.signIns.mu.Unlock()
		return s.Ctrl.StartConnection(s.realmContext(ctx), pluginID, connectionID)
	}
	joins := run != nil
	if run == nil {
		asking, cancel := context.WithCancel(context.WithoutCancel(ctx))
		run = &signIn{done: make(chan struct{}), cancel: cancel, waiting: make(map[*context.Context]struct{}), kept: false, status: status, err: nil}
		if s.signIns.open == nil {
			s.signIns.open, s.signIns.made = make(map[connectionKey]*signIn), make(map[connectionKey]uint64)
		}
		s.signIns.open[key] = run
		go s.signIn(asking, key, run)
	}
	run.waiting[&ctx] = struct{}{}
	s.signIns.mu.Unlock()
	if joins && s.RaiseQuestion != nil {
		s.RaiseQuestion(pluginID, connectionID) // It can stand behind the window that asks now.
	}
	select {
	case <-run.done:
		return run.status, run.err
	case <-ctx.Done():
	}
	s.signIns.mu.Lock()
	defer s.signIns.mu.Unlock()
	if delete(run.waiting, &ctx); len(run.waiting) == 0 && !run.kept {
		run.cancel()
	}
	return types.ConnectionStatus{}, apperror.ForResource(ctx.Err(), "")
}

// signIn stops and starts a connection, unless the person keeps what the stop ends.
func (s *ServiceWrapper) signIn(ctx context.Context, key connectionKey, run *signIn) {
	defer run.cancel()
	stopped := false
	defer func() {
		s.signIns.mu.Lock()
		defer s.signIns.mu.Unlock()
		if !stopped {
			delete(s.signIns.open, key)
		}
		close(run.done)
	}()
	release := func() {}
	if s.PrepareRestart != nil {
		var err error
		if release, err = s.PrepareRestart(ctx, key.plugin, key.connection, "Sign in again", "sign in"); err != nil {
			if ctx.Err() != nil {
				run.err = apperror.ForResource(ctx.Err(), "") // Nobody said no: it was taken back.
			} else if apperror.ForResource(err, "").Code != apperror.CodeDeclined {
				run.err = err
			}
			return
		}
	}
	s.signIns.mu.Lock()
	for call := range run.waiting {
		ctx, run.kept = *call, true
		break
	}
	left := !run.kept
	s.signIns.mu.Unlock()
	if left {
		release()
		run.err = apperror.ForResource(context.Canceled, "")
		return
	}
	ctx = s.realmContext(context.WithoutCancel(ctx))
	if s.Ctrl.LoginPending(key.plugin, key.connection) {
		s.Ctrl.CancelStart(key.plugin, key.connection) // The stop would wait for the login that is to end.
	}
	defer s.Ctrl.ExpectStart(key.plugin, key.connection)()
	_, run.err = s.Ctrl.StopConnection(ctx, key.plugin, key.connection)
	release() // The start is none of what the yes was for: whoever ends it is asked about what came up since.
	if run.err != nil {
		return
	}
	stopped = true
	// Only its stop is shared: a Start over during the login that begins now ends that one too, and begins another.
	s.signIns.mu.Lock()
	s.signIns.made[key]++
	delete(s.signIns.open, key)
	s.signIns.mu.Unlock()
	run.status, run.err = s.Ctrl.StartConnection(ctx, key.plugin, key.connection)
}
