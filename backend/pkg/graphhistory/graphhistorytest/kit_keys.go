package graphhistorytest

import (
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

// keySentenceWorld is one sentence of keys: the Ingress fixture, recorded to a history with the rules that join its keys.
type keySentenceWorld struct {
	k        *kit
	fixture  *IngressFixture
	recorded Recorded
}

func keyWorld(t T, harness Harness) *keySentenceWorld {
	k := start(t, harness)
	fixture := NewIngressFixture()
	recorded, err := fixture.Record(k.ctx, k.b)
	k.must("record the fixture", err)
	return &keySentenceWorld{k: k, fixture: fixture, recorded: recorded}
}

// hood reads the resources that a resource is joined to by keys, one step either way, and the links between them.
func (w *keySentenceWorld) hood(id string) graphhistory.NeighbourhoodResult {
	w.k.t.Helper()
	return w.k.neighbourhoodOf(w.recorded.Populations, w.recorded.Ref(id), "", 1, 1, true)
}

// neighbourhoodOf reads the neighbourhood of a resource as of an instant, crossing the links that keys make when it is asked to.
func (k *kit) neighbourhoodOf(
	allow []graphhistory.Population, root graphhistory.Ref, at graphhistory.Instant, up, down int, links bool,
) graphhistory.NeighbourhoodResult {
	k.t.Helper()
	result, err := k.b.Neighbourhood(k.ctx, graphhistory.NeighbourhoodQuery{
		Root: root, At: at, Up: up, Down: down, Relationships: nil, Links: links, Weak: true, Beyond: false, MaxNodes: 0, Allow: allow,
	})
	k.must("Neighbourhood", err)
	return result
}

// linked returns what a resource is linked to and what it is linked from by keys, each as the identifier of the resource and the kind of the key.
func (w *keySentenceWorld) linked(id string) ([]string, []string) {
	w.k.t.Helper()
	root := w.recorded.Ref(id)
	var outgoing, incoming []string
	for _, link := range w.hood(id).Links {
		if link.Via == nil {
			continue
		}
		if link.Source == root {
			outgoing = append(outgoing, w.recorded.ID(link.Target)+"|"+link.Via.Kind)
		}
		if link.Target == root {
			incoming = append(incoming, w.recorded.ID(link.Source)+"|"+link.Via.Kind)
		}
	}
	slices.Sort(outgoing)
	slices.Sort(incoming)
	return outgoing, incoming
}

// holders returns the identifiers of the resources that hold a key, found across every environment of the fixture.
func (w *keySentenceWorld) holders(key graphhistory.Key) []string {
	w.k.t.Helper()
	found := w.k.findAll(graphhistory.FindQuery{
		Environment: "", Type: "", Scope: "", Prefix: "", Name: "", Labels: nil, Key: key, At: "", Limit: 0, Cursor: "", Allow: w.recorded.Populations,
		IncludeRemoved: false,
	})
	ids := make([]string, len(found))
	for i, match := range found {
		ids[i] = w.recorded.ID(match.Ref)
	}
	slices.Sort(ids)
	return ids
}

// findAll follows the cursor of a find to its end, and returns the matches of every page.
func (k *kit) findAll(query graphhistory.FindQuery) []graphhistory.Match {
	k.t.Helper()
	var matches []graphhistory.Match
	for range attempts {
		page, err := k.b.Find(k.ctx, query)
		k.must("Find", err)
		matches = append(matches, page.Matches...)
		if page.Next == "" {
			return matches
		}
		query.Cursor = page.Next
	}
	k.t.Fatalf("a find did not end in %d pages", attempts)
	return matches
}

// expected returns the links of the fixture from a resource, and to it, as the sentences read them.
func (w *keySentenceWorld) expected(id string) ([]string, []string) {
	var outgoing, incoming []string
	for _, link := range w.fixture.Links() {
		if link.From == id {
			outgoing = append(outgoing, link.To+"|"+link.Kind)
		}
		if link.To == id {
			incoming = append(incoming, link.From+"|"+link.Kind)
		}
	}
	slices.Sort(outgoing)
	slices.Sort(incoming)
	return outgoing, incoming
}

// sortedList returns the items in order, as the sentences of keys read the links of a resource.
func sortedList(items ...string) []string { return slices.Sorted(slices.Values(items)) }

func sentenceKeysLinkTheHolder(t T, harness Harness) {
	w := keyWorld(t, harness)
	for _, resource := range w.fixture.Resources() {
		wantOut, wantIn := w.expected(resource.ID())
		out, in := w.linked(resource.ID())
		wantList(t, "what "+resource.ID()+" is linked to", out, wantOut)
		wantList(t, "what is linked to "+resource.ID(), in, wantIn)
	}
}

func sentenceKeysShareALoadBalancer(t T, harness Harness) {
	w := keyWorld(t, harness)
	shared := pluginAWS + "/loadbalancers/" + albShared
	for _, name := range []string{nameWeb, nameAPI} {
		out, _ := w.linked(pluginKubernetes + "/ingresses/" + name)
		if !slices.Contains(out, shared+"|"+KeyELBDNS) {
			t.Errorf("the Ingress %s is not linked to the load balancer that its group shares: %q", name, out)
		}
	}
	_, in := w.linked(shared)
	for _, name := range []string{nameWeb, nameAPI} {
		if !slices.Contains(in, pluginKubernetes+"/ingresses/"+name+"|"+KeyELBDNS) {
			t.Errorf("the load balancer that a group shares is not linked from the Ingress %s: %q", name, in)
		}
	}
}

func sentenceKeysNeedNoAnnotations(t T, harness Harness) {
	w := keyWorld(t, harness)
	bare, balancer := pluginKubernetes+"/ingresses/bare", pluginAWS+"/loadbalancers/"+albBare
	out, _ := w.linked(bare)
	wantList(t, "what an Ingress with no annotations is linked to", out, []string{balancer + "|" + KeyELBDNS})
	// One hop on: the security group of the load balancer, and the listener that refers to it, with its certificate.
	out, in := w.linked(balancer)
	wantList(t, "what the load balancer is linked to", out, []string{pluginAWS + "/securitygroups/" + sgBare + "|" + KeyVPCID})
	wantList(t, "what is linked to the load balancer", in, sortedList(pluginAWS+"/listeners/"+listenerBare+"|"+KeyARN, bare+"|"+KeyELBDNS))
	out, _ = w.linked(pluginAWS + "/listeners/" + listenerBare)
	wantList(t, "what the listener is linked to", out, sortedList(balancer+"|"+KeyARN, pluginAWS+"/certificates/"+certECDSA+"|"+KeyARN))
}

func sentenceKeysTakeBothNames(t T, harness Harness) {
	w := keyWorld(t, harness)
	out, _ := w.linked(pluginKubernetes + "/services/edge")
	if !slices.Contains(out, pluginAWS+"/loadbalancers/"+nlbEdge+"|"+KeyELBDNS) {
		t.Errorf("a Service whose load balancer is a network load balancer is not linked to it by its host name: %q", out)
	}
	if out, _ = w.linked(pluginKubernetes + "/services/legacy"); len(out) != 0 {
		t.Errorf("a Service whose load balancer is a Classic ELB, which nothing holds, is linked to %q", out)
	}
	wantList(t, "the holders of the name of a Classic ELB", w.holders(graphhistory.Key{Kind: KeyELBDNS, Value: dnsClassic, Relationship: ""}), []string{})
	wantList(t, "the holders of the name of a network load balancer", w.holders(graphhistory.Key{Kind: KeyELBDNS, Value: dnsEdge, Relationship: ""}), []string{pluginAWS + "/loadbalancers/" + nlbEdge})
	wantList(t, "the holders of the name of an application load balancer", w.holders(graphhistory.Key{Kind: KeyELBDNS, Value: dnsShared, Relationship: ""}), []string{pluginAWS + "/loadbalancers/" + albShared})
}

func sentenceKeysHoldACertificate(t T, harness Harness) {
	w := keyWorld(t, harness)
	ecdsa := pluginAWS + "/certificates/" + certECDSA
	wantList(t, "the holders of the ARN of an ECDSA certificate", w.holders(graphhistory.Key{Kind: KeyARN, Value: certECDSA, Relationship: ""}), []string{ecdsa})
	_, in := w.linked(ecdsa)
	wantList(t, "what refers to an ECDSA certificate", in, sortedList(
		pluginAWS+"/listeners/"+listenerBare+"|"+KeyARN, pluginAWS+"/listeners/"+listenerWeb+"|"+KeyARN, pluginKubernetes+"/ingresses/web|"+KeyARN,
	))
}

func sentenceKeysChangeWithTheirHolder(t T, harness Harness) {
	w := keyWorld(t, harness)
	k := w.k
	k.pass()
	k.must("change the security group", w.fixture.ChangeSecurityGroup(k.ctx, k.b, w.recorded))
	shared := w.recorded.Ref(w.fixture.SharedSecurityGroup())
	changes := k.changesAround(w.recorded.Populations, w.recorded.Ref(pluginKubernetes+"/ingresses/web"), "", "", true)
	for _, change := range changes.Nodes {
		if change.Ref == shared && change.Kind == graphhistory.ChangeModified {
			return
		}
	}
	t.Errorf("the changes of an Ingress do not hold the change of a security group that it is linked to: %v", changeNames(changes))
}
