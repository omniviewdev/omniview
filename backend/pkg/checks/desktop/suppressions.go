package desktop

import (
	"context"
	"slices"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/omniview/backend/pkg/checks/settings"
	"github.com/omniviewdev/plugin-sdk/pkg/ident"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// suppressionsPage is how many suppressions one page holds.
const suppressionsPage = 200

type suppressionsRequest struct {
	Plugin     string `json:"plugin"`
	Connection string `json:"connection"`
	// Cursor is the id the page before ended with.
	Cursor string `json:"cursor"`
}

func (r *suppressionsRequest) check() error {
	if len(r.Plugin) > maxNameBytes || len(r.Connection) > ident.MaxConnectionIDBytes || len(r.Cursor) > maxNameBytes {
		return errTooLarge()
	}
	if r.Plugin == "" || r.Connection == "" {
		return errInvalid()
	}
	return nil
}

// Suppression is what a person set to hide findings of a connection.
type Suppression struct {
	ID        string     `json:"id"`
	Scope     string     `json:"scope"`
	Finding   string     `json:"finding,omitempty"`
	Check     string     `json:"check,omitempty"`
	Dimension string     `json:"dimension,omitempty"`
	Value     string     `json:"value,omitempty"`
	Reason    string     `json:"reason,omitempty"`
	Note      string     `json:"note,omitempty"`
	Author    string     `json:"author,omitempty"`
	Created   time.Time  `json:"created"`
	Expires   *time.Time `json:"expires,omitempty"`
	// Object is the address of the object a suppression of an object or of one finding is on, as a finding the host
	// holds names it. It is absent while none is held.
	Object *resourcev2.ResourceAddress `json:"object,omitempty"`
}

// SuppressionsAnswer is one page of the suppressions of a connection, by id.
type SuppressionsAnswer struct {
	Suppressions []Suppression `json:"suppressions"`
	// Next is the cursor of the next page, and empty on the last.
	Next string `json:"next"`
}

// Suppressions answers one page of the suppressions of a connection.
func (s *Service) Suppressions(ctx context.Context, request string) (*SuppressionsAnswer, error) {
	var in suppressionsRequest
	ctx, err := s.admit(ctx, request, &in)
	if err != nil {
		return nil, err
	}
	// A page of a browser is told no value a person set.
	if browserPage(ctx) {
		return nil, refusal(codeForbidden, "The call is not allowed.")
	}
	// One that ended hides nothing, though the settings keep it until their next write.
	now := time.Now()
	held := slices.DeleteFunc(s.config.Settings.For(in.Plugin, in.Connection).Suppressions, func(one settings.Suppression) bool {
		return !one.Expires.IsZero() && !now.Before(one.Expires)
	})
	if in.Cursor != "" {
		at, found := slices.BinarySearchFunc(held, in.Cursor, func(one settings.Suppression, id string) int { return strings.Compare(one.ID, id) })
		if found {
			at++
		}
		held = held[at:]
	}
	page := held[:min(len(held), suppressionsPage)]
	answer := &SuppressionsAnswer{Suppressions: make([]Suppression, len(page)), Next: ""}
	for i := range page {
		one := &page[i]
		answer.Suppressions[i] = Suppression{
			ID: one.ID, Scope: string(one.Scope), Finding: one.Finding, Check: one.Check, Dimension: one.Dimension, Value: one.Value,
			Reason: string(one.Reason), Note: one.Note, Author: one.Author, Created: one.Created, Expires: nil, Object: nil,
		}
		if !one.Expires.IsZero() {
			answer.Suppressions[i].Expires = &one.Expires
		}
	}
	s.nameObjects(in.Plugin, in.Connection, page, answer.Suppressions)
	if len(held) > len(page) {
		answer.Next = page[len(page)-1].ID
	}
	return answer, nil
}

// nameObjects says of each suppression of an object, or of one finding, which object it is on, as a finding held of it
// names it: one that resolved is held for a while and names it too.
func (s *Service) nameObjects(pluginID, connection string, held []settings.Suppression, answers []Suppression) {
	findings, subjects := map[string][]int{}, map[string][]int{}
	for i := range held {
		switch held[i].Scope {
		case checks.SuppressByFinding:
			findings[held[i].Finding] = append(findings[held[i].Finding], i)
		case checks.SuppressBySubject:
			subjects[held[i].Subject] = append(subjects[held[i].Subject], i)
		case checks.SuppressByCheck, checks.SuppressByCheckIn, checks.SuppressByConnection:
		}
	}
	if len(findings) == 0 && len(subjects) == 0 {
		return
	}
	var query checks.Query
	for _, one := range s.config.Host.Watched() {
		if one.PluginID == pluginID && one.Connection == connection {
			query.Connection = one.ID
		}
	}
	if query.Connection == "" {
		return
	}
	for _, state := range []checks.State{"", checks.StateResolved} {
		query.State = state
		for f := range s.config.Engine.Findings(query).All() {
			for _, i := range findings[f.ID] {
				answers[i].Object, answers[i].Check = &f.Reference.Address, f.Check
			}
			for _, i := range subjects[f.Key] {
				answers[i].Object = &f.Reference.Address
			}
		}
	}
}

// ExportAnswer is the suppressions of a connection as YAML.
type ExportAnswer struct {
	YAML string `json:"yaml"`
}

type exported struct {
	Plugin       string                `yaml:"plugin"`
	Connection   string                `yaml:"connection"`
	Suppressions []exportedSuppression `yaml:"suppressions"`
}

type exportedSuppression struct {
	ID        string    `yaml:"id"`
	Scope     string    `yaml:"scope"`
	Finding   string    `yaml:"finding,omitempty"`
	Subject   string    `yaml:"subject,omitempty"`
	Check     string    `yaml:"check,omitempty"`
	Dimension string    `yaml:"dimension,omitempty"`
	Value     string    `yaml:"value,omitempty"`
	Reason    string    `yaml:"reason,omitempty"`
	Note      string    `yaml:"note,omitempty"`
	Author    string    `yaml:"author,omitempty"`
	Created   time.Time `yaml:"created"`
	Expires   time.Time `yaml:"expires,omitempty"`
}

// ExportSuppressions answers every suppression of a connection, which the settings bound, as YAML.
func (s *Service) ExportSuppressions(ctx context.Context, request string) (*ExportAnswer, error) {
	var in connectionRequest
	ctx, err := s.admit(ctx, request, &in)
	if err != nil {
		return nil, err
	}
	if browserPage(ctx) {
		return nil, refusal(codeForbidden, "The call is not allowed.")
	}
	held := s.config.Settings.For(in.Plugin, in.Connection).Suppressions
	out := exported{Plugin: in.Plugin, Connection: in.Connection, Suppressions: make([]exportedSuppression, len(held))}
	for i := range held {
		one := &held[i]
		out.Suppressions[i] = exportedSuppression{
			ID: one.ID, Scope: string(one.Scope), Finding: one.Finding, Subject: one.Subject, Check: one.Check,
			Dimension: one.Dimension, Value: one.Value, Reason: string(one.Reason), Note: one.Note, Author: one.Author,
			Created: one.Created, Expires: one.Expires,
		}
	}
	text, err := yaml.Marshal(out)
	if err != nil {
		return nil, refusal(codeUnavailable, "The suppressions could not be written.")
	}
	return &ExportAnswer{YAML: string(text)}, nil
}
