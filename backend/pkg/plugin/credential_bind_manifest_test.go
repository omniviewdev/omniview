package plugin

import (
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	"github.com/omniviewdev/plugin-sdk/pkg/credential"
	"github.com/omniviewdev/plugin-sdk/pkg/sdk"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
	pb "github.com/omniviewdev/plugin-sdk/proto/v1/credential"
)

// The credential capability is the installed manifest's to grant (credential_bind.go): what a plugin whose manifest does
// not declare it sees of the host, and what the host does for one that does.

// undeclaredByTheManifest is a capability that the manifests of the plugins of these tests declare in place of the
// credential capability.
const undeclaredByTheManifest = "resource"

// A plugin whose manifest does not declare the capability is spoken to as it was before the host could bind one. The
// child writes down every call it receives, to a service it serves and to one it does not, so that what the host asked of
// it while it loaded is the host's own detection of what it advertises and nothing more: one request of its lifecycle
// and, when it has none, one probe of each service it may serve.
func TestAPluginWhoseManifestDoesNotDeclareTheCapabilityIsSpokenToAsBefore(t *testing.T) {
	const capabilities = "/omniview.sdk.lifecycle.v1.PluginLifecycle/GetCapabilities"
	probes := []string{
		"/omniview.sdk.settings.v1.SettingsPlugin/ListSettings",
		"/com.omniview.pluginsdk.ResourcePlugin/GetResourceGroups",
		"/com.omniview.pluginsdk.ExecPlugin/GetSupportedResources",
		"/com.omniview.pluginsdk.NetworkerPlugin/GetSupportedPortForwardTargets",
		"/com.omniview.pluginsdk.LogPlugin/GetSupportedResources",
		"/com.omniview.pluginsdk.MetricPlugin/GetSupportedResources",
	}
	for _, test := range []struct {
		name, mode string
		asked      []string
	}{
		{"a plugin with a lifecycle", credentialModePlain, []string{capabilities}},
		{"a plugin with no lifecycle", credentialModeNoLifecycle, append([]string{capabilities}, probes...)},
	} {
		t.Run(test.name, func(t *testing.T) {
			pm, _, _ := newCredentialBindManager(t)
			pids := installCredentialPlugin(t, pm, test.mode, undeclaredByTheManifest)
			made := watchCredential(pm, nil)

			_, err := pm.LoadPlugin(credentialPluginID, nil)
			t.Cleanup(func() { _ = pm.UnloadPlugin(credentialPluginID) })

			require.NoError(t, err)
			require.Equal(t, test.asked, credentialHeardBy(t, pids), "the host asked what it has always asked of a plugin, once")
			watches := made()
			require.Len(t, watches, 1)
			require.Equal(t, credentialCounts{}, watches[0].counts(), "the host held no client of the capability")
			_, err = watches[0].PluginBackend.Dispense(credential.PluginID)
			require.Error(t, err, "the plugin set the process was launched with has no client of the capability")
			_, bound := boundCredentialOf(pm, credentialPluginID)
			require.False(t, bound)
		})
	}
}

// A process that advertises the capability when it runs, and serves it, is ignored when its manifest does not declare
// it: nothing is dispensed, asked or bound, and the host has no controller that an advertisement of it could start.
func TestARuntimeAdvertisementOfTheCredentialCapabilityIsIgnored(t *testing.T) {
	pm, _, _ := newCredentialBindManager(t)
	pids := installCredentialPlugin(t, pm, credentialModeUndeclared, undeclaredByTheManifest)
	made := watchCredential(pm, nil)

	_, err := pm.LoadPlugin(credentialPluginID, nil)
	t.Cleanup(func() { _ = pm.UnloadPlugin(credentialPluginID) })

	require.NoError(t, err)
	watches := made()
	require.Len(t, watches, 1)
	advertised, err := watches[0].DetectCapabilities()
	require.NoError(t, err)
	require.Contains(t, advertised, credential.PluginID, "the process advertises the capability, and its manifest does not declare it")
	require.Equal(t, credentialCounts{}, watches[0].counts(), "the host did nothing about it")
	require.Empty(t, credentialHeardBy(t, pids), "the credential service the process serves was never called")
	require.Nil(t, pm.controllerFor(sdktypes.CapabilityCredential), "nothing starts for an advertisement of the capability")
	_, bound := boundCredentialOf(pm, credentialPluginID)
	require.False(t, bound)
}

// A plugin whose manifest declares the capability must serve it: the host binds it, and a process that does not serve the
// capability fails the load as one that refused to negotiate, and is ended.
func TestAPluginWhoseManifestDeclaresTheCapabilityMustServeIt(t *testing.T) {
	pm, recorder, _ := newCredentialBindManager(t)
	pids := installCredentialPlugin(t, pm, credentialModePlain)
	before := goroutinesByCreator()

	_, err := pm.LoadPlugin(credentialPluginID, nil)

	requireFailedCredentialLoad(t, pm, err, bindNegotiationRefused)
	processEnds(t, pids)
	requireGoroutinesBackTo(t, before, "a bind that failed leaves no goroutine of its own", credentialBindCreators()...)
	require.Equal(t, []string{pb.CredentialPlugin_Negotiate_FullMethodName}, credentialHeardBy(t, pids),
		"the host asked the process for the capability, and for nothing else of it")
	events := recorder.getEvents()
	require.Equal(t, toldOf(credentialPluginID, "failed"), toldUnloaded(t, events), "the window is told a code: %v", names(events))
}

// The transport is launched for a plugin whose manifest declares the capability, one for each process, and for no other.
func TestTheCredentialTransportIsLaunchedOnlyForAPluginWhoseManifestDeclaresTheCapability(t *testing.T) {
	accepted := plugintypes.AcceptedProtocols()
	options := sdk.GRPCDialOptions()
	undeclared := config.PluginMeta{ID: "plain", Capabilities: []string{"resource", "exec"}}
	declared := config.PluginMeta{ID: "keys", Capabilities: []string{"resource", credential.PluginID}}

	plugins, dial := credentialLaunch(undeclared, versionedPlugins(), options)
	require.Len(t, dial, len(options), "no dial option is added for a plugin that does not declare the capability")
	for number, set := range plugins {
		require.NotContains(t, set, credential.PluginID, "protocol %d", number)
		if accepted.Contains(number) {
			require.Len(t, set, len(capabilityClients()), "protocol %d keeps the clients it had", number)
		}
	}

	first, firstDial := credentialLaunch(declared, versionedPlugins(), sdk.GRPCDialOptions())
	second, _ := credentialLaunch(declared, versionedPlugins(), sdk.GRPCDialOptions())
	require.Len(t, firstDial, len(options)+1, "the dial option of the transport is added")
	for number, set := range first {
		if !accepted.Contains(number) {
			require.Empty(t, set, "protocol %d is only named", number)
			continue
		}
		transport, ok := set[credential.PluginID].(*credential.Plugin)
		require.True(t, ok, "protocol %d carries the transport", number)
		require.Len(t, set, len(capabilityClients())+1)
		require.NotSame(t, transport, second[number][credential.PluginID], "one transport for each process, never shared")
	}
}

// goroutineStacksHolding is the stacks of the goroutines of this process that hold frame, for a test to say what they
// are waiting on.
func goroutineStacksHolding(frame string) string {
	var dump string
	for size := 1 << 16; ; size *= 2 {
		buffer := make([]byte, size)
		if written := runtime.Stack(buffer, true); written < size {
			dump = string(buffer[:written])
			break
		}
	}
	var found []string
	for _, block := range strings.Split(dump, "\n\n") {
		if strings.Contains(block, frame) {
			found = append(found, block)
		}
	}
	return strings.Join(found, "\n\n")
}

// A plugin process that is alive and does not answer (a stopped or wedged one, as opposed to a dead one) is not waited
// for by the retirement of its bind: the bind has left the holder when the retirement returns, with the process still
// stopped. The stop of the callback server waits on the process's connection, which a process that does not answer does
// not close, until the connection's keepalive gives it up (about 40 seconds); the retirement does not wait for it, and
// the stop ends, with nothing of the bind left behind, when the process does.
func TestRetiringABindDoesNotWaitForAProcessThatDoesNotAnswer(t *testing.T) {
	if !freezeSupported() {
		t.Skip("a process cannot be stopped by a signal on this OS")
	}
	pm, _, _ := newCredentialBindManager(t)
	pids := installCredentialPlugin(t, pm, credentialModeSDK)
	before := goroutinesByCreator()
	loadCredentialPlugin(t, pm)
	requireBindGoroutines(t, before)
	pid := pidsIn(t, pids)[0]
	// Ended before the unload that loadCredentialPlugin registered, so that the unload has no stopped process to wait on.
	t.Cleanup(func() { killProcess(pid) })

	require.NoError(t, freezeProcess(pid))
	require.Eventually(t, func() bool {
		stopped, known := processStopped(pid)
		return stopped || !known
	}, 10*time.Second, 5*time.Millisecond, "the process is stopped")

	returned := make(chan struct{})
	go func() {
		defer close(returned)
		pm.retireCredential(credentialPluginID)
	}()
	// The time given is only the backstop that fails the test: a retirement that does not wait returns at once.
	select {
	case <-returned:
	case <-time.After(15 * time.Second):
		require.FailNow(t, "the retirement of a bind waited for a process that does not answer",
			"what its stop is waiting on:\n%s", goroutineStacksHolding("(*hostBinding).stop"))
	}

	if stopped, known := processStopped(pid); known {
		require.True(t, stopped, "the process is still stopped when the retirement has returned")
	}
	_, bound := boundCredentialOf(pm, credentialPluginID)
	require.False(t, bound)
	t.Logf("the stop of the callback server, waiting on the stopped process:\n%s", goroutineStacksHolding("(*hostBinding).stop"))

	killProcess(pid)
	requireProcessEnds(t, pid)
	pm.credentialBinds.stopping.Wait()
	requireGoroutinesBackTo(t, before, "the stop ends with the process, and nothing of the bind is left", credentialBindCreators()...)
}
