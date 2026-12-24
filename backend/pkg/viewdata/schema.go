package viewdata

import (
	"encoding/json"

	"github.com/omniviewdev/omniview/backend/pkg/resourcecatalog"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The schema arm answers the bindings of the source schema: the schema of a type of a connection, or of one field of it. The resource catalog resolves it ([SchemaOwner]), and reads
// it again only when the plugin's catalog changes revision. A list never opens a schema binding.

// KindSchema is the kind of the event that tells a window the answer of a schema binding.
const KindSchema = "schema"

// SchemaPayload is what the schema arm tells a window: the one answer that the binding names. A binding with no path asks for the whole type, and the answer carries the document
// that the editor draws; a binding with a path asks for one field, and the answer carries the field and the fields below it.
type SchemaPayload struct {
	// Type is the resource type that the answer is of.
	Type string `json:"type"`
	// Target is the representation of the type that the schema is the schema of.
	Target resourcev2.SchemaTarget `json:"target"`
	// Observation names this read of the schema: two reads that find the same schema in the same state have the same observation.
	Observation string `json:"observation"`
	// Status says what the catalog found.
	Status SchemaStatus `json:"status"`
	// Code is the reviewed machine code of a status that is not available.
	Code string `json:"code,omitempty"`
	// SchemaRevision is the revision that the plugin gave the schema.
	SchemaRevision string `json:"schemaRevision,omitempty"`
	// Dialect is the dialect that the plugin wrote the schema in.
	Dialect string `json:"dialect,omitempty"`
	// Root names the definition of the document that the whole type starts at. A binding with a path has none.
	Root string `json:"root,omitempty"`
	// Document is the host-rendered draft-07 document of the whole type. A binding with a path has none.
	Document *SchemaDocument `json:"document,omitempty"`
	// Field describes the field that the path names, as the catalog lists it among the fields of its parent. The whole type has none.
	Field *resourcecatalog.FieldInfo `json:"field,omitempty"`
	// Fields are the fields one tier below the path. A binding with no path has none.
	Fields []resourcecatalog.FieldInfo `json:"fields,omitempty"`
	// Overlay says what the host can check for the type, and what the plugin declares natively. A binding with no path has none.
	Overlay *resourcecatalog.TypeOverlay `json:"overlay,omitempty"`
	// Truncated says that the catalog listed some of the fields below the path and not all, and TruncationReason is the bound it met.
	Truncated        bool   `json:"truncated,omitempty"`
	TruncationReason string `json:"truncationReason,omitempty"`
}

// SchemaDocument is the document of the whole type, rendered for the editor.
type SchemaDocument struct {
	// DocumentID is the digest of the document, hex.
	DocumentID string `json:"documentId"`
	// Schema is the document, as JSON.
	Schema json.RawMessage `json:"schema"`
}

type (
	// SchemaOwner is the owner of the schemas that the schema arm shares.
	SchemaOwner = AnswerOwner[SchemaBinding, SchemaPayload]
	// SchemaReader reads one schema binding for one audience.
	SchemaReader = AnswerReader[SchemaPayload]
	// SchemaArm is the arm of the data plane that reads schemas.
	SchemaArm = AnswerArm[SchemaBinding, SchemaPayload]
)

var _ Arm = (*SchemaArm)(nil)

// NewSchemaArm makes the arm over an owner of schemas.
func NewSchemaArm(owner SchemaOwner, delivery *Delivery, options ...AnswerOption) *SchemaArm {
	return newAnswerArm(answerKind[SchemaBinding, SchemaPayload]{
		source: SourceSchema, event: KindSchema,
		put: func(event *Event, answer *SchemaPayload) { event.Schema = answer },
		finding: func(answer SchemaPayload) AnswerFinding {
			return AnswerFinding{Pending: false, Status: answer.Status, Code: answer.Code, Truncation: answer.TruncationReason}
		},
		state: StateOfSchema,
		// Avoid encoding an ID that alone cannot fit.
		oversized: func(answer SchemaPayload, limit int) bool {
			return answer.Target.Representation != nil && len(answer.Target.Representation.ID) > limit
		},
	}, owner, delivery, options)
}
