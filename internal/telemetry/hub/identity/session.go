package identity

import (
	"crypto/rand"
	"encoding/hex"
	"sync"
)

// sessionIDBytes is the size of a session id: 128 bits (plan 01 §2.4).
const sessionIDBytes = 16

//nolint:gochecknoglobals // One session id per process launch, shared by every signal (plan 01 §2.4).
var processSession = sync.OnceValue(newSessionID)

// SessionID returns this process's session id: 128 random bits in hex, made on first use and
// the same for the rest of the process. It is the resource's service.instance.id and the
// diagnostics capture identity's SessionID, so local captures and traces of one launch join.
func SessionID() string {
	return processSession()
}

func newSessionID() string {
	var b [sessionIDBytes]byte
	// crypto/rand.Read never returns an error; it crashes the program if the system's random
	// source fails.
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}
