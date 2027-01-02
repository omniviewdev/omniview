package desktop

import "strconv"

// fetchOver is the length past which a payload of a session that holds them is not emitted.
const fetchOver = 8 << 10

// sent is a payload that was sent, or that is about to be, and that the window has not acknowledged.
type sent struct {
	seq    uint64
	bytes  int
	answer bool
}

// outstanding is what a session sent its window and the window has not acknowledged, in its order. Whoever holds it guards it.
type outstanding struct {
	// fetch has the payloads past fetchOver held for the window to read, which is sent a notice of them.
	fetch bool
	// seq is the number of the payload that was sent last.
	seq   uint64
	sent  []sent
	bytes int
	held  map[uint64][]byte
}

func newOutstanding(fetch bool) outstanding {
	return outstanding{fetch: fetch, seq: 0, sent: nil, bytes: 0, held: make(map[uint64][]byte)}
}

// toHold is the bytes of a payload that the window is to fetch, and nil for one that goes in its event. It is asked before anything is locked, as it may copy megabytes.
func (o *outstanding) toHold(payload string) []byte {
	if !o.fetch || len(payload) <= fetchOver {
		return nil
	}
	return []byte(payload)
}

// add takes the payload that has the next number, with what [outstanding.toHold] made of it, and returns what is to be emitted of it.
func (o *outstanding) add(payload string, held []byte, answer bool) string {
	o.seq++
	o.sent = append(o.sent, sent{seq: o.seq, bytes: len(payload), answer: answer})
	o.bytes += len(payload)
	if held == nil {
		return payload
	}
	o.held[o.seq] = held
	return `{"seq":` + strconv.FormatUint(o.seq, decimal) + `,"type":"fetch","bytes":` + strconv.Itoa(len(payload)) + `}`
}

// ack lets go of the payloads up to seq, and returns them.
func (o *outstanding) ack(seq uint64) []sent {
	done := 0
	for done < len(o.sent) && o.sent[done].seq <= seq {
		o.bytes -= o.sent[done].bytes
		delete(o.held, o.sent[done].seq)
		done++
	}
	acknowledged := o.sent[:done]
	o.sent = o.sent[done:]
	return acknowledged
}

// payload is the one of the number, when it is held.
func (o *outstanding) payload(seq uint64) ([]byte, bool) {
	held, found := o.held[seq]
	return held, found
}

func (o *outstanding) drop() { o.sent, o.bytes, o.held = nil, 0, nil }
