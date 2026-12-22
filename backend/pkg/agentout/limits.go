package agentout

// The limits of what an agent reads, defined once. Each one bounds how much of a thing a
// call may ask for; the bytes of a reply are bounded by the [Budget], not by these.
//
// Transport limits are not here: the time of a call, the size of a request, the headers
// and body timeouts and the size and time of a headless read bound work and input, and
// stay with the code that does the work.
const (
	// DescriptionBytes is the most bytes of one description that a plugin wrote: of a
	// tool, an action, a resource, a prompt, an argument or a parameter (see [Description]).
	DescriptionBytes = 2 << 10
	// LabelBytes is the most bytes of one name or title that a plugin wrote (see [Inline]),
	// and of the id of an action, a metric, a query language or a representation.
	LabelBytes = 256
	// TextBytes is the most of one text of a plugin that is read to be shown. A longer one
	// is not shown ([TooLong] says so): cut before it is redacted, it could lose what names a
	// credential in it, and the SDK lets a descriptor hold far more than this.
	TextBytes = 256 << 10

	// IdentifierBytes is the most bytes of a resource type, a dimension, a property name or
	// an enumerated value that a caller sends back (see [ShownAsIs]).
	IdentifierBytes = 512

	// ListDefault is how many records of a list a call gets when it names no limit. It
	// came from the literal 200 in internal/mcprelay/resource_collection.go.
	ListDefault = 200
	// ListMax is the most records of a list that one call gets. It came from
	// resourceCollectionLimit in internal/mcprelay/resource_collection.go.
	ListMax = 500

	// EventsDefault is how many events a call gets when it names no limit. It came from
	// eventLimitDefault in internal/mcprelay/resource_tools.go.
	EventsDefault = 50
	// EventsMax is the most events that one call gets. It came from eventLimitMax in
	// internal/mcprelay/resource_tools.go.
	EventsMax = 256

	// LogTailDefault is how many log lines a call gets when it names no count. It came
	// from headlessDefaultTail in backend/pkg/plugin/logsv2/headless.go and the literal
	// 200 in backend/pkg/plugin/logs/headless.go.
	LogTailDefault = 200
	// LogTailMax is the most log lines that one call asks for. It came from
	// resourceLogTailMax in internal/mcprelay/resource_tools.go, headlessMaxTail in
	// backend/pkg/plugin/logsv2/headless.go and the literal 5000 in
	// backend/pkg/plugin/logs/headless.go.
	LogTailMax = 5000

	// MetricPointsMax is the most points of a metric that one call gets. It came from
	// metricMaxPoints in internal/mcprelay/resource_tools.go.
	MetricPointsMax = 10000

	// DevLogLinesDefault is how many lines of a plugin's development log a call gets when
	// it names no count. It came from defaultLogLines in
	// backend/pkg/plugin/devtools/mcp.go.
	DevLogLinesDefault = 200
	// DevLogLinesMax is the most lines of a plugin's development log that one call gets. It
	// came from maxToolLogLines in backend/pkg/plugin/devtools/mcp.go.
	DevLogLinesMax = 1000
)
