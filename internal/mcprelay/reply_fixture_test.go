package mcprelay

import (
	"encoding/json"

	"github.com/omniviewdev/omniview/backend/pkg/toolcatalog"
)

// textReply is a reply of one block of text.
func textReply(text string) *toolcatalog.Reply {
	return &toolcatalog.Reply{Content: []toolcatalog.Text{{Text: text}}, StructuredContent: nil, IsError: false, ErrorCode: ""}
}

// indentedJSONReply is a reply whose text is the JSON of v written with indentation, and whose structured content is the same JSON compact: the reply of a plugin that
// writes its answer for a person to read.
func indentedJSONReply(v any) (*toolcatalog.Reply, error) {
	compact, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	indented, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return nil, err
	}
	return &toolcatalog.Reply{Content: []toolcatalog.Text{{Text: string(indented)}}, StructuredContent: compact, IsError: false, ErrorCode: ""}, nil
}
