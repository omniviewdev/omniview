package desktop

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A request that is printed, whole or in part, shows nothing of a typed secret.
func TestAPrintedRequestShowsNoTypedSecret(t *testing.T) {
	var in setUpRequest
	require.NoError(t, json.Unmarshal([]byte(`{"signIn":{"type":"bearer","material":{"token":"typed-token-value"}}}`), &in))
	written, err := json.Marshal(in)
	require.NoError(t, err)
	for _, printed := range []string{
		fmt.Sprintf("%v %+v %#v", in, in, in), fmt.Sprintf("%v %+v %#v", *in.SignIn, *in.SignIn, in.SignIn.Material), string(written),
	} {
		assert.NotContains(t, printed, "typed-token-value")
	}
}
