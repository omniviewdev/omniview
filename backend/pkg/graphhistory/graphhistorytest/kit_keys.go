package graphhistorytest

import (
	"context"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

// LinkedResource is a resource that the keys of another link it to: the kind of the key, and which way the reference goes. Outgoing says that
// the resource that was asked about refers to a value that this one holds, and not that this one refers to a value that the other holds.
type LinkedResource struct {
	Ref      graphhistory.Ref
	Kind     string
	Outgoing bool
}

// KeyReads is what the sentences about keys ask of a history whose seam carries them. Today's seam has none, so the sentences are not among
// [Sentences]: a history that gives the seam keys says how its seam carries them and how it reads the links that they make, and runs
// [KeySentences] beside the others. The fixture of the sentences is [IngressFixture].
type KeyReads struct {
	// Attach gives an upsert the keys of its resource.
	Attach KeyAttach
	// Linked returns the resources that the keys of a resource link it to, in either direction, of the allowed populations of the fixture.
	Linked func(ctx context.Context, backend graphhistory.Backend, recorded Recorded, root graphhistory.Ref) ([]LinkedResource, error)
	// Holders returns the resources that hold a key, of the allowed populations of the fixture.
	Holders func(ctx context.Context, backend graphhistory.Backend, recorded Recorded, key Key) ([]graphhistory.Ref, error)
	// Changes returns the changes of a resource, over the whole of the history of the allowed populations of the fixture, and of the resources
	// that its relationships and the links that its keys make join it to: the read that a history whose seam carries keys makes of them is its own.
	Changes func(ctx context.Context, backend graphhistory.Backend, recorded Recorded, root graphhistory.Ref) (graphhistory.ChangesResult, error)
}

// keySentenceWorld is one sentence of keys: the fixture, recorded to a history that carries keys.
type keySentenceWorld struct {
	k        *kit
	fixture  *IngressFixture
	recorded Recorded
	reads    KeyReads
}

func keyWorld(t T, harness Harness, reads KeyReads) *keySentenceWorld {
	k := start(t, harness)
	fixture := NewIngressFixture()
	recorded, err := fixture.Record(k.ctx, k.b, reads.Attach)
	k.must("record the fixture", err)
	return &keySentenceWorld{k: k, fixture: fixture, recorded: recorded, reads: reads}
}

// linked returns what a resource is linked to and what it is linked from, each as the identifier of the resource and the kind of the key.
func (w *keySentenceWorld) linked(id string) ([]string, []string) {
	w.k.t.Helper()
	found, err := w.reads.Linked(w.k.ctx, w.k.b, w.recorded, w.recorded.Ref(id))
	w.k.must("Linked", err)
	var outgoing, incoming []string
	for _, other := range found {
		if other.Outgoing {
			outgoing = append(outgoing, w.recorded.ID(other.Ref)+"|"+other.Kind)
		} else {
			incoming = append(incoming, w.recorded.ID(other.Ref)+"|"+other.Kind)
		}
	}
	slices.Sort(outgoing)
	slices.Sort(incoming)
	return outgoing, incoming
}

// holders returns the identifiers of the resources that hold a key.
func (w *keySentenceWorld) holders(key Key) []string {
	w.k.t.Helper()
	found, err := w.reads.Holders(w.k.ctx, w.k.b, w.recorded, key)
	w.k.must("Holders", err)
	ids := make([]string, len(found))
	for i, ref := range found {
		ids[i] = w.recorded.ID(ref)
	}
	slices.Sort(ids)
	return ids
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

// KeySentences returns the sentences about the keys of resources: they record [IngressFixture] to a history that carries keys, and say what
// the history links, finds and changes. They are the sentences of keys that were written before the seam carried them.
func KeySentences(reads KeyReads) []Sentence {
	return []Sentence{
		{"keys: a reference to a value that a resource holds links the two, and a reference that nothing holds links nothing", func(t T, harness Harness) {
			sentenceKeysLinkTheHolder(keyWorld(t, harness, reads))
		}},
		{"keys: the Ingresses of one IngressGroup are linked to the one load balancer that the group shares", func(t T, harness Harness) {
			sentenceKeysShareALoadBalancer(keyWorld(t, harness, reads))
		}},
		{"keys: an Ingress with no annotations is linked to its load balancer by its status alone", func(t T, harness Harness) {
			sentenceKeysNeedNoAnnotations(keyWorld(t, harness, reads))
		}},
		{"keys: both forms of the name of a load balancer link, and a Classic ELB that nothing holds links nothing", func(t T, harness Harness) {
			sentenceKeysTakeBothNames(keyWorld(t, harness, reads))
		}},
		{"keys: an ECDSA certificate is held under its ARN, and linked to by what refers to it", func(t T, harness Harness) {
			sentenceKeysHoldACertificate(keyWorld(t, harness, reads))
		}},
		{"keys: a change to a security group is a change of the Ingress that is linked to it", func(t T, harness Harness) {
			sentenceKeysChangeWithTheirHolder(keyWorld(t, harness, reads))
		}},
	}
}

func sentenceKeysLinkTheHolder(w *keySentenceWorld) {
	t := w.k.t
	for _, resource := range w.fixture.Resources() {
		wantOut, wantIn := w.expected(resource.ID())
		out, in := w.linked(resource.ID())
		wantList(t, "what "+resource.ID()+" is linked to", out, wantOut)
		wantList(t, "what is linked to "+resource.ID(), in, wantIn)
	}
}

func sentenceKeysShareALoadBalancer(w *keySentenceWorld) {
	t := w.k.t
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

func sentenceKeysNeedNoAnnotations(w *keySentenceWorld) {
	t := w.k.t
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

func sentenceKeysTakeBothNames(w *keySentenceWorld) {
	t := w.k.t
	out, _ := w.linked(pluginKubernetes + "/services/edge")
	if !slices.Contains(out, pluginAWS+"/loadbalancers/"+nlbEdge+"|"+KeyELBDNS) {
		t.Errorf("a Service whose load balancer is a network load balancer is not linked to it by its host name: %q", out)
	}
	if out, _ = w.linked(pluginKubernetes + "/services/legacy"); len(out) != 0 {
		t.Errorf("a Service whose load balancer is a Classic ELB, which nothing holds, is linked to %q", out)
	}
	wantList(t, "the holders of the name of a Classic ELB", w.holders(Key{Kind: KeyELBDNS, Value: dnsClassic, Reference: false}), nil)
	wantList(t, "the holders of the name of a network load balancer", w.holders(Key{Kind: KeyELBDNS, Value: dnsEdge, Reference: false}), []string{pluginAWS + "/loadbalancers/" + nlbEdge})
	wantList(t, "the holders of the name of an application load balancer", w.holders(Key{Kind: KeyELBDNS, Value: dnsShared, Reference: false}), []string{pluginAWS + "/loadbalancers/" + albShared})
}

func sentenceKeysHoldACertificate(w *keySentenceWorld) {
	t := w.k.t
	ecdsa := pluginAWS + "/certificates/" + certECDSA
	wantList(t, "the holders of the ARN of an ECDSA certificate", w.holders(Key{Kind: KeyARN, Value: certECDSA, Reference: false}), []string{ecdsa})
	_, in := w.linked(ecdsa)
	wantList(t, "what refers to an ECDSA certificate", in, sortedList(
		pluginAWS+"/listeners/"+listenerBare+"|"+KeyARN, pluginAWS+"/listeners/"+listenerWeb+"|"+KeyARN, pluginKubernetes+"/ingresses/web|"+KeyARN,
	))
}

func sentenceKeysChangeWithTheirHolder(w *keySentenceWorld) {
	k := w.k
	k.pass()
	k.must("change the security group", w.fixture.ChangeSecurityGroup(k.ctx, k.b, w.recorded, w.reads.Attach))
	shared := w.recorded.Ref(w.fixture.SharedSecurityGroup())
	changes, err := w.reads.Changes(k.ctx, k.b, w.recorded, w.recorded.Ref(pluginKubernetes+"/ingresses/web"))
	k.must("Changes", err)
	for _, change := range changes.Nodes {
		if change.Ref == shared && change.Kind == graphhistory.ChangeModified {
			return
		}
	}
	k.t.Errorf("the changes of an Ingress do not hold the change of a security group that it is linked to: %v", changeNames(changes))
}
