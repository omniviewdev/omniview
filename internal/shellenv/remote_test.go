package shellenv

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRemoteShellsReadsNamesAndAbsolutePathsSeparatedBySpacesOrCommas(t *testing.T) {
	shells, err := RemoteShells(DefaultRemoteShells)
	require.NoError(t, err)
	assert.Equal(t, []string{"bash", "zsh", "ash", "sh"}, shells)

	shells, err = RemoteShells(" fish,/opt/bin/bash ,\tksh93 ")
	require.NoError(t, err)
	assert.Equal(t, []string{"fish", "/opt/bin/bash", "ksh93"}, shells)

	for _, value := range []string{"", " , ", "bash;reboot", "$(reboot)", "-i", "bin/bash", "a b c d e f g h i", strings.Repeat("a", 129), "bash\nsh"} {
		_, refused := RemoteShells(value)
		assert.ErrorIs(t, refused, ErrRemoteShells, "%q", value)
	}
}
