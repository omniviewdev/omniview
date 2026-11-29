package extensionread

import "context"

// Binding identifies the exact declared read and the two loads it was made for, each by the generation the host
// issued when that plugin was loaded. It carries no operation, row schema, provider or root authority.
type Binding struct {
	Point                 string `json:"point"`
	Offer                 string `json:"offer"`
	OwnerGeneration       string `json:"ownerGeneration"`
	ContributorGeneration string `json:"contributorGeneration"`
	Read                  string `json:"read"`
}

// Contract is native metadata from the point owner's manifest. Row is read-only;
// the broker must not mutate it or publish it to the renderer.
type Contract struct {
	Operation       string
	Row             map[string]string
	OwnerLife       context.Context
	ContributorLife context.Context
}
