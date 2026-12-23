package problems

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// A check that gains or loses its fix says another thing of the same problem.
func TestARecordThatGainsAFixSaysAnotherThing(t *testing.T) {
	a := Record{Key: "f:1", Title: "one"}
	b := a
	b.Fixable = true

	assert.False(t, same(&a, &b))
}
