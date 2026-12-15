package resource

import (
	"testing"

	"github.com/omniviewdev/omniview/backend/pkg/graphextract"
	"github.com/omniviewdev/plugin-sdk/pkg/link"
)

// BenchmarkIngestWithKeys times what BenchmarkGraphIngest/project times for the same members, and the reading of the keys that two of its types declare
// (a pod holds an identifier of its own and refers to its node by name, and a node holds its name), with the bodies already decoded, as the benchmark of the ingest has
// them. The budget of graph G5b is that it is at most 5% over the baseline of docs/links/BASELINE.md: the reading of keys is the work that a plugin that declares them adds to each member.
func BenchmarkIngestWithKeys(b *testing.B) {
	set := newIngestBenchSet(b)
	readers := benchKeyReaders(b)
	b.ReportAllocs()
	b.ResetTimer()
	var marks graphextract.KeyMarks
	for range b.N {
		for i := range set.members {
			typ := set.types[set.kinds[i]]
			upsert, held, changing, ok := typ.upsertOf(set.members[i])
			if !ok {
				b.Fatal("a member of the benchmark cannot be named")
			}
			typ.attach(&upsert, set.environment, set.member(i), nil, set.claimed[set.kinds[i]])
			if reader := readers[set.kinds[i]]; reader != nil {
				upsert.Keys = reader.Read(set.bodies[i], nil, &marks)
				if len(upsert.Keys) == 0 {
					b.Fatal("a member of the benchmark lost a key")
				}
			}
			held.digest = digestOf(&upsert, changing)
		}
	}
	reportPerMember(b, set)
	if marks.Total() != 0 {
		b.Fatalf("the benchmark left %d values out, and the members of it all hold keys", marks.Total())
	}
}

// benchKeyReaders gives the pods and the nodes of the listing the keys they declare, and returns the reader of each type that declares any.
func benchKeyReaders(b *testing.B) map[string]*graphextract.KeyReader {
	b.Helper()
	declared := map[string]ingestKeys{
		"k8s:/pods": {owner: "p1", kinds: []link.KindSpec{ownKind("uid")}, sensitive: nil, fields: []link.KeyField{
			{Kind: "p1.uid", Path: "metadata.uid", Split: "", Relationship: ""},
			{Kind: link.KindDNSName, Path: "spec.nodeName", Split: "", Relationship: "uses"},
		}},
		"k8s:/nodes": {owner: "p1", kinds: nil, sensitive: nil, fields: []link.KeyField{{Kind: link.KindDNSName, Path: "metadata.name", Split: "", Relationship: ""}}},
	}
	readers := make(map[string]*graphextract.KeyReader, len(declared))
	for typ, keys := range declared {
		reader, err := keys.reader(nil)
		if err != nil {
			b.Fatal(err)
		}
		readers[typ] = reader
	}
	return readers
}
