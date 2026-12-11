package main

import (
	"fmt"
	"sync"
	"unicode/utf8"

	"github.com/blevesearch/bleve/v2"
	"github.com/blevesearch/bleve/v2/index/scorch"
	"github.com/blevesearch/bleve/v2/search/query"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource/namesearch"
)

const (
	literalField = "literal"
	termField    = "term"
	gramField    = "gram"
	facetField   = "facet"
)

var facets = [...]string{"plugin", "connection", "kind", "namespace"}

type bleveArm struct {
	mu    sync.RWMutex
	index bleve.Index
	docs  map[string]namesearch.CandidateDocument
}

func newBleve(docs []namesearch.Document) (*bleveArm, error) {
	m := bleve.NewIndexMapping()
	m.DefaultMapping.Dynamic = false
	for _, field := range []string{literalField, termField, gramField, facetField} {
		f := bleve.NewKeywordFieldMapping()
		f.Store, f.IncludeTermVectors, f.IncludeInAll, f.DocValues = false, false, false, false
		m.DefaultMapping.AddFieldMappingsAt(field, f)
	}
	// Scorch uses the empty path for memory-only operation and its fuzzy
	// automaton handles transposition. NewUsing still requires a store name.
	idx, err := bleve.NewUsing("", m, scorch.Name, bleve.Config.DefaultMemKVStore, nil)
	if err != nil {
		return nil, err
	}
	a := &bleveArm{index: idx, docs: make(map[string]namesearch.CandidateDocument, len(docs))}
	const batchSize = 1024
	for start := 0; start < len(docs); start += batchSize {
		batch := idx.NewBatch()
		for _, doc := range docs[start:min(start+batchSize, len(docs))] {
			prepared := namesearch.AnalyzeDocument(doc)
			if err := batch.Index(doc.ID, bleveFields(prepared)); err != nil {
				_ = idx.Close()
				return nil, err
			}
			a.docs[doc.ID] = prepared
		}
		if err := idx.Batch(batch); err != nil {
			_ = idx.Close()
			return nil, err
		}
	}
	return a, nil
}

func (a *bleveArm) upsert(d namesearch.Document) error {
	prepared := namesearch.AnalyzeDocument(d)
	fields := bleveFields(prepared)
	a.mu.Lock()
	defer a.mu.Unlock()
	if err := a.index.Index(d.ID, fields); err != nil {
		return err
	}
	a.docs[d.ID] = prepared
	return nil
}

func (a *bleveArm) remove(id string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if err := a.index.Delete(id); err != nil {
		return err
	}
	delete(a.docs, id)
	return nil
}

func bleveFields(p namesearch.CandidateDocument) map[string]any {
	var scoped []string
	for _, c := range [...]namesearch.Context{p.Context, p.Aliases} {
		for i, value := range [...]string{c.Plugin, c.Connection, c.Kind, c.Namespace} {
			if value != "" {
				scoped = append(scoped, facets[i]+":"+value)
			}
		}
	}
	// Raw names and raw bodies are not stored by Bleve. The keyword fields
	// consist of the same folded public names, name tokens, and facets as Go.
	grams := make([]string, 0, 3*len(p.Literal))
	for start := range p.Literal {
		end := start
		for width := 0; width < 3 && end < len(p.Literal); width++ {
			_, size := utf8.DecodeRuneInString(p.Literal[end:])
			end += size
			grams = append(grams, p.Literal[start:end])
		}
	}
	return map[string]any{literalField: p.Literal, termField: p.Terms, gramField: grams, facetField: scoped}
}

func (a *bleveArm) search(q namesearch.Query) (namesearch.Result, error) {
	p := namesearch.AnalyzeQuery(q)
	if !p.Valid {
		return namesearch.Result{Limited: p.Limited}, nil
	}
	filters := make([]query.Query, 0, len(p.Filters)+1)
	for _, f := range p.Filters {
		filters = append(filters, term(facetField, f.Field+":"+f.Value))
	}
	if p.Literal != "" {
		text := candidates(p.Literal, p.Terms, p.Editable)
		if p.Implied != "" {
			var anyFacet []query.Query
			for _, field := range facets {
				anyFacet = append(anyFacet, term(facetField, field+":"+p.Implied))
			}
			alt := bleve.NewConjunctionQuery(bleve.NewDisjunctionQuery(anyFacet...), candidates(p.Alternate, p.AlternateTerms, p.AlternateEditable))
			text = bleve.NewDisjunctionQuery(text, alt)
		}
		filters = append(filters, text)
	}
	var cq query.Query
	switch len(filters) {
	case 0:
		// An allow-only query has no searchable facet. SelectAnalyzed still
		// applies the caller's ID predicate before scoring a document.
		cq = bleve.NewMatchAllQuery()
	case 1:
		cq = filters[0]
	default:
		cq = bleve.NewConjunctionQuery(filters...)
	}

	a.mu.RLock()
	defer a.mu.RUnlock()
	// Request every candidate, not Bleve's own top K. Only the shared verifier
	// may choose or order hits; neither BM25 nor candidate order can hide one.
	req := bleve.NewSearchRequestOptions(cq, len(a.docs), 0, false)
	req.Score = bleve.ScoreNone
	result, err := a.index.Search(req)
	if err != nil {
		return namesearch.Result{}, err
	}
	if uint64(len(result.Hits)) != result.Total {
		return namesearch.Result{}, fmt.Errorf("Bleve returned %d of %d candidates", len(result.Hits), result.Total)
	}
	return namesearch.SelectAnalyzed(q, func(yield func(namesearch.CandidateDocument) bool) {
		for _, hit := range result.Hits {
			if !yield(a.docs[hit.ID]) {
				return
			}
		}
	}), nil
}

func term(field, value string) query.Query {
	q := bleve.NewTermQuery(value)
	q.SetField(field)
	return q
}

func fuzzy(field, value string) query.Query {
	q := bleve.NewFuzzyQuery(value)
	q.SetField(field)
	q.SetFuzziness(1)
	return q
}

func candidates(literal string, terms []string, editable uint32) query.Query {
	// A literal match (exact, prefix, or substring) must have each sampled
	// gram. Spacing and separators stay intact. False positives are verified.
	runes := []rune(literal)
	w := min(3, len(runes))
	grams := []query.Query{term(gramField, string(runes[:w]))}
	if end := len(runes) - w; end > 0 {
		grams = append(grams, term(gramField, string(runes[end:])))
		if mid := end / 2; mid > 0 {
			grams = append(grams, term(gramField, string(runes[mid:mid+w])))
		}
	}
	literalMatches := bleve.NewConjunctionQuery(grams...)
	if len(terms) == 0 {
		return literalMatches
	}

	// Exact terms and a final prefix cover both phrase and all-token matches.
	// For each editable term, require all others exactly and use Scorch's fuzzy
	// dictionary lookup. The final ranker checks adjacency and the edit itself.
	required := make([]query.Query, len(terms))
	for i, token := range terms {
		required[i] = term(termField, token)
	}
	last := len(required) - 1
	prefix := bleve.NewPrefixQuery(terms[last])
	prefix.SetField(termField)
	clauses := make([]query.Query, len(required))
	copy(clauses, required)
	clauses[last] = prefix
	variants := []query.Query{literalMatches, bleve.NewConjunctionQuery(clauses...)}
	for i, token := range terms {
		if editable&(1<<i) == 0 {
			continue
		}
		clauses := make([]query.Query, len(required))
		copy(clauses, required)
		clauses[i] = fuzzy(termField, token)
		variants = append(variants, bleve.NewConjunctionQuery(clauses...))
	}
	if len(terms) == 1 && literal == terms[0] && editable != 0 {
		variants = append(variants, fuzzy(literalField, literal))
	}
	return bleve.NewDisjunctionQuery(variants...)
}
