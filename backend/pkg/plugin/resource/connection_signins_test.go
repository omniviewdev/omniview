package resource

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/omniviewdev/plugin-sdk/pkg/link"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

// The host reads how its listed connections sign in, each value of a core kind in its normal form; a window reads
// nothing of it.
func TestTheHostReadsHowListedConnectionsSignInAndAWindowDoesNot(t *testing.T) {
	signsIn := types.Connection{
		ID: "a", Name: "A",
		SignIn: link.SignIns{{Kind: link.KindAWSProfile, Value: "prod@0123456789abcdef", Parameters: map[string]string{"role": "arn:x"}}},
		Keys:   []link.ConnectionKey{{Kind: link.KindHTTPOrigin, Value: "HTTPS://SSO.Example.com:443/start"}, {Kind: "other.kind", Value: "x"}},
	}
	ctrl := newJoinedController()
	ctrl.connections["p"] = []types.Connection{signsIn, {ID: "b", Name: "B"}}

	got := ListedSignIns(ctrl)

	assert.Equal(t, map[string]map[string]SignInValues{"p": {"a": {
		Holds:  []link.ConnectionKey{{Kind: link.KindHTTPOrigin, Value: "https://sso.example.com"}},
		Refers: []link.ConnectionKey{{Kind: link.KindAWSProfile, Value: "prod@0123456789abcdef"}},
	}}}, got)
	forWindow(&signsIn)
	assert.Nil(t, signsIn.SignIn)
	assert.Nil(t, signsIn.Keys)
}
