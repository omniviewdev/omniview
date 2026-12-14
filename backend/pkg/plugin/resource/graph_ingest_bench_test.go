package resource

import (
	"fmt"
	"strings"
	"testing"

	"github.com/omniviewdev/omniview/backend/pkg/derived"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// BenchmarkGraphIngest times what the ingest of a connection does with each member of a listing, which is the CPU that it spends without keys:
// the projection of a member into the upsert the history takes (upsertOf), the edges that the declarations of its type read from its body
// (edgesOf, which attach calls), and the digest that says whether a version is new (digestOf). It is the baseline that BenchmarkIngestWithKeys
// of graph G5b compares with: the same members, the same declarations, and the budget is at most 5% more.
//
// The members are those of the estate-eks-small fixture's shapes at the size of a small cluster: pods (the bulk), nodes, service accounts,
// Ingresses and Services, 3,200 in all, in the namespaces and with the labels, facts and references of the estate: a pod refers to its node and
// its service account, an Ingress to the Service it exposes. The bodies are the decoded JSON that the ingest reads references from. They hold the
// fields of the estate's objects among the ordinary fields of a real object, and a pod's is about 2.6 KiB. What the plugin does before the
// projection (the decoding of a body, the reading of a listing) and what the history does after it are not timed.
//
// Each leaf runs the members of the listing once for each iteration, and reports the time of one member as ns/member.
func BenchmarkGraphIngest(b *testing.B) {
	set := newIngestBenchSet(b)
	b.Run("upsertOf", func(b *testing.B) { benchUpsertOf(b, set) })
	b.Run("edges", func(b *testing.B) { benchEdges(b, set) })
	b.Run("project", func(b *testing.B) { benchProject(b, set) })
}

func benchUpsertOf(b *testing.B, set *ingestBenchSet) {
	b.ReportAllocs()
	for range b.N {
		for i := range set.members {
			if _, _, _, ok := set.types[set.kinds[i]].upsertOf(set.members[i]); !ok {
				b.Fatal("a member of the benchmark cannot be named")
			}
		}
	}
	reportPerMember(b, set)
}

func benchEdges(b *testing.B, set *ingestBenchSet) {
	b.ReportAllocs()
	for range b.N {
		for i := range set.members {
			if len(set.types[set.kinds[i]].edgesOf(set.environment, set.bodies[i])) < set.minEdges[i] {
				b.Fatal("a member of the benchmark lost an edge")
			}
		}
	}
	reportPerMember(b, set)
}

func benchProject(b *testing.B, set *ingestBenchSet) {
	b.ReportAllocs()
	for range b.N {
		for i := range set.members {
			typ := set.types[set.kinds[i]]
			upsert, held, changing, ok := typ.upsertOf(set.members[i])
			if !ok {
				b.Fatal("a member of the benchmark cannot be named")
			}
			typ.attach(&upsert, set.environment, set.bodies[i], set.claimed[set.kinds[i]])
			held.digest = digestOf(&upsert, changing)
		}
	}
	reportPerMember(b, set)
}

// reportPerMember reports the time of one member of the listing, whatever the iterations did.
func reportPerMember(b *testing.B, set *ingestBenchSet) {
	b.ReportMetric(float64(b.Elapsed().Nanoseconds())/float64(b.N*len(set.members)), "ns/member")
}

// ingestBenchSet is a listing of the benchmark: each member with the type it belongs to, the body its edges are read from, and the least
// number of edges that its declarations find in it.
type ingestBenchSet struct {
	environment graphhistory.Environment
	types       map[string]*ingestType
	claimed     map[string][]string
	kinds       []string
	members     []sourceMember
	bodies      [][]byte
	minEdges    []int
}

const (
	benchPods            = 2400
	benchNodes           = 100
	benchServiceAccounts = 400
	benchIngresses       = 200
	benchServices        = 100
	benchNamespaces      = 20
)

func newIngestBenchSet(b *testing.B) *ingestBenchSet {
	b.Helper()
	pods := ingestTestType("k8s:/pods", "namespace")
	nodes := ingestTestType("k8s:/nodes")
	accounts := ingestTestType("k8s:/serviceaccounts", "namespace")
	ingresses := ingestTestType("k8s:networking.k8s.io/ingresses", "namespace")
	services := ingestTestType("k8s:/services", "namespace")
	inNamespace := []resourcev2.ScopeExtractor{{Dimension: "namespace", FieldPath: "metadata.namespace"}}
	onNode := ingestDeclared(resourcev2.RelRunsOn, "k8s:/nodes", resourcev2.EdgeOutgoing, ingestFieldPath("spec.nodeName"))
	usesAccount := ingestDeclared(resourcev2.RelUses, "k8s:/serviceaccounts", resourcev2.EdgeOutgoing, ingestFieldPath("spec.serviceAccountName"))
	usesAccount.ScopeExtractors = inNamespace
	exposes := ingestDeclared(resourcev2.RelExposes, "k8s:/services", resourcev2.EdgeOutgoing, ingestFieldPath("spec.defaultBackend.service.name"))
	exposes.ScopeExtractors = inNamespace
	plan := planIngest(
		resourcev2.Catalog{Revision: "bench", Types: []resourcev2.ResourceType{pods, nodes, accounts, ingresses, services}},
		map[string][]resourcev2.RelationshipDescriptor{
			"k8s:/pods": {onNode, usesAccount}, "k8s:networking.k8s.io/ingresses": {exposes},
		},
		maxGraphIngestTypes,
	)
	set := &ingestBenchSet{environment: "bench-environment", types: make(map[string]*ingestType), claimed: make(map[string][]string)}
	for i := range plan.types {
		set.types[plan.types[i].typ] = &plan.types[i]
		set.claimed[plan.types[i].typ] = plan.types[i].origins()
	}
	if len(set.types) != 5 {
		b.Fatalf("the plan records %d types, and the benchmark has 5", len(set.types))
	}

	add := func(kind, namespace, name string, labels map[string]string, body string, minEdges int) {
		facts, err := derived.NewFactSet(&resourcev2.DerivedFacts{Facts: map[string]resourcev2.FactValue{"phase": resourcev2.StringFact("Running")}, Parts: nil, Links: nil}, nil)
		if err != nil {
			b.Fatal(err)
		}
		var scope []resourcev2.ScopeEntry
		if namespace != "" {
			scope = []resourcev2.ScopeEntry{{Dimension: "namespace", Value: namespace}}
		}
		address := resourcev2.ResourceAddress{Provider: "kubernetes", Authority: "live", Type: kind, Scope: scope, ID: name}
		set.kinds = append(set.kinds, kind)
		set.bodies = append(set.bodies, []byte(body))
		set.minEdges = append(set.minEdges, minEdges)
		set.members = append(set.members, sourceMember{
			header:   &sourceMemberHeader{reference: resourcev2.ResourceReference{Address: address}},
			metadata: &resourcev2.ResourceMetadata{Labels: labels},
			facts:    facts,
		})
	}
	namespace := func(i int) string { return fmt.Sprintf("ns-%02d", i%benchNamespaces) }
	for i := range benchPods {
		name := fmt.Sprintf("web-%04d-5d8f7c9b6d-x2k4p", i)
		node := fmt.Sprintf("ip-10-0-%d-%d.eu-west-1.compute.internal", i%3, 10+i%100)
		add("k8s:/pods", namespace(i), name, map[string]string{"app": "web", "pod-template-hash": "5d8f7c9b6d", "tier": "frontend"}, benchPod(namespace(i), name, node), 2)
	}
	for i := range benchNodes {
		name := fmt.Sprintf("ip-10-0-%d-%d.eu-west-1.compute.internal", i%3, 10+i%100)
		add("k8s:/nodes", "", name, map[string]string{"kubernetes.io/hostname": name, "topology.kubernetes.io/zone": "eu-west-1a"}, benchNode(name, i), 0)
	}
	for i := range benchServiceAccounts {
		name := fmt.Sprintf("web-%04d", i)
		add("k8s:/serviceaccounts", namespace(i), name, map[string]string{"app": "web"}, benchServiceAccount(namespace(i), name), 0)
	}
	for i := range benchIngresses {
		name := fmt.Sprintf("web-%04d", i)
		add("k8s:networking.k8s.io/ingresses", namespace(i), name, map[string]string{"app": "web"}, benchIngress(namespace(i), name), 1)
	}
	for i := range benchServices {
		name := fmt.Sprintf("web-%04d", i)
		add("k8s:/services", namespace(i), name, map[string]string{"app": "web"}, benchService(namespace(i), name), 0)
	}
	return set
}

// benchPod is the body of a pod: the references of the estate's pod (its node, its service account, its image and image id) among the fields
// that a real pod holds.
func benchPod(namespace, name, node string) string {
	container := func(n int) string {
		return fmt.Sprintf(`{"name":"c%d","image":"111122223333.dkr.ecr.eu-west-1.amazonaws.com/shop/web:1.4.%d","imagePullPolicy":"IfNotPresent",`+
			`"ports":[{"containerPort":8080,"protocol":"TCP"}],"env":[{"name":"LOG_LEVEL","value":"info"},{"name":"REGION","value":"eu-west-1"}],`+
			`"resources":{"requests":{"cpu":"100m","memory":"128Mi"},"limits":{"memory":"256Mi"}},`+
			`"volumeMounts":[{"name":"config","mountPath":"/etc/web"},{"name":"kube-api-access","mountPath":"/var/run/secrets/kubernetes.io/serviceaccount","readOnly":true}]}`, n, n)
	}
	status := func(n int) string {
		return fmt.Sprintf(`{"name":"c%d","ready":true,"restartCount":0,"started":true,"image":"111122223333.dkr.ecr.eu-west-1.amazonaws.com/shop/web:1.4.%d",`+
			`"imageID":"111122223333.dkr.ecr.eu-west-1.amazonaws.com/shop/web@sha256:0a1b2c3d4e5f60718293a4b5c6d7e8f90a1b2c3d4e5f60718293a4b5c6d7e8f9",`+
			`"containerID":"containerd://9f8e7d6c5b4a39281706f5e4d3c2b1a09f8e7d6c5b4a39281706f5e4d3c2b1a0","state":{"running":{"startedAt":"2026-12-01T09:00:00Z"}}}`, n, n)
	}
	return `{"metadata":{"name":"` + name + `","namespace":"` + namespace + `","uid":"0a1b2c3d-4e5f-6071-8293-a4b5c6d7e8f9","resourceVersion":"123456",` +
		`"creationTimestamp":"2026-12-01T09:00:00Z","labels":{"app":"web","pod-template-hash":"5d8f7c9b6d","tier":"frontend"},` +
		`"annotations":{"kubectl.kubernetes.io/restartedAt":"2026-12-01T09:00:00Z","prometheus.io/scrape":"true"},` +
		`"ownerReferences":[{"apiVersion":"apps/v1","kind":"ReplicaSet","name":"web-5d8f7c9b6d","uid":"1a2b3c4d-5e6f-7081-9203-b4c5d6e7f809","controller":true}]},` +
		`"spec":{"nodeName":"` + node + `","serviceAccountName":"web","restartPolicy":"Always","terminationGracePeriodSeconds":30,"dnsPolicy":"ClusterFirst",` +
		`"containers":[` + container(1) + `,` + container(2) + `],"volumes":[{"name":"config","configMap":{"name":"web"}}],` +
		`"tolerations":[{"key":"node.kubernetes.io/not-ready","operator":"Exists","effect":"NoExecute","tolerationSeconds":300}]},` +
		`"status":{"phase":"Running","hostIP":"10.0.1.11","podIP":"10.0.1.101","qosClass":"Burstable","conditions":[{"type":"Ready","status":"True"},{"type":"ContainersReady","status":"True"}],` +
		`"containerStatuses":[` + status(1) + `,` + status(2) + `]}}`
}

func benchNode(name string, i int) string {
	return `{"metadata":{"name":"` + name + `","uid":"2b3c4d5e-6f70-8192-a3b4-c5d6e7f80910","labels":{"kubernetes.io/hostname":"` + name + `","topology.kubernetes.io/zone":"eu-west-1a",` +
		`"node.kubernetes.io/instance-type":"t3.medium","eks.amazonaws.com/nodegroup":"ng-default"}},` +
		fmt.Sprintf(`"spec":{"providerID":"aws:///eu-west-1a/i-0a1b2c3d4e5f6%04d","podCIDR":"10.244.%d.0/24"},`, i, i%250) +
		`"status":{"capacity":{"cpu":"2","memory":"3943236Ki","pods":"17"},"allocatable":{"cpu":"1930m","memory":"3388228Ki","pods":"17"},` +
		`"addresses":[{"type":"InternalIP","address":"10.0.1.11"},{"type":"InternalDNS","address":"` + name + `"}],` +
		`"conditions":[{"type":"Ready","status":"True"},{"type":"MemoryPressure","status":"False"},{"type":"DiskPressure","status":"False"}],` +
		`"nodeInfo":{"kubeletVersion":"v1.34.0-eks-0a1b2c3","osImage":"Amazon Linux 2023","containerRuntimeVersion":"containerd://1.7.27","architecture":"amd64"}}}`
}

func benchServiceAccount(namespace, name string) string {
	return `{"metadata":{"name":"` + name + `","namespace":"` + namespace + `","uid":"3c4d5e6f-7081-92a3-b4c5-d6e7f8091021","labels":{"app":"web"},` +
		`"annotations":{"eks.amazonaws.com/role-arn":"arn:aws:iam::111122223333:role/shop-web-irsa"}},"secrets":[]}`
}

func benchIngress(namespace, name string) string {
	return `{"metadata":{"name":"` + name + `","namespace":"` + namespace + `","uid":"4d5e6f70-8192-a3b4-c5d6-e7f809102132","labels":{"app":"web"},` +
		`"annotations":{"alb.ingress.kubernetes.io/group.name":"shared","alb.ingress.kubernetes.io/security-groups":"` +
		strings.Join([]string{"sg-0a1b2c3d4e5f60001", "sg-0a1b2c3d4e5f60002"}, ", ") + `","alb.ingress.kubernetes.io/certificate-arn":"arn:aws:acm:eu-west-1:111122223333:certificate/11111111-2222-3333-4444-555555555555"}},` +
		`"spec":{"ingressClassName":"alb","defaultBackend":{"service":{"name":"` + name + `","port":{"number":8080}}},` +
		`"rules":[{"host":"shop.example.test","http":{"paths":[{"path":"/","pathType":"Prefix","backend":{"service":{"name":"` + name + `","port":{"number":8080}}}}]}}]},` +
		`"status":{"loadBalancer":{"ingress":[{"hostname":"k8s-shared-0a1b2c3d4e-1234567890.eu-west-1.elb.amazonaws.com"}]}}}`
}

func benchService(namespace, name string) string {
	return `{"metadata":{"name":"` + name + `","namespace":"` + namespace + `","uid":"5e6f7081-92a3-b4c5-d6e7-f80910213243","labels":{"app":"web"}},` +
		`"spec":{"type":"ClusterIP","clusterIP":"10.100.12.34","selector":{"app":"web"},"ports":[{"name":"http","port":8080,"protocol":"TCP","targetPort":8080}]},"status":{"loadBalancer":{}}}`
}
