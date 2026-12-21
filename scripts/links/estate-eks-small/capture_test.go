package main

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/omniviewdev/plugin-sdk/pkg/link"
	resource "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

func TestTheCatalogCaptureKeepsTheTypesThatDeclareKeysOrRecordTheirListsAndCountsAll(t *testing.T) {
	t.Parallel()
	catalog := resource.Catalog{
		Provider: "p", Revision: "a token that differs on each start",
		Types: []resource.ResourceType{
			{Type: "z"},
			{Type: "listed", History: &resource.HistoryPolicy{RecordListings: true}},
			{Type: "private", History: &resource.HistoryPolicy{}},
			{Type: "keyed", Keys: []link.KeyField{{Kind: link.KindAWSARN, Path: "Arn"}}},
		},
	}

	captured := captureCatalog(catalog)

	assert.Equal(t, 4, captured.TypeCount)
	names := make([]string, 0, len(captured.Types))
	for _, kept := range captured.Types {
		names = append(names, kept.Type)
	}
	assert.Equal(t, []string{"keyed", "listed"}, names, "by name, and only those that a link can read or the history records")
}
