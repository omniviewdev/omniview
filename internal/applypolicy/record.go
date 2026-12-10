package applypolicy

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"slices"
	"strings"

	"github.com/omniviewdev/omniview/internal/keycustody"
)

const (
	maxRules = 128
	maxBytes = keycustody.MaxApplyPolicyItemBytes

	recordVersion = 2
	nonceBytes    = 16
	modeOffset    = 1 + sha256.Size*2 + nonceBytes
	headerBytes   = modeOffset + 2
	headBytes     = sha256.Size + 2
)

func (g GVR) valid() bool {
	if !dnsLabel(g.Version) || !dnsLabel(g.Resource) || len(g.Group) > 253 {
		return false
	}
	if g.Group != "" {
		for label := range strings.SplitSeq(g.Group, ".") {
			if !dnsLabel(label) {
				return false
			}
		}
	}
	return true
}

func dnsLabel(s string) bool {
	if len(s) == 0 || len(s) > 63 || s[0] == '-' || s[len(s)-1] == '-' {
		return false
	}
	for i := range len(s) {
		c := s[i]
		if c != '-' && (c < 'a' || c > 'z') && (c < '0' || c > '9') {
			return false
		}
	}
	return true
}

func compareGVR(a, b GVR) int {
	if group := cmp.Compare(a.Group, b.Group); group != 0 {
		return group
	}
	if version := cmp.Compare(a.Version, b.Version); version != 0 {
		return version
	}
	return cmp.Compare(a.Resource, b.Resource)
}

type state byte

const (
	unavailable state = iota
	absent
	invalid
	replaced
	enrolled
)

type snapshot struct {
	state state
	head  [sha256.Size]byte
	direct bool
	rules []GVR
}

func (s snapshot) decision(t target) Decision {
	d := Decision{RequireReview: true, Editable: s.state != unavailable, Enrolled: s.state == enrolled && s.direct}
	if s.state == enrolled {
		_, exception := slices.BinarySearchFunc(s.rules, t.gvr, compareGVR)
		d.RequireReview = s.direct == exception
	}
	d.Generation.digest = digestParts("decision", string(t.route[:]), string(t.continuity[:]),
		t.gvr.Group, t.gvr.Version, t.gvr.Resource, string([]byte{byte(s.state)}), string(s.head[:]))
	return d
}

func headAccount(route [sha256.Size]byte) [sha256.Size]byte {
	return digestParts("head", string(route[:]))
}

func readErrorState(err error) state {
	switch {
	case errors.Is(err, keycustody.ErrNoKey):
		return absent
	case errors.Is(err, keycustody.ErrDamaged):
		return invalid
	default:
		return unavailable
	}
}

func (s *Store) read(ctx context.Context, t target) snapshot {
	commitment, err := s.items.Read(ctx, headAccount(t.route), headBytes)
	if err != nil {
		return snapshot{state: readErrorState(err)}
	}
	if len(commitment) != headBytes {
		return snapshot{state: invalid}
	}
	size := int(binary.BigEndian.Uint16(commitment[sha256.Size:]))
	if size < headerBytes || size > maxBytes {
		return snapshot{state: invalid}
	}
	snap := snapshot{head: [sha256.Size]byte(commitment)}
	payload, err := s.items.Read(ctx, t.route, size)
	if err != nil {
		snap.state = readErrorState(err)
		return snap
	}
	if len(payload) != size || sha256.Sum256(payload) != snap.head {
		snap.state = invalid
		return snap
	}
	snap.rules, snap.state = decodeRecord(payload, t)
	snap.direct = snap.state == enrolled && payload[modeOffset] == 1
	return snap
}

func recordHead(payload []byte) (head [headBytes]byte) {
	digest := sha256.Sum256(payload)
	copy(head[:], digest[:])
	binary.BigEndian.PutUint16(head[sha256.Size:], uint16(len(payload)))
	return head
}

func (s *Store) remove(ctx context.Context, route [sha256.Size]byte) error {
	// Revoke before touching the body. A partial removal must not leave an
	// authoritative record, even if an old body is restored afterward.
	if err := s.items.Remove(ctx, headAccount(route)); err != nil {
		return err
	}
	return s.items.Remove(ctx, route)
}

func (s *Store) save(ctx context.Context, t target, direct bool, rules []GVR) error {
	payload, err := encodeRecord(t, direct, rules)
	if err != nil {
		return err
	}
	if err := s.remove(ctx, t.route); err != nil {
		return err
	}
	if err := s.items.Add(ctx, t.route, payload); err != nil {
		return err
	}
	// The protected commitment is published last. It rejects replacement or
	// replay of just the body, while the body binds the exact route and continuity.
	head := recordHead(payload)
	return s.items.Add(ctx, headAccount(t.route), head[:])
}

// The versioned encoding contains a fixed header followed by counted triples
// of length-prefixed ASCII DNS names. Every successful write has a fresh nonce,
// even when the user's final settings equal an earlier generation.
func encodeRecord(t target, direct bool, rules []GVR) ([]byte, error) {
	size := headerBytes
	for _, gvr := range rules {
		size += 3 + len(gvr.Group) + len(gvr.Version) + len(gvr.Resource)
	}
	if size > maxBytes {
		return nil, ErrLimit
	}
	var nonce [nonceBytes]byte
	_, _ = rand.Read(nonce[:])
	data := make([]byte, 0, size)
	data = append(data, recordVersion)
	data = append(data, t.route[:]...)
	data = append(data, t.continuity[:]...)
	data = append(data, nonce[:]...)
	var mode byte
	if direct {
		mode = 1
	}
	data = append(data, mode)
	data = append(data, byte(len(rules)))
	for _, gvr := range rules {
		for _, part := range [...]string{gvr.Group, gvr.Version, gvr.Resource} {
			data = append(data, byte(len(part)))
			data = append(data, part...)
		}
	}
	return data, nil
}

func decodeRecord(data []byte, t target) ([]GVR, state) {
	if len(data) < headerBytes || len(data) > maxBytes || data[0] != recordVersion || data[modeOffset] > 1 || data[headerBytes-1] > maxRules {
		return nil, invalid
	}
	if [sha256.Size]byte(data[1:]) != t.route {
		return nil, invalid
	}
	if [sha256.Size]byte(data[1+sha256.Size:]) != t.continuity {
		return nil, replaced
	}
	count := int(data[headerBytes-1])
	data = data[headerBytes:]
	if count > len(data)/5 { // Three lengths, with nonempty version and resource.
		return nil, invalid
	}
	rules := make([]GVR, count)
	for i := range rules {
		var names [3]string
		for j := range names {
			if len(data) == 0 || len(data) <= int(data[0]) {
				return nil, invalid
			}
			n := int(data[0]) + 1
			names[j] = string(data[1:n])
			data = data[n:]
		}
		rules[i] = GVR{Group: names[0], Version: names[1], Resource: names[2]}
		if !rules[i].valid() || i > 0 && compareGVR(rules[i-1], rules[i]) >= 0 {
			return nil, invalid
		}
	}
	if len(data) != 0 {
		return nil, invalid
	}
	return rules, enrolled
}
