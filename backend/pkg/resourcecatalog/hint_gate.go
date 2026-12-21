package resourcecatalog

import (
	"regexp"
	"slices"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The hint gate is the outer rule of hint privacy. Hints are a nicety and a
// leaked secret default is not, so a document serves Default and Examples for
// no field at all when any schema in it carries a sensitivity signal, or when
// it uses a keyword that can attach a schema to a location in a way the scope
// (navigate.go) does not model exactly. Inside a document that passes, the
// scope of each pointer decides. The gate walks the decoded document
// generically, every object that is a schema or might be one, and does not
// depend on the scope. The other annotations are not hints and are kept.

// unmodelledKeyword says that a keyword attaches a schema to a location that
// the scope does not model.
func unmodelledKeyword(key string) bool {
	switch key {
	case "if", "then", "else", "not", "contains", "propertyNames", keywordDependent,
		"unevaluatedProperties", "unevaluatedItems", "additionalItems", "$dynamicRef", "$recursiveRef":
		return true
	}
	return false
}

// nameMap says that a keyword's value maps names to schemas.
func nameMap(key string) bool {
	switch key {
	case keywordProperties, patternProperties, keywordDefs, keywordDefinitions, keywordDependent, "dependencies":
		return true
	}
	return false
}

// withholdsHints says that no field of the document serves a hint. tree is
// the decoded document and n has scanned it, so its locations are known.
func (n *normalizer) withholdsHints(tree any) bool {
	return n.gateValue(tree, true, true)
}

// unmodelledScope says that a schema of the document uses a keyword the scope does not model: the privacy of no pointer of it is known. A
// sensitivity signal alone does not close it; the scope reads signals.
func (n *normalizer) unmodelledScope(tree any) bool {
	return n.gateValue(tree, true, false)
}

// gateValue reads a value that is a schema or might be one: an object is read
// as a schema and an array as a list of them. root marks the document root.
// signals says that a sensitivity signal closes the gate too.
func (n *normalizer) gateValue(value any, root, signals bool) bool {
	switch v := value.(type) {
	case []any:
		return slices.ContainsFunc(v, func(item any) bool { return n.gateValue(item, false, signals) })
	case map[string]any:
		return n.gateSchema(v, root, signals)
	}
	return false
}

func (n *normalizer) gateSchema(m map[string]any, root, signals bool) bool {
	if (signals && sensitiveSignal(m)) || n.unmodelled(m, root) {
		return true
	}
	for key, value := range m {
		switch names, isMap := value.(map[string]any); {
		case key == "enum" || key == "const":
			// data, never a schema
		case nameMap(key) && isMap:
			for _, schema := range names {
				if n.gateValue(schema, false, signals) {
					return true
				}
			}
		case n.gateValue(value, false, signals):
			return true
		}
	}
	return false
}

// sensitiveSignal says that a schema marks its values sensitive.
func sensitiveSignal(m map[string]any) bool {
	format, _ := m["format"].(string)
	return m["writeOnly"] == true || m["x-sensitive"] == true || sensitiveFormat(format)
}

// unmodelled says that a schema uses a keyword the scope does not model
// exactly.
func (n *normalizer) unmodelled(m map[string]any, root bool) bool {
	for key := range m {
		if unmodelledKeyword(key) {
			return true
		}
	}
	if m["x-kubernetes-preserve-unknown-fields"] == true || m["x-kubernetes-embedded-resource"] == true {
		return true
	}
	if _, tuple := m["items"].([]any); tuple {
		return true
	}
	if _, ok := m["prefixItems"]; ok && n.rules.dialect != resourcev2.DialectJSONSchema202012 {
		return true
	}
	if _, ok := m["$id"]; ok && !root {
		return true
	}
	return n.unmodelledDependencies(m["dependencies"]) || n.unmodelledPatterns(m[patternProperties]) || n.unresolvedRef(m["$ref"])
}

// unmodelledDependencies says that dependencies holds a schema, not only
// lists of names.
func (n *normalizer) unmodelledDependencies(value any) bool {
	entries, _ := value.(map[string]any)
	for _, entry := range entries {
		if _, schema := entry.(map[string]any); schema {
			return true
		}
	}
	return false
}

// unmodelledPatterns says that a patternProperties keyword holds a pattern
// the scope does not match: any pattern of a dialect whose schemas ignore the
// keyword, or one the regular expression engine refuses.
func (n *normalizer) unmodelledPatterns(value any) bool {
	if value == nil {
		return false
	}
	entries, isMap := value.(map[string]any)
	if !isMap || n.rules.openAPI {
		return true
	}
	for pattern := range entries {
		if _, err := regexp.Compile(pattern); err != nil {
			return true
		}
	}
	return false
}

// unresolvedRef says that a $ref is one the normalizer does not resolve to a
// schema of the document.
func (n *normalizer) unresolvedRef(value any) bool {
	if value == nil {
		return false
	}
	ref, isString := value.(string)
	if !isString {
		return true
	}
	pointer, local := fragmentPointer(ref)
	if !local {
		return true
	}
	_, scanned := n.locations[pointer]
	return !scanned
}
