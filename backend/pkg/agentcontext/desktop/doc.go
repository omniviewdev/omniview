// Package desktop is the window service of page context: how a window of the host says what page it has on screen. It
// answers no record to anyone.
//
// A call is admitted as a window that the host created itself before anything of it is read: a page of a browser and a
// session of the audit gateway are refused. The window that a record is of is the one the call came from, as the window
// realm names it, and nothing of a record names a window.
//
// A page names itself with a document, which it makes when it loads and gives to every call. A window that is reloaded
// keeps its name and its place in the realm, and its new page is another document: what the one before sent is dropped,
// and what it still sends is refused.
//
// Any page in the window realm can call these, plugin pages included. Agents have no way to them.
package desktop
