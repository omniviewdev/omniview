package desktop

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	"github.com/omniviewdev/omniview/backend/pkg/transportjson"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/severity"
)

const (
	// maxRequestBytes bounds the JSON text of a request, and with it every text in it, before any of it is decoded.
	maxRequestBytes = 64 << 10

	maxNameBytes    = 512
	maxIDBytes      = 128
	maxSubjectBytes = 4 << 10
	maxCursorBytes  = 16 << 10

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
func refusal(code, sentence string) error {
	out := apperror.ForResource(resourcev2.NewError(code, ""), "")
	out.Detail = sentence
	return out
}

func errInvalid() error  { return refusal(codeInvalid, "The request is not valid.") }
func errTooLarge() error { return refusal(codeLimit, "The request is too large.") }
func errNotFound() error { return refusal(codeNotFound, "The finding was not found.") }

// request is one decoded request, which says whether it is within its bounds.
type request interface{ check() error }

// admit refuses a call that no window made, and then reads its request strictly.
func (s *Service) admit(ctx context.Context, encoded string, out request) error {
	if _, _, err := s.config.Windows.AdmitCaller(ctx); err != nil {
		switch {
		case errors.Is(err, invocation.ErrBrowserWindowPending):
			return refusal(codeUnavailable, "The window is not ready.")
		case errors.Is(err, invocation.ErrWindowLimit):
			return refusal(codeLimit, "There are too many windows.")
		}
		return refusal(codeForbidden, "The call is not allowed.")
	}
	if len(encoded) > maxRequestBytes {
		return errTooLarge()
	}
	if err := transportjson.Decode(encoded, out); err != nil {
		var refused *apperror.AppError
		if errors.As(err, &refused) && refused.Code == codeLimit {
			return errTooLarge()
		}
		return errInvalid()
	}
	return out.check()
}

type connectionRequest struct {
	Plugin     string `json:"plugin"`
	Connection string `json:"connection"`
}

func (r *connectionRequest) check() error {
	if len(r.Plugin) > maxNameBytes || len(r.Connection) > maxNameBytes {
		return errTooLarge()
	}
	if r.Plugin == "" || r.Connection == "" {
		return errInvalid()
	}
	return nil
}

type findingRequest struct {
	Plugin     string `json:"plugin"`
	Connection string `json:"connection"`
	ID         string `json:"id"`
}

func (r *findingRequest) check() error {
	if len(r.Plugin) > maxNameBytes || len(r.Connection) > maxNameBytes || len(r.ID) > maxIDBytes {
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
}

func (r *listRequest) check() error {
	if len(r.Plugin) > maxNameBytes || len(r.Connection) > maxNameBytes || len(r.Check) > maxNameBytes ||
		len(r.SubjectKey) > maxSubjectBytes || len(r.Cursor) > maxCursorBytes {
		return errTooLarge()
	}
	switch r.State {
	case "", checks.StateOpen, checks.StateSuppressed, checks.StateResolved:
	default:
		return errInvalid()
	}
	if r.MinSeverity != "" && !r.MinSeverity.Valid() || r.Limit < 0 || r.Limit > maxLimit ||
		r.Connection != "" && r.Plugin == "" {
		return errInvalid()
	}
	return nil
}

// query is what the engine is asked, and the length of the page.
func (r *listRequest) query(watched []resource.CheckWatched) (checks.Query, int, error) {
	var query checks.Query
	query.Check, query.Subject, query.State, query.MinSeverity = r.Check, r.SubjectKey, r.State, r.MinSeverity
	if r.Connection != "" {
		for _, one := range watched {
			if one.PluginID == r.Plugin && one.Connection == r.Connection {
				query.Connection = one.ID
			}
		}
	}
	if r.Cursor != "" {
		after, err := positionOf(r.Cursor, watched)
		if err != nil {
			return query, 0, err
		}
		query.After = after
	}
	limit := r.Limit
	if limit == 0 {
		limit = defaultLimit
	}
	return query, limit, nil
}

// cursor is a position in the order of the findings, with the connection named as a window names it.
type cursor struct {
	Severity   severity.Severity `json:"s"`
	Check      string            `json:"c"`
	Subject    string            `json:"k"`
	Part       *resourcev2.Part  `json:"p,omitempty"`
	Plugin     string            `json:"o"`
	Connection string            `json:"n"`
}

func cursorOf(pluginID, connection string, f *checks.Finding) string {
	//nolint:errchkjson // Texts alone, which always encode.
	encoded, _ := json.Marshal(cursor{
		Severity: f.Severity, Check: f.Check, Subject: f.Key, Part: f.Part, Plugin: pluginID, Connection: connection,
	})
	return base64.RawURLEncoding.EncodeToString(encoded)
}

func positionOf(encoded string, watched []resource.CheckWatched) (*checks.Position, error) {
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
	return &checks.Position{Severity: at.Severity, Check: at.Check, Subject: at.Subject, Part: at.Part, Connection: id}, nil
}
