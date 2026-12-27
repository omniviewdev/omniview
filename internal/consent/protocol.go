//go:build !server && !mcp && ((darwin && !ios && cgo && !purego && !private_mac_apis) || (linux && !android && cgo && !purego) || windows)

package consent

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"math"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/access"
)

const (
	// The relay accepts 1 MiB of input; the display payload also wraps that
	// input as JSON text, escaping characters in the second envelope.
	maxPromptBytes   = 8 << 20
	maxProofBytes    = 512
	frameHeaderBytes = 8
)

type prompt struct {
	Request   access.Confirmation `json:"request"`
	Challenge string              `json:"challenge"`
	Deadline  time.Time           `json:"deadline"`
	Theme     Theme               `json:"theme"`
}

// promptFrame is the one frame a child receives. Anchor is the host window the
// child centers over, in Wails screen coordinates; it only places the window
// and the page never sees it. Without one the child centers on the screen.
type promptFrame struct {
	prompt
	Anchor *application.Rect `json:"anchor,omitempty"`
	// Followed says that packets with an access.EndChange come after this one, and that the child says that its window lives, with beats.
	Followed bool `json:"followed,omitempty"`
}

// raise begins the one message that may come after a prompt that is not followed, as often as the person asks for its window: the byte, and the digest of the id of
// the question that is meant. It is no part of a decision, and no packet starts with it: the length that begins one starts with a zero.
const raise = 'R'

// raiseOf is the wish to see the window of a question.
func raiseOf(question string) []byte {
	meant := sha256.Sum256([]byte(question))
	return append([]byte{raise}, meant[:]...)
}

// readRaise reads the rest of a wish whose first byte came, and says whether it means question.
func readRaise(input io.Reader, question string) (bool, error) {
	var meant [sha256.Size]byte
	_, err := io.ReadFull(input, meant[:])
	return meant == sha256.Sum256([]byte(question)), err
}

// beat is a packet of no length, which the child of a followed prompt writes before its proof: its window shows the question and answers.
var beat [frameHeaderBytes]byte //nolint:gochecknoglobals // Never written.

// valid rejects a frame the child must not show: nothing identifies or
// authenticates it, or it is already out of time.
func (f *promptFrame) valid() bool {
	return f.Challenge != "" && f.Request.ID != "" && time.Now().Before(f.Deadline)
}

// pageSize is what the page says its content needs: the height, in CSS pixels,
// at which it shows all of it. The host clamps it to what a window may be.
type pageSize struct {
	Height float64 `json:"height"`
}

// maxReportedHeight is far above any window the host makes. A taller report is
// clamped like any other, and the cap keeps the conversion to pixels exact.
const maxReportedHeight = 1 << 20

// pixels is the reported height in whole pixels, or zero if the page named none.
func (s pageSize) pixels() int {
	if s.Height < 1 {
		return 0
	}
	return int(math.Ceil(math.Min(s.Height, maxReportedHeight)))
}

type pageAnswer struct {
	Challenge string `json:"challenge"`
	Approved  *bool  `json:"approved"`
}

type decisionProof struct {
	ID     string     `json:"id"`
	Answer pageAnswer `json:"answer"`
}

func encodePayload(value any, limit int) ([]byte, error) {
	body, err := json.Marshal(value)
	if err != nil || len(body) > limit {
		return nil, errUnavailable
	}
	return body, nil
}

func writePacket(output io.Writer, body []byte) error {
	if err := binary.Write(output, binary.BigEndian, int64(len(body))); err != nil {
		return err
	}
	_, err := output.Write(body)
	return err
}

func readPacket(input io.Reader, limit int64, value any) error {
	var length int64
	if err := binary.Read(input, binary.BigEndian, &length); err != nil || length <= 0 || length > limit {
		return errUnavailable
	}
	body := io.LimitedReader{R: input, N: length}
	if err := decodeJSON(&body, value); err != nil || body.N != 0 {
		return errUnavailable
	}
	return nil
}

func decodeJSON(input io.Reader, value any) error {
	decoder := json.NewDecoder(input)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(value); err != nil {
		return errUnavailable
	}
	if err := decoder.Decode(new(json.RawMessage)); !errors.Is(err, io.EOF) {
		return errUnavailable
	}
	return nil
}

func (a pageAnswer) authentic(challenge string) bool {
	return a.Approved != nil && subtle.ConstantTimeCompare([]byte(a.Challenge), []byte(challenge)) == 1
}

func verifyProof(request prompt, proof decisionProof) (bool, error) {
	if proof.ID != request.Request.ID || !proof.Answer.authentic(request.Challenge) {
		return false, errUnavailable
	}
	if !time.Now().Before(request.Deadline) {
		return false, errUnavailable
	}
	return *proof.Answer.Approved, nil
}
