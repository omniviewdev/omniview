// Package applypolicy holds host-only confirmation preferences for manifest Apply.
// A policy never grants permission to read or write a resource.
package applypolicy

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/omniviewdev/omniview/internal/devcontract"
	"github.com/omniviewdev/omniview/internal/keycustody"
	"github.com/omniviewdev/omniview/internal/releasechannel"
)

var (
	ErrChanged     = errors.New("Apply confirmation policy changed")
	ErrInvalid     = errors.New("invalid Apply confirmation policy scope or rule")
	ErrLimit       = errors.New("Apply confirmation policy exceeds storage limits")
	ErrNotEditable = errors.New("Apply confirmation policy is unavailable")
)

// Scope combines an installed plugin, its provider and a host connection with
// stable, reverified backing-cluster evidence, such as the kube-system namespace
// UID. Leave Continuity empty when that evidence is missing or ambiguous. Never
// take it from a renderer. Local authorities and source epochs instead belong in
// the separate in-flight resource fence: they can retire on an ordinary restart.
type Scope struct {
	Owner, Provider, Connection, Continuity string
}

// GVR is an exact Kubernetes group, served version and plural resource. An
// empty Group denotes the core API. There are no wildcard or subresource rules.
type GVR struct{ Group, Version, Resource string }

// RuleMode selects how an exact GVR relates to the cluster default.
type RuleMode string

const (
	RuleInherit RuleMode = "inherit"
	RuleRequire RuleMode = "require"
	RuleDirect  RuleMode = "direct"
)

// Generation is an opaque, comparable stamp for one scope, GVR and policy.
type Generation struct{ digest [sha256.Size]byte }

// Decision is an observation, not approval. Get it from Current, then fence an
// authorized action with IfCurrent. Editable permits offering a trusted setting
// action, not a guarantee that the next write will succeed.
type Decision struct {
	RequireReview, DirectByDefault, Editable bool
	Rule                                    RuleMode
	Generation                              Generation
}

const maxScopePartBytes = 1024

// Store uses the native Keychain only. A nil store has no policy backend.
// The host's profile lock excludes other processes on the same state root.
// policyGate also serializes all Store handles in this process, including the
// final dispatch fence. No network or renderer work may run under that gate.
type Store struct {
	profile [sha256.Size]byte
	items   items
}

var policyGate = make(chan struct{}, 1)

type items interface {
	Read(context.Context, [sha256.Size]byte, int) ([]byte, error)
	Add(context.Context, [sha256.Size]byte, []byte) error
	Remove(context.Context, [sha256.Size]byte) error
}

// Open selects the immutable host profile. It does not touch the Keychain or
// create any policy. The runtime generation is deliberately not part of the
// profile: a verified connection can use its enrollment after a host restart.
func Open(profile devcontract.InstanceDescriptor) *Store {
	if !keycustody.ApplyPolicyKeychainSupported {
		return nil
	}
	if profile.Kind != "development" {
		return open(profile, keycustody.ApplyPolicyKeychain(""))
	}
	// A development profile never uses the production login keychain.
	path := os.Getenv("OMNIVIEW_DEV_APPLY_KEYCHAIN")
	if path == "" {
		return nil
	}
	if !filepath.IsAbs(path) {
		return &Store{}
	}
	path, err := filepath.EvalSymlinks(path)
	if err != nil {
		return &Store{}
	}
	root, err := filepath.EvalSymlinks(profile.StateRoot)
	if err != nil {
		return &Store{}
	}
	rel, err := filepath.Rel(root, path)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return &Store{}
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return &Store{}
	}
	return open(profile, keycustody.ApplyPolicyKeychain(path))
}

func open(profile devcontract.InstanceDescriptor, storage items) *Store {
	if !filepath.IsAbs(profile.StateRoot) || profile.StateRoot != filepath.Clean(profile.StateRoot) {
		return nil
	}
	switch profile.Kind {
	case "production":
		if profile.InstanceID != profile.Channel || profile.WorkspaceID != "" || !releasechannel.Valid(profile.Channel) {
			return nil
		}
	case "development":
		if profile.Channel != "local" || !validPart(profile.WorkspaceID) || profile.InstanceID != profile.WorkspaceID {
			return nil
		}
	default:
		return nil
	}
	return &Store{profile: digestParts("profile", profile.Kind, profile.Channel, profile.InstanceID, profile.StateRoot), items: storage}
}

func validPart(s string) bool {
	return len(s) <= maxScopePartBytes && strings.TrimSpace(s) != "" && utf8.ValidString(s)
}

func digestParts(parts ...string) (out [sha256.Size]byte) {
	h := sha256.New()
	var length [4]byte
	for _, part := range parts {
		binary.BigEndian.PutUint32(length[:], uint32(len(part)))
		h.Write(length[:])
		h.Write([]byte(part))
	}
	h.Sum(out[:0])
	return out
}

func (s *Store) route(scope Scope) ([sha256.Size]byte, bool) {
	if s == nil || s.items == nil || !validPart(scope.Owner) || !validPart(scope.Provider) || !validPart(scope.Connection) {
		return [sha256.Size]byte{}, false
	}
	return digestParts("route", string(s.profile[:]), scope.Owner, scope.Provider, scope.Connection), true
}

type target struct {
	route, continuity [sha256.Size]byte
	gvr               GVR
	verified          bool
}

func (s *Store) target(scope Scope, gvr GVR) (target, bool) {
	route, ok := s.route(scope)
	if !ok || !gvr.valid() {
		return target{}, false
	}
	t := target{route: route, gvr: gvr, verified: validPart(scope.Continuity)}
	if t.verified {
		t.continuity = sha256.Sum256([]byte(scope.Continuity))
	}
	return t, true
}

func acquire(ctx context.Context) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case policyGate <- struct{}{}:
		if err := ctx.Err(); err != nil {
			release()
			return err
		}
		return nil
	}
}

func release() { <-policyGate }

// Current reads the latest policy. It never prompts, enrolls, or caches a grant.
func (s *Store) Current(ctx context.Context, scope Scope, gvr GVR) Decision {
	t, ok := s.target(scope, gvr)
	if !ok {
		return Decision{RequireReview: true, Rule: RuleInherit}
	}
	if !t.verified || acquire(ctx) != nil {
		return (snapshot{}).decision(t)
	}
	defer release()
	snap := s.read(ctx, t)
	if ctx.Err() != nil {
		snap = snapshot{}
	}
	return snap.decision(t)
}

// IfCurrent runs the final synchronous dispatch fence only while the exact
// decision is current. The caller must also enforce resource authorization,
// bind the exact reviewed draft and, when required, obtain explicit review.
// fn must not call Store methods or perform network or UI work.
func (s *Store) IfCurrent(ctx context.Context, scope Scope, gvr GVR, expected Decision, fn func() error) error {
	current := Decision{RequireReview: true, Rule: RuleInherit}
	if t, ok := s.target(scope, gvr); ok {
		var snap snapshot
		if t.verified {
			if err := acquire(ctx); err != nil {
				return err
			}
			defer release()
			snap = s.read(ctx, t)
		}
		current = snap.decision(t)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if current != expected {
		return ErrChanged
	}
	return fn()
}

// SetDefault chooses how to handle unlisted GVRs on the verified connection.
// Restoring review by default does not erase either kind of exact override.
// Only an authorized native control may make either choice.
func (s *Store) SetDefault(ctx context.Context, scope Scope, gvr GVR, expected Decision, direct bool) error {
	return s.edit(ctx, scope, gvr, expected, func(snap snapshot) (snapshot, bool, error) {
		if snap.direct == direct {
			return snap, false, nil
		}
		snap.direct = direct
		return snap, true, nil
	})
}

// SetRule sets or clears the override for exactly the displayed GVR, without
// changing the cluster default or any other rule.
func (s *Store) SetRule(ctx context.Context, scope Scope, gvr GVR, expected Decision, mode RuleMode) error {
	if mode != RuleInherit && mode != RuleRequire && mode != RuleDirect {
		return ErrInvalid
	}
	return s.edit(ctx, scope, gvr, expected, func(snap snapshot) (snapshot, bool, error) {
		index, found := snap.ruleIndex(gvr)
		switch {
		case mode == RuleInherit:
			if !found {
				return snap, false, nil
			}
			snap.rules = slices.Delete(snap.rules, index, index+1)
		case found:
			if snap.rules[index].mode == mode {
				return snap, false, nil
			}
			snap.rules[index].mode = mode
		default:
			if len(snap.rules) == maxRules {
				return snap, false, ErrLimit
			}
			snap.rules = slices.Insert(snap.rules, index, rule{gvr: gvr, mode: mode})
		}
		return snap, true, nil
	})
}

type editFenceKey struct{}

// WithEditFence attaches the trusted native authority's final source and
// activation check. Setters invoke it under the policy gate, after verifying
// the displayed decision and before writing. It must not reenter the store or
// perform network or UI work.
func WithEditFence(ctx context.Context, fence func() error) context.Context {
	return context.WithValue(ctx, editFenceKey{}, fence)
}

func (s *Store) edit(ctx context.Context, scope Scope, gvr GVR, expected Decision, change func(snapshot) (snapshot, bool, error)) error {
	if s == nil || s.items == nil {
		return ErrNotEditable
	}
	t, ok := s.target(scope, gvr)
	if !ok || !t.verified {
		return ErrInvalid
	}
	if err := acquire(ctx); err != nil {
		return err
	}
	defer release()
	snap := s.read(ctx, t)
	if err := ctx.Err(); err != nil {
		return err
	}
	current := snap.decision(t)
	if current != expected {
		return ErrChanged
	}
	if !current.Editable {
		return ErrNotEditable
	}
	next, changed, err := change(snap)
	if err != nil || !changed {
		return err
	}
	if fence, _ := ctx.Value(editFenceKey{}).(func() error); fence != nil {
		if err := fence(); err != nil {
			return err
		}
	}
	return s.save(ctx, t, next.direct, next.rules)
}

// Invalidate revokes policy on explicit route retirement, even if continuity can
// no longer be established. An unconfigured or unsupported store has nothing to
// revoke. For a configured store, failure does not guarantee durable revocation.
func (s *Store) Invalidate(ctx context.Context, scope Scope) error {
	if s == nil {
		return nil
	}
	if s.items == nil {
		return keycustody.ErrUnavailable
	}
	route, ok := s.route(scope)
	if !ok {
		return ErrInvalid
	}
	if err := acquire(ctx); err != nil {
		return err
	}
	defer release()
	return s.remove(ctx, route)
}
