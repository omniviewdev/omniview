package invocation

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestWhatWasConfirmedOutlivesItsWindowAndNothingElseDoes(t *testing.T) {
	realm, window := NewWindowRealm(nil), &realmWindow{id: 1}
	boundary := NewBoundary(nil)
	admit := func(ctx context.Context, object string) context.Context {
		admitted, err := boundary.Admit(ctx, "resource.Mutate", Target{Object: object})
		require.NoError(t, err)
		return admitted
	}
	call := realm.Context(realmWindowContext(window))
	until, done := context.WithCancel(t.Context())
	defer done()
	confirmed, ok := Confirm(admit(call, "one"), until, func(operation string, target Target) bool {
		return operation == "resource.Mutate" && target.Object != "another"
	})
	require.True(t, ok)
	require.NoError(t, WindowLifetime(confirmed).Err())
	unconfirmed := admit(call, "one")

	window.onClose(nil)

	require.NoError(t, Recheck(confirmed))
	require.NoError(t, Recheck(admit(confirmed, "two")))
	require.NoError(t, WindowLifetime(confirmed).Err())
	require.ErrorIs(t, Recheck(admit(confirmed, "another")), context.Canceled, "it was not confirmed")
	require.ErrorIs(t, WindowLifetime(admit(confirmed, "another")).Err(), context.Canceled)
	require.ErrorIs(t, Recheck(unconfirmed), context.Canceled, "its call was not told of a yes")
	require.Error(t, Recheck(NewScope(KindWindow).Context(confirmed)), "another caller")

	_, ok = Confirm(unconfirmed, until, func(string, Target) bool { return true })
	require.False(t, ok, "the yes went with its window")

	again, ok := Confirm(confirmed, t.Context(), func(string, Target) bool { return true })
	require.True(t, ok, "what was taken up can be handed on")
	require.NoError(t, Recheck(again))
	require.ErrorIs(t, Recheck(admit(again, "another")), context.Canceled, "and grows no wider")
	require.ErrorIs(t, Recheck(Unconfirmed(confirmed)), context.Canceled, "a question needs the window")

	done()
	require.ErrorIs(t, Recheck(confirmed), context.Canceled, "it is done")
}

func TestOnlyAWindowConfirms(t *testing.T) {
	window := &realmWindow{id: 1}
	call := NewWindowRealm(nil).Context(realmWindowContext(window))
	principal, _ := PrincipalOf(call)
	policy := NewBoundary(AuthorizeFunc(func(Principal, string, Target) error { return nil }))
	for name, scope := range map[string]*Scope{
		"a page of a plugin": ForPluginUI("acme", principal), "a plugin": ForPlugin("acme"), "an agent": ForAgent("session"),
	} {
		ctx, err := policy.Admit(scope.Context(t.Context()), "resource.Mutate", Target{Object: "one"})
		require.NoError(t, err)
		_, ok := Confirm(ctx, t.Context(), func(string, Target) bool { return true })
		require.False(t, ok, name)
	}
	_, ok := Confirm(t.Context(), t.Context(), func(string, Target) bool { return true })
	require.False(t, ok)
}
