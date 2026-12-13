package plugin

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
)

// What the credential service tells a window while nothing is stored is what it told before the credentials that plugins issue were
// listed beside the stored ones: the same lists, the same refusals in the same codes and words, and the same events. The transcript was
// recorded from the service of the commit before, call by call, and the test replays it: a word of it that changes is one that a window
// written then shows differently. It holds no call that stores something, because what a listed credential is told as has a field more
// now (its kind) by design.
const nothingStoredTranscript = `ListCredentials: []
ListCredentialBindings: []
GetCredentialStoreStatus: {"usable":true,"reason":"","recovery":"none"}
DeleteCredential: CREDENTIAL_NOT_FOUND omniview:resource/not-found 404 "Credential not found" "That credential no longer exists. Reload the list."
RenameCredential: CREDENTIAL_NOT_FOUND omniview:resource/not-found 404 "Credential not found" "That credential no longer exists. Reload the list."
ReplaceCredentialMaterial: CREDENTIAL_NOT_FOUND omniview:resource/not-found 404 "Credential not found" "That credential no longer exists. Reload the list."
CreateCredential with a type that is not declared: CREDENTIAL_TYPE_INVALID omniview:validation 422 "Credential type not accepted" "This plugin does not accept that kind of credential. Choose one of the types that the plugin lists."
CreateCredential with no label: CREDENTIAL_LABEL_INVALID omniview:validation 422 "Credential name not valid" "A credential's name must be 1 to 256 bytes of printable text. Enter another name."
CreateCredential of a plugin that does not run: CREDENTIAL_PLUGIN_NOT_BOUND omniview:plugin/not-loaded 404 "Credential support not available" "The plugin is not running with credential support, so its credentials cannot be created or replaced and its bindings cannot be changed until it is. Uninstalling the plugin removes them."
SetCredentialBinding: CREDENTIAL_NOT_FOUND omniview:resource/not-found 404 "Credential not found" "That credential no longer exists. Reload the list."
ClearCredentialBinding: {"result":"unchanged","stoppedMeanwhile":false}
`

func TestWithNothingStoredTheServiceTellsWhatItToldBeforeIssuedCredentialsWereListed(t *testing.T) {
	f := newBindingFixture(t)
	f.install(bindingPluginA, bindingInventory(bindingPluginA))
	events := &testRecordingEmitter{}
	service := NewCredentialService(f.pm, events, &answeringApprover{answer: nil})
	ctx := t.Context()
	const absent = "AAAAAAAAAAAAAAAAAAAAAAAAAA"
	held := materialOf(t, map[string]string{"token": "x"})

	var transcript strings.Builder
	told := func(call string, answer any, err error) {
		t.Helper()
		if err != nil {
			var app *apperror.AppError
			require.ErrorAs(t, err, &app, call)
			fmt.Fprintf(&transcript, "%s: %s %s %d %q %q\n", call, app.Code, app.Type, app.Status, app.Title, app.Detail)
			return
		}
		encoded, marshalErr := json.Marshal(answer)
		require.NoError(t, marshalErr, call)
		fmt.Fprintf(&transcript, "%s: %s\n", call, encoded)
	}

	listed, err := service.ListCredentials(ctx, bindingPluginA)
	told("ListCredentials", listed, err)
	bindings, err := service.ListCredentialBindings(ctx, bindingPluginA, "")
	told("ListCredentialBindings", bindings, err)
	told("GetCredentialStoreStatus", service.GetCredentialStoreStatus(ctx), nil)
	told("DeleteCredential", nil, service.DeleteCredential(ctx, bindingPluginA, absent))
	_, err = service.RenameCredential(ctx, bindingPluginA, absent, "another name")
	told("RenameCredential", nil, err)
	_, err = service.ReplaceCredentialMaterial(ctx, bindingPluginA, absent, held)
	told("ReplaceCredentialMaterial", nil, err)
	_, err = service.CreateCredential(ctx, bindingPluginA, CreateCredentialRequest{Type: "nothing.like/v1", Label: "a label", Material: held})
	told("CreateCredential with a type that is not declared", nil, err)
	_, err = service.CreateCredential(ctx, bindingPluginA, CreateCredentialRequest{Type: tokenOf(bindingPluginA), Label: "", Material: held})
	told("CreateCredential with no label", nil, err)
	_, err = service.CreateCredential(ctx, "not-installed", CreateCredentialRequest{Type: tokenOf(bindingPluginA), Label: "a label", Material: held})
	told("CreateCredential of a plugin that does not run", nil, err)
	set, err := service.SetCredentialBinding(ctx, bindingPluginA, "conn-1", api, absent, BindingApplyModeNextStart)
	told("SetCredentialBinding", set, err)
	cleared, err := service.ClearCredentialBinding(ctx, bindingPluginA, "conn-1", api, BindingApplyModeNextStart)
	told("ClearCredentialBinding", cleared, err)
	for _, event := range events.getEvents() {
		payload, marshalErr := json.Marshal(event.data)
		require.NoError(t, marshalErr, event.event)
		fmt.Fprintf(&transcript, "event %s: %s\n", event.event, payload)
	}

	require.Equal(t, nothingStoredTranscript, transcript.String())
}
