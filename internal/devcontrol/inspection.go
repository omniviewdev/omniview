package devcontrol

import "github.com/omniviewdev/omniview/internal/devcontract"

// InstanceInspection adds host build facts only to the authenticated response.
// Keep them out of persisted discovery and its strict private-record schema.
type InstanceInspection struct {
	devcontract.InstanceDescriptor
	HostMode string `json:"hostMode,omitempty"`
	HostUI   string `json:"hostUI,omitempty"`
}
