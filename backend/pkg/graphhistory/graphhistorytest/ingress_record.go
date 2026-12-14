package graphhistorytest

import (
	"context"
	"errors"
	"fmt"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

// Recorded is what recording the fixture gave: the environment of each plugin, and the populations that were listed, which are the allow
// list that reads the fixture with.
type Recorded struct {
	Environments map[string]graphhistory.Environment
	Populations  []graphhistory.Population
	refs         map[string]graphhistory.Ref
	ids          map[graphhistory.Ref]string
}

// Ref returns the reference of a resource of the fixture, by its identifier.
func (r Recorded) Ref(id string) graphhistory.Ref { return r.refs[id] }

// ID returns the identifier of the resource a reference names, and the empty text for a resource that is not of the fixture.
func (r Recorded) ID(ref graphhistory.Ref) string { return r.ids[ref] }

// populationKey names the resources that one listing holds.
type populationKey struct{ plugin, typ, scope string }

// Record lists every population of the fixture to a history, one complete listing each, and commits them. It ensures the environment of each
// plugin first, and gives the history the rules that join the keys of the fixture, as the host does when it has admitted the key kinds of its plugins;
// the fingerprints are synthetic. The resources are listed with their keys.
func (f *IngressFixture) Record(ctx context.Context, backend graphhistory.Backend) (Recorded, error) {
	recorded := Recorded{
		Environments: make(map[string]graphhistory.Environment), Populations: nil,
		refs: make(map[string]graphhistory.Ref), ids: make(map[graphhistory.Ref]string),
	}
	for _, target := range [...]struct{ plugin, value string }{{pluginKubernetes, clusterUID}, {pluginAWS, accountRegion}} {
		environment, err := backend.EnsureEnvironment(ctx, graphhistory.EnvironmentSpec{
			Fingerprints: []graphhistory.Fingerprint{{Scheme: target.plugin + ".target", Value: target.value, Strong: true, Exclusive: false}},
			DisplayName:  target.plugin,
		})
		if err != nil {
			return recorded, fmt.Errorf("ensure the environment of %s: %w", target.plugin, err)
		}
		recorded.Environments[target.plugin] = environment
	}
	if err := backend.SetKeyLinkRules(ctx, f.Rules()); err != nil {
		return recorded, fmt.Errorf("give the rules that join the keys: %w", err)
	}
	var order []populationKey
	listings := make(map[populationKey][]graphhistory.Upsert)
	for _, resource := range f.resources {
		key := populationKey{plugin: resource.Plugin, typ: resource.Type, scope: resource.Scope}
		if _, known := listings[key]; !known {
			order = append(order, key)
		}
		listings[key] = append(listings[key], f.upsertOf(resource))
		ref := graphhistory.Ref{Environment: recorded.Environments[resource.Plugin], Type: resource.Type, Scope: resource.Scope, Name: resource.Name}
		recorded.refs[resource.ID()], recorded.ids[ref] = ref, resource.ID()
	}
	for _, key := range order {
		population := graphhistory.Population{Environment: recorded.Environments[key.plugin], Type: key.typ, Scope: key.scope}
		recorded.Populations = append(recorded.Populations, population)
		if err := listPopulation(backend, population, listings[key]); err != nil {
			return recorded, err
		}
	}
	return recorded, backend.Flush(ctx)
}

// listPopulation gives a history the exhaustive listing of a population.
func listPopulation(backend graphhistory.Backend, population graphhistory.Population, upserts []graphhistory.Upsert) error {
	if err := backend.BeginSnapshot(population); err != nil {
		return fmt.Errorf("begin the listing of %s: %w", population.Type, err)
	}
	if err := backend.SnapshotPart(population, upserts); err != nil {
		return fmt.Errorf("list %s: %w", population.Type, err)
	}
	if err := backend.EndSnapshot(population, true); err != nil {
		return fmt.Errorf("end the listing of %s: %w", population.Type, err)
	}
	return nil
}

// upsertOf is a resource of the fixture as the history is given it: its labels, the part of its body that the keys are read from as its attributes, and
// the complete set of its keys.
func (f *IngressFixture) upsertOf(resource IngressResource) graphhistory.Upsert {
	keys, _ := f.Keys(resource)
	return graphhistory.Upsert{
		Scope: resource.Scope, Name: resource.Name, Incarnation: "", Keys: keys, Labels: resource.Labels, WithheldLabels: nil, Attributes: resource.Body,
		SourceRevision: "", EventTime: "", Edges: nil, EdgeOrigins: nil,
	}
}

// ChangeSecurityGroup gives the security group that the Ingresses of the group share a later description: a new version of the resource
// that changes none of its keys.
func (f *IngressFixture) ChangeSecurityGroup(ctx context.Context, backend graphhistory.Backend, recorded Recorded) error {
	resource, found := f.Resource(pluginAWS + "/securitygroups/" + sgShared)
	if !found {
		return errors.New("the fixture has no security group of the group")
	}
	resource.Labels = map[string]string{labelDescription: "shared tier, and the api"}
	population := graphhistory.Population{Environment: recorded.Environments[pluginAWS], Type: resource.Type, Scope: resource.Scope}
	if err := backend.Update(population, []graphhistory.Upsert{f.upsertOf(resource)}, nil); err != nil {
		return fmt.Errorf("change the security group: %w", err)
	}
	return backend.Flush(ctx)
}

// SharedSecurityGroup is the identifier of the security group that ChangeSecurityGroup changes.
func (f *IngressFixture) SharedSecurityGroup() string {
	return pluginAWS + "/securitygroups/" + sgShared
}
