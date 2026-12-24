package factsource

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/omniview/backend/pkg/derived"
)

type unserved struct{}

func (unserved) Findings(string, string, checks.Query) checks.Snapshot           { return checks.Snapshot{} }
func (unserved) SetCheckFacts(string, string, map[string][]derived.CheckFinding) {}

// The keys held of a connection's findings go with them: a connection that is no longer served keeps no finding alive.
func TestNothingIsKeptOfAConnectionThatSaysNothing(t *testing.T) {
	s := New(unserved{}, unserved{})
	of := connection{plugin: "demo", id: "c1"}
	s.keys[of] = map[*checks.Finding]string{new(checks.Finding): "k"}

	s.rebuild(of)

	assert.Empty(t, s.keys)
}
