//go:build devcontrol

package host

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/plugin"
	"github.com/omniviewdev/omniview/internal/devcontrol"
)

// credentials is the host's credential service as control reaches it: the same service that the application registers with Wails, so
// that what control asks of it is checked as the page's asks are, is refused in the same words, and is told to the open windows by the
// same events. It checks nothing of its own.
type credentials struct {
	service *plugin.CredentialService
}

// NewCredentials returns the credential adapter of control over the service.
func NewCredentials(service *plugin.CredentialService) devcontrol.Credentials {
	return &credentials{service: service}
}

func (c *credentials) StoreStatus(ctx context.Context) (any, error) {
	return c.service.GetCredentialStoreStatus(ctx), nil
}

func (c *credentials) Declarations(_ context.Context, p devcontrol.CredentialPluginParams) (any, error) {
	return c.service.GetCredentialDeclarations(p.PluginID), nil
}

func (c *credentials) List(ctx context.Context) (any, error) {
	infos, err := c.service.ListCredentials(ctx)
	return infos, refusal(err)
}

func (c *credentials) Types(context.Context) (any, error) {
	return c.service.ListCredentialTypes(), nil
}

func (c *credentials) Uses(ctx context.Context, p devcontrol.CredentialUsesParams) (any, error) {
	uses, err := c.service.ListCredentialUses(ctx, p.CredentialID)
	return uses, refusal(err)
}

func (c *credentials) Revocations(ctx context.Context) (any, error) {
	revocations, err := c.service.ListCredentialRevocations(ctx)
	return revocations, refusal(err)
}

func (c *credentials) Create(ctx context.Context, p devcontrol.CredentialCreateParams) (any, error) {
	material, err := serviceMaterial(p.Material)
	if err != nil {
		return nil, err
	}
	info, err := c.service.CreateCredential(ctx, plugin.CreateCredentialRequest{Type: p.Type, Label: p.Label, Material: material})
	return info, refusal(err)
}

func (c *credentials) Replace(ctx context.Context, p devcontrol.CredentialReplaceParams) (any, error) {
	material, err := serviceMaterial(p.Material)
	if err != nil {
		return nil, err
	}
	info, err := c.service.ReplaceCredentialMaterial(ctx, p.CredentialID, material)
	return info, refusal(err)
}

func (c *credentials) Rename(ctx context.Context, p devcontrol.CredentialRenameParams) (any, error) {
	info, err := c.service.RenameCredential(ctx, p.CredentialID, p.Label)
	return info, refusal(err)
}

func (c *credentials) Delete(ctx context.Context, p devcontrol.CredentialDeleteParams) (any, error) {
	return nil, refusal(c.service.DeleteCredential(ctx, p.CredentialID))
}

func (c *credentials) Bindings(ctx context.Context, p devcontrol.CredentialBindingsParams) (any, error) {
	views, err := c.service.ListCredentialBindings(ctx, p.PluginID, p.ConnectionID)
	return views, refusal(err)
}

func (c *credentials) Bind(ctx context.Context, p devcontrol.CredentialBindParams) (any, error) {
	result, err := c.service.SetCredentialBinding(ctx, p.PluginID, p.ConnectionID, p.Slot, p.CredentialID, plugin.BindingApplyMode(p.Apply))
	return result, refusal(err)
}

func (c *credentials) Unbind(ctx context.Context, p devcontrol.CredentialUnbindParams) (any, error) {
	result, err := c.service.ClearCredentialBinding(ctx, p.PluginID, p.ConnectionID, p.Slot, plugin.BindingApplyMode(p.Apply))
	return result, refusal(err)
}

func (c *credentials) Reset(ctx context.Context, p devcontrol.CredentialResetParams) (any, error) {
	status, err := c.service.ResetCredentialStore(ctx, plugin.CredentialStoreErasure(p.Erase))
	return status, refusal(err)
}

func (c *credentials) Issuers(context.Context) (any, error) {
	return c.service.ListCredentialIssuers(), nil
}

func (c *credentials) Candidates(ctx context.Context, p devcontrol.CredentialCandidatesParams) (any, error) {
	candidates, err := c.service.ListCredentialCandidates(ctx, p.IssuerPlugin, p.Issuer)
	return candidates, refusal(err)
}

func (c *credentials) CreateIssued(ctx context.Context, p devcontrol.CredentialCreateIssuedParams) (any, error) {
	info, err := c.service.CreateIssuedCredential(ctx, issuedRequest(p))
	return info, refusal(err)
}

// issuedRequest is what the service is asked to make of the parameters of the operation.
func issuedRequest(p devcontrol.CredentialCreateIssuedParams) plugin.CreateIssuedCredentialRequest {
	return plugin.CreateIssuedCredentialRequest{
		IssuerPlugin: p.IssuerPlugin, Issuer: p.Issuer, Label: p.Label,
		Parameters:       plugin.IssuedParameters{Candidate: p.Parameters.Candidate, MaxLeaseSeconds: p.Parameters.MaxLeaseSeconds},
		IssuerParameters: p.IssuerParameters, Inputs: p.Inputs,
	}
}

func (c *credentials) ResetRecipe(ctx context.Context, p devcontrol.CredentialResetRecipeParams) (any, error) {
	reset, err := c.service.ResetIssuedCredential(ctx, p.CredentialID)
	return reset, refusal(err)
}

// serviceMaterial is the material in the form that the service takes, which only its own decoder makes. The copy of it that is made on
// the way is wiped once it is decoded; the strings of the decoded material cannot be, as the service says of its own.
func serviceMaterial(fields devcontrol.CredentialMaterial) (plugin.CredentialMaterial, error) {
	var material plugin.CredentialMaterial
	data, err := json.Marshal(map[string]string(fields))
	if err != nil {
		return material, err
	}
	defer clear(data)
	err = json.Unmarshal(data, &material)
	return material, err
}

// refusal is the error of a call of the service as control tells it: the service's code and its sentence, and nothing of the failure
// behind them. A caller that gave up is told as every operation's is.
func refusal(err error) error {
	var app *apperror.AppError
	switch {
	case err == nil:
		return nil
	case !errors.As(err, &app):
		return err
	case app.Type == apperror.TypeCancelled:
		return context.Canceled
	}
	return &devcontrol.CredentialError{Code: app.Code, Message: app.Detail}
}
