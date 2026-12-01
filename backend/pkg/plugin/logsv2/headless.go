package logsv2

import (
	"context"
	"errors"

	hostlogs "github.com/omniviewdev/omniview/backend/pkg/plugin/logs"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// errNotImplemented is what the headless read answers until it is written.
var errNotImplemented = errors.New("logsv2: not implemented")

// HeadlessRequest asks for a finite read of the logs of one resource.
type HeadlessRequest struct {
	ResourceKey  string
	ResourceID   string
	ResourceData *resourcev2.Value
	// Reference and Route are the caller's bindings, which the host admits with the invocation identity of the caller. Both are required.
	Reference *resourcev2.ResourceReference
	Route     *resourcev2.AccessRoute
	// Target names one source of the resource by the value of one of its dimensions; empty reads the default sources.
	Target string
	// TailLines is the number of lines wanted: 0 is 200, and the most is 5,000.
	TailLines int64
}

func (c *controller) ReadResourceLogs(context.Context, string, HeadlessRequest) (*hostlogs.HeadlessResult, error) {
	return nil, errNotImplemented
}
