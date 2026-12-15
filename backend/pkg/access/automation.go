package access

import (
	"errors"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

// ErrNotGranted is what [AuthorizeAutomation] answers for a call that the grant of an automation does not cover.
var ErrNotGranted = errors.New("access: the grant of this automation does not cover the call")

// The operations an automation is admitted under, as the host names them to its boundary: listing the actions of a type, running one action, and previewing one.
const (
	operationGetActions    = "resource.GetActions"
	operationAction        = "resource.Action"
	operationActionPreview = "resource.ActionPreview"
)

// AuthorizeAutomation says whether the grant of an automation covers a call: the operations of an action run, and only on the plugin and the connection
// the grant names. Every other operation is refused, so an automation cannot read the graph, open a stream, delete, run a command, change a record or call
// a tool, whatever its approver says; and every other plugin or connection is refused, whatever the operation. A call of any other kind is not an
// automation's and is refused. What an action run may do beyond this, a finite action that is not destructive, the hub holds where it reads the
// action's descriptor.
func AuthorizeAutomation(caller invocation.Principal, operation string, target invocation.Target) error {
	_, plugin, connection := caller.Grant()
	if caller.Kind() != invocation.KindAutomation || target.Provider != plugin || target.Connection != connection {
		return ErrNotGranted
	}
	switch operation {
	case operationGetActions, operationAction, operationActionPreview:
		return nil
	}
	return ErrNotGranted
}
