// Package agentcontext holds what each window says the person has on screen, for the agents that may be told of it.
//
// A window sends one bounded record of the page it shows. [Decode] reads it and [Store] keeps one for each window, in
// memory and nowhere else. A [View] answers what an agent is shown of a record, which is decided when the record is
// read, by the [Gate] of that call, and tells a watch when that answer is another.
//
// A record is untrusted and is a hint: plugin code runs in the window that writes it. No code may use it as a target,
// an argument or a permission, and no record, label, name or id of a subject goes to a log, a span or an error.
package agentcontext
