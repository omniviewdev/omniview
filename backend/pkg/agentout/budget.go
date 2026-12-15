package agentout

// DefaultResponseBytes is the size of a reply, in bytes of text, when its budget names
// none: 32 KiB.
const DefaultResponseBytes = 32 << 10

// MaxResponseBytes is the most that a reply holds, whatever its budget asks for: 256 KiB,
// the largest size that a person can set. A budget that asks for more gets this much. An
// agent can ask for a smaller reply and never for a larger one.
const MaxResponseBytes = 256 << 10

// MinResponseBytes is the least that a budget is raised to. A reply that says what it
// left out needs room to say it.
const MinResponseBytes = 256

// Budget is the room that a reply has.
type Budget struct {
	// ResponseBytes is the most bytes of text in the reply, the line that tells what was
	// left out included. Below MinResponseBytes it is raised to that, above
	// MaxResponseBytes it is lowered to that, and 0 is DefaultResponseBytes.
	ResponseBytes int `json:"responseBytes"`
	// ItemLimit is the most entries in a reply that is a list. 0 is no limit beyond the
	// bytes. A value that is not a list has no entries and ignores it.
	ItemLimit int `json:"itemLimit,omitempty"`
}

// effective is the budget that holds: b with its size brought into the range that a reply
// may have and no negative limit.
func (b Budget) effective() Budget {
	switch {
	case b.ResponseBytes <= 0:
		b.ResponseBytes = DefaultResponseBytes
	case b.ResponseBytes < MinResponseBytes:
		b.ResponseBytes = MinResponseBytes
	case b.ResponseBytes > MaxResponseBytes:
		b.ResponseBytes = MaxResponseBytes
	}
	b.ItemLimit = max(b.ItemLimit, 0)
	return b
}
