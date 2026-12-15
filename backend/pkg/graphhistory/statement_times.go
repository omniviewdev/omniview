package graphhistory

import "time"

// The instants of a node or a relationship of a statement's graph: when the state began and ended, and where the history noticed
// either only after a gap in what it observed. The package documentation ("What a statement answers") says what they mean.

// envelopeInstantLayout is the canonical form of an instant of the envelope: UTC, with six fractional digits.
const envelopeInstantLayout = "2006-01-02T15:04:05.000000Z"

// statementTimes holds the instants of a node or a relationship. A member that is absent, or null, is nil.
type statementTimes struct {
	ValidFrom    *string `json:"valid_from"`
	ValidTo      *string `json:"valid_to"`
	ValidFromGap *string `json:"valid_from_gap"`
	ValidToGap   *string `json:"valid_to_gap"`
}

// validateTimes refuses an instant that is not canonical, a gap that qualifies no instant, and a gap that starts after the instant it
// qualifies.
func (t statementTimes) validateTimes() error {
	if err := validInstants(t.ValidFrom, t.ValidFromGap); err != nil {
		return err
	}
	return validInstants(t.ValidTo, t.ValidToGap)
}

// validInstants checks an instant and the start of the gap it fell in, either of which may be absent.
func validInstants(instant, gap *string) error {
	var at, gapAt time.Time
	if instant != nil {
		var ok bool
		if at, ok = envelopeInstant(*instant); !ok {
			return answerBroken("an instant of the graph is not in the canonical form")
		}
	}
	if gap == nil {
		return nil
	}
	if instant == nil {
		return answerBroken("a gap is given for an instant that the graph does not give")
	}
	gapAt, ok := envelopeInstant(*gap)
	if !ok {
		return answerBroken("the start of a gap is not an instant in the canonical form")
	}
	if gapAt.After(at) {
		return answerBroken("a gap starts after the instant it qualifies")
	}
	return nil
}

// envelopeInstant reads an instant of the envelope, and reports whether the text is the canonical form of one.
func envelopeInstant(text string) (time.Time, bool) {
	at, err := time.Parse(envelopeInstantLayout, text)
	if err != nil || at.Format(envelopeInstantLayout) != text {
		return time.Time{}, false
	}
	return at, true
}

// misspeltTimeName reports whether a name is one of the four members that hold the instants of a node or a relationship in another
// spelling than the seam writes it, so that an object that spells one another way is found (see [exactScan.member]). None of the four has a letter that a
// letter outside ASCII folds to (k and s have one), so that folding ASCII alone decides it.
func misspeltTimeName(name []byte) bool {
	for _, member := range [...]string{"valid_from", "valid_to", "valid_from_gap", "valid_to_gap"} {
		if len(name) == len(member) && string(name) != member && foldsASCII(name, member) {
			return true
		}
	}
	return false
}
