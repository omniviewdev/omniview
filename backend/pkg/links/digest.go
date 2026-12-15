package links

import "crypto/sha256"

// DigestBytes is the size of a [Digest].
const DigestBytes = 16

// digestScratch is the size of the buffer a digest is made in: a kind and a value that fit are hashed without an allocation.
const digestScratch = 256

// Digest names the kind and the value of a key in a fixed size: the first DigestBytes of the SHA-256 of the kind, a zero byte and the value. It is what the index holds in place of a
// value, so that no value of any kind is held, and what a lookup asks for. A digest of 128 bits is not guessed, and two values do not share one short of a chance of 2 to the power
// of minus 64 in about 2 to the power of 64 keys; a plugin chooses the values it declares, and cannot choose a collision.
type Digest [DigestBytes]byte

// DigestOf returns the digest of a key of the given kind and value, as the keys carry them: the value is the one its kind's normalizer wrote, or the keyed hash of it for a kind that
// the host stores as one. A kind holds no zero byte, so the pair is never read as another pair.
func DigestOf(kind, value string) Digest {
	var scratch [digestScratch]byte
	text := append(append(append(scratch[:0], kind...), 0), value...)
	sum := sha256.Sum256(text)
	return Digest(sum[:DigestBytes])
}
