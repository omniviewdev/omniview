package actions

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// A map with a hidden member has a row that says nothing and a row for each member: what is shown there is not hidden.
func TestHiddenValuesAreThoseThatNoRowShows(t *testing.T) {
	login := resourcev2.Value{Kind: mcpMapKind, Map: map[string]resourcev2.Value{"user": stringValue("slow-"), "password": stringValue("hunter2")}}
	whole := resourcev2.Value{Kind: mcpMapKind, Map: map[string]resourcev2.Value{"a": stringValue("inner")}}
	object := resourcev2.Value{Kind: mcpMapKind, Map: map[string]resourcev2.Value{"login": login, "whole": whole, "size": stringValue("large")}}
	rows := []access.Change{{Path: "/login"}, {Path: "/login/password"}, {Path: "/login/user", After: `"slow-"`}, {Path: "/size", After: `"large"`}, {Path: "/whole"}}
	require.Equal(t, []resourcev2.Value{stringValue("hunter2"), whole}, hiddenValues(rows, object))
}
