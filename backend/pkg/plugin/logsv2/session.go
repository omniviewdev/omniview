package logsv2

import (
	sdklogs "github.com/omniviewdev/plugin-sdk/pkg/v2/logs"
)

// session is a session in the controller's index: whose it is, and where its output goes. It is in the index from before the plugin is asked to create it until the host closes it, its plugin stops or its
// stream breaks.
type session struct {
	id           string
	pluginID     string
	connectionID string
	// headless is a finite read of the host's own (ReadResourceLogs): no window shows it, so no window can name it.
	headless bool
	sink     sink
}

// sink takes what the plugin sends for one session, in the order it sends it, from the one goroutine that reads the plugin's stream. Its methods never block on the consumer.
type sink interface {
	// batch takes a batch of lines with the table entries it introduces.
	batch(b *sdklogs.LogLineBatch)
	// event takes an event of the session, after every line that came before it.
	event(ev *sdklogs.Event)
	// end delivers the end of the session when its plugin cannot say it, because the plugin stopped or its stream broke: after every line the plugin did send, and then it stops the sink. A session that ended
	// already is not ended again.
	end(cause sdklogs.EndCause, message string)
	// discard stops the sink and drops what it holds: nobody wants the output of a session that was closed.
	discard()
}
