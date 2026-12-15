package resource

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	"github.com/omniviewdev/omniview/backend/pkg/graphextract"
	"github.com/omniviewdev/plugin-sdk/pkg/link"
)

// BenchmarkIngestWithKeys times what BenchmarkGraphIngest/project times for the same members, and the reading of the keys that types of the listing declare, with the bodies already decoded, as the
// benchmark of the ingest has them. The members read their keys through the Doc that their edges are read through, as the ingest reads them: a path that both ask is scanned for once. The budget of
// graph G5b is that it is at most 5% over the baseline of docs/links/BASELINE.md.
//
//   - estate: the keys that the types of the estate which name cloud resources declare, as a plugin that reads them would: a service account holds the role it assumes, an Ingress the security groups, the
//     certificate and the load balancer it names and the host it serves, and a node its name. Pods, which are the bulk of the listing, hold none.
//   - pods: the same, and every pod refers to its node by name (a path that its edges read as well) and to the repository of each image it runs: the keys of the bulk of the listing.
func BenchmarkIngestWithKeys(b *testing.B) {
	set := newIngestBenchSet(b)
	estate, withPods := ingestBenchKeys()
	b.Run("estate", func(b *testing.B) { benchWithKeys(b, set, estate) })
	b.Run("pods", func(b *testing.B) { benchWithKeys(b, set, withPods) })
}

func ingestBenchKeys() (map[string][]link.KeyField, map[string][]link.KeyField) {
	estate := map[string][]link.KeyField{
		"k8s:/serviceaccounts": {{Kind: link.KindAWSARN, Path: `metadata.annotations.eks\.amazonaws\.com/role-arn`, Split: "", Relationship: "uses"}},
		"k8s:networking.k8s.io/ingresses": {
			{Kind: link.KindAWSVPCID, Path: `metadata.annotations.alb\.ingress\.kubernetes\.io/security-groups`, Split: ",", Relationship: "uses"},
			{Kind: link.KindAWSARN, Path: `metadata.annotations.alb\.ingress\.kubernetes\.io/certificate-arn`, Split: "", Relationship: "uses"},
			{Kind: link.KindAWSELBDNS, Path: "status.loadBalancer.ingress.#.hostname", Split: "", Relationship: "uses"},
			{Kind: link.KindDNSName, Path: "spec.rules.#.host", Split: "", Relationship: ""},
		},
		"k8s:/nodes": {{Kind: link.KindDNSName, Path: "metadata.name", Split: "", Relationship: ""}},
	}
	withPods := map[string][]link.KeyField{"k8s:/pods": {
		{Kind: link.KindDNSName, Path: "spec.nodeName", Split: "", Relationship: "uses"},
		{Kind: link.KindOCIRepository, Path: "spec.containers.#.image", Split: "", Relationship: "uses"},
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
	readers := make(map[string]*graphextract.KeyReader, len(declared))
	for typ, plan := range set.types {
		plan.reader.Compile(declared[typ])
	}
	for typ, fields := range declared {
		reader, err := ingestKeys{owner: "p1", kinds: nil, fields: fields, sensitive: nil}.reader(nil)
		if err != nil {
			b.Fatal(err)
		}
		readers[typ] = reader
	}
	var doc graphextract.Doc
	var marks graphextract.KeyMarks
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		for i := range set.members {
			typ := set.types[set.kinds[i]]
			upsert, held, changing, ok := typ.upsertOf(set.members[i])
			if !ok {
				b.Fatal("a member of the benchmark cannot be named")
			}
			typ.reader.ScanValid(&doc, set.bodies[i])
			typ.attachDoc(&upsert, set.environment, set.member(i), &doc, nil, set.claimed[set.kinds[i]])
			if reader := readers[set.kinds[i]]; reader != nil {
				upsert.Keys = reader.ReadDoc(&doc, nil, &marks)
				if len(upsert.Keys) == 0 {
					b.Fatal("a member of the benchmark lost a key")
				}
			}
			held.digest = digestOf(&upsert, changing)
		}
	}
	reportPerMember(b, set)
	if marks.Total() != 0 {
		b.Fatalf("the benchmark left %d values out: %v", marks.Total(), marks.Counts())
	}
}
