package writegatetest

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

// RequireTold holds what a window gets of a refused send: the text of the error is all that crosses to it, and it shows the title and the detail.
func RequireTold(t *testing.T, err error) {
	t.Helper()
	require.Error(t, err)
	var told struct {
		Type   string `json:"type"`
		Code   string `json:"code"`
		Title  string `json:"title"`
		Detail string `json:"detail"`
	}
	require.NoError(t, json.Unmarshal([]byte(err.Error()), &told), "%s", err.Error())
	require.Equal(t, "FORBIDDEN", told.Code)
	require.Equal(t, Refusal, told.Detail)
	require.NotEmpty(t, told.Title)
	require.NotEmpty(t, told.Type)
}
