package desktop

import (
	"context"
	"slices"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/omniviewdev/omniview/backend/pkg/checks/settings"
	"github.com/omniviewdev/plugin-sdk/pkg/ident"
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
	held := s.config.Settings.For(in.Plugin, in.Connection).Suppressions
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
			Reason: string(one.Reason), Note: one.Note, Author: one.Author, Created: one.Created, Expires: nil,
		}
		if !one.Expires.IsZero() {
			answer.Suppressions[i].Expires = &one.Expires
		}
	}
	if len(held) > len(page) {
		answer.Next = page[len(page)-1].ID
	}
	return answer, nil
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
