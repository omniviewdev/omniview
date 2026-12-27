package mcprelay

import (
	"testing"

	"github.com/stretchr/testify/assert"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

func TestTheObjectOfARunIsWhatTheHostReadElseWhatTheCallNames(t *testing.T) {
	named := func(id string) *resourcev2.ResourceReference {
		return &resourcev2.ResourceReference{Address: resourcev2.ResourceAddress{ID: id}}
	}
	var none resourceInvocation
	assert.Empty(t, runObject(&none))

	asked := none
	asked.args.Reference = named("asked\nfor")
	assert.Equal(t, "asked for", runObject(&asked))

	read := asked
	read.observed = &resourcev2.Record{Reference: *named("api")}
	assert.Equal(t, "api", runObject(&read))
}
