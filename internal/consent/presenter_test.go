//go:build !server && !mcp && ((darwin && !ios && cgo && !purego && !private_mac_apis) || (linux && !android && cgo && !purego) || windows)

package consent

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestDecisionProofOnlyAcceptsExactRequest(t *testing.T) {
	d := newTestDialog(t.Context())
	issueTestPrompt(t, d)
	d.choose(true)
	proof := d.proof()
	for _, different := range []func(*prompt){
		func(p *prompt) { p.Request.ID = "stale-request" },
		func(p *prompt) { p.Challenge = "other-process" },
		func(p *prompt) { p.Deadline = time.Now().Add(-time.Second) },
	} {
		other := d.prompt
		different(&other)
		approved, err := verifyProof(other, proof)
		require.Error(t, err)
		require.False(t, approved)
	}
	approved, err := verifyProof(d.prompt, proof)
	require.NoError(t, err)
	require.True(t, approved)
}

func TestDecisionProofRejectsExtraOutput(t *testing.T) {
	d := newTestDialog(t.Context())
	issueTestPrompt(t, d)
	d.choose(true)
	encoded, err := encodePayload(d.proof(), maxProofBytes)
	require.NoError(t, err)
	var output proofBuffer
	require.NoError(t, writePacket(&output, encoded))
	_, err = output.Write([]byte{'\n'})
	require.NoError(t, err)
	_, err = output.proof()
	require.Error(t, err)
}

func TestConsentPromptDoesNotTruncateOverflowingArguments(t *testing.T) {
	request := newTestDialog(t.Context()).prompt
	request.Request.Stage = "action-batch"
	request.Request.ArgumentsJSON = `{"input":"` + strings.Repeat("<", 1<<20) + `"}`
	body, err := encodePayload(request, maxPromptBytes)
	require.NoError(t, err)

	var decoded prompt
	require.NoError(t, decodeJSON(strings.NewReader(string(body)), &decoded))
	require.Equal(t, request.Request.ArgumentsJSON, decoded.Request.ArgumentsJSON)

	// These bytes fit before JSON escaping, but the real prompt envelope exceeds the cap.
	request.Request.ArgumentsJSON = `{"input":"` + strings.Repeat("<", maxPromptBytes/6) + `"}`
	body, err = encodePayload(request, maxPromptBytes)
	require.ErrorIs(t, err, errUnavailable)
	require.Nil(t, body)
}

func TestConsentChildDoesNotInheritHostDebugOrProfile(t *testing.T) {
	profile := t.TempDir()
	env := childEnvironment(profile, []string{
		"HOME=/host", "XDG_DATA_HOME=/host", "FRONTEND_DEVSERVER_URL=http://localhost:1234",
		"WAILS_MCP_PORT=1234", "WEBKIT_INSPECTOR_SERVER=localhost:1234", "WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS=debug",
		"OMNIVIEW_STATE_DIR=/host", "DISPLAY=:10", "XDG_RUNTIME_DIR=/session",
	})
	require.Contains(t, env, "HOME="+profile)
	require.Contains(t, env, "XDG_DATA_HOME="+profile)
	require.Contains(t, env, "DISPLAY=:10")
	require.Contains(t, env, "XDG_RUNTIME_DIR=/session")
	require.NotContains(t, env, "HOME=/host")
	require.NotContains(t, env, "XDG_DATA_HOME=/host")
	require.NotContains(t, env, "FRONTEND_DEVSERVER_URL=http://localhost:1234")
	require.NotContains(t, env, "WAILS_MCP_PORT=1234")
	require.NotContains(t, env, "WEBKIT_INSPECTOR_SERVER=localhost:1234")
	require.NotContains(t, env, "WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS=debug")
	require.NotContains(t, env, "OMNIVIEW_STATE_DIR=/host")
}

func TestConsentPreservesDisplayAuthenticationButNotHome(t *testing.T) {
	home := t.TempDir()
	profile := t.TempDir()
	env := childEnvironment(profile, []string{
		"HOME=" + home, "DISPLAY=:2", "XDG_SESSION_TYPE=wayland",
		"GDK_BACKEND=wayland,x11", "GDK_BACKEND=broadway",
	})
	require.Contains(t, env, "XAUTHORITY="+filepath.Join(home, ".Xauthority"))
	require.Contains(t, env, "HOME="+profile)
	require.Contains(t, env, "XDG_SESSION_TYPE=wayland")
	require.Contains(t, env, "GDK_BACKEND=wayland,x11")
	require.NotContains(t, env, "GDK_BACKEND=broadway")
	require.NotContains(t, env, "HOME="+home)

	authority := filepath.Join(home, "authority")
	withExplicit := childEnvironment(profile, []string{"HOME=" + home, "DISPLAY=:2", "XAUTHORITY=" + authority})
	require.Contains(t, withExplicit, "XAUTHORITY="+authority)
	require.NotContains(t, withExplicit, "XAUTHORITY="+filepath.Join(home, ".Xauthority"))
}

func TestConsentPreservesGTKWildcardFallbackWithoutBrowserBackend(t *testing.T) {
	profile := t.TempDir()
	wayland := childEnvironment(profile, []string{"GDK_BACKEND=wayland,*"})
	require.Contains(t, wayland, "GDK_BACKEND=wayland,x11")

	x11 := childEnvironment(profile, []string{"GDK_BACKEND=x11,broadway,*"})
	require.Contains(t, x11, "GDK_BACKEND=x11,wayland")
	require.NotContains(t, x11, "GDK_BACKEND=x11,broadway,*")
}
