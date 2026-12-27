package desktop

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	"github.com/omniviewdev/omniview/backend/pkg/transportjson"
	"github.com/omniviewdev/plugin-sdk/pkg/ident"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/severity"
)

const (
	// maxRequestBytes bounds the JSON text of a request, and with it every text in it, before any of it is decoded.
	maxRequestBytes = 128 << 10

	maxNameBytes    = 512
	maxIDBytes      = 128
	maxSubjectBytes = 64 << 10
	maxCursorBytes  = 64 << 10
	// maxCursorKeyBytes is the longest subject key a cursor holds whole: a longer one is held by its hash and its start.
	maxCursorKeyBytes = 1 << 10

	// maxPageBytes ends a page before its limit, once the texts of its findings take this many bytes.
	maxPageBytes = 1 << 20

	defaultLimit = 50
	maxLimit     = 500
)

// The codes of an AppError that this service answers, which are the host's codes of the resource calls.
const (
	codeForbidden   = "FORBIDDEN"
	codeNotFound    = "NOT_FOUND"
	codeInvalid     = "INVALID_REQUEST"
	codeUnavailable = "UNAVAILABLE"
	codeLimit       = "RESOURCE_LIMIT"
)

// refusal is an error as a window is told it: a code and the host's own sentence, and nothing of what was asked.
func refusal(code, sentence string) *apperror.AppError {
	out := apperror.ForResource(resourcev2.NewError(code, ""), "")
	out.Detail = sentence
	return out
}

func errInvalid() error  { return refusal(codeInvalid, "The request is not valid.") }
func errTooLarge() error { return refusal(codeLimit, "The request is too large.") }
func errNotFound() error { return refusal(codeNotFound, "The finding was not found.") }

// request is one decoded request, which says whether it is within its bounds.
type request interface{ check() error }

// admit refuses a call that no window made, and then reads its request strictly. It returns the context of the window
// that made the call.
func (s *Service) admit(ctx context.Context, encoded string, out request) (context.Context, error) {
	_, scope, err := s.config.Windows.AdmitCaller(ctx)
	if err != nil {
		switch {
		case errors.Is(err, invocation.ErrBrowserWindowPending):
			return ctx, refusal(codeUnavailable, "The window is not ready.")
		case errors.Is(err, invocation.ErrWindowLimit):
			return ctx, refusal(codeLimit, "There are too many windows.")
		}
		return ctx, refusal(codeForbidden, "The call is not allowed.")
	}
	ctx = scope.Context(ctx)
	if len(encoded) > maxRequestBytes {
		return ctx, errTooLarge()
	}
	if err := transportjson.Decode(encoded, out); err != nil {
		var refused *apperror.AppError
		if errors.As(err, &refused) && refused.Code == codeLimit {
			return ctx, errTooLarge()
		}
		return ctx, errInvalid()
	}
	return ctx, out.check()
}

type connectionRequest struct {
	Plugin     string `json:"plugin"`
	Connection string `json:"connection"`
}

func (r *connectionRequest) check() error {
	if len(r.Plugin) > maxNameBytes || len(r.Connection) > ident.MaxConnectionIDBytes {
		return errTooLarge()
	}
	if r.Plugin == "" || r.Connection == "" {
		return errInvalid()
	}
	return nil
}

type checksRequest struct {
	connectionRequest

	// WithoutDocs leaves the documents of the checks out, for a reader that shows none.
	WithoutDocs bool `json:"withoutDocs"`
}

type findingRequest struct {
	Plugin     string `json:"plugin"`
	Connection string `json:"connection"`
	ID         string `json:"id"`
}

func (r *findingRequest) check() error {
	if len(r.Plugin) > maxNameBytes || len(r.Connection) > ident.MaxConnectionIDBytes || len(r.ID) > maxIDBytes {
		return errTooLarge()
	}
	if r.Plugin == "" || r.Connection == "" || r.ID == "" {
		return errInvalid()
	}
	return nil
}

// listRequest filters a list. Every member is optional, and a connection is named with its plugin.
type listRequest struct {
	Plugin      string            `json:"plugin"`
	Connection  string            `json:"connection"`
	SubjectKey  string            `json:"subjectKey"`
	Check       string            `json:"check"`
	State       checks.State      `json:"state"`
	MinSeverity severity.Severity `json:"minSeverity"`
	Limit       int               `json:"limit"`
	Cursor      string            `json:"cursor"`
	// Address is the subject as a window knows it, on one connection.
	Address *addressRequest `json:"address"`
}

// addressRequest is what of an address names a resource on one connection.
type addressRequest struct {
	Type  string                  `json:"type"`
	ID    string                  `json:"id"`
	Scope []resourcev2.ScopeEntry `json:"scope"`
}

// names says the address is the one of the reference, whatever the order of its scope.
func (a *addressRequest) names(reference *resourcev2.ResourceReference) bool {
	of := &reference.Address
	if a.ID != of.ID || a.Type != of.Type || len(a.Scope) != len(of.Scope) {
		return false
	}
	for _, entry := range a.Scope {
		if !slices.Contains(of.Scope, entry) {
			return false
		}
	}
	return true
}

func (r *listRequest) check() error {
	if len(r.Plugin) > maxNameBytes || len(r.Connection) > ident.MaxConnectionIDBytes || len(r.Check) > maxNameBytes ||
		len(r.SubjectKey) > maxSubjectBytes || len(r.Cursor) > maxCursorBytes {
		return errTooLarge()
	}
	switch r.State {
	case "", checks.StateOpen, checks.StateSuppressed, checks.StateResolved:
	default:
		return errInvalid()
	}
	if r.MinSeverity != "" && !r.MinSeverity.Valid() || r.Limit < 0 || r.Limit > maxLimit ||
		r.Connection != "" && r.Plugin == "" || r.Address != nil && (r.Connection == "" || r.Address.ID == "" || r.Address.Type == "") {
		return errInvalid()
	}
	return nil
}

// query is what the engine is asked, without the position of the cursor, and the length of the page.
func (r *listRequest) query(watched []resource.CheckWatched) (checks.Query, int) {
	var query checks.Query
	query.Check, query.Subject, query.State, query.MinSeverity = r.Check, r.SubjectKey, r.State, r.MinSeverity
	if r.Connection != "" {
		for _, one := range watched {
			if one.PluginID == r.Plugin && one.Connection == r.Connection {
				query.Connection = one.ID
			}
		}
	}
	limit := r.Limit
	if limit == 0 {
		limit = defaultLimit
	}
	return query, limit
}

// cursor is a position in the order of the findings, with the connection named as a window names it.
type cursor struct {
	Severity severity.Severity `json:"s"`
	Check    string            `json:"c"`
	// Subject is the subject key, or the start of one that Hash names.
	Subject    string           `json:"k"`
	Hash       []byte           `json:"h,omitempty"`
	Part       *resourcev2.Part `json:"p,omitempty"`
	Plugin     string           `json:"o"`
	Connection string           `json:"n"`
}

func cursorOf(pluginID, connection string, f *checks.Finding) string {
	at := cursor{
		Severity: f.Severity, Check: f.Check, Subject: f.Key, Hash: nil, Part: f.Part, Plugin: pluginID, Connection: connection,
	}
	if len(f.Key) > maxCursorKeyBytes {
		sum := sha256.Sum256([]byte(f.Key))
		at.Subject, at.Hash = strings.ToValidUTF8(f.Key[:maxCursorKeyBytes], ""), sum[:]
	}
	//nolint:errchkjson // Texts and bytes alone, which always encode.
	encoded, _ := json.Marshal(at)
	return base64.RawURLEncoding.EncodeToString(encoded)
}

// keyOf is the key that a cursor holds by its hash. A finding that resolved is still held, so the one the cursor was
// made of is found unless it is forgotten, and then the page goes on from the start of its key.
func (s *Service) keyOf(at *cursor) string {
	var query checks.Query
	query.Check = at.Check
	for _, state := range []checks.State{"", checks.StateResolved} {
		query.State = state
		for f := range s.config.Engine.Findings(query).All() {
			if sum := sha256.Sum256([]byte(f.Key)); bytes.Equal(sum[:], at.Hash) {
				return f.Key
			}
		}
	}
	return at.Subject
}

func (s *Service) positionOf(encoded string, watched []resource.CheckWatched) (*checks.Position, error) {
	text, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		return nil, errInvalid()
	}
	var at cursor
	if json.Unmarshal(text, &at) != nil || !at.Severity.Valid() || at.Check == "" || at.Plugin == "" || at.Connection == "" {
		return nil, errInvalid()
	}
	// The order ends with the engine's id of the connection. One that is gone has no findings to be listed, and its
	// place among the others is the same without its provider.
	id := resource.CheckConnectionID(at.Plugin, at.Connection, "")
	for _, one := range watched {
		if one.PluginID == at.Plugin && one.Connection == at.Connection {
			id = one.ID
		}
	}
	if at.Hash != nil {
		at.Subject = s.keyOf(&at)
	}
	return &checks.Position{Severity: at.Severity, Check: at.Check, Subject: at.Subject, Part: at.Part, Connection: id}, nil
}
