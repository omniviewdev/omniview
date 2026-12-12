//go:build !server && !mcp && ((darwin && !ios && cgo && !purego && !private_mac_apis) || (linux && !android && cgo && !purego) || windows)

package consent

import (
	"crypto/subtle"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
)

const (
	// The relay accepts 1 MiB of input; the display payload also wraps that
	// input as JSON text, escaping characters in the second envelope.
	maxPromptBytes   = 8 << 20
	maxProofBytes    = 512
	frameHeaderBytes = 8
)

type prompt struct {
	Request   actions.Confirmation `json:"request"`
	Challenge string               `json:"challenge"`
	Deadline  time.Time            `json:"deadline"`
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
