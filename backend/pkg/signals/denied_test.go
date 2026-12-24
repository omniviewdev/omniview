package signals_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/require"

	hub "github.com/omniviewdev/omniview/backend/pkg/signals"
	"github.com/omniviewdev/omniview/backend/pkg/signals/hubtest"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

// A source that refuses the credential says signals.Denied. Through the SDK's server and client the hub's table reads it as
// denied, in the host's sentence, and nothing of what the plugin wrote comes with it.
func TestAProvidersDenialIsReadAsDenied(t *testing.T) {
	const sentence = "the caller may not read the signals of this connection"
	refused := func() error { return signals.Denied(errors.New("canary: the token of the plugin expired")) }

	synctest.Test(t, func(t *testing.T) {
		fake := hubtest.NewFake()
		fake.OnDescribe(func(context.Context, signals.DescribeRequest) (signals.Catalog, error) {
			return signals.Catalog{}, refused()
		})
		catalog := warm(t, served(t, fake))

		require.Len(t, catalog.Failures, 1)
		require.Equal(t, hub.ClassDenied, catalog.Failures[0].Class)
		require.Equal(t, sentence, catalog.Failures[0].Message)
		require.NotContains(t, fmt.Sprintf("%+v", catalog), "canary")
	})

	synctest.Test(t, func(t *testing.T) {
		fake := hubtest.NewFake()
		fake.SetCatalog(catalogOf(hubtest.Alpha, "cpu"))
		fake.OnQuery(func(context.Context, signals.QueryRequest) (signals.QueryResponse, error) {
			return signals.QueryResponse{}, refused()
		})
		h := served(t, fake)
		warm(t, h)

		answer := mustQuery(t, h, current("a", "cpu"))

		require.Len(t, answer.Frames, 1)
		require.Equal(t, signals.StatusDenied, answer.Frames[0].Meta.Status)
		said := fmt.Sprintf("%+v", answer)
		require.Contains(t, said, sentence)
		require.NotContains(t, said, "canary")
	})
}
