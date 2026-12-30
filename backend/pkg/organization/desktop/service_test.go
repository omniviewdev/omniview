package desktop_test

import (
	"context"
	"encoding/json"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/organization"
	"github.com/omniviewdev/omniview/backend/pkg/organization/desktop"
	logging "github.com/omniviewdev/plugin-sdk/log"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

type windows struct{ kind invocation.Kind }

func (w windows) AdmitCaller(context.Context) (invocation.WindowIdentity, *invocation.Scope, error) {
	var identity invocation.WindowIdentity
	return identity, invocation.NewScope(w.kind), nil
}

func TestAWindowSaysWhatWasOpened(t *testing.T) {
	service, err := organization.Open(organization.Options{Dir: t.TempDir(), Channel: "stable", Logger: logging.NewNop()})
	require.NoError(t, err)
	t.Cleanup(service.Close)
	service.Listed("acme", []organization.Listed{{Connection: "a", Name: "a"}, {Connection: "b", Name: "b"}})

	require.NoError(t, desktop.New(service, windows{invocation.KindWindow}).Opened(t.Context(), "acme", "b"))
	assert.Equal(t, "b", service.Home().Apps[0].Last)
	require.NoError(t, desktop.New(service, windows{invocation.KindWindow}).Confirm(t.Context(), 1))

	service.Lay("acme", organization.Rows{Favourites: []string{"old"}}, nil)
	require.Equal(t, 1, service.Home().Favourites.Unlisted)
	require.NoError(t, desktop.New(service, windows{invocation.KindWindow}).PutAway(t.Context(), "acme", "old", true))
	assert.Zero(t, service.Home().Favourites.Unlisted)

	err = desktop.New(service, windows{invocation.KindWindow}).PutAway(t.Context(), "acme", "b", true)
	assert.Equal(t, "CONFLICT", resourcev2.ErrorCode(err), "one that is listed stays, and the window is told")

	require.NoError(t, desktop.New(service, windows{invocation.KindWindow}).SetLook(t.Context(), organization.Look{By: organization.ByFolder}))
	assert.Equal(t, organization.ByFolder, service.Home().By)
	assert.Equal(t, "INVALID_REQUEST", resourcev2.ErrorCode(desktop.New(service, windows{invocation.KindWindow}).SetLook(t.Context(), organization.Look{By: "x"})))

	for _, kind := range []invocation.Kind{invocation.KindAgent, invocation.KindPlugin} {
		assert.Equal(t, "FORBIDDEN", resourcev2.ErrorCode(desktop.New(service, windows{kind}).SetLook(t.Context(), organization.Look{By: organization.ByApp})), kind)
		err = desktop.New(service, windows{kind}).Opened(t.Context(), "acme", "a")
		assert.Equal(t, "FORBIDDEN", resourcev2.ErrorCode(err), kind)
		assert.Equal(t, "FORBIDDEN", resourcev2.ErrorCode(desktop.New(service, windows{kind}).PutAway(t.Context(), "acme", "old", false)), kind)
	}
	assert.Equal(t, "b", service.Home().Apps[0].Last)
	assert.Equal(t, "UNAVAILABLE", resourcev2.ErrorCode(desktop.New(nil, windows{invocation.KindWindow}).Opened(t.Context(), "acme", "a")))
}

func started(t *testing.T, dir string) *organization.Service {
	t.Helper()
	service, err := organization.Open(organization.Options{Dir: dir, Channel: "stable", Logger: logging.NewNop(), Keepers: []string{"keeper"}})
	require.NoError(t, err)
	t.Cleanup(service.Close)
	service.Listed("acme", []organization.Listed{{Connection: "a", Name: "a"}})
	return service
}

// asked is a change as Wails decodes it from the page.
func asked(t *testing.T, raw string) organization.Change {
	t.Helper()
	var change organization.Change
	require.NoError(t, json.Unmarshal([]byte(raw), &change))
	return change
}

func TestAWindowChangesACardAndTakesItBack(t *testing.T) {
	ctx, window := t.Context(), desktop.New(started(t, t.TempDir()), windows{invocation.KindWindow})
	done, err := window.Change(ctx, asked(t, `{"operation":"one","seen":0,"steps":[{"do":"set","at":"acme/a","field":"owner","value":"Ann","was":0},{"do":"addTag","at":"acme/a","value":"x"}]}`))
	require.NoError(t, err)
	card, err := window.Card(ctx, "acme", "a")
	require.NoError(t, err)
	assert.Equal(t, "Ann", card.Owner.Value)
	assert.Equal(t, organization.Actor("person"), card.Owner.By, "the host says who it was")

	told, err := window.Change(ctx, asked(t, `{"operation":"two","seen":0,"steps":[{"do":"set","at":"acme/a","field":"owner","value":"Bob","was":0}]}`))
	require.NoError(t, err)
	require.Len(t, told.Conflicts, 1)
	raw, err := json.Marshal(told)
	require.NoError(t, err)
	assert.Contains(t, string(raw), `"value":"Ann"`)

	_, err = window.Undo(ctx, "three", done.Revision)
	require.NoError(t, err)
	card, err = window.Card(ctx, "acme", "a")
	require.NoError(t, err)
	assert.False(t, card.Owner.Set)
	assert.Empty(t, card.Tags)
}

func TestARefusalOfAChangeIsASentence(t *testing.T) {
	window := desktop.New(started(t, t.TempDir()), windows{invocation.KindWindow})
	for step, sentence := range map[string]string{
		`{"do":"putLink","at":"acme/a","value":{"title":"x","address":"javascript:alert(1)"}}`: "A link needs an http or https address.",
		`{"do":"putLink","at":"acme/a","value":{"title":"x","address":"file:///etc/passwd"}}`:  "A link needs an http or https address.",
		`{"do":"addTag","at":"keeper/a","value":"x"}`:                                          "keeper keeps",
	} {
		_, err := window.Change(t.Context(), asked(t, `{"operation":"one","seen":0,"steps":[`+step+`]}`))
		require.ErrorContains(t, err, sentence)
		assert.Equal(t, "INVALID_REQUEST", resourcev2.ErrorCode(err), step)
	}
	_, err := window.Undo(t.Context(), "two", 99)
	assert.Equal(t, "INVALID_REQUEST", resourcev2.ErrorCode(err))
}

func TestOnlyThePersonChangesOrReadsACard(t *testing.T) {
	service := started(t, t.TempDir())
	change := asked(t, `{"operation":"one","seen":0,"steps":[{"do":"addTag","at":"acme/a","value":"x"}]}`)
	for _, kind := range []invocation.Kind{invocation.KindAgent, invocation.KindPlugin} {
		caller := desktop.New(service, windows{kind})
		_, err := caller.Change(t.Context(), change)
		assert.Equal(t, "FORBIDDEN", resourcev2.ErrorCode(err), kind)
		_, err = caller.Undo(t.Context(), "two", 1)
		assert.Equal(t, "FORBIDDEN", resourcev2.ErrorCode(err), kind)
		_, err = caller.Card(t.Context(), "acme", "a")
		assert.Equal(t, "FORBIDDEN", resourcev2.ErrorCode(err), kind)
		_, err = caller.Folder(t.Context(), "g")
		assert.Equal(t, "FORBIDDEN", resourcev2.ErrorCode(err), kind)
	}
	assert.Empty(t, service.Card("acme", "a").Tags)
	_, err := desktop.New(nil, windows{invocation.KindWindow}).Change(t.Context(), change)
	assert.Equal(t, "UNAVAILABLE", resourcev2.ErrorCode(err))
}

// The host dies after a change is on the disk and before the window has its answer. The window sends the same change to the host that starts next.
func TestAChangeThatIsSentAgainAfterACrashIsMadeOnce(t *testing.T) {
	first, second := t.TempDir(), t.TempDir()
	change := asked(t, `{"operation":"one","seen":0,"steps":[{"do":"set","at":"acme/a","field":"owner","value":"Ann","was":0},{"do":"putLink","at":"acme/a","value":{"title":"x","address":"https://x.example"}}]}`)
	made, err := desktop.New(started(t, first), windows{invocation.KindWindow}).Change(t.Context(), change)
	require.NoError(t, err)
	raw, err := os.ReadFile(first + "/" + organization.FileName)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(second+"/"+organization.FileName, raw, 0o600))

	window := desktop.New(started(t, second), windows{invocation.KindWindow})
	again, err := window.Change(t.Context(), change)
	require.NoError(t, err)
	assert.True(t, again.Again)
	assert.Empty(t, again.Conflicts, "its own change is no change of another window")
	assert.Equal(t, made.Revision, again.Revision)
	card, err := window.Card(t.Context(), "acme", "a")
	require.NoError(t, err)
	assert.Len(t, card.Links, 1)
	_, err = window.Undo(t.Context(), "two", again.Revision)
	require.NoError(t, err)
	card, err = window.Card(t.Context(), "acme", "a")
	require.NoError(t, err)
	assert.Empty(t, card.Links)
}
