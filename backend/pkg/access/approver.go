package access

import (
	"context"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

// Origin identifies the finding behind a fix or rollback. Only a rollback names an earlier run.
// The host supplies the origin independently of both the caller's identity and the action input.
type Origin struct {
	Kind         string `json:"kind"`
	CheckID      string `json:"checkID"`
	CheckVersion string `json:"checkVersion"`
	FindingID    string `json:"findingID"`
	FixID        string `json:"fixID"`
	EvidenceHash string `json:"evidenceHash,omitempty"`
	OfRun        string `json:"ofRun,omitempty"`
}

// Validate applies the journal's bounds before a run is admitted.
func (o Origin) Validate() error {
	return graphhistory.ActionOrigin(o).Validate()
}

// Subject names the admitted target for display. Only Target carries authority.
type Subject struct {
	Name string `json:"name"`
	Kind string `json:"kind"`
	Meta string `json:"meta"`
}

// EvidenceRow is one observation behind a finding, not an action argument.
type EvidenceRow struct {
	Label string `json:"label"`
	Value string `json:"value"`
}

// Change is a redacted change shown to the approver. Values are JSON text.
type Change struct {
	Path   string `json:"path"`
	Op     string `json:"op"`
	Before string `json:"before,omitempty"`
	After  string `json:"after,omitempty"`
}

// RunContext explains a fix or rollback. The host supplies the finding. Only
// the hub supplies the changes, omitted count and time of its own preview.
// A nil PreviewedAt means no preview, not a preview with no changes.
type RunContext struct {
	CheckID        string        `json:"checkID"`
	CheckTitle     string        `json:"checkTitle,omitempty"`
	Message        string        `json:"message,omitempty"`
	Evidence       []EvidenceRow `json:"evidence,omitempty"`
	Verification   string        `json:"verification,omitempty"`
	Changes        []Change      `json:"changes,omitempty"`
	OmittedChanges int           `json:"omittedChanges,omitempty"`
	PreviewedAt    *time.Time    `json:"previewedAt,omitempty"`
}

// Confirmation describes one host-admitted request awaiting an approver's answer. It is what the consent window shows a person, field for
// field: its JSON is the prompt the window decodes, so a member is not renamed, retyped or dropped without the window. A question of kind
// automation is the one that the window is never shown: it is put to the approver of the grant that asks, and the window refuses a kind it does not know.
type Confirmation struct {
	ID             string `json:"id"`
	MCPName        string `json:"mcpName"`
	PluginID       string `json:"pluginID"`
	PluginName     string `json:"pluginName"`
	ConnectionID   string `json:"connectionID"`
	ConnectionName string `json:"connectionName"`
	// ArgumentsJSON stays text so JavaScript cannot round numbers before display.
	ArgumentsJSON    string            `json:"argumentsJSON"`
	RequestedAt      time.Time         `json:"requestedAt"`
	Kind             string            `json:"kind"`
	CredentialID     string            `json:"credentialID"`
	SessionID        string            `json:"sessionID"`
	InvocationID     string            `json:"invocationID"`
	Target           invocation.Target `json:"target"`
	PolicyRevision   uint64            `json:"policyRevision"`
	CatalogRevision  uint64            `json:"catalogRevision"`
	Stage            string            `json:"stage"` // group, exact, settings, credential, command, action-batch or resource-delete
	Title            string            `json:"title"`
	Message          string            `json:"message"`
	Label            string            `json:"label"`
	Effect           string            `json:"effect"`
	ProviderDeclared bool              `json:"providerDeclared"`
	DescriptorDigest string            `json:"descriptorDigest"`
	Generation       string            `json:"generation"`
	Incarnation      string            `json:"incarnation"`
	// GrantID is the id of the grant of the automation that asks. The host sets it from the admitted caller, for a question of kind automation, and it is
	// absent from every other question, so that the JSON of those is what it always was.
	GrantID string      `json:"grantID,omitempty"`
	Subject *Subject    `json:"subject,omitempty"`
	Origin  *Origin     `json:"origin,omitempty"`
	Context *RunContext `json:"context,omitempty"`
}

// Approver puts one [Confirmation] to whoever may say yes to it, and reports whether they did. On the desktop it is the consent window,
// which shows the question to the person who is at the host; a build with no native surface has none. An automation has its own: the approver
// of its grant answers where a person cannot, and is never asked the person's questions. Approve stops when ctx ends and never returns approved
// together with an error: an answer that did not come is a no.
type Approver interface {
	Approve(ctx context.Context, c Confirmation) (approved bool, err error)
}
