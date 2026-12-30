package signals_test

import (
	"context"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	hub "github.com/omniviewdev/omniview/backend/pkg/signals"
	"github.com/omniviewdev/omniview/backend/pkg/signals/hubtest"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

func finding(t *testing.T, h *hub.Hub) hub.FoundAnswer {
	t.Helper()
	found, err := h.FindSources(context.Background(), window(), alphaKey())
	require.NoError(t, err)
	return found
}

func places(found hub.FoundAnswer) []string {
	out := []string{}
	for _, one := range found.Sources {
		out = append(out, one.Where)
	}
	return out
}

// The hub says all that the plugin sent: the page cuts to what it shows, after it leaves out what cannot be offered. What a person hid is not among it.
func TestAllThatWasSentIsToldLessWhatWasHidden(t *testing.T) {
	var many signals.FoundSources
	for i := range signals.MaxFoundSources + 6 {
		many.Sources = append(many.Sources, prometheus("Service a/"+strconv.Itoa(i), ""))
	}
	h := foundHub(t, &finder{Fake: hubtest.NewFake(), found: many}, memoryStore{})
	before := finding(t, h)
	require.Len(t, before.Sources, len(many.Sources))
	assert.False(t, before.More)

	require.NoError(t, h.HideFound(context.Background(), window(), alphaKey(), []hub.FoundObject{{Type: "prometheus", Where: "Service a/0"}, {Type: "prometheus", Where: "Service a/1"}}))

	after := finding(t, h)
	require.Len(t, after.Sources, len(many.Sources)-2)
	assert.Equal(t, 2, after.Hidden)
	assert.False(t, after.More)
}

// What is left out because it reads as a secret was found all the same: the connection holds more than is said.
func TestAFoundSourceLeftOutForASecretSaysThatThereIsMore(t *testing.T) {
	h := foundHub(t, &finder{Fake: hubtest.NewFake(), found: signals.FoundSources{Sources: []signals.FoundSource{
		prometheus("Service a/k "+secret, ""), prometheus("Service a/good", ""),
	}}}, memoryStore{})

	found := finding(t, h)

	assert.Equal(t, []string{"Service a/good"}, places(found))
	assert.True(t, found.More)
}

// What has an id is hidden by it: the object that is made again under the name is shown, and the same object at another place stays hidden.
func TestWhatHasAnIDIsHiddenByIt(t *testing.T) {
	old := prometheus("Service a/b", "")
	old.ID = "0e8a7c1d-4b52-4a49-9d33-4c5f9e2a1b07"
	plugin := &finder{Fake: hubtest.NewFake(), found: signals.FoundSources{Sources: []signals.FoundSource{old}}}
	store := memoryStore{}
	h := foundHub(t, plugin, store)
	found := finding(t, h)
	require.Equal(t, old.ID, found.Sources[0].ID)

	require.NoError(t, h.HideFound(context.Background(), window(), alphaKey(), []hub.FoundObject{{Type: "prometheus", Where: "Service a/b", ID: old.ID}}))

	assert.Empty(t, finding(t, h).Sources)
	moved := old
	moved.Where = "Service a/renamed"
	plugin.found.Sources = []signals.FoundSource{moved}
	assert.Empty(t, finding(t, foundHub(t, plugin, store)).Sources, "the same object elsewhere")
	without := old
	without.ID = ""
	plugin.found.Sources = []signals.FoundSource{without}
	assert.Empty(t, finding(t, h).Sources, "a plugin that says no id any more: hidden by its place")
	again := old
	again.ID = "another-uid"
	plugin.found.Sources = []signals.FoundSource{again}
	assert.Equal(t, []string{"Service a/b"}, places(finding(t, h)), "made again under its name")
}

func TestWhatWasHiddenByItsPlaceStaysHiddenWithAnID(t *testing.T) {
	one := prometheus("Service a/b", "")
	one.ID = "arn:aws:elasticloadbalancing:us-east-1:123456789012:loadbalancer/app/prometheus/50dc6c495c0c9188"
	h := foundHub(t, &finder{Fake: hubtest.NewFake(), found: signals.FoundSources{Sources: []signals.FoundSource{one}}}, memoryStore{})
	assert.Equal(t, one.ID, finding(t, h).Sources[0].ID, "an ARN is an id")

	require.NoError(t, h.HideFound(context.Background(), window(), alphaKey(), []hub.FoundObject{{Type: "prometheus", Where: "Service a/b"}}))

	assert.Empty(t, finding(t, h).Sources)
}

func TestWhereAFoundSourceIsReachedFromIsWhatThePluginSays(t *testing.T) {
	said := func(reach signals.FoundReach, address string) signals.FoundSource {
		one := prometheus("Service a/"+string(reach)+address, address)
		one.Reach = reach
		return one
	}
	h := foundHub(t, &finder{Fake: hubtest.NewFake(), found: signals.FoundSources{Sources: []signals.FoundSource{
		said(signals.ReachInside, "https://metrics.example"), said(signals.ReachInside, ""), said(signals.ReachOutside, "https://metrics.example"),
		said(signals.ReachUnknown, "http://prometheus.monitoring.svc:9090"), said(signals.ReachUnknown, ""),
	}}}, memoryStore{})

	got := [][2]any{}
	for _, one := range finding(t, h).Sources {
		got = append(got, [2]any{one.Inside, one.Address})
	}

	assert.Equal(t, [][2]any{{true, ""}, {true, ""}, {false, "https://metrics.example"}, {true, ""}, {false, ""}}, got)
}

func TestTheKindsThatWereReadAreTold(t *testing.T) {
	one := prometheus("Service a/b", "")
	one.ObjectKind = "Service"
	h := foundHub(t, &finder{Fake: hubtest.NewFake(), found: signals.FoundSources{Sources: []signals.FoundSource{one}, ReadKinds: []string{"Service", "Ingress"}}}, memoryStore{})

	found := finding(t, h)

	assert.Equal(t, []string{"Service", "Ingress"}, found.ReadKinds)
	assert.Equal(t, "Service", found.Sources[0].ObjectKind)
}

// An IPv6 address that holds an IPv4 address reaches what that one reaches: where that one is not offered, neither is this.
func TestAnAddressWrappedInIPv6IsOfferedOnlyWhereTheOneInItIs(t *testing.T) {
	refused := []string{
		"[64:ff9b::a9fe:a9fe]", "[64:ff9b::7f00:1]", "[64:ff9b:1::a9fe:a9fe]", "[::127.0.0.1]", "[::a9fe:a9fe]", "[::ffff:127.0.0.1]", "[::ffff:0:a9fe:a9fe]",
		"[2002:7f00:1::1]", "[2002:a9fe:a9fe::]", "[64:ff9b::6464:64c8]",
	}
	offered := []string{"[64:ff9b::808:808]", "[2002:808:808::1]", "[2001:db8::1]"}
	var found signals.FoundSources
	for i, host := range append(append([]string{}, refused...), offered...) {
		found.Sources = append(found.Sources, prometheus("Service a/"+strconv.Itoa(i), "http://"+host+":9090"))
	}

	got := finding(t, foundHub(t, &finder{Fake: hubtest.NewFake(), found: found}, memoryStore{}))

	require.Len(t, got.Sources, len(refused)+len(offered))
	for i, host := range refused {
		assert.Empty(t, got.Sources[i].Address, host)
	}
	for i, host := range offered {
		assert.Equal(t, "http://"+host+":9090", got.Sources[len(refused)+i].Address, host)
	}
}
