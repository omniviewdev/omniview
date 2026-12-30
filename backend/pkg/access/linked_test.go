package access_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
)

func linkedItem() access.LinkedResource {
	return access.LinkedResource{Direction: "from", Relationship: "mounts", Plugin: "other", Type: "gadgets", Connection: "West", Name: "claim", Hidden: false}
}

// TestLinkedEvidenceTravelsWithTheQuestion holds the member's JSON: the consent window decodes it strictly, member by member, and a question with none is the bytes it was.
func TestLinkedEvidenceTravelsWithTheQuestion(t *testing.T) {
	question := goldenConfirmation()
	question.LinkedEvidence = &access.LinkedEvidence{Items: []access.LinkedResource{linkedItem()}, Omitted: 2, Partial: true, Reason: ""}

	encoded, err := json.Marshal(question)
	require.NoError(t, err)
	require.True(t, strings.HasSuffix(string(encoded),
		`,"linkedEvidence":{"items":[{"direction":"from","relationship":"mounts","plugin":"other","type":"gadgets","connection":"West","name":"claim"}],"omitted":2,"partial":true}}`), string(encoded))
}

func TestLinkedEvidenceIsConsistentOnlyWhereItCanBeTrue(t *testing.T) {
	with := func(change func(*access.LinkedResource)) access.LinkedEvidence {
		one := linkedItem()
		change(&one)
		return access.LinkedEvidence{Items: []access.LinkedResource{one}, Omitted: 0, Partial: false, Reason: ""}
	}
	items := func(n int) []access.LinkedResource {
		list := make([]access.LinkedResource, n)
		for i := range list {
			list[i] = linkedItem()
		}
		return list
	}

	for name, evidence := range map[string]access.LinkedEvidence{
		"an item":          with(func(*access.LinkedResource) {}),
		"a hidden item":    with(func(r *access.LinkedResource) { r.Hidden, r.Direction, r.Name, r.Connection = true, "", "", "" }),
		"eight and more":   {Items: items(access.MaxLinkedEvidence), Omitted: 1, Partial: false, Reason: ""},
		"all left out":     {Items: nil, Omitted: 3, Partial: false, Reason: ""},
		"nothing was read": {Items: nil, Omitted: 0, Partial: true, Reason: ""},
		"not checked":      access.LinksNotChecked(),
		"at every bound": with(func(r *access.LinkedResource) {
			r.Relationship, r.Plugin, r.Type = strings.Repeat("r", 64), strings.Repeat("p", 128), strings.Repeat("t", 128)
			r.Connection, r.Name = strings.Repeat("c", 128), strings.Repeat("n", 256)
		}),
	} {
		require.True(t, evidence.Consistent(), name)
	}

	for name, evidence := range map[string]access.LinkedEvidence{
		"no link and nothing unread":      {Items: nil, Omitted: 0, Partial: false, Reason: ""},
		"a ninth item":                    {Items: items(access.MaxLinkedEvidence + 1), Omitted: 0, Partial: false, Reason: ""},
		"a count below none":              {Items: items(1), Omitted: -1, Partial: false, Reason: ""},
		"a reason beside items":           {Items: items(1), Omitted: 0, Partial: false, Reason: "notChecked"},
		"a reason beside partial":         {Items: nil, Omitted: 0, Partial: true, Reason: "notChecked"},
		"another reason":                  {Items: nil, Omitted: 0, Partial: false, Reason: "denied"},
		"a hidden item with a name":       with(func(r *access.LinkedResource) { r.Hidden, r.Direction, r.Connection = true, "", "" }),
		"a hidden item with a connection": with(func(r *access.LinkedResource) { r.Hidden, r.Direction, r.Name = true, "", "" }),
		"a hidden item with a direction":  with(func(r *access.LinkedResource) { r.Hidden, r.Name, r.Connection = true, "", "" }),
		"no direction where not hidden":   with(func(r *access.LinkedResource) { r.Direction = "" }),
		"another direction":               with(func(r *access.LinkedResource) { r.Direction = "up" }),
		"no relationship":                 with(func(r *access.LinkedResource) { r.Relationship = "" }),
		"no name where it is not hidden":  with(func(r *access.LinkedResource) { r.Name = "" }),
		"no plugin":                       with(func(r *access.LinkedResource) { r.Plugin = "" }),
		"no type":                         with(func(r *access.LinkedResource) { r.Type = "" }),
		"a long relationship":             with(func(r *access.LinkedResource) { r.Relationship = strings.Repeat("r", 65) }),
		"a long plugin":                   with(func(r *access.LinkedResource) { r.Plugin = strings.Repeat("p", 129) }),
		"a long type":                     with(func(r *access.LinkedResource) { r.Type = strings.Repeat("t", 129) }),
		"a long connection":               with(func(r *access.LinkedResource) { r.Connection = strings.Repeat("c", 129) }),
		"a long name":                     with(func(r *access.LinkedResource) { r.Name = strings.Repeat("n", 257) }),
	} {
		require.False(t, evidence.Consistent(), name)
	}
}
