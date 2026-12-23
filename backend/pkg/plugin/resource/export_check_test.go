package resource

import (
	"testing"

	"github.com/stretchr/testify/require"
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
