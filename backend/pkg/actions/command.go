package actions

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const (
	commandOperation       = "extension.ConfirmCommand"
	commandEndpointLimit   = 257
	commandGenerationLimit = 128
	commandTargetLimit     = 4096
	commandTargetLabelMax  = 320 // A label of up to 80 UTF-16 units fits in this many UTF-8 bytes.
	commandFieldsLimit     = 64
	commandInputLimit      = 16 << 10
)

// CommandTarget identifies a displayed menu's subject. These fields describe
// the choice; none authorizes access to a connection or resource.
type CommandTarget struct {
	Subject    string `json:"subject"`
	ScopeKey   string `json:"scopeKey"`
	Connection string `json:"connection,omitempty"`
	Label      string `json:"label,omitempty"`
	// Resource is the resource a menu of one is chosen on: the host reads it itself, and takes nothing else of it from
	// the window.
	Resource *CommandResource `json:"resource,omitempty"`
}

// CommandResource names a resource of the target's connection: the plugin whose it is and its address key.
type CommandResource struct {
	Plugin string `json:"plugin"`
	Key    string `json:"key"`
}

// CommandRequest names the menu offer and its exact choice, not dialog copy.
// Input contains only the facts projected for that command by the menu host.
type CommandRequest struct {
	Point                 string                     `json:"point"`
	Offer                 string                     `json:"offer"`
	OwnerGeneration       string                     `json:"ownerGeneration"`
	ContributorGeneration string                     `json:"contributorGeneration"`
	Target                CommandTarget              `json:"target"`
	Input                 map[string]json.RawMessage `json:"input"`
}

// CommandResolver supplies consent metadata only from the matching live loads.
// It verifies the binding and projected facts, and returns no execution grant.
type CommandResolver interface {
	ResolveExtensionCommand(context.Context, CommandRequest) (CommandContract, bool)
}

// CommandContract is native-only metadata for a declared command question.
type CommandContract struct {
	Title           string
	Body            string
	Verb            string
	Label           string
	ContributorName string
	Destructive     bool
	// TargetLabel is the host's own name for what the command is chosen on, which the question says in place of the
	// window's words. It is empty where the host has no reading of its own. Where TargetPlugin is set the command is chosen
	// on a resource of that plugin's connection, and the question is about it: TargetType and TargetScope
	// ("<dimension>=<value>") are the host's reading of it too. TargetKind is the name the type has in the catalog held,
	// as the plugin declares it: words of the question and no part of what is compared.
	TargetLabel     string
	TargetPlugin    string
	TargetType      string
	TargetKind      string
	TargetScope     []string
	ManifestDigest  [2][sha256.Size]byte // Owner and contributor, respectively.
	OwnerLife       context.Context
	ContributorLife context.Context
}

func (c CommandContract) live() bool {
	return c.OwnerLife != nil && c.ContributorLife != nil && c.OwnerLife.Err() == nil && c.ContributorLife.Err() == nil
}

func (c CommandContract) sameQuestion(other CommandContract) bool {
	return c.ManifestDigest == other.ManifestDigest && c.Title == other.Title && c.Body == other.Body &&
		c.Verb == other.Verb && c.Label == other.Label && c.TargetLabel == other.TargetLabel && c.TargetPlugin == other.TargetPlugin &&
		c.TargetType == other.TargetType && slices.Equal(c.TargetScope, other.TargetScope) && c.ContributorName == other.ContributorName &&
		c.Destructive == other.Destructive
}

// ConfirmExtensionCommand requests one private decision for an authenticated
// window. It dispatches nothing and returns no authority the host can redeem.
func (h *Hub) ConfirmExtensionCommand(
	ctx context.Context, windows invocation.AuthenticatedWindows, resolver CommandResolver, pluginID string, input CommandRequest,
) (bool, error) {
	target := invocation.Target{
		Provider: pluginID, Connection: input.Target.Connection, ResourceType: "", Object: "", Action: input.Offer, Scope: nil,
	}
	ctx, err := h.host.Admit(ctx, commandOperation, target)
	if err != nil {
		return false, err
	}
	approved, err := h.confirmAdmittedCommand(ctx, windows, resolver, target, input)
	h.host.Finish(ctx, &err)
	return approved && err == nil, err
}

func (h *Hub) confirmAdmittedCommand(
	ctx context.Context, windows invocation.AuthenticatedWindows, resolver CommandResolver, target invocation.Target, input CommandRequest,
) (bool, error) {
	request, _ := invocation.FromContext(ctx)
	principal := request.Principal()
	if principal.Kind() != invocation.KindWindow || !request.OwnedBy(ctx) || windows.WindowRealm == nil || !windows.CallerCurrent(ctx, principal) {
		return false, resourcev2.NewError(actionForbiddenCode, "Extension commands require their authenticated window.")
	}
	if !input.own(target.Provider) {
		return false, resourcev2.NewError("INVALID_REQUEST", "Invalid extension command choice.")
	}
	if resolver == nil {
		return false, resourcev2.NewError("UNAVAILABLE", "Extension command confirmation is unavailable.")
	}

	deadline := time.Now().Add(confirmationTimeout)
	wait, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	contract, resolved := resolver.ResolveExtensionCommand(wait, input)
	if err := wait.Err(); err != nil {
		return false, err
	}
	if !resolved || !contract.live() {
		return false, resourcev2.NewError(actionForbiddenCode, "The declared extension command is not available for this choice.")
	}
	// Pending consent already watches the caller, hub and contributor. The
	// owner is independent of the contributor and must also revoke a question.
	stopOwner := watchCancellation(contract.OwnerLife, cancel)
	defer stopOwner()
	pending, err := h.beginConsent(wait, contract.ContributorLife)
	if err != nil {
		return false, err
	}
	defer pending.end()

	confirmation, err := commandConfirmation(input, target, contract)
	if err != nil {
		return false, err
	}
	if contract.TargetPlugin != "" {
		confirmation.Subject, confirmation.ShowConnectionID = h.resourceQuestionSubject(input.Target.Connection, contract)
		confirmation.Connection = access.ConnectionRef{Plugin: contract.TargetPlugin, Connection: input.Target.Connection}
	}
	if err = h.askApprover(pending.ctx, confirmation); err != nil {
		var refusal *resourcev2.ResourceOperationError
		if errors.As(err, &refusal) && refusal.Code == actionDeclinedCode {
			return false, nil
		}
		return false, err
	}

	if err = recheckCommandReply(pending.ctx, windows, resolver, input, contract, deadline); err != nil {
		return false, err
	}
	err = pending.commit()
	return err == nil, err
}

func recheckCommandReply(
	ctx context.Context, windows invocation.AuthenticatedWindows, resolver CommandResolver, input CommandRequest, contract CommandContract, deadline time.Time,
) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	current, resolved := resolver.ResolveExtensionCommand(ctx, input)
	if !resolved || !contract.live() || !current.live() || !contract.sameQuestion(current) {
		return context.Canceled
	}
	if err := invocation.Recheck(ctx); err != nil {
		return err
	}
	request, _ := invocation.FromContext(ctx)
	if !windows.CallerCurrent(ctx, request.Principal()) || !contract.live() || !current.live() {
		return context.Canceled
	}
	if !time.Now().Before(deadline) {
		return context.DeadlineExceeded
	}
	return nil
}

// resourceQuestionSubject names the resource a command is chosen on in the header of its question, from the host's
// reading of it: a destructive one asks for that name, and two of one name read apart by their scope and connection. The
// offer stays in the details. It also says whether the id of the connection must stand beside its name.
func (h *Hub) resourceQuestionSubject(connection string, contract CommandContract) (*access.Subject, bool) {
	// The type is said by its name, as the other questions say it, and by its ID where it has none that can be shown.
	kind, ok := apperror.PublicText(contract.TargetKind, subjectLabelRunes)
	if !ok {
		kind = contract.TargetType
	}
	label, needsID := h.connectionLabel(contract.TargetPlugin, connection)
	// A scope the host could not carry is nil.
	subject := &access.Subject{Name: contract.TargetLabel, Kind: kind, Meta: label, Scope: nil, ScopeUnknown: contract.TargetScope == nil}
	for _, item := range contract.TargetScope {
		dimension, value, _ := strings.Cut(item, "=")
		subject.Scope = append(subject.Scope, access.SubjectScope{Dimension: dimension, Value: agentout.Redact(value)})
	}
	return subject, needsID
}

// own validates the host request envelope and takes its own copy of the facts
// before an interactive wait. The resolver admits their exact manifest types.
func (r *CommandRequest) own(pluginID string) bool {
	contributor, offer, qualified := strings.Cut(r.Offer, "/")
	if !qualified || contributor == "" || offer == "" || contributor != pluginID || len(r.Offer) > commandEndpointLimit ||
		!boundedCommandString(r.Point, commandEndpointLimit, true) ||
		!boundedCommandString(r.OwnerGeneration, commandGenerationLimit, true) ||
		!boundedCommandString(r.ContributorGeneration, commandGenerationLimit, true) ||
		!boundedCommandString(r.Target.Subject, commandTargetLimit, true) ||
		!boundedCommandString(r.Target.ScopeKey, commandTargetLimit, true) ||
		!boundedCommandString(r.Target.Connection, commandTargetLimit, false) ||
		!boundedCommandString(r.Target.Label, commandTargetLabelMax, false) || !r.ownResource() || r.Input == nil || len(r.Input) > commandFieldsLimit {
		return false
	}
	// Compact JSON has braces, a separator between fields, and three bytes
	// of quoting and colon per field. Declared field names are ASCII IDs.
	const fieldOverhead = len(`"":,`)
	remaining := commandInputLimit - 1
	for key, value := range r.Input {
		if !boundedCommandString(key, commandGenerationLimit, true) || len(value) == 0 || len(value) > remaining {
			return false
		}
		remaining -= len(key) + len(value) + fieldOverhead
		if remaining < 0 {
			return false
		}
	}
	owned := make(map[string]json.RawMessage, len(r.Input))
	for key, value := range r.Input {
		owned[key] = bytes.Clone(value)
	}
	r.Input = owned
	return true
}

// ownResource bounds the resource a command names and takes its own copy of it.
func (r *CommandRequest) ownResource() bool {
	if r.Target.Resource == nil {
		return true
	}
	named := *r.Target.Resource
	r.Target.Resource = &named
	return boundedCommandString(named.Plugin, commandEndpointLimit, true) && boundedCommandString(named.Key, commandTargetLimit, true)
}

func boundedCommandString(value string, limit int, required bool) bool {
	return (!required || value != "") && len(value) <= limit && utf8.ValidString(value)
}

type commandConsentArguments struct {
	Point  string                     `json:"point"`
	Offer  string                     `json:"offer"`
	Label  string                     `json:"label"`
	Target CommandTarget              `json:"target"`
	Input  map[string]json.RawMessage `json:"input"`
}

func commandConfirmation(input CommandRequest, target invocation.Target, contract CommandContract) (access.Confirmation, error) {
	if contract.TargetLabel != "" {
		input.Target.Label = contract.TargetLabel
	}
	arguments, err := json.Marshal(commandConsentArguments{
		Point: input.Point, Offer: input.Offer, Label: contract.Label, Target: input.Target, Input: input.Input,
	})
	if err != nil {
		return access.Confirmation{}, resourcev2.NewError("INVALID_REQUEST", "The extension command facts cannot be confirmed.")
	}
	// The lengths disambiguate the two opaque generations from each other
	// and from the exact display data. Manifest digests have fixed lengths.
	digest := sha256.New()
	_, _ = digest.Write(contract.ManifestDigest[0][:])
	_, _ = digest.Write(contract.ManifestDigest[1][:])
	var generationLength [binary.MaxVarintLen64]byte
	_, _ = digest.Write(binary.AppendVarint(generationLength[:0], int64(len(input.OwnerGeneration))))
	_, _ = digest.Write(binary.AppendVarint(generationLength[:0], int64(len(input.ContributorGeneration))))
	_, _ = digest.Write([]byte(input.OwnerGeneration))
	_, _ = digest.Write([]byte(input.ContributorGeneration))
	_, _ = digest.Write(arguments)

	effect := sdkaction.EffectWrite
	if contract.Destructive {
		effect = sdkaction.EffectDestructive
	}
	confirmation := humanConfirmation(target, input.ContributorGeneration, hex.EncodeToString(digest.Sum(nil)), string(arguments), 0, effect,
		sdkaction.Confirmation{Title: contract.Title, Message: contract.Body, Label: contract.Verb}, nil)
	confirmation.Stage = "command"
	confirmation.Subject = &access.Subject{Name: target.Action, Kind: "Extension command", Meta: target.Connection, Scope: nil, ScopeUnknown: false}
	// Whose connection the window named is not known here, so neither is a name for it.
	confirmation.ShowConnectionID = target.Connection != ""
	confirmation.PluginName = contract.ContributorName
	confirmation.ProviderDeclared = true
	return confirmation, nil
}
