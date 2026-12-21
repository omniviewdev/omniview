package viewdata

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// The size allowance of a graph binding: one without a plugin keeps all of what it had before the member existed, and one that names a plugin is charged for the member and for nothing else.
func TestAGraphBindingIsChargedForThePluginMemberOnlyWhenItIsThere(t *testing.T) {
	envelope := len(`{"binding":"` + BindingVersion + `","source":"` + string(SourceGraph) + `","read":"","request":}`)
	request := func(size int) json.RawMessage { return json.RawMessage(`{` + strings.Repeat(" ", size-2) + `}`) }

	unmarked := MaxBindingBytes - envelope - len("find")
	require.NoError(t, GraphBinding{Read: "find", Request: request(unmarked)}.validate(), "an unmarked binding at the old maximum is accepted")
	require.Error(t, GraphBinding{Read: "find", Request: request(unmarked + 1)}.validate())

	marked := unmarked - len("acme") - len(`"plugin":"",`)
	require.NoError(t, GraphBinding{Plugin: "acme", Read: "find", Request: request(marked)}.validate(), "a marked binding at its maximum is accepted")
	require.Error(t, GraphBinding{Plugin: "acme", Read: "find", Request: request(marked + 1)}.validate())
}
