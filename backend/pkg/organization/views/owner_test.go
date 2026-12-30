package views_test

import (
	"encoding/json/jsontext"
	"sync/atomic"
	"testing"
	"testing/synctest"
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
		_, err = owner.Reader(t.Context(), access.AudienceOf(scope.Principal()), viewdata.OrganizationBinding{Read: viewdata.ReadCard, Plugin: "acme", Connection: "a"})
		assert.Equal(t, "FORBIDDEN", resourcev2.ErrorCode(err), scope.Principal().Kind())
	}
}

func TestAWindowReadsAFolder(t *testing.T) {
	service := opened(t)
	_, err := service.Change(organization.As(t.Context(), "person"), organization.Change{Operation: "one", Steps: []organization.Step{
		{Do: organization.CreateGroup, Group: "g", Value: jsontext.Value(`{"name":"Payments","folder":true}`)},
	}})
	require.NoError(t, err)
	owner := views.New(service, invocation.NewBoundary(nil))
	for id, name := range map[string]string{"g": "Payments", "gone": ""} {
		reader, openErr := owner.Reader(t.Context(), window(), viewdata.OrganizationBinding{Read: viewdata.ReadFolder, Folder: id})
		require.NoError(t, openErr)
		answer, readErr := reader.Read(t.Context(), false)
		require.NoError(t, readErr)
		assert.Equal(t, name, answer.Folder.Name.Value)
		assert.Equal(t, id == "gone", answer.Folder.Gone)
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

// Two windows have the card open. One gives it a colour and the other a tag, one right after the other: both stay, and both windows are told of both in less than 250 ms.
func TestTwoWindowsSeeWhatEachChangesOfACard(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		service, err := organization.Open(organization.Options{Dir: t.TempDir(), Channel: "stable", Logger: logging.NewNop()})
		require.NoError(t, err)
		defer service.Close()
		owner := views.New(service, invocation.NewBoundary(nil))
		type opened struct {
			reader viewdata.OrganizationReader
			shown  organization.Card
			at     time.Time
		}
		open := make([]*opened, 2)
		for i := range open {
			reader, openErr := owner.Reader(t.Context(), window(), viewdata.OrganizationBinding{Read: viewdata.ReadCard, Plugin: "acme", Connection: "a"})
			require.NoError(t, openErr)
			one := &opened{reader: reader}
			defer reader.Follow(func() {
				answer, readErr := reader.Read(t.Context(), false)
				if readErr == nil {
					one.shown, one.at = *answer.Card, time.Now()
				}
			}, func() {})()
			open[i] = one
		}
		at := &organization.AddressKey{Plugin: "acme", Connection: "a"}
		began := time.Now()
		for i, step := range []organization.Step{
			{Do: organization.Set, At: at, Field: "owner", Value: jsontext.Value(`"red"`), Was: new(uint64(0))},
			{Do: organization.AddTag, At: at, Value: jsontext.Value(`"x"`)},
		} {
			result, changeErr := service.Change(organization.As(t.Context(), "person"), organization.Change{Operation: string(rune('a' + i)), Steps: []organization.Step{step}})
			require.NoError(t, changeErr)
			require.Empty(t, result.Conflicts)
		}
		time.Sleep(time.Second)
		synctest.Wait()
		for _, one := range open {
			assert.Equal(t, "red", one.shown.Owner.Value)
			assert.Len(t, one.shown.Tags, 1)
			assert.Less(t, one.at.Sub(began), 250*time.Millisecond)
		}
	})
}
