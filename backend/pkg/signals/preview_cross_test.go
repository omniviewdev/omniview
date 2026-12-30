package signals_test

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	hub "github.com/omniviewdev/omniview/backend/pkg/signals"
	"github.com/omniviewdev/omniview/backend/pkg/signals/hubtest"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

// A preview of a recipe for a subject of another plugin than the provider's: allowed where a saved binding already lets
// that datasource be told of the subject's connection, and under the same question and checks as any preview.

// crossed is a routed hub whose provider answers a preview with the value 1 of each subject that it was sent.
type crossed struct {
	*routed
	config *hubtest.ConfigFake
	// sent are the previews that the provider was given.
	sent []*signals.PreviewRequest
	// frames are those of the provider's last answer.
	frames []signals.Frame
	// answers replaces the subject that the provider's frame is about.
	answers func(signals.QuerySubject) signals.QuerySubject
	who     invocation.Principal
}

func newCrossed(t *testing.T) *crossed {
	t.Helper()
	c := &crossed{routed: newRouted(t, newDocuments()), who: window()}
	c.config = hubtest.NewConfigFake(settingsForm(), stored())
	c.providers[beta] = settingsProvider{c.other, c.config}
	c.config.OnConfigure(func(_ context.Context, request signals.ConfigureRequest) (signals.ConfigureResponse, error) {
		if request.Preview == nil {
			return signals.ConfigureResponse{}, nil
		}
		c.sent = append(c.sent, request.Preview)
		subject := request.Preview.Subject
		if c.answers != nil {
			subject = c.answers(subject)
		}
		source := signals.Source{PluginID: beta, ConnectionID: told().Connection, DatasourceUID: request.Preview.Datasource}
		frame := numeric(source, "recipe", []signals.QuerySubject{subject}, time.Now().UnixMicro())
		c.frames = []signals.Frame{frame}
		return signals.ConfigureResponse{Preview: &signals.QueryResponse{Frames: c.frames}}, nil
	})
	return c
}

// shared binds the provider's datasource to the subject's connection and forgets that the person was asked.
func (c *crossed) shared(t *testing.T, binding hub.Binding) {
	t.Helper()
	require.NoError(t, c.bind(t, binding))
	c.person.got = nil
}

func crossPreview(datasource string) *signals.PreviewRequest {
	request := preview(datasource, "up")
	request.Subject = thing(connection)
	request.Recipe.Params = []signals.RecipeParam{{Name: "cluster", Value: ""}}
	return request
}

func (c *crossed) preview(t *testing.T, request *signals.PreviewRequest) (signals.ConfigureResponse, error) {
	t.Helper()
	return c.hub.Configure(t.Context(), c.who, hub.ConfigCall{
		Plugin:  beta,
		Request: signals.ConfigureRequest{Connection: told().Connection, Preview: request},
		Current: stillThere,
		Names:   c.call(bound()).Names,
	})
}

func (c *crossed) requireNothingSent(t *testing.T) {
	t.Helper()
	require.Empty(t, c.sent)
}

func TestNoBindingNoPreviewOfAnotherPlugin(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := newCrossed(t)

		_, err := c.preview(t, crossPreview("ds-1"))

		require.Equal(t, hub.ClassInvalid, hub.ClassOf(err))
		require.Empty(t, c.person.got)
		require.Empty(t, c.config.Requests())
	})
}

func TestAPreviewNeedsBothConnections(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, refused := range []string{"subject", "provider"} {
			c := newCrossed(t)
			c.shared(t, bound())
			key := about()
			if refused == "provider" {
				key = told()
			}
			c.policy.refuse(c.who, key)

			_, err := c.preview(t, crossPreview("ds-1"))

			require.Equal(t, hub.ClassDenied, hub.ClassOf(err), refused)
			require.Empty(t, c.person.got, refused)
			c.requireNothingSent(t)
		}
	})
}

func TestABindingRemovedDuringTheQuestionSendsNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := newCrossed(t)
		c.shared(t, bound())
		c.person.during = func(ctx context.Context, _ hub.ConfigQuestion) {
			require.NoError(t, c.hub.RemoveBinding(context.WithoutCancel(ctx), window(), bound()))
		}

		_, err := c.preview(t, crossPreview("ds-1"))

		require.Error(t, err)
		require.Len(t, c.person.got, 1)
		c.requireNothingSent(t)
	})
}

func TestARetiredSubjectConnectionEndsTheQuestion(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := newCrossed(t)
		c.shared(t, bound())
		var asked context.Context
		c.person.during = func(ctx context.Context, _ hub.ConfigQuestion) {
			asked = ctx
			c.hub.Retire(hubtest.Alpha, connection)
		}

		_, err := c.preview(t, crossPreview("ds-1"))

		require.Equal(t, hub.ClassUnavailable, hub.ClassOf(err))
		require.Error(t, asked.Err(), "the question was withdrawn")
		c.requireNothingSent(t)
	})
}

// The subject's connection is held before anything is read of it, so that a retirement from there on ends the operation.
func TestARetirementWhileTheNamesAreReadAsksNobody(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := newCrossed(t)
		c.shared(t, bound())
		names := c.call(bound()).Names

		_, err := c.hub.Configure(t.Context(), c.who, hub.ConfigCall{
			Plugin:  beta,
			Request: signals.ConfigureRequest{Connection: told().Connection, Preview: crossPreview("ds-1")},
			Current: stillThere,
			Names: func(key access.Key) (string, string, error) {
				c.hub.Retire(hubtest.Alpha, connection)
				return names(key)
			},
		})

		require.Equal(t, hub.ClassUnavailable, hub.ClassOf(err))
		require.Empty(t, c.person.got)
		c.requireNothingSent(t)
	})
}

func TestAPermissionLostWhileAPreviewStandsEndsIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, during := range []string{"question", "call"} {
			c := newCrossed(t)
			c.shared(t, bound())
			refuse := func() { c.policy.refuse(c.who, about()) }
			if during == "question" {
				c.person.during = func(context.Context, hub.ConfigQuestion) { refuse() }
			} else {
				c.answers = func(s signals.QuerySubject) signals.QuerySubject {
					refuse()
					return s
				}
			}

			response, err := c.preview(t, crossPreview("ds-1"))

			require.Equal(t, hub.ClassDenied, hub.ClassOf(err), during)
			require.Nil(t, response.Preview, during)
			if during == "question" {
				c.requireNothingSent(t)
			}
		}
	})
}

func TestADatasourceTheBindingDoesNotNameIsRefused(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := newCrossed(t)
		c.shared(t, bound())

		for _, datasource := range []string{"", "ds-2"} {
			_, err := c.preview(t, crossPreview(datasource))

			require.Equal(t, hub.ClassInvalid, hub.ClassOf(err), "%q", datasource)
		}

		require.Empty(t, c.person.got)
		c.requireNothingSent(t)
	})
}

func TestPreviewFramesCarryTheSubjectsRoute(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := newCrossed(t)
		c.shared(t, bound())

		response, err := c.preview(t, crossPreview("ds-1"))

		require.NoError(t, err)
		require.Len(t, c.sent, 1)
		assert.Equal(t, told().Connection, c.sent[0].Subject.Subject.Route.Connection, "the provider is told its own")
		assert.Equal(t, hubtest.Alpha, c.sent[0].Subject.PluginID)
		require.Len(t, response.Preview.Frames, 1)
		entry := response.Preview.Frames[0].Meta.Subjects[0]
		assert.Equal(t, connection, entry.Subject.Route.Connection)
		assert.Equal(t, hubtest.Alpha, entry.PluginID)
		assert.Equal(t, told().Connection, c.frames[0].Meta.Subjects[0].Subject.Route.Connection, "the provider's own frame is as it was")

		// A frame about something else than what was sent is nothing that was asked.
		c.answers = func(signals.QuerySubject) signals.QuerySubject {
			return hubtest.Subject(hubtest.Alpha, told().Connection, "things", "another")
		}
		_, err = c.preview(t, crossPreview("ds-1"))
		require.Equal(t, hub.ClassFailed, hub.ClassOf(err))
	})
}

func TestTheQuestionNamesTheSubjectsPlugin(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := newCrossed(t)
		binding := bound()
		binding.Values = []hub.BindingValue{{Name: "cluster", Value: "east"}}
		c.shared(t, binding)

		_, err := c.preview(t, crossPreview("ds-1"))

		require.NoError(t, err)
		require.Len(t, c.person.got, 1)
		question := c.person.got[0]
		require.NotNil(t, question.Subject)
		assert.Equal(t, hub.NamedConnection{
			Plugin: hubtest.Alpha, PluginName: "Alpha", Connection: connection, ConnectionName: "first",
		}, *question.Subject)
		require.NotNil(t, question.Receiver)
		assert.Equal(t, hub.NamedConnection{
			Plugin: beta, PluginName: "Beta", Connection: told().Connection, ConnectionName: "metrics",
		}, *question.Receiver)
		var params []string
		for _, detail := range question.Details {
			if detail.Kind == hub.DetailParam {
				params = append(params, detail.Name+"="+detail.Value.Text)
			}
		}
		assert.Equal(t, []string{"cluster=east"}, params, "the person is shown what is sent")
		for _, detail := range question.Details {
			assert.NotEqual(t, "provider", detail.Name, "the resource's plugin is named once")
		}
		assert.Equal(t, "east", c.sent[0].Recipe.Params[0].Value)
	})
}
