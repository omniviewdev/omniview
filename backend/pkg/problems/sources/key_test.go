package sources

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestAKeyOfLongIdsIsTheirDigest(t *testing.T) {
	long := strings.Repeat("c", 4000)

	one, other := keyOf("connection", long+"1"), keyOf("connection", long+"2")

	assert.Less(t, len(one), 100)
	assert.NotEqual(t, one, other)
	assert.Equal(t, "connection:short", keyOf("connection", "short"))
}
