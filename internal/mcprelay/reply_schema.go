package mcprelay

import (
	"bytes"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
)

// askOutputChanged is the sentence of the reply to a tool that declares an output schema when the answer, once the host removed text from it, is no longer one that the schema accepts.
// It is the host's own words: no byte of the answer, of the tool or of the plugin is in it. It says first that the tool ran, because a tool that changes something has changed it.
const askOutputChanged = "OUTPUT_CHANGED: The tool ran and returned an answer. Text was removed from it (a credential or control characters), and what is left does not match the tool's declared output, so it is shown as text only. Do not run the tool again to see it."

// askOutputChangedTooLarge is the sentence of the same reply when the answer, as text, is larger than a reply can hold at the person's size: the answer is not shown at all, and the sentence says
// so. It is the host's own words, fixed, with no byte of the plugin in it.
const askOutputChangedTooLarge = "OUTPUT_CHANGED: The tool ran and returned an answer. Text was removed from it (a credential or control characters), what is left does not match the tool's declared output, and it is larger than a reply can hold at this size, so it is not shown. Do not run the tool again to see it; a larger response size shows it."

// outputBroken says whether what the host did to an answer made an answer that its tool's output schema accepted into one that it does not. written is what the tool returned and shown is
// what the host would send: its credentials removed and its text made canonical. A string that a schema constrains (an enum, a length) can be replaced by "[REDACTED]", and the host never
// weakens a redaction to satisfy a schema: such an answer is not sent as a success that claims the schema (see [replyFrame.changedAnswer]).
//
// The schema is the validator of the SDK, compiled with the descriptor: it reads numbers as their exact text, as the SDK does, so an integer outside the range of a float or a number a float cannot
// hold neither rejects an answer nor changes it. Only whether each document is accepted is read: what the validator says of a document that is not is never kept, because it is not the host's
// sentence. An answer that the host did not change is the tool's own, valid or not, and is not the host's doing. An answer that the validator cannot read (larger than the SDK's work budget for a
// document) is not told apart from a valid one, as before this rule.
func outputBroken(validator *sdkaction.Validator, written, shown []byte) bool {
	if validator == nil || bytes.Equal(written, shown) {
		return false
	}
	return validator.ValidateJSON(written) == nil && validator.ValidateJSON(shown) != nil
}

// changedAnswer is the reply to an answer that the host changed into one that its tool's output schema rejects: an error, with no structured content, because a client that checks the schema
// throws on structured content that does not conform. It holds the host's sentence, then the answer as a success would have shown it (redacted, quoted once as the data of the source), and the
// provenance. When the whole does not fit the size it is the second sentence alone, which says that the answer is not shown: the answer is never cut into another fact.
func (f replyFrame) changedAnswer(shown []byte) *mcp.CallToolResult {
	out := errorResult(askOutputChanged)
	out.Meta = mcp.Meta{provenanceKey: provenance{Plugin: f.source.Plugin, Kind: f.source.Kind, Connection: f.source.Connection}}
	out.Content = append(out.Content, &mcp.TextContent{Text: agentout.Quote(f.source, string(shown)), Meta: nil, Annotations: nil})
	if size, err := encodedSize(out); err != nil || size > f.size {
		out.Content = []mcp.Content{&mcp.TextContent{Text: askOutputChangedTooLarge, Meta: nil, Annotations: nil}}
	}
	return out
}
