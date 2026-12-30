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
// The relay and every family of host tools size their replies through this one budget.
// Its size is the person's setting: the relay puts it in the context of a call with
// [WithResponseBytes], and a family that sizes its own reply reads it with
// [ResponseBytesFrom]. It is [DefaultResponseBytes] until the person sets another, and
// never more than [MaxResponseBytes]. A context that carries none answers
// [MinPersonBytes]. An agent can ask for less and never for more.
//
// A family of host tools does not size its text: the relay quotes the family's answer once and sends it twice, as a text block and as structured content, and the size bounds
// the whole result. The relay puts in the context of the call the bytes it writes around the answer ([WithFrameBytes]), and the family cuts its answer to what is left
// ([BodyBytesFrom]), counting each entry with [BodyCost], which is what it adds to the result in both copies.
//
// The limits of what one call may ask for (records, events, log lines, points) are
// defined once, in limits.go. The package holds no policy about who may read what. It
// imports neither Wails, nor the MCP relay, nor the plugin log package, so that a headless
// runner can use it. The package agentouttest holds hostile text for the tests of every
// caller.
package agentout
