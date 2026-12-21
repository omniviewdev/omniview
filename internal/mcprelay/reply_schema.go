package mcprelay

import (
	"bytes"
	"encoding/json"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// askOutputRedacted is the sentence of the reply to a tool that declares an output schema when the answer, once the host removed its credentials, is no longer one that the schema accepts.
// It is the host's own words: no byte of the answer, of the tool or of the plugin is in it.
const askOutputRedacted = "OUTPUT_REDACTED: The answer held a credential that was removed, and what is left does not match the tool's declared output, so none of it is shown."

// redactionBreaksSchema says whether removing the credentials from written, which gave shown, made an answer that its tool's output schema accepted into one that it does not. A string
// that a schema constrains (an enum, a length, a pattern) can be replaced by "[REDACTED]", and the host never weakens a redaction to satisfy a schema: such an answer is not sent as a
// success that claims the schema (see [replyFrame.unfit]).
//
// The answer is read twice only when the redaction changed it: an answer that redaction left as it was is the plugin's own, valid or not, and is not the redaction's doing. A schema that
// cannot be resolved cannot say that the answer is valid, so a changed answer under it is taken as broken; the catalog already refuses such a schema, so this is not reached.
func redactionBreaksSchema(schema map[string]any, written, shown []byte) bool {
	if len(schema) == 0 || bytes.Equal(written, shown) {
		return false
	}
	encoded, err := json.Marshal(schema)
	if err != nil {
		return true
	}
	var declared jsonschema.Schema
	if json.Unmarshal(encoded, &declared) != nil {
		return true
	}
	resolved, err := declared.Resolve(nil)
	if err != nil {
		return true
	}
	return accepts(resolved, written) && !accepts(resolved, shown)
}

// accepts says whether the JSON in doc is a value that the schema accepts. A document that is not JSON is not.
func accepts(schema *jsonschema.Resolved, doc []byte) bool {
	var value any
	if json.Unmarshal(doc, &value) != nil {
		return false
	}
	return schema.Validate(value) == nil
}

// unfit is the reply to an answer that redaction made invalid: an error, because a client that checks the output schema of a tool throws on a success whose structured content it
// does not accept. It holds the host's sentence, the provenance, and no copy of the answer.
func (f replyFrame) unfit() *mcp.CallToolResult {
	out := errorResult(askOutputRedacted)
	out.Meta = mcp.Meta{provenanceKey: provenance{Plugin: f.source.Plugin, Kind: f.source.Kind, Connection: f.source.Connection}}
	return out
}
