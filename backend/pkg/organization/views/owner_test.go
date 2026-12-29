package views_test

import (
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/organization"
	"github.com/omniviewdev/omniview/backend/pkg/organization/views"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	logging "github.com/omniviewdev/plugin-sdk/log"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

func window() access.Audience {
	return access.AudienceOf(invocation.NewScope(invocation.KindWindow).Principal())
}

func opened(t *testing.T) *organization.Service {
	t.Helper()
	service, err := organization.Open(organization.Options{Dir: t.TempDir(), Channel: "stable", Logger: logging.NewNop()})
	require.NoError(t, err)
	t.Cleanup(service.Close)
	return service
}

func TestAWindowReadsHomeAndIsToldWhenItChanges(t *testing.T) {
	service := opened(t)
	owner := views.New(service, invocation.NewBoundary(nil))
	_, err := owner.Admit(invocation.NewScope(invocation.KindWindow).Context(t.Context()), viewdata.OrganizationBinding{Read: viewdata.ReadHome})
	require.NoError(t, err)
	reader, err := owner.Reader(t.Context(), window(), viewdata.OrganizationBinding{Read: viewdata.ReadHome})
	require.NoError(t, err)
	changed := make(chan struct{}, 10)
	stop := reader.Follow(func() { changed <- struct{}{} }, func() {})
	service.Listed("acme", []organization.Listed{{Connection: "a", Name: "a"}})
	select {
	case <-changed:
	case <-time.After(5 * time.Second):
		require.Fail(t, "a listing is told")
	}
	page, err := reader.Read(t.Context(), false)
	require.NoError(t, err)
	require.Len(t, page.Rows, 1)
	assert.Equal(t, "a", page.Rows[0].Name)
	assert.True(t, reader.Current())
	stop()
	reader.Close()
}

func TestNobodyButAWindowReadsWhatThePersonOrganized(t *testing.T) {
	owner := views.New(opened(t), invocation.NewBoundary(nil))
	for _, scope := range []*invocation.Scope{invocation.ForPlugin("acme"), invocation.ForAgent("s"), invocation.NewScope(invocation.KindPlugin)} {
		_, err := owner.Reader(t.Context(), access.AudienceOf(scope.Principal()), viewdata.OrganizationBinding{Read: viewdata.ReadHome})
		assert.Equal(t, "FORBIDDEN", resourcev2.ErrorCode(err), scope.Principal().Kind())
	}
}

func TestAHostWithoutTheStoreSaysSo(t *testing.T) {
	reader, err := views.New(nil, invocation.NewBoundary(nil)).Reader(t.Context(), window(), viewdata.OrganizationBinding{Read: viewdata.ReadHome})
	require.NoError(t, err)
	var told atomic.Int32
	reader.Follow(func() { told.Add(1) }, func() {})()
	_, err = reader.Read(t.Context(), false)
	assert.Equal(t, "UNAVAILABLE", resourcev2.ErrorCode(err))
	assert.Zero(t, told.Load())
}
