// Package agentout makes what an agent reads: it sizes a reply, marks the text in it that
// Omniview did not write, and removes credentials from it. It is the one place for these
// rules, so that every agent-facing tool that uses it leaves a reply of the same shape,
// within the same limits.
//
// A reply is made in three steps, in this order:
//
//  1. [Redact] the strings that go into the reply. Redact before anything is cut or
//     wrapped: a cut through the middle of a URL leaves a credential without the scheme
//     that identifies it.
//  2. [Fit] the value to a [Budget]. The text it returns is within the budget, shows
//     whole entries only, and says when it left entries out. The value it returns beside
//     the text is raw, so that a structured result still validates against its schema.
//  3. [Quote] the text. Text that came from a plugin, a cluster or a person is data, and
//     the envelope says so; no text can end its own envelope.
//
// The package holds no policy about who may read what, and no limit of any one tool: a
// caller passes its limits in a [Budget]. It imports neither Wails, nor the MCP relay,
// nor the plugin log package, so that a headless runner can use it.
package agentout
