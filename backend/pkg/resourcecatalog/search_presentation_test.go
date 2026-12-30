package resourcecatalog

import (
	"testing"

	"github.com/stretchr/testify/require"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The search metadata and the presentation of a type are copied: a change to what a caller holds never reaches the catalog.
func TestCatalogClonesSearchMetadataAndPresentation(t *testing.T) {
	declared := resourcev2.ResourceType{
		Type: "t", ShortNames: []string{"po"}, Categories: []string{"all"}, Keywords: []string{"pod"},
		Presentation: &resourcev2.TypePresentation{StatusField: resourcev2.FieldPath{"status", "phase"}},
	}
	cloned := cloneResourceType(declared)
	cloned.ShortNames[0], cloned.Categories[0], cloned.Keywords[0] = "x", "x", "x"
	cloned.Presentation.StatusField[0] = "x"

	require.Equal(t, []string{"po"}, declared.ShortNames)
	require.Equal(t, []string{"all"}, declared.Categories)
	require.Equal(t, []string{"pod"}, declared.Keywords)
	require.Equal(t, resourcev2.FieldPath{"status", "phase"}, declared.Presentation.StatusField)
}
