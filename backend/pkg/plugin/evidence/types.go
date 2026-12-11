// Package evidence owns session-scoped admission and delivery of finite audit reads.
package evidence

import (
	"context"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	audit "github.com/omniviewdev/plugin-sdk/pkg/audit/v1"
)

const (
	ReadOperation   = "audit.evidence.read.v1"
	maxRequest      = audit.MaxRequestBytes
	maxRows         = audit.MaxRows
	maxIdentifier   = audit.MaxIdentifierBytes
	maxDisplay      = audit.MaxProjectionBytes
	maxScopeItems   = 64
	maxGrants       = 128
	maxReads        = 4
	maxCursors      = 128
	cursorsPerGrant = 4
	readTimeout     = audit.RPCTimeout
	cursorTimeout   = 2 * time.Minute
)

// Route selects a resource owner's configured connection. It is never a grant.
type Route struct {
	PluginID     string `json:"PluginID"`
	ConnectionID string `json:"ConnectionID"`
}

// OwnerLease is a current owner/catalog/credential proof, captured without
// starting a connection. Revision changes even if the same configuration is
// later restored. Life ends at retirement, not at Release. Current must be a
// local check; AdmitTarget must prove native/caller entitlement for the exact
// target, not merely recognize its shape. Both may be called more than once.
type OwnerLease struct {
	Revision    string
	Life        context.Context
	Current     func() bool
	AdmitTarget func(context.Context, *audit.ResourceRef) bool
	// ObservationCurrent locally rechecks the original receipt after a
	// successful target admission. It never reauthorizes or asks a provider.
	ObservationCurrent func() bool
	Release            func()
}

// ProviderClient is the authenticated, finite SDK transport, not an adapter
// configuration API. The provider owns source settings and credentials.
type ProviderClient interface {
	Describe(context.Context, *audit.DescribeRequest) (*audit.Description, error)
	Query(context.Context, *audit.QueryRequest) (*audit.Page, error)
}

// ProviderLease identifies one committed, negotiated loader generation.
type ProviderLease struct {
	Client      ProviderClient
	Description *audit.Description
	Generation  uint64
	Artifact    string
	Fingerprint string
	Life        context.Context
	Current     func() bool
}

type Options struct {
	Realm           *invocation.WindowRealm
	Boundary        *invocation.Boundary
	ResolveOwner    func(context.Context, Route) (OwnerLease, error)
	ResolveProvider func(string) (ProviderLease, error)
	Epochs          *Epochs
}

// Binding is a native, reviewed, session-only grant. No persisted credential,
// source path, native cursor, or browser-supplied principal belongs here. An
// optional Resource restricts this approval to one exact resource selector.
// ActorRealm is required for actor modes; approval of a resource never grants
// actor or literal searches.
type Binding struct {
	Route              Route
	OwnerRevision      string
	ProviderID         string
	ProviderGeneration uint64
	Artifact           string
	Fingerprint        string
	SourceID           string
	ProfileID          string
	ProfileRevision    string
	Scope              *audit.Scope
	Modes              []audit.Mode
	Resource           *audit.ResourceRef
	ActorRealm         string
	ViewID             string
	OwnerLife          context.Context
	Epoch              EpochPin
	ProviderLife       context.Context
	ViewLife           context.Context
	// GuardApprovedTarget rechecks the exact observation used for approval,
	// never a replacement observation of the same resource address.
	GuardApprovedTarget func(context.Context) bool
	// OnRetire runs once, outside the service lock, to invalidate a native
	// view after any retirement. The callback must not block retirement.
	OnRetire func()
}

// Request names exactly one selector. Route, selector and a continuation are
// input, not authority. The host supplies the profile and approved projection.
type Request struct {
	Route    Route
	Resource *audit.ResourceRef
	Actor    *audit.ActorRef
	Literal  *audit.LiteralSelector
	From     time.Time
	To       time.Time
	Limit    uint32
	Cursor   string
	ViewID   string
}

type State string

const (
	StateOK                     State = "ok"
	StatePartial                State = "partial"
	StateForbidden              State = "forbidden"
	StateNotConfigured          State = "not_configured"
	StateUnavailable            State = "unavailable"
	StateUnsupported            State = "unsupported"
	StateIncompatible           State = "incompatible"
	StateRevoked                State = "revoked"
	StateResetRequired          State = "reset_required"
	StateAuthenticationRequired State = "authentication_required"
	StateInvalidRequest         State = "invalid_request"
	StateResourceLimit          State = "resource_limit"
	StateTimeout                State = "timeout"
	StateRateLimited            State = "rate_limited"
	StateInvalidEvidence        State = "invalid_evidence"
	StateCanceled               State = "canceled"
)

// Result contains no page, counts, cursor, or provider-supplied message on
// failure. Only admitted success/partial results carry projected evidence.
type Result struct {
	State State `json:"state"`
	Page  *Page `json:"page,omitempty"`
}

type Page struct {
	Rows       []*audit.Evidence `json:"rows"`
	Coverage   *audit.Coverage   `json:"coverage"`
	Cursor     string            `json:"cursor,omitempty"`
	Continuity string            `json:"continuity"`
	Provenance Provenance        `json:"provenance"`
}

type Provenance struct {
	Route              Route     `json:"route"`
	ProviderID         string    `json:"providerID"`
	ProviderGeneration uint64    `json:"providerGeneration"`
	SourceID           string    `json:"sourceID"`
	ProfileID          string    `json:"profileID"`
	Major              uint32    `json:"major"`
	ReceivedAt         time.Time `json:"receivedAt"`
}
