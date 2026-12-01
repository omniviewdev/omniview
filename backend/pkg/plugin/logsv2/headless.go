package logsv2

import (
	"context"
	"errors"

	hostlogs "github.com/omniviewdev/omniview/backend/pkg/plugin/logs"
)

// errNotImplemented is what the headless read answers until it is written.
var errNotImplemented = errors.New("logsv2: not implemented")

// HeadlessRequest asks for a finite read of the logs of one resource.
type HeadlessRequest struct{}

func (c *controller) ReadResourceLogs(context.Context, string, HeadlessRequest) (*hostlogs.HeadlessResult, error) {
	return nil, errNotImplemented
}
