package quit

import "time"

// handOverLimit is how long a start waits for the running app to take it.
const handOverLimit = 10 * time.Second

// HandOver gives a start that found the state held to the app that holds it: hand asks that one to show itself and ends this process when
// it takes the start. A start that goes on past hand, or that hand holds, ends here too: this process has no lock and writes nothing.
func HandOver(hand func(), say func(string), exit func(int)) {
	silent := time.AfterFunc(handOverLimit, func() {
		say("Omniview is already running and does not answer. End its process, then start it again.")
		exit(1)
	})
	hand()
	if silent.Stop() {
		say("Omniview is already running and did not take this start. Start it again.")
		exit(1)
	}
}
