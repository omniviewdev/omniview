package mcprelay

import (
	"encoding/json"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
)

// textReply is a reply of one block of text.
func textReply(text string) *actions.MCPReply {
	return &actions.MCPReply{Content: []actions.MCPText{{Text: text}}, StructuredContent: nil, IsError: false, ErrorCode: ""}
}

// indentedJSONReply is a reply whose text is the JSON of v written with indentation, and whose structured content is the same JSON compact: the reply of a plugin that
// writes its answer for a person to read.
func indentedJSONReply(v any) (*actions.MCPReply, error) {
	compact, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	indented, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return nil, err
	}
	return &actions.MCPReply{Content: []actions.MCPText{{Text: string(indented)}}, StructuredContent: compact, IsError: false, ErrorCode: ""}, nil
}
