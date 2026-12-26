package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	hub "github.com/omniviewdev/omniview/backend/pkg/signals"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

const (
	sentenceNotSetUp     = "The source was not set up. Anything that was begun of it is removed, now or when the plugin next answers."
	sentenceSetUpTooLong = "This source and its connections are too long to show whole in a question, so nothing was set up. " +
		"Set it up with fewer connections, then share it with the others one at a time."
)

// secretFields are the fields of a typed sign-in, by name. Every rendering of them is a fixed word, whatever the verb and the encoder, as those of
// the credential service's material are.
type secretFields struct{ values map[string]string }

const redactedFields = "[REDACTED]"

// Format writes the fixed word.
func (secretFields) Format(s fmt.State, _ rune) { _, _ = io.WriteString(s, redactedFields) }

// MarshalJSON writes the fixed word.
func (secretFields) MarshalJSON() ([]byte, error) { return []byte(`"` + redactedFields + `"`), nil }

// UnmarshalJSON reads an object of text values. Its error says nothing of what it found, which is the secret.
func (f *secretFields) UnmarshalJSON(data []byte) error {
	var values map[string]string
	if json.Unmarshal(data, &values) != nil {
		return classError(hub.ClassInvalid)
	}
	f.values = values
	return nil
}

// signInRequest is a saved sign-in, by the id of its credential, or one that was typed now, by its type, name and fields.
type signInRequest struct {
	Credential string       `json:"credential"`
	Type       string       `json:"type"`
	Name       string       `json:"name"`
	Material   secretFields `json:"material"`
}

type trySourceRequest struct {
	PluginID   string            `json:"pluginId"`
	Connection string            `json:"connection"`
	Datasource datasourceRequest `json:"datasource"`
	// SignIn is null for a source with none.
	SignIn *signInRequest `json:"signIn"`
	Front  bool           `json:"front"`
}

type shareRequest struct {
	About  connectionRequest  `json:"about"`
	Values []hub.BindingValue `json:"values"`
}

type setUpRequest struct {
	PluginID   string            `json:"pluginId"`
	Connection string            `json:"connection"`
	Datasource datasourceRequest `json:"datasource"`
	SignIn     *signInRequest    `json:"signIn"`
	// Share are the connections that are told of their resources to the new source.
	Share []shareRequest `json:"share"`
	Front bool           `json:"front"`
}

// source is what a window drafts, as the hub takes it. The caller wipes the material of its sign-in.
func (s *Service) source(
	ctx context.Context, call *datasourceCall, plugin, connection string, datasource datasourceRequest, signIn *signInRequest,
) (hub.SourceCall, error) {
	if s.config.Names == nil {
		return hub.SourceCall{}, classError(hub.ClassUnsupported)
	}
	out := hub.SourceCall{
		Plugin: plugin, Connection: connection, Source: *datasource.sdk(), SignIn: nil, Current: call.current, Front: false,
		Names: func(key access.Key) (string, string, error) { return s.config.Names(ctx, key.Plugin, key.Connection) },
	}
	if signIn != nil {
		out.SignIn = hub.NewSignIn(signIn.Credential, signIn.Type, signIn.Name, signIn.Material.values)
	}
	return out, nil
}

func wipe(call hub.SourceCall) {
	if call.SignIn != nil {
		for _, value := range call.SignIn.Material {
			clear(value)
		}
	}
}

// TrySource tests a source that is not saved, with a saved or a typed sign-in or with none, after a person has allowed it.
func (s *Service) TrySource(ctx context.Context, request string) (*TestAnswer, error) {
	var in trySourceRequest
	call, err := s.datasources(ctx, request, &in)
	if err != nil {
		return nil, err
	}
	source, err := s.source(ctx, call, in.PluginID, in.Connection, in.Datasource, in.SignIn)
	if err != nil {
		return nil, err
	}
	defer wipe(source)
	source.Front = s.front(ctx, call.caller, in.Front)
	result, err := s.config.Hub.TrySource(ctx, call.caller, source)
	if err != nil {
		return nil, datasourceError(err)
	}
	return testAnswer(&result), nil
}

// SetUpSource saves a source, binds its sign-in and shares it with connections, all or none, after one question.
func (s *Service) SetUpSource(ctx context.Context, request string) (*SaveAnswer, error) {
	var in setUpRequest
	call, err := s.datasources(ctx, request, &in)
	if err != nil {
		return nil, err
	}
	source, err := s.source(ctx, call, in.PluginID, in.Connection, in.Datasource, in.SignIn)
	if err != nil {
		return nil, err
	}
	defer wipe(source)
	source.Front, source.Changed = s.front(ctx, call.caller, in.Front), s.changed(ctx)
	setUp := hub.SetUpCall{SourceCall: source, Share: make([]hub.Share, 0, len(in.Share))}
	for _, share := range in.Share {
		setUp.Share = append(setUp.Share, hub.Share{Subject: share.About.key(), Values: share.Values})
	}
	made, err := s.config.Hub.SetUpSource(ctx, call.caller, setUp)
	switch {
	case errors.Is(err, hub.ErrNotSetUp):
		return nil, sessionError(hub.ClassOf(err), sentenceNotSetUp)
	case errors.Is(err, hub.ErrQuestionTooLong):
		return nil, sessionError(hub.ClassTooLarge, sentenceSetUpTooLong)
	case errors.Is(err, hub.ErrNoSignals):
		return nil, sessionError(hub.ClassUnsupported, sentenceNoSignals)
	case err != nil:
		return nil, datasourceError(err)
	}
	return &SaveAnswer{Datasource: datasourceAnswer(&made)}, nil
}

// SourceType is a product that a datasource can be of, in the plugin's words.
type SourceType struct {
	ID              string        `json:"id"`
	Name            string        `json:"name"`
	Description     string        `json:"description"`
	Icon            string        `json:"icon"`
	Kinds           []string      `json:"kinds"`
	Fields          []SourceField `json:"fields"`
	CredentialSlots []string      `json:"credentialSlots"`
	SignInRequired  bool          `json:"signInRequired"`
	// TriesSignIn says that a source of the type can be tried with a sign-in before it is saved.
	TriesSignIn bool `json:"triesSignIn"`
}

// SourceField is a field of the form as one type has it.
type SourceField struct {
	Name     string `json:"name"`
	Required bool   `json:"required"`
	Help     string `json:"help"`
	Example  string `json:"example"`
}

// Check is one step of a test.
type Check struct {
	Step         string `json:"step"`
	Result       string `json:"result"`
	Milliseconds int64  `json:"milliseconds"`
	// Reason says why, and is empty where the step and its result say all.
	Reason string `json:"reason"`
}

// Sample is one thing that a source says now.
type Sample struct {
	Name   string        `json:"name"`
	Unit   string        `json:"unit"`
	Value  float64       `json:"value"`
	Points []SamplePoint `json:"points"`
}

// SamplePoint is a value at a time in microseconds since the Unix epoch.
type SamplePoint struct {
	Time  int64   `json:"time"`
	Value float64 `json:"value"`
}

// Choices are what a source offers for one field. They are data of the source, which a page shows as text, each value beside its name.
type Choices struct {
	Field   string   `json:"field"`
	Choices []Choice `json:"choices"`
	More    bool     `json:"more"`
}

// Choice is one value of a field and what a person reads for it.
type Choice struct {
	Value string `json:"value"`
	Name  string `json:"name"`
}

func sourceTypes(types []signals.SourceType) []SourceType {
	out := make([]SourceType, 0, len(types))
	for _, kind := range types {
		one := SourceType{
			ID: kind.ID, Name: kind.Name, Description: kind.Description, Icon: kind.Icon, Kinds: make([]string, 0, len(kind.Kinds)),
			Fields: make([]SourceField, 0, len(kind.Fields)), CredentialSlots: append([]string{}, kind.CredentialSlots...),
			SignInRequired: kind.SignInRequired, TriesSignIn: kind.TriesSignIn,
		}
		for _, gives := range kind.Kinds {
			one.Kinds = append(one.Kinds, string(gives))
		}
		for _, field := range kind.Fields {
			one.Fields = append(one.Fields, SourceField(field))
		}
		out = append(out, one)
	}
	return out
}

func testAnswer(result *signals.TestResult) *TestAnswer {
	out := &TestAnswer{
		OK: result.OK, Issues: make([]Issue, 0, len(result.Issues)), Checks: make([]Check, 0, len(result.Checks)), Sample: nil, Choices: nil,
	}
	for _, issue := range result.Issues {
		out.Issues = append(out.Issues, Issue{Field: issue.Field, Code: string(issue.Code)})
	}
	for _, check := range result.Checks {
		out.Checks = append(out.Checks, Check{
			Step: string(check.Step), Result: string(check.Result), Milliseconds: check.Milliseconds, Reason: string(check.Reason),
		})
	}
	if sample := result.Sample; sample != nil {
		out.Sample = &Sample{Name: sample.Name, Unit: sample.Unit, Value: sample.Value, Points: make([]SamplePoint, 0, len(sample.Points))}
		for _, point := range sample.Points {
			out.Sample.Points = append(out.Sample.Points, SamplePoint(point))
		}
	}
	if offered := result.Choices; offered != nil {
		out.Choices = &Choices{Field: offered.Field, Choices: make([]Choice, 0, len(offered.Choices)), More: offered.More}
		for _, choice := range offered.Choices {
			out.Choices.Choices = append(out.Choices.Choices, Choice(choice))
		}
	}
	return out
}
