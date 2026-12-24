package desktop

import (
	"crypto/rand"
	"encoding/base64"

	hub "github.com/omniviewdev/omniview/backend/pkg/signals"
)

// How a session sends its window a large payload: in the event, as it sends every payload, or as a notice of one that the window then reads from the payload route.
const (
	transportInline = "inline"
	transportFetch  = "fetch"
)

// sessionKeyBytes is the number of random bytes of the key of a session that holds payloads.
const sessionKeyBytes = 32

// SessionKey is what the call that started a session is answered, and no one else: the key that the session's held payloads are read with, which is empty for a session that
// holds none. It is in no event, address or log of the host. Wails' Debug log writes what a bound call answers, and so would hold the key of an answer of Watch or Open;
// a release build discards that log.
type SessionKey struct {
	Key string `json:"key"`
}

// keyOf is the key of a new session of the transport, and empty for one whose payloads are all in their events.
func keyOf(transport string) (string, error) {
	switch transport {
	case "", transportInline:
		return "", nil
	case transportFetch:
		var raw [sessionKeyBytes]byte
		if _, err := rand.Read(raw[:]); err != nil {
			return "", classError(hub.ClassFailed)
		}
		return base64.RawURLEncoding.EncodeToString(raw[:]), nil
	}
	return "", classError(hub.ClassInvalid)
}
