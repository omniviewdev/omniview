// Package logengine holds the lines of the open logs of the host in memory, in the order they are shown, for readers that take them at their own pace: a window, a search, an
// agent. It knows no window, no plugin and no rule of who may read.
//
// An [Engine] has one budget for all its logs. A [Log] is the sink of one live session of the hub: it takes what the session sends, puts the lines of several sources in the order
// they were written, gives each a number from 1 that never changes, and keeps them in blocks. Past the budget the oldest block of all logs goes, so a log loses its oldest lines
// first, and a [Page] says which numbers are still held.
//
// A line is read once as it comes, for its level, its time and its format. Its colors and its fields are not kept: [Engine.Spans] and [Log.Detail] read the line again when
// somebody looks at it, which takes less than a microsecond.
package logengine
