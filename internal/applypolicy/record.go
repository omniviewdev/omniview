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

	recordVersion = 3
	nonceBytes    = 16
	modeOffset    = 1 + sha256.Size*2 + nonceBytes
	headerBytes   = modeOffset + 2
	headBytes     = sha256.Size + 2
	storedRequire = 1
	storedDirect  = 2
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

type rule struct {
	gvr  GVR
	mode RuleMode
}

type snapshot struct {
	state  state
	head   [sha256.Size]byte
	direct bool
	rules  []rule
}

func (s snapshot) ruleIndex(gvr GVR) (int, bool) {
	return slices.BinarySearchFunc(s.rules, gvr, func(r rule, gvr GVR) int {
		return compareGVR(r.gvr, gvr)
	})
}

func (s snapshot) decision(t target) Decision {
	d := Decision{RequireReview: true, Rule: RuleInherit, Editable: s.state != unavailable}
	if s.state == enrolled {
		d.DirectByDefault = s.direct
		if index, found := s.ruleIndex(t.gvr); found {
			d.Rule = s.rules[index].mode
		}
		d.RequireReview = d.Rule == RuleRequire || d.Rule == RuleInherit && !d.DirectByDefault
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

func (s *Store) save(ctx context.Context, t target, direct bool, rules []rule) error {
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

// The encoding stores the cluster default and counted exact GVR overrides.
// Every successful write has a fresh nonce, even when the final settings equal
// an earlier generation.
func encodeRecord(t target, direct bool, rules []rule) ([]byte, error) {
	size := headerBytes
	for _, r := range rules {
		size += 4 + len(r.gvr.Group) + len(r.gvr.Version) + len(r.gvr.Resource)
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
	for _, r := range rules {
		mode := byte(storedRequire)
		if r.mode == RuleDirect {
			mode = storedDirect
		}
		data = append(data, mode)
		for _, part := range [...]string{r.gvr.Group, r.gvr.Version, r.gvr.Resource} {
			data = append(data, byte(len(part)))
			data = append(data, part...)
		}
	}
	return data, nil
}

func decodeRecord(data []byte, t target) ([]rule, state) {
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
	if count > len(data)/6 { // Override tag, three lengths, nonempty version and resource.
		return nil, invalid
	}
	rules := make([]rule, count)
	for i := range rules {
		if len(data) == 0 {
			return nil, invalid
		}
		switch data[0] {
		case storedRequire:
			rules[i].mode = RuleRequire
		case storedDirect:
			rules[i].mode = RuleDirect
		default:
			return nil, invalid
		}
		data = data[1:]
		var names [3]string
		for j := range names {
			if len(data) == 0 || len(data) <= int(data[0]) {
				return nil, invalid
			}
			n := int(data[0]) + 1
			names[j] = string(data[1:n])
			data = data[n:]
		}
		rules[i].gvr = GVR{Group: names[0], Version: names[1], Resource: names[2]}
		if !rules[i].gvr.valid() || i > 0 && compareGVR(rules[i-1].gvr, rules[i].gvr) >= 0 {
			return nil, invalid
		}
	}
	if len(data) != 0 {
		return nil, invalid
	}
	return rules, enrolled
}
