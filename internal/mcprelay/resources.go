package mcprelay

import (
	"context"
	"errors"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/omniviewdev/omniview/backend/pkg/agentout"
)

// This file serves the MCP resources of the providers: the only place that gives a server a resource or a template.
// (The plugins' resource tools are resource_*.go.)

// privateScope marks what a read answers as the person's own: no client or intermediary other than theirs may keep it.
const privateScope = "private"

// projectResources gives the server of s the resources and templates of lists that cfg lets an agent be told of, and
// takes away the ones that are gone.
func (r *Relay) projectResources(s *surface, lists *providerLists, cfg *Config) {
	for _, item := range lists.resources {
		if cfg.contentOn(item.spec.Plugin) && keep(s.resources, item.spec.URI, item, s.pass, sameResource) {
			s.server.AddResource(item.resource, r.readResource(item))
		}
	}
	if gone := sweep(s.resources, s.pass); len(gone) > 0 {
		s.server.RemoveResources(gone...)
	}
	for _, item := range lists.templates {
		if cfg.contentOn(item.spec.Plugin) && keep(s.templates, item.spec.URITemplate, item, s.pass, sameResource) {
			s.server.AddResourceTemplate(item.template, r.readResource(item))
		}
	}
	if gone := sweep(s.templates, s.pass); len(gone) > 0 {
		s.server.RemoveResourceTemplates(gone...)
	}
}

// resourceName is the name a client reads for a resource: its name as the relay makes it, or its URI when nothing of the name is left.
func resourceName(spec ResourceSpec) string {
	if name := label(spec.Name); name != "" {
		return name
	}
	return spec.URI + spec.URITemplate
}

func mcpResource(spec ResourceSpec) *mcp.Resource {
	resource := new(mcp.Resource)
	resource.URI, resource.Name, resource.Title = spec.URI, resourceName(spec), label(spec.Title)
	resource.Description, resource.MIMEType = agentout.Description(spec.Description), spec.MIMEType
	return resource
}

func mcpResourceTemplate(spec ResourceSpec) *mcp.ResourceTemplate {
	template := new(mcp.ResourceTemplate)
	template.URITemplate, template.Name, template.Title = spec.URITemplate, resourceName(spec), label(spec.Title)
	template.Description, template.MIMEType = agentout.Description(spec.Description), spec.MIMEType
	return template
}

// pluginsOf are the plugins whose content a read of uri touches (see [providerLists.pluginsOf]).
func (r *Relay) pluginsOf(uri string) []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.lists.pluginsOf(uri)
}

// readResource is what a server runs for a read of a URI that the resource or the template of item matches: only such a
// URI reaches the provider. The SDK routes a URI that no resource holds to the first template that matches it, whatever the
// plugin of the template, so the read is admitted only if the content of the plugin of every entry that can match the URI is
// on, those that a person switched off included. A read the policy no longer lets through, and one of content that does not
// exist, are told as the SDK tells a URI that no resource has.
func (r *Relay) readResource(item listedResource) mcp.ResourceHandler {
	provider := r.resourceProviders[item.provider]
	spec := item.spec
	return func(requestCtx context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
		uri := req.Params.URI
		target := readTarget{operation: ResourcesRead, subject: string(spec.Area), plugin: spec.Plugin, also: r.pluginsOf(uri)}
		var text string
		err := r.serveRead(requestCtx, req.Session, target, func(ctx context.Context, call BoundRead) error {
			reply, readErr := provider.Read(ctx, call, uri)
			var shownErr error
			text, shownErr = shownReply(call, spec.Plugin, "resource", reply, readErr, func(shown string) any {
				return resourceReadResult(uri, spec.MIMEType, shown)
			})
			return shownErr
		})
		if errors.Is(err, ErrNotFound) {
			return nil, mcp.ResourceNotFoundError(uri)
		}
		if err != nil {
			return nil, err
		}
		return resourceReadResult(uri, spec.MIMEType, text), nil
	}
}

// resourceReadResult is the result of a read of a resource of a provider whose text, as shown, is text.
func resourceReadResult(uri, mimeType, text string) *mcp.ReadResourceResult {
	contents := new(mcp.ResourceContents)
	contents.URI, contents.MIMEType, contents.Text = uri, mimeType, text
	result := new(mcp.ReadResourceResult)
	result.Contents = []*mcp.ResourceContents{contents}
	result.CacheScope = privateScope
	return result
}
