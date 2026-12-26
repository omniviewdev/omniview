package desktop_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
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
			})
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
