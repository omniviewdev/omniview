package devsession

import "context"

// ConfirmNativeQuit reports completed native shutdown, not a request to stop
// processes. The supervisor still waits for the actual exit and tree disposal.
func (c *ProcessBridgeClient) ConfirmNativeQuit(ctx context.Context) error {
	_, err := c.call(ctx, ProcessRequest{Operation: "native-quit"})
	return err
}
