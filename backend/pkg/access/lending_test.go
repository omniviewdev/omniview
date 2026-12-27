package access_test

import (
	"context"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/access/accesstest"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

type terms struct {
	of  access.Terms
	err error
}

func (t terms) Terms(_ context.Context, _ string, _ access.Key, _ string, types []string) ([]access.Terms, error) {
	return slices.Repeat([]access.Terms{t.of}, len(types)), t.err
}

// One table for what may be lent, whoever asks.
func TestWhatIsLent(t *testing.T) {
	granted := access.Terms{Running: true, Asked: true, Exported: true, Granted: true, Listed: true, NeverLent: false}
	with := func(edit func(*access.Terms)) access.Terms {
		out := granted
		edit(&out)
		return out
	}
	owner := access.Key{Plugin: "owner", Connection: "c"}
	for name, c := range map[string]struct {
		contributor string
		terms       access.Terms
		want        access.Lending
	}{
		"own":         {"owner", access.Terms{}, access.Lending{State: access.Lent, Reason: access.LendingOwn}},
		"granted":     {"guest", granted, access.Lending{State: access.Lent, Reason: access.LendingGranted}},
		"stopped":     {"guest", with(func(t *access.Terms) { t.Running = false }), access.Lending{State: access.LendingRefused, Reason: access.LendingNotRunning}},
		"unasked":     {"guest", with(func(t *access.Terms) { t.Asked = false }), access.Lending{State: access.LendingRefused, Reason: access.LendingNotAsked}},
		"withheld":    {"guest", with(func(t *access.Terms) { t.Exported, t.Granted = false, false }), access.Lending{State: access.LendingRefused, Reason: access.LendingNotLent}},
		"not granted": {"guest", with(func(t *access.Terms) { t.Granted = false }), access.Lending{State: access.LendingRefused, Reason: access.LendingNotAsked}},
		"never":       {"guest", with(func(t *access.Terms) { t.NeverLent = true }), access.Lending{State: access.LendingRefused, Reason: access.LendingNotLent}},
		"unread":      {"guest", with(func(t *access.Terms) { t.Listed = false }), access.Lending{State: access.LendingUnknown, Reason: access.LendingNotRead}},
	} {
		assert.Equal(t, c.want, access.Judge(c.contributor, owner, c.terms), name)
	}
}

func TestMayReadAsksThePortAndRefusesWhoIsNoPlugin(t *testing.T) {
	policy := access.New(accesstest.NewSources(), access.WithLending(terms{of: access.Terms{Running: true, Asked: true, Exported: true, Granted: true, Listed: true}}))
	owner := access.Key{Plugin: "owner", Connection: "c"}

	assert.Equal(t, access.LendingRefused, policy.MayRead(t.Context(), host(), owner, "t", "get").State)
	window := invocation.ForWindow(nil, "", nil).Principal()
	for _, contributor := range []invocation.Principal{
		invocation.ForPlugin("guest").Principal(), invocation.ForPluginUI("guest", window).Principal(),
	} {
		assert.Equal(t, access.Lent, policy.MayRead(t.Context(), contributor, owner, "t", "get").State, "a backend and a window of it")
	}
	without := access.New(accesstest.NewSources())
	assert.Equal(t, access.LendingRefused, without.MayRead(t.Context(), invocation.ForPlugin("guest").Principal(), owner, "t", "get").State,
		"a host that wired no lender lends nothing")
	assert.Equal(t, access.Lending{State: access.Lent, Reason: access.LendingOwn}, without.MayRead(t.Context(), invocation.ForPlugin("owner").Principal(), owner, "t", "get"),
		"a plugin reads its own with no lender")
}
