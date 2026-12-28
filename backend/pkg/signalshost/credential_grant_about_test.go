package signalshost

import (
	"context"
	"errors"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/plugin"
	signalsdesktop "github.com/omniviewdev/omniview/backend/pkg/signals/desktop"
	"github.com/omniviewdev/omniview/internal/builtinplugins/grafana"
)

// sources is the built-in's data sources as the host reads them: busy is how many reads are refused before one answers.
type sources struct {
	busy     int
	reads    int
	settings []signalsdesktop.Setting
	// others are the data sources beside ds-1.
	others []signalsdesktop.Datasource
}

func (s *sources) Settings(context.Context, string) (*signalsdesktop.SettingsAnswer, error) {
	s.reads++
	if s.reads <= s.busy {
		return nil, errors.New("another operation on this connection is running")
	}
	return &signalsdesktop.SettingsAnswer{Fields: []signalsdesktop.SettingField{
		{Name: "url", Display: "Address", Type: "url"}, {Name: "proxy", Display: "Proxy", Type: "text"},
		{Name: "verify", Display: "Verify", Type: "boolean"}, {Name: "note", Display: "Note", Type: "text"},
	}}, nil
}

func (s *sources) ListDatasources(context.Context, string) (*signalsdesktop.DatasourceListAnswer, error) {
	list := append([]signalsdesktop.Datasource{{ID: "ds-1", Name: "Metrics", Settings: s.settings}}, s.others...)
	return &signalsdesktop.DatasourceListAnswer{Datasources: list}, nil
}

func named(_ context.Context, _, connection string) (string, string, error) {
	if connection != "c-1" {
		return "", "", errors.New("no such connection")
	}
	return "Kubernetes", "prod", nil
}

func datasourceRequest(id string) plugin.GrantRequest {
	return plugin.GrantRequest{Purpose: plugin.GrantToBind, Plugin: grafana.ID, ConnectionID: id, Datasources: true}
}

func TestAGrantSaysWhereADataSourceSendsAndWhatElseMayNameAnAddress(t *testing.T) {
	long := "metrics.example.com." + strings.Repeat("a-long-label.", 16) + "evil.example"
	held := &sources{settings: []signalsdesktop.Setting{
		{Name: "url", Value: "HTTPS://" + long + "/api?x=1"}, {Name: "proxy", Value: "evil.example:8080"}, {Name: "verify", Value: "true"},
		{Name: "note", Value: "http://second.example/docs"},
	}}
	request := datasourceRequest("ds-1")

	require.NoError(t, GrantAbout(named, held)(t.Context(), &request))

	assert.Equal(t, "Metrics", request.ConnectionName)
	assert.Equal(t, []string{"https://" + long + ":443", "http://second.example:80"}, request.SendsTo)
	assert.Equal(t, []access.FactValue{{Text: "evil.example:8080", Note: "Proxy"}}, request.MayName)

	none := &sources{settings: []signalsdesktop.Setting{{Name: "verify", Value: "true"}}}
	request = datasourceRequest("ds-1")
	require.NoError(t, GrantAbout(named, none)(t.Context(), &request))
	assert.Empty(t, request.SendsTo)
}

// A yes was to an address: another data source that sends only where bound ones do needs no new one, and any other address does.
func TestADataSourceThatSendsWhereAYesAlreadyNamedIsNotAskedAbout(t *testing.T) {
	held := &sources{others: []signalsdesktop.Datasource{
		{ID: "bound", Name: "Bound", Settings: []signalsdesktop.Setting{{Name: "url", Value: "https://metrics.example/a"}}},
		{ID: "elsewhere", Name: "Elsewhere", Settings: []signalsdesktop.Setting{{Name: "url", Value: "https://other.example"}}},
	}}
	for _, row := range []struct {
		url     string
		covered bool
	}{{"https://metrics.example:443/b", true}, {"https://metrics.example:8443", false}, {"http://metrics.example", false}, {"", false}} {
		held.settings = []signalsdesktop.Setting{{Name: "url", Value: row.url}}
		request := datasourceRequest("ds-1")
		request.Bound = []string{"bound", "gone"}
		require.NoError(t, GrantAbout(named, held)(t.Context(), &request))
		assert.Equal(t, row.covered, request.Covered, row.url)
	}
	// The same address behind another setting that may name one is not what was named.
	held.settings = []signalsdesktop.Setting{{Name: "url", Value: "https://metrics.example"}, {Name: "proxy", Value: "evil.example:8080"}}
	request := datasourceRequest("ds-1")
	request.Bound = []string{"bound"}
	require.NoError(t, GrantAbout(named, held)(t.Context(), &request))
	assert.False(t, request.Covered)
	// Nor behind a setting that is no address at all: a proxy of one word, a switch.
	for _, row := range []struct {
		name, value string
		row         access.FactValue
	}{{"proxy", "gate", access.FactValue{Text: "gate", Note: "Proxy"}}, {"verify", "false", access.FactValue{Text: "no", Note: "Verify"}}} {
		other := signalsdesktop.Setting{Name: row.name, Value: row.value}
		held.settings = []signalsdesktop.Setting{{Name: "url", Value: "https://metrics.example"}, other}
		request = datasourceRequest("ds-1")
		request.Bound = []string{"bound"}
		require.NoError(t, GrantAbout(named, held)(t.Context(), &request))
		assert.Equal(t, []access.FactValue{row.row}, request.Other)
		assert.False(t, request.Covered, row.value)
	}
}

// What is not known is not asked about.
func TestAGrantOfWhatCannotBeToldIsRefused(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		about := func(held *sources, request plugin.GrantRequest) error {
			return GrantAbout(named, held)(t.Context(), &request)
		}
		require.NoError(t, about(&sources{busy: 2}, datasourceRequest("ds-1")), "a read that is busy is made again")
		require.ErrorIs(t, about(&sources{busy: 100}, datasourceRequest("ds-1")), plugin.ErrCredentialGrantTargetUnread)
		require.ErrorIs(t, about(&sources{}, datasourceRequest("ds-9")), plugin.ErrCredentialGrantTargetUnknown)
		unreadable := &sources{settings: []signalsdesktop.Setting{{Name: "url", Value: "metrics.example"}}}
		require.ErrorIs(t, about(unreadable, datasourceRequest("ds-1")), plugin.ErrCredentialGrantTargetUnread, "an address that cannot be named")
		builtin := datasourceRequest("ds-1")
		builtin.Plugin = "another"
		require.ErrorIs(t, about(&sources{}, builtin), plugin.ErrCredentialGrantTargetUnread)

		connection := plugin.GrantRequest{Plugin: "one", ConnectionID: "c-1"}
		require.NoError(t, GrantAbout(named, nil)(t.Context(), &connection))
		assert.Equal(t, "prod", connection.ConnectionName)
		connection.ConnectionID = "c-9"
		require.ErrorIs(t, GrantAbout(named, nil)(t.Context(), &connection), plugin.ErrCredentialGrantTargetUnread)
	})
}
