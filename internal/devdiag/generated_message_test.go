package devdiag

import (
	"encoding/base64"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/encoding/prototext"
	"google.golang.org/protobuf/proto"

	resourcepb "github.com/omniviewdev/plugin-sdk/proto/resource/v2"
	hostpb "github.com/omniviewdev/plugin-sdk/proto/v1/hostconnections"
)

// The generated messages that hold a delegation token print it: String, and so zap.Any and zap.Stringer, prototext and
// protojson. What the host's logs keep is what Redact leaves of that text.
func TestRedactTakesTheTokenOutOfAGeneratedMessage(t *testing.T) {
	// A token is random bytes, of which the encoders escape some. A marker among them tells what is left.
	token := []byte("\x01\"\\\nMARKERBYTES\x7f\xfe ,;'")
	input := &resourcepb.ActionInput{Action: "borrow", DelegationToken: token}
	for name, message := range map[string]proto.Message{
		"the input of an action": input,
		"a request":              &resourcepb.Request{Operation: &resourcepb.Request_Action{Action: input}},
		"a callback of a plugin": &hostpb.CallRequest{OwnerPlugin: "widgets", DelegationToken: token},
	} {
		text, err := prototext.Marshal(message)
		require.NoError(t, err)
		document, err := protojson.Marshal(message)
		require.NoError(t, err)
		stringer, ok := message.(fmt.Stringer)
		require.True(t, ok)
		for form, said := range map[string]string{
			"String":            stringer.String(),
			"prototext":         string(text),
			"protojson":         string(document),
			"protojson, quoted": fmt.Sprintf("body=%q", document),
		} {
			for _, out := range []string{Redact(said), RedactLines(said)} {
				require.NotContains(t, out, "MARKERBYTES", "%s as %s: %s", name, form, out)
				require.NotContains(t, out, base64.StdEncoding.EncodeToString(token), "%s as %s: %s", name, form, out)
			}
		}
	}
}
