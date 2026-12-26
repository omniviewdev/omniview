package desktop_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	hub "github.com/omniviewdev/omniview/backend/pkg/signals"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

// A call asks nothing only where it says that it is the press of the host's own form, and the host says that such a press is taken in this window now.
func TestAPressOnTheFormIsTheYesOnlyWhereTheHostTakesIt(t *testing.T) {
	unsigned := `{` + onConnection + `,"datasource":{"name":"new","type":"prom","settings":[{"name":"url","value":"` + savedURL + `"}]},"signIn":null`
	for name, test := range map[string]struct {
		request string
		taken   bool
		asked   int
	}{
		"said and taken":                         {request: unsigned + `,"front":true}`, taken: true, asked: 0},
		"said by a window that is not looked at": {request: unsigned + `,"front":true}`, taken: false, asked: 1},
		"not said, as the old shell calls":       {request: unsigned + `}`, taken: true, asked: 1},
	} {
		t.Run(name, func(t *testing.T) {
			asked := 0
			d := newSourcesWith(t, func(context.Context, invocation.Principal) bool {
				asked++
				return test.taken
			}, nil)
			d.fake.OnConfigure(func(_ context.Context, request signals.ConfigureRequest) (signals.ConfigureResponse, error) {
				if request.Test == nil {
					return signals.ConfigureResponse{}, nil
				}
				return signals.ConfigureResponse{Test: &signals.TestResult{OK: true}}, nil
			})
			ctx, _ := d.windows.window(t)

			_, err := d.service.TrySource(ctx, test.request)

			require.NoError(t, err)
			assert.Len(t, d.person.asked, test.asked)
			// A call that does not say it counts nothing against the window.
			assert.Equal(t, map[bool]int{true: 1, false: 0}[name != "not said, as the old shell calls"], asked)
		})
	}
}

func TestTheWindowThatSavesIsToldWhereANewSourceSends(t *testing.T) {
	var told []hub.SourceChange
	d := newSourcesWith(t, nil, func(_ context.Context, change hub.SourceChange) { told = append(told, change) })
	ctx, _ := d.windows.window(t)

	_, err := d.service.SetUpSource(ctx, setUpTyped)
	require.NoError(t, err)
	_, err = d.service.SaveDatasource(ctx, `{`+onConnection+`,"datasource":{"name":"other","type":"prom","settings":[{"name":"url","value":"https://elsewhere.example"}]}}`)
	require.NoError(t, err)

	assert.Equal(t, []hub.SourceChange{{Added: true, Name: "new", Address: "metrics.example"}, {Added: true, Name: "other", Address: "elsewhere.example"}}, told)
}

// A person who says no to a test is told that the test was cancelled: nothing was to be changed.
func TestATestThatIsNotConfirmedSaysItWasCancelled(t *testing.T) {
	d := newSources(t)
	d.fake.OnConfigure(func(context.Context, signals.ConfigureRequest) (signals.ConfigureResponse, error) {
		return signals.ConfigureResponse{}, nil
	})
	ctx, _ := d.windows.window(t)
	d.person.yes = false

	_, tried := d.service.TrySource(ctx, trySaved)
	_, tested := d.service.TestDatasource(ctx, `{`+onConnection+`,"datasource":{"name":"new","type":"prom","settings":[{"name":"url","value":"`+savedURL+`"}]}}`)
	_, saved := d.service.SetUpSource(ctx, setUpTyped)

	for err, want := range map[error]string{tried: "Test cancelled.", tested: "Test cancelled.", saved: "The change was not confirmed."} {
		_, detail := problem(t, err)
		assert.Equal(t, want, detail)
	}

	// One that was not asked again so soon after is told to wait, not that it was cancelled.
	d.person.cannot = hub.ErrAskedTooSoon
	_, tried = d.service.TrySource(ctx, trySaved)
	_, detail := problem(t, tried)
	assert.NotEqual(t, "Test cancelled.", detail)
}
