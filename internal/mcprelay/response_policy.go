package mcprelay

import (
	"context"
	"fmt"

	"github.com/omniviewdev/omniview/backend/pkg/agentout"
)

// ResponsePolicy is the key of the relay's document that says how large one reply to an agent may be. Only the person sets it: no tool,
// argument or plugin text can. It changes how much of what an agent may already read is shown in one reply, and not what it may read.
type ResponsePolicy struct {
	// Bytes is the size of a reply, in bytes of text. A document holds a value in [agentout.MinPersonBytes, agentout.MaxResponseBytes].
	Bytes int `json:"bytes"`
}

// defaultResponse is what a document says of the reply size until a person changes it. A document that does not have the key takes it
// (see [configBase]).
func defaultResponse() ResponsePolicy { return ResponsePolicy{Bytes: agentout.DefaultResponseBytes} }

// validate refuses a size that is outside what a person may set. A value that is not a size is not read as the default, for the reason
// that [configBase] gives for the context level.
func (p ResponsePolicy) validate() error {
	if p.Bytes < agentout.MinPersonBytes || p.Bytes > agentout.MaxResponseBytes {
		return fmt.Errorf("response bytes %d must be between %d and %d", p.Bytes, agentout.MinPersonBytes, agentout.MaxResponseBytes)
	}
	return nil
}

// responseWidens says whether the size after shows an agent more in one reply than the size before.
func responseWidens(before, after int) bool { return after > before }

// responseBytes is the size of a reply in the policy that the call was admitted under, which the call's context carries to a host
// handler ([agentout.WithResponseBytes]). A context that holds no bound call answers the default.
func (a *Authority) responseBytes(ctx context.Context) int {
	c, ok := ctx.Value(authorityContextKey{}).(*authorityCall)
	if !ok {
		return agentout.DefaultResponseBytes
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return c.config.Response.Bytes
}
