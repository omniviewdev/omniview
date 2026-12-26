package signals_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	hub "github.com/omniviewdev/omniview/backend/pkg/signals"
	"github.com/omniviewdev/omniview/backend/pkg/signals/hubtest"
	"github.com/omniviewdev/plugin-sdk/pkg/credential"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

const elsewhereURL = "https://elsewhere.example/api"

func unsigned(pairs ...string) signals.Datasource {
	source := draft(pairs...)
	source.CredentialSlot = ""
	return source
}

// formed is a drafting whose plugin answers a test and holds one datasource of an id, as a plugin does.
func formed(t *testing.T) *drafting {
	t.Helper()
	d := newDrafting(t)
	d.plugin.test = func(context.Context, signals.Datasource) (*signals.TestResult, error) {
		return &signals.TestResult{OK: true, Issues: nil, Checks: nil, Sample: nil, Choices: nil}, nil
	}
	d.plugin.save = func(_ context.Context, saved signals.Datasource) error {
		d.plugin.mu.Lock()
		defer d.plugin.mu.Unlock()
		d.plugin.held = slices.DeleteFunc(d.plugin.held, func(held signals.Datasource) bool { return held.ID == saved.ID })
		return nil
	}
	return d
}

// pressed is a test as the host's own form sends it.
func (d *drafting) pressed(t *testing.T, source signals.Datasource, signIn *hub.SignIn) error {
	t.Helper()
	call := sourceCall(source, signIn)
	call.Front = true
	_, err := d.hub.TrySource(t.Context(), d.caller, call)
	return err
}

func (d *drafting) saveForm(t *testing.T, source signals.Datasource, signIn *hub.SignIn, share []hub.Share) (signals.Datasource, error) {
	t.Helper()
	call := sourceCall(source, signIn)
	call.Front = true
	return d.hub.SetUpSource(t.Context(), d.caller, hub.SetUpCall{SourceCall: call, Share: share})
}

func (d *drafting) configureForm(t *testing.T, request signals.ConfigureRequest) (signals.ConfigureResponse, error) {
	t.Helper()
	request.Connection = connection
	return d.hub.Configure(t.Context(), d.caller, hub.ConfigCall{Plugin: hubtest.Alpha, Request: request, Current: stillThere, Names: pluginNames, Front: true})
}

func TestAFormsPressAsksNothingWhereNoSignInGoesOut(t *testing.T) {
	d := formed(t)

	require.NoError(t, d.pressed(t, unsigned(), nil))
	made, err := d.saveForm(t, unsigned(), nil, shares())

	require.NoError(t, err)
	assert.Empty(t, d.person.got)
	assert.Equal(t, []signals.Datasource{made}, d.plugin.datasources())
	assert.Equal(t, []hub.Binding{{Subject: subjectKey(), Provider: alphaKey(), Datasource: made.ID, Values: shares()[0].Values}}, d.bindings(t))

	// A saved one is tried by its id, and its values as they are typed, as a save of it and one more sharing are: nothing is asked.
	_, err = d.configureForm(t, signals.ConfigureRequest{Test: &signals.Datasource{ID: made.ID}})
	require.NoError(t, err)
	_, err = d.configureForm(t, signals.ConfigureRequest{Test: new(unsigned("url", elsewhereURL))})
	require.NoError(t, err)
	renamed := made
	renamed.Name, renamed.Values = "renamed", unsigned("url", elsewhereURL).Values
	_, err = d.configureForm(t, signals.ConfigureRequest{Save: &renamed})
	require.NoError(t, err)
	require.NoError(t, d.hub.AddBinding(t.Context(), d.caller, hub.BindCall{
		Binding: hub.Binding{Subject: access.Key{Plugin: hubtest.Beta, Connection: "other"}, Provider: alphaKey(), Datasource: made.ID, Values: nil},
		Names:   pluginNames, Current: stillThere, Front: true,
	}))
	assert.Empty(t, d.person.got)

	// A removal is asked, as it was.
	_, err = d.configureForm(t, signals.ConfigureRequest{Delete: &signals.DeleteDatasource{ID: made.ID}})
	require.NoError(t, err)
	require.Len(t, d.person.got, 1)
}

func TestACallThatIsNoFormsPressIsAskedAsBefore(t *testing.T) {
	d := formed(t)

	_, err := d.try(t, unsigned(), nil)
	require.NoError(t, err)
	_, err = d.setUp(t, nil, shares())
	require.NoError(t, err)

	require.Len(t, d.person.got, 2)
}

func TestASignInIsAskedOnceForAnAddress(t *testing.T) {
	for name, signIn := range map[string]func() *hub.SignIn{"typed": typed, "saved": withSaved} {
		t.Run(name, func(t *testing.T) {
			d := formed(t)

			require.NoError(t, d.pressed(t, draft(), signIn()))
			require.Len(t, d.person.got, 1)
			// The same again, another setting of the same address, and the save of it.
			require.NoError(t, d.pressed(t, draft(), signIn()))
			require.NoError(t, d.pressed(t, draft("url", sourceURL, "uid", "chosen"), signIn()))
			_, err := d.saveForm(t, draft("url", sourceURL, "uid", "chosen"), signIn(), shares())
			require.NoError(t, err)
			require.Len(t, d.person.got, 1)

			require.NoError(t, d.pressed(t, draft("url", elsewhereURL), signIn()))
			require.Len(t, d.person.got, 2, "another address")
		})
	}
}

func TestAYesToASignInIsForThatSignInAndThatCaller(t *testing.T) {
	d := formed(t)
	require.NoError(t, d.pressed(t, draft(), typed()))

	other := typed()
	other.Material = credential.Bearer([]byte("another-token-value"))
	require.NoError(t, d.pressed(t, draft(), other))
	require.Len(t, d.person.got, 2)
	// Who is not the form is asked, whatever the form was allowed.
	_, err := d.try(t, draft(), typed())
	require.NoError(t, err)
	require.Len(t, d.person.got, 3)
}

func TestASaveFromTheFormAsksOnlyWhereASignInWouldGoSomewhereNew(t *testing.T) {
	d := formed(t)
	made, err := d.saveForm(t, draft(), withSaved(), nil)
	require.NoError(t, err)
	require.Len(t, d.person.got, 1, "a save with no test before it is the first send")

	renamed := made
	renamed.Name = "renamed"
	_, err = d.configureForm(t, signals.ConfigureRequest{Save: &renamed})
	require.NoError(t, err)
	_, err = d.configureForm(t, signals.ConfigureRequest{Test: &signals.Datasource{ID: made.ID}})
	require.NoError(t, err)
	require.Len(t, d.person.got, 1)

	moved := renamed
	moved.Values = draft("url", elsewhereURL).Values
	_, err = d.configureForm(t, signals.ConfigureRequest{Save: &moved})
	require.NoError(t, err)
	require.Len(t, d.person.got, 2, "its sign-in would go to another address")

	// Where the new address was tried with that sign-in, the save asks nothing more.
	back := moved
	back.Values = draft("url", "https://third.example/api").Values
	require.NoError(t, d.pressed(t, draft("url", "https://third.example/api"), withSaved()))
	require.Len(t, d.person.got, 3)
	_, err = d.configureForm(t, signals.ConfigureRequest{Save: &back})
	require.NoError(t, err)
	require.Len(t, d.person.got, 3)
}

func TestASourceThatIsGivenASlotFromTheFormIsAsked(t *testing.T) {
	d := formed(t)
	made, err := d.saveForm(t, unsigned(), nil, nil)
	require.NoError(t, err)

	// Saved with no question, then named a slot: a sign-in bound to it later would go to an address that nobody was shown.
	made.CredentialSlot = "token"
	_, err = d.configureForm(t, signals.ConfigureRequest{Save: &made})

	require.NoError(t, err)
	require.Len(t, d.person.got, 1)
}

func TestAPluginOfItsOwnIsAskedAboutAnyChangedSettingOfASourceWithASlot(t *testing.T) {
	d := formed(t)
	d.signIns.lends = false
	source := draft("url", sourceURL, "note", "first")
	source.CredentialSlot = "token"
	answer, err := d.configureForm(t, signals.ConfigureRequest{Save: &source})
	require.NoError(t, err)
	require.Len(t, d.person.got, 1)
	made := *answer.Saved

	made.Name = "renamed"
	_, err = d.configureForm(t, signals.ConfigureRequest{Save: &made})
	require.NoError(t, err)
	require.Len(t, d.person.got, 1, "a rename")

	// Its destination need not be a URL: any setting may be where its sign-in goes.
	made.Values = settings("url", sourceURL, "note", "proxy.elsewhere.example")
	_, err = d.configureForm(t, signals.ConfigureRequest{Save: &made})
	require.NoError(t, err)
	require.Len(t, d.person.got, 2)
	made.Values = settings("url", sourceURL)
	_, err = d.configureForm(t, signals.ConfigureRequest{Save: &made})
	require.NoError(t, err)
	require.Len(t, d.person.got, 3, "a setting that is taken away")
}

func TestAPersonIsToldOfASourceThatIsAddedAndOfOneThatSendsElsewhere(t *testing.T) {
	d := formed(t)
	var told []hub.SourceChange
	tell := func(change hub.SourceChange) { told = append(told, change) }
	call := sourceCall(unsigned(), nil)
	call.Front, call.Changed = true, tell
	made, err := d.hub.SetUpSource(t.Context(), d.caller, hub.SetUpCall{SourceCall: call, Share: nil})
	require.NoError(t, err)
	save := func(source signals.Datasource) {
		_, saved := d.hub.Configure(t.Context(), d.caller, hub.ConfigCall{
			Plugin: hubtest.Alpha, Request: signals.ConfigureRequest{Connection: connection, Save: &source}, Current: stillThere, Names: pluginNames, Front: true, Changed: tell,
		})
		require.NoError(t, saved)
	}
	made.Name = "renamed"
	save(made)
	made.Values = settings("url", "http://elsewhere.example:9090/a/path")
	save(made)
	added := made
	added.ID, added.Name = "", "another"
	added.Values = settings("url", elsewhereURL)
	save(added)

	assert.Equal(t, []hub.SourceChange{
		{Added: true, Name: "main", Address: "metrics.example"},
		{Added: false, Name: "renamed", Address: "elsewhere.example:9090"},
		{Added: true, Name: "another", Address: "elsewhere.example"},
	}, told)
}

func TestNothingIsToldOfASaveThatFailed(t *testing.T) {
	d := formed(t)
	d.plugin.save = func(context.Context, signals.Datasource) error { return errors.New("no") }
	call := sourceCall(unsigned(), nil)
	call.Front, call.Changed = true, func(change hub.SourceChange) { t.Errorf("told %v", change) }

	_, err := d.hub.SetUpSource(t.Context(), d.caller, hub.SetUpCall{SourceCall: call, Share: nil})

	require.Error(t, err)
}

func TestAPersonIsToldTheNameThatThePluginStored(t *testing.T) {
	d := formed(t)
	d.plugin.named = "as stored"
	var told []hub.SourceChange
	source := unsigned()

	_, err := d.hub.Configure(t.Context(), d.caller, hub.ConfigCall{
		Plugin: hubtest.Alpha, Request: signals.ConfigureRequest{Connection: connection, Save: &source}, Current: stillThere, Names: pluginNames, Front: true,
		Changed: func(change hub.SourceChange) { told = append(told, change) },
	})

	require.NoError(t, err)
	require.Len(t, told, 1)
	assert.Equal(t, "as stored", told[0].Name)
}

func TestAYesIsNotLengthenedByWhatItAllows(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := formed(t)
		require.NoError(t, d.pressed(t, draft(), typed()))
		require.Len(t, d.person.got, 1)

		time.Sleep(hub.SignInYes - time.Minute)
		_, err := d.saveForm(t, draft(), typed(), nil)
		require.NoError(t, err)
		require.Len(t, d.person.got, 1)
		time.Sleep(2 * time.Minute)
		require.NoError(t, d.pressed(t, draft(), typed()))

		require.Len(t, d.person.got, 2, "the yes was said more than its time ago")
	})
}
