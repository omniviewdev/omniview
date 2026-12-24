package desktop

import (
	"fmt"

	"github.com/omniviewdev/omniview/backend/pkg/agentcontext"
)

// TopicWants is the event that says that the windows are to send more or less of their pages, or nothing. A window
// that hears it sends its page again.
const TopicWants = "agentcontext:wants"

// SharingSink takes the sharing level as the relay says it: store holds what the level allows before it returns, and the
// windows are told through emit when it is another. The relay says it under its own lock, one call at a time, so emit
// must not block or call the relay.
func SharingSink(store *agentcontext.Store, emit func(topic, payload string)) func(agentcontext.Sharing) {
	return func(level agentcontext.Sharing) {
		before := store.Sharing()
		store.SetSharing(level)
		if now := store.Sharing(); now != before {
			emit(TopicWants, fmt.Sprintf(`{"sharing":%q}`, now))
		}
	}
}
