// Package desktop is the window service of the checks: what a window of the host reads of findings, coverage and the
// loaded checks. It writes nothing.
//
// A call is admitted as a window before anything of it is read. A connection is named by plugin and connection, and the
// engine's own id of it never leaves the service: not in an answer and not in a cursor. Only the findings of a connection
// that is connected and that checks read are served. An error holds nothing of the request.
//
// Every page is computed from the findings held when it is asked. A cursor is a position in their order, so it stays
// good when the finding it was made of is gone. The event [Topic] says only that something changed.
//
// Any page in the window realm can call these, plugin pages included. Agents have no way to them.
package desktop
