package activity

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
)

// A 0.37.0 host sets a whole history aside that names the origin of a batch member.
func containsKey(data []byte, key string) bool {
	var members map[string]json.RawMessage
	_, held := members[key], json.Unmarshal(data, &members) == nil && members[key] != nil
	return held
}

func TestTheOriginOfABatchMemberIsNotSaved(t *testing.T) {
	origin := &access.Origin{Kind: "fix", CheckID: "p/c", CheckVersion: "1.0.0", FindingID: "one", FixID: "f", EvidenceHash: "h"}
	for _, member := range []bool{true, false} {
		data, err := storedRecord{Origin: origin, NativeAction: &storedNativeAction{BatchChild: member}}.MarshalJSON()
		require.NoError(t, err)
		assert.Equal(t, !member, len(data) > 0 && containsKey(data, "origin"), "member %v", member)
	}
}
