package viewdata

import (
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/organization"
)

// The organization arm answers the bindings of the source organization: a page of what Home shows, or the card of a connection or of a folder. The host holds all of it in memory, so an answer waits for no plugin, and it is told
// again when it changes.

// KindOrganization is the kind of the event that tells a window the answer of an organization binding.
const KindOrganization = "organization"

type (
	// OrganizationPayload is what the organization arm tells a window: a page of Home, or the card of a connection or of a folder.
	OrganizationPayload struct {
		*organization.HomePage

		Card   *organization.Card       `json:"card,omitempty"`
		Folder *organization.FolderCard `json:"folder,omitempty"`
	}
	// OrganizationOwner is the owner of the answers that the organization arm shares.
	OrganizationOwner = AnswerOwner[OrganizationBinding, OrganizationPayload]
	// OrganizationReader reads one organization binding.
	OrganizationReader = AnswerReader[OrganizationPayload]
	// OrganizationArm is the arm of the data plane that reads what a person organized.
	OrganizationArm = AnswerArm[OrganizationBinding, OrganizationPayload]
)

var _ Arm = (*OrganizationArm)(nil)

// NewOrganizationArm makes the arm over its owner.
func NewOrganizationArm(owner OrganizationOwner, delivery *Delivery, options ...AnswerOption) *OrganizationArm {
	return newAnswerArm(answerKind[OrganizationBinding, OrganizationPayload]{
		source: SourceOrganization, event: KindOrganization,
		put: func(event *Event, answer *OrganizationPayload) { event.Organization = answer },
		finding: func(OrganizationPayload) AnswerFinding {
			return AnswerFinding{Pending: false, Status: SchemaAvailable, Code: "", Truncation: ""}
		},
		state: StateOfOrganization, oversized: nil,
	}, owner, delivery, options)
}

// StateOfOrganization maps what the owner says onto the state of a reader: the table of [StateOfSchema] with the organization as the owner. An answer is all of its page.
func StateOfOrganization(key Key, finding AnswerFinding, asOf time.Time, degraded bool) DataState {
	s := StateOfSchema(key, finding, asOf, degraded)
	s.Source.Owner = OwnerOrganization
	return s
}
