package graphhistorytest

import (
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

// estateFiles is the fixture `estate-eks-small`, as data. testdata/estate-eks-small/manifest.json says what it holds and how it was made.
//
//go:embed testdata/estate-eks-small
var estateFiles embed.FS

const estateRoot = "testdata/estate-eks-small"

// The plugins and the host environment that hold the resources of the estate. The two plugins are those of the fixture of the Ingress proof.
const (
	estateHostPlugin = "omniview"
	// estateConnectionType is the type of the node that the host writes for a connection of a plugin.
	estateConnectionType = "omniview/connection"
)

// Estate is the golden estate `estate-eks-small` of the links plan: one EKS cluster, seen by the Kubernetes plugin through its objects and its
// two connections, and by the real AWS plugin through its connection and the responses that it was recorded to give. The Ingress half is the fixture of the Ingress
// proof (see [NewIngressFixture]) with the type ids of the real plugins, and a test keeps the two from drifting apart.
//
// Its resources have the shape of those of the Ingress fixture. The Kubernetes bodies are decoded objects; the AWS bodies are the goldens, which
// are what the AWS plugin listed when it was given the recorded responses, never bodies written by hand. A link of the estate says how the
// keys of its ends are read: by the path of a field of each body.
type Estate struct {
	// Account and Region are the identity of the AWS side, and Namespace the one of the Kubernetes objects of the Ingress proof.
	Account, Region, Namespace string
	// Resources lists those of the Kubernetes plugin, then those of the AWS plugin, each by its type and name.
	Resources []IngressResource
	// Connection is the connection of the Kubernetes plugin to the cluster, as its kubeconfig has it. SecondConnection is another context of that
	// kubeconfig on the same cluster entry, with another user, and CloudConnection is the connection of the AWS plugin to the account.
	Connection, SecondConnection, CloudConnection EstateConnection
	// Links are the links that the estate must make once keys are declared and joined.
	Links []EstateLink
	// Unmatched are the references that nothing in the estate holds, and Undecided the links that the plan names no key for.
	Unmatched []EstateReference
	Undecided []EstateUndecided
	// Relationships says which resources have their Relationships section asserted, and in which modes of recording.
	Relationships EstateRelationships
	// AWSTypes are the types of the AWS plugin that the estate lists.
	AWSTypes []string

	byID map[string]int
}

// EstateConnection is the connection record of a plugin. That of the Kubernetes plugin holds a kubeconfig whose server and certificate
// authority are the endpoint and the certificate authority of the EKS cluster that the AWS side lists; that of the AWS plugin holds the account.
type EstateConnection struct {
	Plugin, ID, Name string
	// Body is the record: for the Kubernetes plugin with the kubeconfig that holds the server, the authority and the exec block.
	Body json.RawMessage
}

// ResourceID is the identifier of the node that the host writes for the connection, in the form of [IngressResource.ID]: the host environment,
// the type of a connection, and the plugin with the connection id.
func (c EstateConnection) ResourceID() string {
	return estateHostPlugin + "/" + estateConnectionType + "/" + c.Plugin + "/" + c.ID
}

// Connections lists the connections of the estate: the two of the cluster, then that of the account.
func (e *Estate) Connections() []EstateConnection {
	return []EstateConnection{e.Connection, e.SecondConnection, e.CloudConnection}
}

// EstateLink is a link of the estate: the resource that refers, the resource that holds, the kinds of key that make it (one, or two when a rule
// joins two kinds), the relationship and strength it has, the row of the plan it comes from, and the phase that makes it.
type EstateLink struct {
	From         string      `json:"from"`
	To           string      `json:"to"`
	Via          []string    `json:"via"`
	Relationship string      `json:"relationship"`
	Strength     string      `json:"strength"`
	Plan         string      `json:"plan"`
	Phase        string      `json:"phase"`
	Keys         []EstateKey `json:"keys"`
}

// EstateKey is one key of a link: its kind, the value that its normalizer gives, and where each end holds it, by the path of a field.
type EstateKey struct {
	Kind     string `json:"kind"`
	Value    string `json:"value"`
	FromPath string `json:"fromPath"`
	ToPath   string `json:"toPath"`
	Split    string `json:"split,omitempty"`
}

// EstateReference is a reference that no resource of the estate holds the value of.
type EstateReference struct {
	From     string `json:"from"`
	Kind     string `json:"kind"`
	Value    string `json:"value"`
	FromPath string `json:"fromPath,omitempty"`
	Note     string `json:"note"`
}

// EstateUndecided is a pair of resources that the plan lists and names no key for. It is not in the expected links, and L3 settles it.
type EstateUndecided struct {
	From string `json:"from"`
	To   string `json:"to"`
	Note string `json:"note"`
}

// EstateRelationships names the five resources whose Relationships sections are asserted, and the two ways the estate is recorded for it.
type EstateRelationships struct {
	Resources []string     `json:"resources"`
	Modes     []EstateMode `json:"modes"`
}

// EstateMode is one way of recording the estate: Recorded names the plugins whose populations are listed to the seam. In the mode that records
// nothing of AWS the AWS ends are joined from the live key index, and what the section says of their changes is AWSEnd.
type EstateMode struct {
	Name     string   `json:"name"`
	Recorded []string `json:"recorded"`
	AWSEnd   string   `json:"awsEnd"`
	Note     string   `json:"note"`
}

// EstatePopulation is a set of resources that one listing holds: a plugin, a type, and a scope.
type EstatePopulation struct{ Plugin, Type, Scope string }

// LoadEstate reads the estate from its data.
func LoadEstate() (*Estate, error) {
	read := func(name string, into any) error {
		raw, err := fs.ReadFile(estateFiles, path.Join(estateRoot, name))
		if err != nil {
			return err
		}
		if err = json.Unmarshal(raw, into); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		return nil
	}
	var manifest struct {
		Identity struct{ Account, Region, Namespace string }
		AWS      struct{ Types []string }
	}
	if err := read("manifest.json", &manifest); err != nil {
		return nil, err
	}
	estate := &Estate{
		Account: manifest.Identity.Account, Region: manifest.Identity.Region, Namespace: manifest.Identity.Namespace,
		Resources: nil, Links: nil, Unmatched: nil, Undecided: nil,
		Relationships: EstateRelationships{Resources: nil, Modes: nil},
		AWSTypes:      manifest.AWS.Types, byID: make(map[string]int),
	}

	var objects []struct {
		Plugin, Type, Name string
		Scope, Labels      map[string]string
		Body               json.RawMessage
	}
	if err := read("kubernetes/objects.json", &objects); err != nil {
		return nil, err
	}
	for _, object := range objects {
		estate.add(IngressResource{Plugin: object.Plugin, Type: object.Type, Scope: estateScope(object.Scope), Name: object.Name, Labels: object.Labels, Body: object.Body})
	}
	for _, typeID := range estate.AWSTypes {
		var listed struct {
			Type    string
			Records []struct {
				ID    string
				Scope map[string]string
				Body  json.RawMessage
			}
		}
		if err := read("aws/golden/"+strings.ReplaceAll(typeID, "::", ".")+".json", &listed); err != nil {
			return nil, err
		}
		for _, record := range listed.Records {
			estate.add(IngressResource{Plugin: pluginAWS, Type: typeID, Scope: estateScope(record.Scope), Name: record.ID, Labels: estateTags(record.Body), Body: record.Body})
		}
	}

	for _, record := range []struct {
		into         *EstateConnection
		plugin, file string
	}{
		{&estate.Connection, pluginKubernetes, "kubernetes/connection.json"},
		{&estate.SecondConnection, pluginKubernetes, "kubernetes/connection-second-context.json"},
		{&estate.CloudConnection, pluginAWS, "aws/connection.json"},
	} {
		var identified struct {
			ID, Name string
		}
		if err := read(record.file, &identified); err != nil {
			return nil, err
		}
		body, err := fs.ReadFile(estateFiles, path.Join(estateRoot, record.file))
		if err != nil {
			return nil, err
		}
		*record.into = EstateConnection{Plugin: record.plugin, ID: identified.ID, Name: identified.Name, Body: body}
	}

	var links struct {
		Links     []EstateLink
		Unmatched []EstateReference
		Undecided []EstateUndecided
	}
	if err := read("links.json", &links); err != nil {
		return nil, err
	}
	estate.Links, estate.Unmatched, estate.Undecided = links.Links, links.Unmatched, links.Undecided
	if err := read("relationships.json", &estate.Relationships); err != nil {
		return nil, err
	}
	return estate, nil
}

func (e *Estate) add(resource IngressResource) {
	e.byID[resource.ID()] = len(e.Resources)
	e.Resources = append(e.Resources, resource)
}

// Resource returns the resource of the estate with an identifier: one that a plugin lists, or the node of a connection. It reports false for
// any other.
func (e *Estate) Resource(id string) (IngressResource, bool) {
	if at, found := e.byID[id]; found {
		return e.Resources[at], true
	}
	for _, connection := range e.Connections() {
		if id == connection.ResourceID() {
			return IngressResource{
				Plugin: estateHostPlugin, Type: estateConnectionType, Scope: estateScope(map[string]string{"plugin": connection.Plugin}), Name: connection.Plugin + "/" + connection.ID,
				Labels: nil, Body: connection.Body,
			}, true
		}
	}
	return IngressResource{Plugin: "", Type: "", Scope: "", Name: "", Labels: nil, Body: nil}, false
}

// Populations lists the populations that a mode of recording lists to the seam: those of every resource of the plugins it names, in order.
func (e *Estate) Populations(mode string) ([]EstatePopulation, error) {
	index := slices.IndexFunc(e.Relationships.Modes, func(candidate EstateMode) bool { return candidate.Name == mode })
	if index < 0 {
		return nil, fmt.Errorf("the estate has no mode %q", mode)
	}
	recorded := e.Relationships.Modes[index].Recorded
	var populations []EstatePopulation
	for _, resource := range e.Resources {
		population := EstatePopulation{Plugin: resource.Plugin, Type: resource.Type, Scope: resource.Scope}
		if slices.Contains(recorded, resource.Plugin) && !slices.Contains(populations, population) {
			populations = append(populations, population)
		}
	}
	return populations, nil
}

// estateScope is the scope key of the entries of a scope.
func estateScope(entries map[string]string) string {
	scope := make([]graphhistory.ScopeEntry, 0, len(entries))
	for dimension, value := range entries {
		scope = append(scope, graphhistory.ScopeEntry{Dimension: dimension, Value: value})
	}
	slices.SortFunc(scope, func(a, b graphhistory.ScopeEntry) int { return strings.Compare(a.Dimension, b.Dimension) })
	return graphhistory.ScopeKey(scope)
}

// estateTags are the tags of an AWS body as labels, whether the service lists them as a list of keys with values or as a map.
func estateTags(body json.RawMessage) map[string]string {
	var tagged struct {
		Tags json.RawMessage `json:"tags"`
	}
	if json.Unmarshal(body, &tagged) != nil || len(tagged.Tags) == 0 {
		return nil
	}
	var list []struct {
		Key   string `json:"key"`
		Value string `json:"value"`
	}
	if json.Unmarshal(tagged.Tags, &list) == nil && len(list) > 0 {
		labels := make(map[string]string, len(list))
		for _, tag := range list {
			labels[tag.Key] = tag.Value
		}
		return labels
	}
	var mapped map[string]string
	if json.Unmarshal(tagged.Tags, &mapped) == nil && len(mapped) > 0 {
		return mapped
	}
	return nil
}
