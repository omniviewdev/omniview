package plugin

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/credentialhost"
	"github.com/omniviewdev/omniview/internal/credentialstore"
	"github.com/omniviewdev/plugin-sdk/pkg/credential"
)

// A change that the store answers with credentialstore.ErrCommitIncomplete is in the store, and the store owes its last steps
// (ErrCredentialCommitIncomplete says what the host does with it). For each writer: the change is made once for whoever watches
// the credential and for a lease, the caller is told that the store owes its steps, and a repeat tells nobody again, or tells of
// another change, with a revision that is higher.

// incompleteScenario is a plugin with a credential that a subscriber watches, over a store that has each change it is given and
// answers it with ErrCommitIncomplete until finished is called.
type incompleteScenario struct {
	*lateScenario
	told <-chan credential.Replacement
	// made is the credential that Create made.
	made credentialhost.CredentialID
}

func newIncompleteScenario(t *testing.T) *incompleteScenario {
	t.Helper()
	s := &incompleteScenario{lateScenario: newLateScenario(t)}
	_, s.told, _ = s.f.watch(storedPluginA, s.id)
	owes := func(next func() error) error {
		if err := next(); err != nil {
			return err
		}
		return credentialstore.ErrCommitIncomplete
	}
	s.store.hooks(nil, func(_ credentialstore.Record, next func() error) error { return owes(next) })
	s.store.hookDelete(func(_ string, next func() error) error { return owes(next) })
	return s
}

// finished is the store having done its last steps: it answers the changes that it is given as it has them.
func (s *incompleteScenario) finished() {
	s.store.hooks(nil, nil)
	s.store.hookDelete(nil)
}

// requireToldOnce requires that the subscriber was told this, and nothing after it. A change is told before the call that makes it
// returns, so that nothing is waited for.
func (s *incompleteScenario) requireToldOnce(want credential.Replacement) {
	s.t.Helper()
	select {
	case got := <-s.told:
		require.Equal(s.t, want, got, "the subscriber is told of the change that the store made")
	default:
		require.FailNow(s.t, "the subscriber was not told of the change that the store made")
	}
	nothingToldYet(s.t, s.told, "the change is told once")
}

func TestAChangeTheStoreMadeAndDidNotFinishIsMadeOnceForWatchersAndLeasesAndTheCallerIsToldTheStoreOwesItsSteps(t *testing.T) {
	ctx := context.Background()
	active := func(revision uint64) *credential.Replacement {
		return new(credential.Replacement{Revision: revision, Status: credential.StatusActive})
	}
	for _, c := range []struct {
		name string
		// change makes the change, and requires what it made, which comes with the error.
		change func(s *incompleteScenario) error
		// told is what the subscriber is told of it, once; nil is nothing.
		told *credential.Replacement
		// agrees requires that a lease and the list say what the change made.
		agrees func(s *incompleteScenario)
		// repeat makes the change again once the store has done its steps (nil: it is not made again), answer is what that answers
		// (nil: nothing) and again what the subscriber is told of it (nil: nothing).
		repeat func(s *incompleteScenario) error
		answer error
		again  *credential.Replacement
	}{
		{
			name: "Create",
			change: func(s *incompleteScenario) error {
				id, err := s.f.stored.Create(ctx, storedPluginA, NewCredential{Type: tokenOf(storedPluginA), Label: "made", Material: tokenMaterial("secret-made")})
				require.NotEmpty(s.t, id, "the id of what was made comes with the error")
				s.made = id
				return err
			},
			agrees: func(s *incompleteScenario) {
				revision, text := s.f.leased(storedPluginA, s.made, "token")
				require.EqualValues(s.t, 1, revision)
				require.Equal(s.t, "secret-made", text)
				require.Equal(s.t, "made", s.f.info(storedPluginA, s.made).Label)
			},
		},
		{
			name: "Replace",
			change: func(s *incompleteScenario) error {
				revision, err := s.f.stored.Replace(ctx, storedPluginA, s.id, tokenMaterial("secret-two"))
				require.EqualValues(s.t, 2, revision, "the revision that was written comes with the error")
				return err
			},
			told: active(2),
			agrees: func(s *incompleteScenario) {
				revision, text := s.f.leased(storedPluginA, s.id, "token")
				require.EqualValues(s.t, 2, revision)
				require.Equal(s.t, "secret-two", text)
			},
			repeat: func(s *incompleteScenario) error {
				revision, err := s.f.stored.Replace(ctx, storedPluginA, s.id, tokenMaterial("secret-three"))
				require.EqualValues(s.t, 3, revision, "another change has a revision that is higher")
				return err
			},
			again: active(3),
		},
		{
			name:   "Rename",
			change: func(s *incompleteScenario) error { return s.f.stored.Rename(ctx, storedPluginA, s.id, "renamed") },
			agrees: func(s *incompleteScenario) {
				info := s.f.info(storedPluginA, s.id)
				require.Equal(s.t, "renamed", info.Label)
				require.EqualValues(s.t, 1, info.Revision, "a rename leaves the revision")
			},
			repeat: func(s *incompleteScenario) error { return s.f.stored.Rename(ctx, storedPluginA, s.id, "renamed") },
		},
		{
			name: "Reject",
			change: func(s *incompleteScenario) error {
				return s.f.stored.Reject(ctx, who(storedPluginA), s.id, s.handle, 1)
			},
			told: new(credential.Replacement{Revision: 2, Status: credential.StatusNeedsInteraction}),
			agrees: func(s *incompleteScenario) {
				_, err := s.f.lease(storedPluginA, s.id)
				require.ErrorIs(s.t, err, credentialhost.ErrSignInRequired)
				info := s.f.info(storedPluginA, s.id)
				require.Equal(s.t, CredentialNeedsAttention, info.Status)
				require.EqualValues(s.t, 2, info.Revision)
			},
			repeat: func(s *incompleteScenario) error {
				return s.f.stored.Reject(ctx, who(storedPluginA), s.id, s.handle, 1)
			},
		},
		{
			name:   "Delete",
			change: func(s *incompleteScenario) error { return s.f.stored.Delete(ctx, storedPluginA, s.id) },
			told:   new(credential.Replacement{Revision: 2, Status: credential.StatusUnbound}),
			agrees: func(s *incompleteScenario) {
				_, err := s.f.lease(storedPluginA, s.id)
				require.ErrorIs(s.t, err, credentialhost.ErrNotConfigured)
				infos, err := s.f.stored.List(ctx, storedPluginA)
				require.NoError(s.t, err)
				require.Empty(s.t, infos)
			},
			repeat: func(s *incompleteScenario) error { return s.f.stored.Delete(ctx, storedPluginA, s.id) },
			answer: ErrCredentialNotFound,
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := newIncompleteScenario(t)

			err := c.change(s)

			if c.told != nil {
				s.requireToldOnce(*c.told)
			} else {
				nothingToldYet(t, s.told, "the change says nothing to a watcher")
			}
			require.ErrorIs(t, err, ErrCredentialCommitIncomplete, "the caller is told that the store owes its last steps")
			require.NotErrorIs(t, err, ErrCredentialsUnavailable, "which is not that the change failed")
			c.agrees(s)

			s.finished()
			if c.repeat == nil {
				return
			}
			err = c.repeat(s)
			if c.answer == nil {
				require.NoError(t, err)
			} else {
				require.ErrorIs(t, err, c.answer)
			}
			if c.again != nil {
				s.requireToldOnce(*c.again)
			} else {
				nothingToldYet(t, s.told, "the repeat tells nobody again")
			}
		})
	}
}

func TestAChangeTheStoreMadeAndDidNotFinishIsMadeEvenWhenTheStoreCannotBeReadAfterIt(t *testing.T) {
	s := newLateScenario(t)
	_, told, _ := s.f.watch(storedPluginA, s.id)
	var written atomic.Bool
	s.store.hooks(func(_ string, next func() (credentialstore.Record, error)) (credentialstore.Record, error) {
		if written.Load() {
			return credentialstore.Record{}, credentialstore.ErrIO // The store cannot be read after the change.
		}
		return next()
	}, func(_ credentialstore.Record, next func() error) error {
		if err := next(); err != nil {
			return err
		}
		written.Store(true)
		return credentialstore.ErrCommitIncomplete
	})

	revision, err := s.f.stored.Replace(t.Context(), storedPluginA, s.id, tokenMaterial("secret-two"))

	select {
	case got := <-told:
		require.Equal(t, credential.Replacement{Revision: 2, Status: credential.StatusActive}, got)
	default:
		require.FailNow(t, "the subscriber was not told of the change that the store made")
	}
	nothingToldYet(t, told, "the change is told once")
	require.ErrorIs(t, err, ErrCredentialCommitIncomplete, "nothing needs to be read to know that the store has it")
	require.EqualValues(t, 2, revision)
	s.store.hooks(nil, nil)
	revision, text := s.f.leased(storedPluginA, s.id, "token")
	require.EqualValues(t, 2, revision)
	require.Equal(t, "secret-two", text)
}
