// Package v038 is the decoder of Omniview 0.38.0 as it was released: types.go and codec.go are those of its tag, and this file has what they need of the others. It is never changed. It says
// whether a file that a later build writes is one that a person can still open after they went back.
package v038

import (
	"encoding/json/jsontext"
	"strings"
	"unicode/utf8"

	"github.com/omniviewdev/omniview/internal/systemdigest"
)

// Carry reads a file and writes it again, as 0.38.0 does with its first change.
func Carry(raw []byte) ([]byte, error) {
	d, err := decode(raw)
	if err != nil {
		return nil, err
	}
	return encode(d)
}

// Order, State and maxGivenBytes are of order.go, service.go and evidence.go.
type (
	Order string
	State string
)

const maxGivenBytes = 4096

type place struct {
	Table string `json:"table"`
	Key   string `json:"key"`
	Part  string `json:"part,omitzero"`
}

type cell struct {
	place

	Before  jsontext.Value `json:"before,omitzero"`
	Gone    bool           `json:"gone,omitzero"`
	Unknown Unknown        `json:",embed"`
}

type saidWord struct {
	Word    systemdigest.Digest `json:"word"`
	Rev     uint64              `json:"rev"`
	Unknown Unknown             `json:",embed"`
}

func validAddress(key AddressKey) bool {
	return key.Plugin != "" && !strings.Contains(key.Plugin, "/") && key.Connection != "" && len(key.Plugin) <= maxGivenBytes &&
		len(key.Connection) <= maxGivenBytes && utf8.ValidString(key.Plugin) && utf8.ValidString(key.Connection)
}

func (a Address) sound(revision uint64) bool {
	present := 0
	for _, s := range a.Seen {
		if s.Last == 0 {
			present++
		}
		if s.First == 0 || s.First > revision || s.Last > revision || s.Last != 0 && s.Last < s.First {
			return false
		}
	}
	return present <= 1 && a.DroppedAt <= revision
}
