package agentout

// The limits of what an agent reads, defined once. Each one bounds how much of a thing a
// call may ask for; the bytes of a reply are bounded by the [Budget], not by these.
//
// Transport limits are not here: the time of a call, the size of a request, the headers
// and body timeouts and the size and time of a headless read bound work and input, and
// stay with the code that does the work.
const (
	// ListDefault is how many records of a list a call gets when it names no limit.
	ListDefault = 200
	// ListMax is the most records of a list that one call gets.
	ListMax = 500

	// EventsDefault is how many events a call gets when it names no limit.
	EventsDefault = 50
	// EventsMax is the most events that one call gets.
	EventsMax = 256

	// LogTailDefault is how many log lines a call gets when it names no count.
	LogTailDefault = 200
	// LogTailMax is the most log lines that one call asks for.
	LogTailMax = 5000

	// MetricPointsMax is the most points of a metric that one call gets.
	MetricPointsMax = 10000

	// DevLogLinesDefault is how many lines of a plugin's development log a call gets when
	// it names no count.
	DevLogLinesDefault = 200
	// DevLogLinesMax is the most lines of a plugin's development log that one call gets.
	DevLogLinesMax = 1000
)
