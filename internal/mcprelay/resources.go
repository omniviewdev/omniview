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
			s.server.AddResource(mcpResource(item.spec), r.readResource(item))
		}
	}
	if gone := sweep(s.resources, s.pass); len(gone) > 0 {
		s.server.RemoveResources(gone...)
	}
	for _, item := range lists.templates {
		if cfg.contentOn(item.spec.Plugin) && keep(s.templates, item.spec.URITemplate, item, s.pass, sameResource) {
			s.server.AddResourceTemplate(mcpResourceTemplate(item.spec), r.readResource(item))
		}
	}
	if gone := sweep(s.templates, s.pass); len(gone) > 0 {
		s.server.RemoveResourceTemplates(gone...)
	}
}

func sameResource(a, b listedResource) bool { return a == b }

func mcpResource(spec ResourceSpec) *mcp.Resource {
	resource := new(mcp.Resource)
	resource.URI, resource.Name, resource.Title = spec.URI, spec.Name, spec.Title
	resource.Description, resource.MIMEType = spec.Description, spec.MIMEType
	return resource
}

func mcpResourceTemplate(spec ResourceSpec) *mcp.ResourceTemplate {
	template := new(mcp.ResourceTemplate)
	template.URITemplate, template.Name, template.Title = spec.URITemplate, spec.Name, spec.Title
	template.Description, template.MIMEType = spec.Description, spec.MIMEType
	return template
}

// readResource is what a server runs for a read of a URI that the resource or the template of item matches: only such a
// URI reaches the provider. A read the policy no longer lets through, and one of content that does not exist, are told as
// the SDK tells a URI that no resource has.
func (r *Relay) readResource(item listedResource) mcp.ResourceHandler {
	provider := r.resourceProviders[item.provider]
	spec := item.spec
	target := readTarget{operation: ResourcesRead, subject: string(spec.Area), plugin: spec.Plugin}
	return func(requestCtx context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
		uri := req.Params.URI
		var reply agentout.Result
		err := r.serveRead(requestCtx, req.Session, target, func(ctx context.Context, call BoundRead) error {
			var readErr error
			reply, readErr = provider.Read(ctx, call, uri)
			return checkReply(reply, readErr)
		})
		if errors.Is(err, ErrNotFound) {
			return nil, mcp.ResourceNotFoundError(uri)
		}
		if err != nil {
			return nil, err
		}
		contents := new(mcp.ResourceContents)
		contents.URI, contents.MIMEType, contents.Text = uri, spec.MIMEType, reply.Text
		result := new(mcp.ReadResourceResult)
		result.Contents = []*mcp.ResourceContents{contents}
		result.CacheScope = privateScope
		return result, nil
	}
}
