package links

import "crypto/sha256"

// DigestBytes is the size of a [Digest].
const DigestBytes = 16

// digestScratch is the size of the buffer a digest is made in: a kind and a value that fit are hashed without an allocation.
const digestScratch = 256

// Digest names the kind and the value of a key in a fixed size: the first DigestBytes of the SHA-256 of the kind, a zero byte and the value. It is what the index holds in place of a
// value, so that no value of any kind is held, and what a lookup asks for. For a uniform 128-bit digest the birthday bound puts a likely collision at about 2^64 distinct inputs:
// at 2^64 inputs the probability of at least one collision is about 39%.
type Digest [DigestBytes]byte

// DigestOf returns the digest of a key of the given kind and value, as the keys carry them: the value is the one its kind's normalizer wrote, or the keyed hash of it for a kind that
// the host stores as one. A kind holds no zero byte, so the pair is never read as another pair.
func DigestOf(kind, value string) Digest {
	var scratch [digestScratch]byte
	text := append(append(append(scratch[:0], kind...), 0), value...)
	sum := sha256.Sum256(text)
	return Digest(sum[:DigestBytes])
}
