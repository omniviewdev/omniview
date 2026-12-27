package resource

import (
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	"github.com/omniviewdev/omniview/backend/pkg/graphextract"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/plugin-sdk/pkg/link"
)

// BenchmarkIngestWithKeys times what BenchmarkGraphIngest/project times for the same members, and the reading of the keys that types of the listing declare, with the bodies already decoded, as the
// benchmark of the ingest has them. The members read their keys through the Doc that their edges are read through, as the ingest reads them: a path that both ask is scanned for once, the path of a condition
// among them. The budget is that it is at most 5% over the baseline of docs/links/BASELINE.md. The declarations are those of the Kubernetes plugin (graph G5b and links L3), with the conditions they have:
//
//   - estate: a node refers to the instance it runs on when its provider ID is one of AWS (the condition reads the path that the field does), a service account to the role it assumes, an Ingress to the
//     security groups, the certificate and the load balancer it names, and a Service to its load balancer when it is of type LoadBalancer and to the name it stands for when it is an ExternalName. The
//     Services of the listing are of type ClusterIP, so that each of them reads two conditions and no key, as nearly every Service of a cluster does. Pods, which are the bulk of the listing, hold none.
//   - pods: the same, and every pod refers to the repository of each image its containers name and to the digest its status reports for each: the keys of the bulk of the listing.
//
// A pass reads the keys of each member and the leaves fail when a member reads other keys than the extractor of the SDK reads from it.
func BenchmarkIngestWithKeys(b *testing.B) {
	set := newIngestBenchSet(b)
	estate, withPods := ingestBenchKeys()
	b.Run("estate", func(b *testing.B) { benchWithKeys(b, set, estate) })
	b.Run("pods", func(b *testing.B) { benchWithKeys(b, set, withPods) })
	b.Run("estateLinkFacts", func(b *testing.B) {
		set.addLinkFacts(b)
		benchWithKeys(b, set, estate)
	})
}

func ingestBenchKeys() (map[string][]link.KeyField, map[string][]link.KeyField) {
	loadBalancer := &link.KeyCondition{Path: "spec.type", Values: []string{"LoadBalancer"}, Prefix: false}
	estate := map[string][]link.KeyField{
		"k8s:/nodes": {{
			Kind: link.KindAWSEC2Instance, Path: "spec.providerID", Split: "", Relationship: "runs_on", When: &link.KeyCondition{Path: "spec.providerID", Values: []string{"aws://"}, Prefix: true},
		}},
		"k8s:/serviceaccounts": {{Kind: link.KindAWSARN, Path: `metadata.annotations.eks\.amazonaws\.com/role-arn`, Split: "", Relationship: "authenticates_with", When: nil}},
		"k8s:networking.k8s.io/ingresses": {
			{Kind: link.KindAWSVPCID, Path: `metadata.annotations.alb\.ingress\.kubernetes\.io/security-groups`, Split: ",", Relationship: "uses", When: nil},
			{Kind: link.KindAWSARN, Path: `metadata.annotations.alb\.ingress\.kubernetes\.io/certificate-arn`, Split: ",", Relationship: "uses", When: nil},
			{Kind: link.KindAWSELBDNS, Path: "status.loadBalancer.ingress.#.hostname", Split: "", Relationship: "uses", When: nil},
		},
		"k8s:/services": {
			{Kind: link.KindAWSVPCID, Path: `metadata.annotations.service\.beta\.kubernetes\.io/aws-load-balancer-security-groups`, Split: ",", Relationship: "uses", When: loadBalancer},
			{Kind: link.KindAWSARN, Path: `metadata.annotations.service\.beta\.kubernetes\.io/aws-load-balancer-ssl-cert`, Split: ",", Relationship: "uses", When: loadBalancer},
			{Kind: link.KindAWSELBDNS, Path: "status.loadBalancer.ingress.#.hostname", Split: "", Relationship: "uses", When: loadBalancer},
			{Kind: link.KindDNSName, Path: "spec.externalName", Split: "", Relationship: "exposes", When: &link.KeyCondition{Path: "spec.type", Values: []string{"ExternalName"}, Prefix: false}},
		},
	}
	withPods := map[string][]link.KeyField{"k8s:/pods": {
		{Kind: link.KindOCIRepository, Path: "spec.containers.#.image", Split: "", Relationship: "uses", When: nil},
		{Kind: link.KindOCIDigest, Path: "status.containerStatuses.#.imageID", Split: "", Relationship: "uses", When: nil},
	}}
	for typ, fields := range estate {
		withPods[typ] = fields
	}
	return estate, withPods
}

func TestIngestDocMatchesGJSONOnClusterFixtures(t *testing.T) {
	var doc graphextract.Doc
	check := func(reader graphextract.Reader, fields []link.KeyField, body []byte) {
		reader.Compile(fields)
		reader.Scan(&doc, body)
		compare := func(path string) {
			require.Equal(t, gjson.GetBytes(body, path), doc.Get(path), "%s in %s", path, body)
		}
		for _, rule := range reader.Rules {
			compare(rule.Descriptor.Extractor.FieldPath)
			for _, scope := range rule.Descriptor.ScopeExtractors {
				compare(scope.FieldPath)
			}
		}
		for _, key := range fields {
			compare(key.Path)
			if key.When != nil {
				compare(key.When.Path)
			}
		}
	}
	set := newIngestBenchSet(t)
	estate, pods := ingestBenchKeys()
	for i, typ := range set.kinds {
		if i == 0 || typ != set.kinds[i-1] {
			check(set.types[typ].reader, nil, set.bodies[i])
			check(set.types[typ].reader, estate[typ], set.bodies[i])
			check(set.types[typ].reader, pods[typ], set.bodies[i])
		}
	}
	for typ, objects := range k8sFixtureCluster() {
		var reader graphextract.Reader
		for _, descriptor := range k8sFixtureRelationships(typ) {
			if graphextract.Reads(descriptor) {
				reader.Rules = append(reader.Rules, graphextract.NewRule(descriptor, nil))
			}
		}
		for _, object := range objects {
			body, err := json.Marshal(object.body)
			require.NoError(t, err)
			check(reader, nil, body)
		}
	}
}

func benchWithKeys(b *testing.B, set *ingestBenchSet, declared map[string][]link.KeyField) {
	pass := newBenchPass(b, set, declared)
	keys := pass.requireKeysAsTheSDKReadsThem(b)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		pass.run(b)
	}
	reportPerMember(b, set)
	b.ReportMetric(float64(keys)/float64(len(set.members)), "keys/member")
	if pass.marks.Total() != 0 {
		b.Fatalf("the benchmark left %d values out: %v", pass.marks.Total(), pass.marks.Counts())
	}
}

// BenchmarkIngestWithKeysInTurns measures what the budget of the ingest with keys is about, how much more one pass takes with keys than without them, on a machine that does other work meanwhile. The leaves of
// BenchmarkIngestWithKeys and BenchmarkGraphIngest/project are timed one after another, and whatever the machine does between them is in their difference. Here each round takes one pass of each variant in
// turn, and the metric of a variant is the median over the rounds of its time against the time of the pass with no keys in the same round. Run it with -benchtime=200x for 200 rounds. A variant that is
// unconditioned reads the same declarations with the conditions taken off, so that what the conditions add is the difference of the two.
func BenchmarkIngestWithKeysInTurns(b *testing.B) {
	benchInTurns(b, newIngestBenchSet(b))
}

// BenchmarkIngestWithLinkFactsInTurns measures the same paired passes while
// both sides also project attributes from derived links.
func BenchmarkIngestWithLinkFactsInTurns(b *testing.B) {
	set := newIngestBenchSet(b)
	set.addLinkFacts(b)
	benchInTurns(b, set)
}

func benchInTurns(b *testing.B, set *ingestBenchSet) {
	estate, withPods := ingestBenchKeys()
	variants := []struct {
		name     string
		declared map[string][]link.KeyField
	}{
		{name: "project", declared: nil},
		{name: "estate", declared: estate}, {name: "estate-unconditioned", declared: withoutConditions(estate)},
		{name: "pods", declared: withPods}, {name: "pods-unconditioned", declared: withoutConditions(withPods)},
	}
	passes := make([]*benchPass, len(variants))
	for i, variant := range variants {
		passes[i] = newBenchPass(b, set, variant.declared)
		if variant.declared != nil {
			passes[i].requireKeysAsTheSDKReadsThem(b)
		}
		passes[i].run(b)
	}
	took := make([]time.Duration, len(variants))
	ratios := make([][]float64, len(variants))
	b.ResetTimer()
	for range b.N {
		for i, pass := range passes {
			start := time.Now()
			pass.run(b)
			took[i] = time.Since(start)
		}
		for i := 1; i < len(variants); i++ {
			ratios[i] = append(ratios[i], float64(took[i])/float64(took[0]))
		}
	}
	b.StopTimer()
	for i := 1; i < len(variants); i++ {
		slices.Sort(ratios[i])
		b.ReportMetric(ratios[i][len(ratios[i])/2], variants[i].name+"/project")
	}
}

// withoutConditions are the declarations with the conditions taken off: every field is read for every member of its type.
func withoutConditions(declared map[string][]link.KeyField) map[string][]link.KeyField {
	unconditioned := make(map[string][]link.KeyField, len(declared))
	for typ, fields := range declared {
		unconditioned[typ] = slices.Clone(fields)
		for i := range unconditioned[typ] {
			unconditioned[typ][i].When = nil
		}
	}
	return unconditioned
}

// benchPass is a pass over the listing as the ingest makes it, with the keys that its declarations read. It has the readers of the edges and of the keys and the Doc of its own, so that the passes of
// different declarations are timed one beside the other and share nothing.
type benchPass struct {
	set      *ingestBenchSet
	declared map[string][]link.KeyField
	types    map[string]*ingestType
	readers  map[string]*graphextract.KeyReader
	doc      graphextract.Doc
	marks    graphextract.KeyMarks
}

func newBenchPass(b testing.TB, set *ingestBenchSet, declared map[string][]link.KeyField) *benchPass {
	b.Helper()
	pass := &benchPass{
		set: set, declared: declared, types: make(map[string]*ingestType, len(set.types)), readers: make(map[string]*graphextract.KeyReader, len(declared)), doc: graphextract.Doc{}, marks: nil,
	}
	for typ, planned := range set.types {
		own := *planned
		own.reader.Compile(declared[typ])
		pass.types[typ] = &own
	}
	for typ, fields := range declared {
		reader, err := ingestKeys{owner: "p1", kinds: nil, fields: fields, sensitive: nil}.reader(nil)
		require.NoError(b, err)
		pass.readers[typ] = reader
	}
	return pass
}

// run reads each member of the listing: the upsert that it projects to, the edges and the keys of its body, and the digest.
func (p *benchPass) run(b testing.TB) {
	for i := range p.set.members {
		typ := p.types[p.set.kinds[i]]
		upsert, held, changing, ok := typ.upsertOf(p.set.members[i])
		if !ok {
			b.Fatal("a member of the benchmark cannot be named")
		}
		typ.reader.ScanValid(&p.doc, p.set.bodies[i])
		typ.attachDoc(&upsert, p.set.environment, p.set.member(i), &p.doc, nil, p.set.claimed[p.set.kinds[i]])
		if reader := p.readers[p.set.kinds[i]]; reader != nil {
			upsert.Keys = reader.ReadDoc(&p.doc, nil, &p.marks)
		}
		held.digest = digestOf(&upsert, changing)
	}
}

// requireKeysAsTheSDKReadsThem reads each member of the listing once with the readers of the pass, as the timed loop reads it, and once with the extractor of the SDK, and fails when the two differ or when the
// declarations read no key from the listing at all, so that the leaves time reads that give keys. It reads outside the timer, and returns how many keys one pass reads.
func (p *benchPass) requireKeysAsTheSDKReadsThem(b testing.TB) int {
	b.Helper()
	extractors := make(map[string]*link.Extractor, len(p.declared))
	for typ, fields := range p.declared {
		extractor, err := link.NewExtractor(link.Core(), fields)
		require.NoError(b, err)
		extractors[typ] = extractor
	}
	var doc graphextract.Doc
	total := 0
	for i := range p.set.members {
		reader := p.readers[p.set.kinds[i]]
		if reader == nil {
			continue
		}
		p.types[p.set.kinds[i]].reader.ScanValid(&doc, p.set.bodies[i])
		got := reader.ReadDoc(&doc, nil, nil)
		doc.Clear()
		want := extractors[p.set.kinds[i]].Extract(p.set.bodies[i], nil, nil)
		require.Len(b, got, len(want), "the keys of member %d (%s)", i, p.set.kinds[i])
		for j := range want {
			require.Equal(b, graphhistory.Key{Kind: want[j].Kind, Value: want[j].Value, Relationship: want[j].Relationship}, got[j], "key %d of member %d (%s)", j, i, p.set.kinds[i])
		}
		total += len(got)
	}
	require.Positive(b, total, "the declarations of the benchmark read no key from its listing")
	return total
}
