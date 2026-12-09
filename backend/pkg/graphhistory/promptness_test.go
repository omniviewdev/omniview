package graphhistory_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

func TestPromptnessNamesTwoLevelsAndNothingElse(t *testing.T) {
	assert.True(t, graphhistory.PromptnessLive.Valid())
	assert.True(t, graphhistory.PromptnessEconomy.Valid())
	assert.False(t, graphhistory.Promptness("").Valid(), "a history that does not say its level says none, and none is not a level to give it")
	assert.False(t, graphhistory.Promptness("fast").Valid())
	assert.Equal(t, graphhistory.PromptnessLive, graphhistory.Promptness("live"), "the words are part of what a window reads in Info")
	assert.Equal(t, graphhistory.PromptnessEconomy, graphhistory.Promptness("economy"))
}
