package graphhistorytest

import (
	"encoding/json"
	"regexp"
	"slices"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

// The kinds of key that the Ingress fixture uses. They are the core kinds of the plan of the graph queries, which the SDK package of keys
// will hold; the fixture names them as text, so that it needs nothing of the SDK, and every value in it is synthetic.
const (
	// KeyARN is the Amazon resource name of a certificate, a load balancer or a listener.
	KeyARN = "aws.arn"
	// KeyVPCID is the identifier of a security group.
	KeyVPCID = "aws.vpc.id"
	// KeyELBDNS is the DNS name of a load balancer, in either of its forms: the name of an application load balancer is
	// `<name>.<region>.elb.amazonaws.com`, and that of a network load balancer `<name>.elb.<region>.amazonaws.com`.
	KeyELBDNS = "aws.elb.dns"
)

// The types of the resources of the fixture, and the labels it gives them.
const (
	typeIngresses     = "ingresses"
	typeServices      = "services"
	typeLoadBalancers = "loadbalancers"
	typeListeners     = "listeners"
	labelApp          = "app"
	labelDescription  = "description"
	labelType         = "type"
)

const (
	pluginKubernetes = "kubernetes"
	pluginAWS        = "aws"
)

// storedKind is the kind that a key sorts by: the kind for a key that is held, and the kind after "@<relationship>/" for one that is referred to, as an
// implementation that keeps a reference as one text keeps it.
func storedKind(key graphhistory.Key) string {
	if key.Refers() {
		return "@" + key.Relationship + "/" + key.Kind
	}
	return key.Kind
}

// KeyField says where a resource type holds a key, by the path of a field of its body, as the declaration of a type of the plan does: the
// kind of the key, the relationship under which the resource refers to it (empty when it holds it), and the separator of a field that holds a list of
// values. A path is dotted, a name that holds dots or slashes is written in brackets and quotes, and "[]" stands for every element of a list:
// `status.loadBalancer.ingress[].hostname`, `metadata.annotations["alb.ingress.kubernetes.io/security-groups"]`.
type KeyField struct {
	Plugin, Type string
	Path         string
	Kind         string
	Relationship string
	Split        string
}

// IngressResource is one resource of the fixture: where it lives, the labels the history holds of it, and the part of its body that the key
// fields read.
type IngressResource struct {
	Plugin, Type, Scope, Name string
	Labels                    map[string]string
	Body                      json.RawMessage
}

// ID names a resource of the fixture apart from the others, without an environment: the plugin, the type and the name.
func (r IngressResource) ID() string { return r.Plugin + "/" + r.Type + "/" + r.Name }

// IngressFixture is the two-plugin fixture of the Ingress proof of the graph queries. The Kubernetes plugin holds Ingresses and Services, and
// the AWS plugin the security groups, certificates, load balancers and listeners that they name; the only thing that joins the two is the
// value of a key. It holds:
//
//   - two Ingresses of one IngressGroup, whose annotations hold comma lists of security groups and of certificates, and whose status names the
//     one load balancer that the group shares;
//   - an Ingress with no annotations, whose load balancer, security group and listener the AWS plugin knows and the Ingress does not name;
//   - a Service whose load balancer is a network load balancer, whose host name has the other form of a name;
//   - a Service whose load balancer is a Classic ELB, which the AWS plugin does not list, so that its reference has no holder;
//   - an ECDSA certificate beside an RSA one, since the AWS plugin lists every kind of key.
//
// A name that holds a security group in an annotation, where the annotation allows an identifier, is no key: it counts as a reference that
// nothing resolves.
type IngressFixture struct {
	resources []IngressResource
	fields    []KeyField
}

const (
	accountRegion = "111122223333/eu-west-1"
	clusterUID    = "synthetic-cluster-0001"

	sgWeb    = "sg-0a1b2c3d4e5f60001"
	sgShared = "sg-0a1b2c3d4e5f60002"
	sgEdge   = "sg-0a1b2c3d4e5f60003"
	sgBare   = "sg-0a1b2c3d4e5f60004"

	certRSA   = "arn:aws:acm:eu-west-1:111122223333:certificate/11111111-2222-3333-4444-555555555555"
	certECDSA = "arn:aws:acm:eu-west-1:111122223333:certificate/aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"

	albShared    = "arn:aws:elasticloadbalancing:eu-west-1:111122223333:loadbalancer/app/k8s-shared-0a1b2c3d4e/50dc6c495c0c9188"
	albBare      = "arn:aws:elasticloadbalancing:eu-west-1:111122223333:loadbalancer/app/k8s-bare-9f8e7d6c5b/6d1e4a2b7c9f3a85"
	nlbEdge      = "arn:aws:elasticloadbalancing:eu-west-1:111122223333:loadbalancer/net/edge-nlb/3b2a1c0d9e8f7a6b"
	listenerWeb  = "arn:aws:elasticloadbalancing:eu-west-1:111122223333:listener/app/k8s-shared-0a1b2c3d4e/50dc6c495c0c9188/f2f7dc8efc522ab2"
	listenerBare = "arn:aws:elasticloadbalancing:eu-west-1:111122223333:listener/app/k8s-bare-9f8e7d6c5b/6d1e4a2b7c9f3a85/0a9b8c7d6e5f4a3b"

	dnsShared  = "k8s-shared-0a1b2c3d4e-1234567890.eu-west-1.elb.amazonaws.com"
	dnsBare    = "k8s-bare-9f8e7d6c5b-0987654321.eu-west-1.elb.amazonaws.com"
	dnsEdge    = "edge-nlb-5a4b3c2d1e.elb.eu-west-1.amazonaws.com"
	dnsClassic = "a1b2c3d4e5f6a7b8c9d0e1f2a3b4c5d6-1122334455.eu-west-1.elb.amazonaws.com"
)

// NewIngressFixture returns the fixture.
func NewIngressFixture() *IngressFixture {
	namespace := scopeOf("shop")
	kube := func(typ, name string, labels map[string]string, body string) IngressResource {
		return IngressResource{Plugin: pluginKubernetes, Type: typ, Scope: namespace, Name: name, Labels: labels, Body: json.RawMessage(body)}
	}
	aws := func(typ, name string, labels map[string]string, body string) IngressResource {
		return IngressResource{Plugin: pluginAWS, Type: typ, Scope: "", Name: name, Labels: labels, Body: json.RawMessage(body)}
	}
	status := func(host string) string {
		return `"status":{"loadBalancer":{"ingress":[{"hostname":"` + host + `"}]}}`
	}
	return &IngressFixture{
		fields: []KeyField{
			{Plugin: pluginKubernetes, Type: typeIngresses, Path: `metadata.annotations["alb.ingress.kubernetes.io/security-groups"]`, Kind: KeyVPCID, Relationship: relUses, Split: ","},
			{Plugin: pluginKubernetes, Type: typeIngresses, Path: `metadata.annotations["alb.ingress.kubernetes.io/certificate-arn"]`, Kind: KeyARN, Relationship: relUses, Split: ","},
			{Plugin: pluginKubernetes, Type: typeIngresses, Path: "status.loadBalancer.ingress[].hostname", Kind: KeyELBDNS, Relationship: relUses, Split: ""},
			{Plugin: pluginKubernetes, Type: typeServices, Path: `metadata.annotations["service.beta.kubernetes.io/aws-load-balancer-security-groups"]`, Kind: KeyVPCID, Relationship: relUses, Split: ","},
			{Plugin: pluginKubernetes, Type: typeServices, Path: `metadata.annotations["service.beta.kubernetes.io/aws-load-balancer-ssl-cert"]`, Kind: KeyARN, Relationship: relUses, Split: ","},
			{Plugin: pluginKubernetes, Type: typeServices, Path: "status.loadBalancer.ingress[].hostname", Kind: KeyELBDNS, Relationship: relUses, Split: ""},
			{Plugin: pluginAWS, Type: "securitygroups", Path: "GroupId", Kind: KeyVPCID, Relationship: "", Split: ""},
			{Plugin: pluginAWS, Type: "certificates", Path: "CertificateArn", Kind: KeyARN, Relationship: "", Split: ""},
			{Plugin: pluginAWS, Type: typeLoadBalancers, Path: "LoadBalancerArn", Kind: KeyARN, Relationship: "", Split: ""},
			{Plugin: pluginAWS, Type: typeLoadBalancers, Path: "DNSName", Kind: KeyELBDNS, Relationship: "", Split: ""},
			{Plugin: pluginAWS, Type: typeLoadBalancers, Path: "SecurityGroups[]", Kind: KeyVPCID, Relationship: relUses, Split: ""},
			{Plugin: pluginAWS, Type: typeListeners, Path: "ListenerArn", Kind: KeyARN, Relationship: "", Split: ""},
			{Plugin: pluginAWS, Type: typeListeners, Path: "LoadBalancerArn", Kind: KeyARN, Relationship: relUses, Split: ""},
			{Plugin: pluginAWS, Type: typeListeners, Path: "Certificates[].CertificateArn", Kind: KeyARN, Relationship: relUses, Split: ""},
		},
		resources: []IngressResource{
			kube(typeIngresses, nameWeb, map[string]string{labelApp: nameWeb}, `{"metadata":{"annotations":{`+
				`"alb.ingress.kubernetes.io/group.name":"shared",`+
				`"alb.ingress.kubernetes.io/security-groups":"`+sgWeb+`, `+sgShared+`",`+
				`"alb.ingress.kubernetes.io/certificate-arn":"`+certRSA+`,`+certECDSA+`"}},`+status(dnsShared)+`}`),
			kube(typeIngresses, nameAPI, map[string]string{labelApp: nameAPI}, `{"metadata":{"annotations":{`+
				`"alb.ingress.kubernetes.io/group.name":"shared",`+
				`"alb.ingress.kubernetes.io/security-groups":"`+sgShared+`,my-named-group"}},`+status(dnsShared)+`}`),
			kube(typeIngresses, "bare", map[string]string{labelApp: "bare"}, `{"metadata":{"annotations":{}},`+status(dnsBare)+`}`),
			kube(typeServices, "edge", map[string]string{labelApp: "edge"}, `{"metadata":{"annotations":{`+
				`"service.beta.kubernetes.io/aws-load-balancer-type":"external",`+
				`"service.beta.kubernetes.io/aws-load-balancer-security-groups":"`+sgEdge+`",`+
				`"service.beta.kubernetes.io/aws-load-balancer-ssl-cert":"`+certRSA+`"}},`+status(dnsEdge)+`}`),
			kube(typeServices, "legacy", map[string]string{labelApp: "legacy"}, `{"metadata":{"annotations":{}},`+status(dnsClassic)+`}`),

			aws("securitygroups", sgWeb, map[string]string{labelDescription: "web tier"}, `{"GroupId":"`+sgWeb+`"}`),
			aws("securitygroups", sgShared, map[string]string{labelDescription: "shared tier"}, `{"GroupId":"`+sgShared+`"}`),
			aws("securitygroups", sgEdge, map[string]string{labelDescription: "edge tier"}, `{"GroupId":"`+sgEdge+`"}`),
			aws("securitygroups", sgBare, map[string]string{labelDescription: "made by the controller"}, `{"GroupId":"`+sgBare+`"}`),
			aws("certificates", certRSA, map[string]string{"keyAlgorithm": "RSA_2048"}, `{"CertificateArn":"`+certRSA+`"}`),
			aws("certificates", certECDSA, map[string]string{"keyAlgorithm": "EC_prime256v1"}, `{"CertificateArn":"`+certECDSA+`"}`),
			aws(typeLoadBalancers, albShared, map[string]string{labelType: "application"}, `{"LoadBalancerArn":"`+albShared+`","DNSName":"`+dnsShared+
				`","SecurityGroups":["`+sgWeb+`","`+sgShared+`"]}`),
			aws(typeLoadBalancers, albBare, map[string]string{labelType: "application"}, `{"LoadBalancerArn":"`+albBare+`","DNSName":"`+dnsBare+
				`","SecurityGroups":["`+sgBare+`"]}`),
			aws(typeLoadBalancers, nlbEdge, map[string]string{labelType: "network"}, `{"LoadBalancerArn":"`+nlbEdge+`","DNSName":"`+dnsEdge+
				`","SecurityGroups":["`+sgEdge+`"]}`),
			aws(typeListeners, listenerWeb, map[string]string{"protocol": "HTTPS"}, `{"ListenerArn":"`+listenerWeb+`","LoadBalancerArn":"`+albShared+
				`","Certificates":[{"CertificateArn":"`+certRSA+`"},{"CertificateArn":"`+certECDSA+`"}]}`),
			aws(typeListeners, listenerBare, map[string]string{"protocol": "HTTPS"}, `{"ListenerArn":"`+listenerBare+`","LoadBalancerArn":"`+albBare+
				`","Certificates":[{"CertificateArn":"`+certECDSA+`"}]}`),
		},
	}
}

// Resources lists the resources of the fixture: those of the Kubernetes plugin, then those of the AWS plugin.
func (f *IngressFixture) Resources() []IngressResource { return slices.Clone(f.resources) }

// Fields lists the key fields that the types of the fixture declare.
func (f *IngressFixture) Fields() []KeyField { return slices.Clone(f.fields) }

// Resource returns the resource of the fixture with an identifier, and false when it has none.
func (f *IngressFixture) Resource(id string) (IngressResource, bool) {
	for _, resource := range f.resources {
		if resource.ID() == id {
			return resource, true
		}
	}
	return IngressResource{Plugin: "", Type: "", Scope: "", Name: "", Labels: nil, Body: nil}, false
}

// Rules returns the rules that join the keys of the fixture into links: one for each kind that a resource refers to, in order of kind, which makes the
// link a relationship that reads from the resource that refers to the one that holds the value, and a strong one. They are what the host registers
// from the key kinds its plugins declare.
func (f *IngressFixture) Rules() []graphhistory.KeyLinkRule {
	var rules []graphhistory.KeyLinkRule
	for _, field := range f.fields {
		if field.Relationship == "" || slices.ContainsFunc(rules, func(rule graphhistory.KeyLinkRule) bool { return rule.Kind == field.Kind }) {
			continue
		}
		rules = append(rules, graphhistory.KeyLinkRule{
			Name: field.Relationship + "-" + field.Kind, Join: graphhistory.JoinReference, Kind: field.Kind, With: "", Agree: nil, Relationship: field.Relationship,
			Sense: graphhistory.SenseForward, Strength: graphhistory.KeyStrong,
		})
	}
	slices.SortFunc(rules, func(a, b graphhistory.KeyLinkRule) int { return strings.Compare(a.Kind, b.Kind) })
	return rules
}

// Keys returns the complete set of keys of a resource, in order of stored kind and then value, as the fields of its type read them from its
// body, and the values they read that no normalizer takes for a key of their kind, which are references that nothing resolves.
func (f *IngressFixture) Keys(resource IngressResource) ([]graphhistory.Key, []string) {
	var body any
	if err := json.Unmarshal(resource.Body, &body); err != nil {
		return nil, nil
	}
	var keys []graphhistory.Key
	var unresolved []string
	for _, field := range f.fields {
		if field.Plugin != resource.Plugin || field.Type != resource.Type {
			continue
		}
		for _, value := range fieldValues(body, field) {
			if normal, ok := normalize(field.Kind, value); ok {
				keys = append(keys, graphhistory.Key{Kind: field.Kind, Value: normal, Relationship: field.Relationship})
			} else {
				unresolved = append(unresolved, value)
			}
		}
	}
	slices.SortFunc(keys, func(a, b graphhistory.Key) int {
		return strings.Compare(storedKind(a)+"\x00"+a.Value, storedKind(b)+"\x00"+b.Value)
	})
	return slices.Compact(keys), unresolved
}

// fieldValues reads the values that a field holds in a body: the text at its path, or every text of a list, cut at its separator.
func fieldValues(body any, field KeyField) []string {
	var found []string
	for _, value := range at(body, parsePath(field.Path)) {
		if text, ok := value.(string); ok {
			if field.Split == "" {
				found = append(found, text)
				continue
			}
			found = append(found, strings.Split(text, field.Split)...)
		}
	}
	return found
}

// pathStep is a step of the path of a field: a name, or every element of a list.
type pathStep struct {
	name string
	each bool
}

func parsePath(path string) []pathStep {
	var steps []pathStep
	for _, part := range regexp.MustCompile(`\["([^"]+)"\]|\[\]|[^.\[\]]+`).FindAllStringSubmatch(path, -1) {
		switch {
		case part[0] == "[]":
			steps = append(steps, pathStep{name: "", each: true})
		case part[1] != "":
			steps = append(steps, pathStep{name: part[1], each: false})
		default:
			steps = append(steps, pathStep{name: part[0], each: false})
		}
	}
	return steps
}

// at returns the values that a path reaches in a decoded body.
func at(value any, steps []pathStep) []any {
	if len(steps) == 0 {
		return []any{value}
	}
	if steps[0].each {
		var reached []any
		if list, ok := value.([]any); ok {
			for _, element := range list {
				reached = append(reached, at(element, steps[1:])...)
			}
		}
		return reached
	}
	if object, ok := value.(map[string]any); ok {
		if next, present := object[steps[0].name]; present {
			return at(next, steps[1:])
		}
	}
	return nil
}

// normalize gives a value the form that the normalizer of a kind gives it, and says whether the value is one of the kind at all.
func normalize(kind, value string) (string, bool) {
	value = strings.TrimSpace(value)
	switch kind {
	case KeyVPCID:
		return value, strings.HasPrefix(value, "sg-")
	case KeyARN:
		return value, strings.HasPrefix(value, "arn:")
	case KeyELBDNS:
		value = strings.ToLower(strings.TrimSuffix(value, "."))
		return value, strings.HasSuffix(value, ".amazonaws.com") && strings.Contains(value, ".elb.")
	default:
		return "", false
	}
}

// KeyLink is a link that a reference key makes: the resource that refers to the key, the resource that holds it, and the kind of the key.
type KeyLink struct {
	From, To string
	Kind     string
}

// Links returns the links that the keys of the fixture make, in order: a reference to a value that a resource holds is a link from the
// resource that refers to it to the one that holds it, and a reference that no resource holds makes none. A resource never links to itself.
func (f *IngressFixture) Links() []KeyLink {
	holders := make(map[string][]string)
	for _, resource := range f.resources {
		keys, _ := f.Keys(resource)
		for _, key := range keys {
			if !key.Refers() {
				holders[key.Kind+"\x00"+key.Value] = append(holders[key.Kind+"\x00"+key.Value], resource.ID())
			}
		}
	}
	var links []KeyLink
	for _, resource := range f.resources {
		keys, _ := f.Keys(resource)
		for _, key := range keys {
			for _, holder := range holders[key.Kind+"\x00"+key.Value] {
				if key.Refers() && holder != resource.ID() {
					links = append(links, KeyLink{From: resource.ID(), To: holder, Kind: key.Kind})
				}
			}
		}
	}
	slices.SortFunc(links, func(a, b KeyLink) int {
		return strings.Compare(a.From+"\x00"+a.To+"\x00"+a.Kind, b.From+"\x00"+b.To+"\x00"+b.Kind)
	})
	return links
}

// Dangling returns the references that no resource of the fixture holds the value of, by the resource that makes them: the host name of the
// Classic ELB, which the AWS plugin does not list, and a security group that an annotation names and does not identify.
func (f *IngressFixture) Dangling() map[string][]string {
	held := make(map[string]struct{})
	for _, resource := range f.resources {
		keys, _ := f.Keys(resource)
		for _, key := range keys {
			if !key.Refers() {
				held[key.Kind+"\x00"+key.Value] = struct{}{}
			}
		}
	}
	dangling := make(map[string][]string)
	for _, resource := range f.resources {
		keys, unresolved := f.Keys(resource)
		for _, key := range keys {
			if _, ok := held[key.Kind+"\x00"+key.Value]; key.Refers() && !ok {
				dangling[resource.ID()] = append(dangling[resource.ID()], key.Value)
			}
		}
		dangling[resource.ID()] = append(dangling[resource.ID()], unresolved...)
	}
	for id, values := range dangling {
		if len(values) == 0 {
			delete(dangling, id)
		}
	}
	return dangling
}
