package agentout

import "context"

// MinPersonBytes is the least that a person can set as the size of a reply: 8 KiB. Below
// it a common tool cannot show one entry and the line that says what it left out.
const MinPersonBytes = 8 << 10

type responseBytesKey struct{}

// WithResponseBytes returns a context that carries n as the size of a reply, in bytes of
// text: the person's setting. The relay sets it once for a call, so that a family that
// sizes its own reply and the relay read the same number.
func WithResponseBytes(ctx context.Context, n int) context.Context {
	return context.WithValue(ctx, responseBytesKey{}, n)
}

type frameBytesKey struct{}

// WithFrameBytes returns a context that carries n as the bytes that the relay writes around the body of a family's answer: the tags of the envelope, the names of
// the members of the result and its provenance. The relay sets it for a call of a host tool, so that a family cuts its answer to what is left of the size.
func WithFrameBytes(ctx context.Context, n int) context.Context {
	return context.WithValue(ctx, frameBytesKey{}, n)
}

// BodyBytesFrom is the room of the body of a family's answer: the size of a reply (see [ResponseBytesFrom]) less the frame that ctx carries, and never less than
// nothing. The body is measured with [BodyCost]. A context that carries no frame leaves the whole size.
func BodyBytesFrom(ctx context.Context) int {
	frame, _ := ctx.Value(frameBytesKey{}).(int)
	return max(ResponseBytesFrom(ctx)-max(frame, 0), 0)
}

// ResponseBytesFrom returns the size of a reply that ctx carries, within
// [MinPersonBytes] and [MaxResponseBytes]. It is [MinPersonBytes] when ctx carries none or
// a size that is not positive: a call without the person's size is a bug of the caller,
// and the smallest reply is the safe one.
func ResponseBytesFrom(ctx context.Context) int {
	n, ok := ctx.Value(responseBytesKey{}).(int)
	if !ok || n <= 0 {
		return MinPersonBytes
	}
	return min(max(n, MinPersonBytes), MaxResponseBytes)
}
