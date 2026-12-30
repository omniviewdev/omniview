package resource

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/checks/settings"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// SecretInAFinding runs checks over a plugin of which one object holds secret in a write-only member, which a check
// quotes, and answers the host once the check fired.
func SecretInAFinding(t *testing.T, secret string) (*CheckHost, string, string) {
	t.Helper()
	rig := newCheckRig(t)
	schemaOf(rig.provider, checkBodySchema)
	loadChecks(t, rig, bodyCheck("token", `has(self.body.spec.token)`, map[string]string{"leaf": "self.body.spec.token"}))
	rig.start(t, "p1", checkRigConnection)
	body := checkBody("fine")
	body["spec"].Map["token"] = body["spec"].Map["mode"]
	held := body["spec"].Map["token"]
	held.String = secret
	body["spec"].Map["token"] = held
	rig.listBody(t, body)
	require.NotNil(t, rig.found("token"))
	return rig.host, "p1", checkRigConnection
}

// ReaderRig is a connection of the plugin p1 whose types the checks of acme may be lent, for what reads the checks from
// outside this package.
type ReaderRig struct {
	Host       *CheckHost
	Connection string
	rig        *checkRig
	lending    *lends
}

// NewReaderRig loads the checks of p1 and of acme, of which p1 lends the types that acme asks.
func NewReaderRig(t *testing.T, asked []string, own, lent []check.Check) *ReaderRig {
	t.Helper()
	rig, lending := newLendingRig(t, asked...)
	require.Empty(t, rig.host.Engine().LoadPacks("p1", []check.Pack{{Schema: check.PackSchema, Checks: own}}))
	rig.host.PacksChanged("p1")
	if lent != nil {
		loadAcme(t, rig, lent...)
	}
	return &ReaderRig{Host: rig.host, Connection: checkRigConnection, rig: rig, lending: lending}
}

// TurnOff turns a check off for the connection.
func (r *ReaderRig) TurnOff(t *testing.T, id string) {
	t.Helper()
	off := false
	require.NoError(t, r.rig.host.store.SetCheck("p1", checkRigConnection, id, settings.Check{Enabled: &off}))
	r.rig.judge()
}

// Start connects, and lists one pod where pods are followed.
func (r *ReaderRig) Start(t *testing.T, listed bool) {
	t.Helper()
	r.rig.start(t, "p1", checkRigConnection)
	if listed {
		r.rig.list(t, "pods", resourcev2.EnumerationExhausted)
	}
	r.rig.judge()
}

// Lend changes what acme asks while the connection runs.
func (r *ReaderRig) Lend(types ...string) {
	r.lending.set(types...)
	r.rig.host.LendingChanged()
	r.rig.judge()
}

// AddressKey is the address key of the listed pod, and empty where none is.
func (r *ReaderRig) AddressKey() string {
	r.rig.host.mu.Lock()
	entry := r.rig.host.connections[checkRigKey()].table["pods"]
	r.rig.host.mu.Unlock()
	if entry == nil || entry.follower == nil {
		return ""
	}
	entry.follower.mu.Lock()
	defer entry.follower.mu.Unlock()
	for key := range entry.follower.rows {
		return key
	}
	return ""
}

// PodCheck is a check over pods, or over pattern, that reads when; with evidence it reads bodies.
func PodCheck(id, pattern, when string, evidence map[string]string) check.Check {
	_, name, _ := strings.Cut(id, "/")
	one := acmeCheck(name, pattern, when, evidence)
	one.ID = id
	return one
}
