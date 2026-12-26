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
func (s *ServiceWrapper) startFresh(ctx context.Context, pluginID string, connectionID string) (types.ConnectionStatus, error) {
	key := connectionKey{pluginID, connectionID}
	s.signIns.mu.Lock()
	made := s.signIns.made[key]
	s.signIns.mu.Unlock()
	// A connection that is not started says so without asking its server.
	status, err := s.Ctrl.CheckConnection(s.realmContext(ctx), pluginID, connectionID)
	if err != nil || status.Status != types.ConnectionStatusUnauthorized {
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
	return types.ConnectionStatus{}, ctx.Err()
}

// signIn stops and starts a connection, unless the person keeps what the stop ends.
func (s *ServiceWrapper) signIn(ctx context.Context, key connectionKey, run *signIn) {
	defer run.cancel()
	stopped := false
	defer func() {
		s.signIns.mu.Lock()
		defer s.signIns.mu.Unlock()
		if stopped {
			s.signIns.made[key]++
		}
		delete(s.signIns.open, key)
		close(run.done)
	}()
	release := func() {}
	if s.PrepareRestart != nil {
		var err error
		if release, err = s.PrepareRestart(ctx, key.plugin, key.connection, "Sign in again", "sign in"); err != nil {
			if apperror.ForResource(err, "").Code != apperror.CodeDeclined {
				run.err = err
			}
			return
		}
	}
	defer release()
	s.signIns.mu.Lock()
	for call := range run.waiting {
		ctx, run.kept = *call, true
		break
	}
	left := !run.kept
	s.signIns.mu.Unlock()
	if left {
		run.err = context.Canceled
		return
	}
	ctx = s.realmContext(context.WithoutCancel(ctx))
	if _, run.err = s.Ctrl.StopConnection(ctx, key.plugin, key.connection); run.err != nil {
		return
	}
	stopped = true
	run.status, run.err = s.Ctrl.StartConnection(ctx, key.plugin, key.connection)
}
