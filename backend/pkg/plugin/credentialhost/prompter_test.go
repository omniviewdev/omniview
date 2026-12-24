package credentialhost

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/omniviewdev/plugin-sdk/pkg/credential"
)

// recordingPrompter records the prompts it is given, and presents each.
type recordingPrompter struct{ calls []string }

func (p *recordingPrompter) Present(_ context.Context, plugin, operation string, _ credential.Prompt) (credential.PromptDisposition, error) {
	p.calls = append(p.calls, plugin+"/"+operation)
	return credential.PromptPresented, nil
}

// A prompt is the Prompter's to present, for the plugin of the bind, until the Generation is closed.
func TestAGenerationForwardsPromptsToItsPrompterUntilItIsClosed(t *testing.T) {
	prompts := &recordingPrompter{}
	gen := NewGeneration(testPlugin, nil, prompts)
	device := credential.DeviceCodePrompt{VerificationURI: "https://device.example.test/", UserCode: "ABCD"}

	disposition, err := gen.Prompt(t.Context(), "operation", device)
	require.NoError(t, err)
	require.Equal(t, credential.PromptPresented, disposition)
	require.Equal(t, []string{testPlugin + "/operation"}, prompts.calls, "the Prompter is told whose bind the prompt came over")

	gen.Close()
	_, err = gen.Prompt(t.Context(), "operation", device)
	require.Equal(t, codes.PermissionDenied, status.Code(err))
	require.Len(t, prompts.calls, 1, "a retired bind's prompt reaches nobody")
}
