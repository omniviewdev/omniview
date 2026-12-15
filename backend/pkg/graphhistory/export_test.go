package graphhistory

import "encoding/json"

// ExactEnvelope gives the tests of the package the scan of the envelope that refuses a member named twice, which the package keeps to itself.
func ExactEnvelope(raw json.RawMessage) error { return exactEnvelope(raw) }

// ScansJSON reports whether the scan of the envelope reads the whole of a document as one JSON value, with only white space around it.
func ScansJSON(raw []byte) bool {
	scan := exactScan{src: raw, pos: 0, depth: 0, names: nil}
	scan.space()
	if err := scan.value(); err != nil {
		return false
	}
	scan.space()
	return scan.pos == len(scan.src)
}
