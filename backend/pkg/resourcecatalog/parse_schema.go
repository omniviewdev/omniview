package resourcecatalog

import (
	"bytes"
	"encoding/json"
	"math"
	"strconv"
	"strings"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// rawValue is the compact JSON text of an annotation (a default or an
// example) that is within its bound. It is nil when the annotation is over its
// bound: the parser never builds a tree for one.
type rawValue []byte

// rawExamples are the first examples of a schema, each a rawValue.
type rawExamples []rawValue

// keyList is the list keys of a schema: within MaxListKeys names of at most
// MaxListKeyBytes each, or nil.
type keyList []string

// kindWord is a list type or a map type of at most maxKindWordBytes, or "".
type kindWord string

const maxKindWordBytes = 16

// maxAnnotationSourceBytes bounds the source text that the parser reads
// one annotation from, white space included. A larger span is skipped without
// being copied.
const maxAnnotationSourceBytes = 8 * MaxAnnotationValueBytes

// schemaContext says what the parser is reading, so that it treats a key named
// like an annotation as a keyword only inside a schema.
type schemaContext uint8

const (
	ctxOpaque     schemaContext = iota // data: an enum, a constant, an extension
	ctxSchema                          // a schema: its keys are keywords
	ctxSchemaMap                       // names mapped to schemas (properties, $defs)
	ctxSchemaList                      // an array of schemas (allOf, anyOf, oneOf)
	ctxEnvelope                        // an OpenAPI document
	ctxComponents                      // the components of an OpenAPI document
)

// Keywords the parser and the normalizer both name.
const (
	keywordProperties  = "properties"
	keywordDefs        = "$defs"
	keywordDefinitions = "definitions"
	keywordAllOf       = "allOf"
	keywordDependent   = "dependentSchemas"
	keywordDefault     = "default"
	keywordExample     = "example"
	keywordExamples    = "examples"
)

// childContext is the context of the value of key inside ctx.
func childContext(ctx schemaContext, key string) schemaContext {
	switch ctx {
	case ctxSchema:
		switch key {
		case keywordProperties, patternProperties, keywordDefs, keywordDefinitions, keywordDependent:
			return ctxSchemaMap
		case "items", "additionalProperties", "additionalItems", "not", "if", "then", "else", "contains",
			"propertyNames", "unevaluatedItems", "unevaluatedProperties":
			return ctxSchema
		case keywordAllOf, combinatorAnyOf, combinatorOneOf, "prefixItems":
			return ctxSchemaList
		}
	case ctxSchemaMap:
		return ctxSchema
	case ctxEnvelope:
		if key == "components" {
			return ctxComponents
		}
	case ctxComponents:
		if key == "schemas" {
			return ctxSchemaMap
		}
	case ctxOpaque, ctxSchemaList:
	}
	return ctxOpaque
}

// decodeSchemaDocument admits raw bytes with the SDK JSON checks and decodes
// them into the tree that normalization reads, like decodeDocument, with one
// difference: inside a schema, the values of default, example and examples
// become rawValue and rawExamples. An annotation over its bound is skipped
// over in the source and never decoded, so what an annotation costs does not
// grow with its size. Everything else, including every structural check, is
// unchanged: the document was validated whole before the parse.
func decodeSchemaDocument(raw []byte, openAPI bool) (any, error) {
	if err := resourcev2.ValidateJSON(raw); err != nil {
		return nil, err
	}
	return parseSchemaDocument(raw, openAPI)
}

// parseSchemaDocument builds the tree of a document that has been validated.
func parseSchemaDocument(raw []byte, openAPI bool) (any, error) {
	p := &schemaParser{raw: raw, pos: 0, built: 0}
	return p.document(openAPI)
}

func (p *schemaParser) document(openAPI bool) (any, error) {
	ctx := ctxSchema
	if openAPI {
		ctx = ctxEnvelope
	}
	tree, err := p.value(ctx)
	if err != nil {
		return nil, invalidf("schema document is not valid JSON")
	}
	if p.skipSpace(); p.pos != len(p.raw) {
		return nil, invalidf("schema document is not valid JSON")
	}
	return tree, nil
}

// schemaParser reads a document that ValidateJSON has accepted. It still
// fails on any byte it does not expect, and never reads past the input.
type schemaParser struct {
	raw []byte
	pos int
	// built counts the values of the tree. An annotation is read as text and
	// adds none, whatever its size.
	built int
}

var errUnexpectedJSON = invalidf("unexpected JSON")

func (p *schemaParser) skipSpace() {
	for p.pos < len(p.raw) {
		switch p.raw[p.pos] {
		case ' ', '\t', '\n', '\r':
			p.pos++
		default:
			return
		}
	}
}

// peek is the next byte after white space, or 0 at the end.
func (p *schemaParser) peek() byte {
	p.skipSpace()
	if p.pos >= len(p.raw) {
		return 0
	}
	return p.raw[p.pos]
}

func (p *schemaParser) value(ctx schemaContext) (any, error) {
	p.built++
	switch c := p.peek(); {
	case c == '{':
		return p.object(ctx)
	case c == '[':
		return p.array(ctx)
	case c == '"':
		return p.str()
	case c == 't':
		return true, p.literal("true")
	case c == 'f':
		return false, p.literal("false")
	case c == 'n':
		return nil, p.literal("null")
	case c == '-' || c >= '0' && c <= '9':
		start := p.pos
		if err := p.skipValue(); err != nil {
			return nil, err
		}
		return json.Number(p.raw[start:p.pos]), nil
	default:
		return nil, errUnexpectedJSON
	}
}

func (p *schemaParser) literal(word string) error {
	if !bytes.HasPrefix(p.raw[p.pos:], []byte(word)) {
		return errUnexpectedJSON
	}
	p.pos += len(word)
	return nil
}

func (p *schemaParser) object(ctx schemaContext) (any, error) {
	p.pos++ // {
	out := map[string]any{}
	if p.peek() == '}' {
		p.pos++
		return out, nil
	}
	for {
		key, err := p.str()
		if err != nil {
			return nil, err
		}
		if _, dup := out[key]; dup {
			return nil, errUnexpectedJSON
		}
		if p.peek() != ':' {
			return nil, errUnexpectedJSON
		}
		p.pos++
		var v any
		switch {
		case ctx == ctxSchema && (key == "default" || key == "example"):
			v, err = p.annotation()
		case ctx == ctxSchema && key == "examples":
			v, err = p.examples()
		case ctx == ctxSchema && key == "x-kubernetes-list-map-keys":
			v, err = p.keys()
		case ctx == ctxSchema && (key == "x-kubernetes-list-type" || key == "x-kubernetes-map-type"):
			v, err = p.kind()
		default:
			v, err = p.value(childContext(ctx, key))
		}
		if err != nil {
			return nil, err
		}
		out[key] = v
		switch p.peek() {
		case ',':
			p.pos++
			p.skipSpace()
		case '}':
			p.pos++
			return out, nil
		default:
			return nil, errUnexpectedJSON
		}
	}
}

func (p *schemaParser) array(ctx schemaContext) (any, error) {
	p.pos++ // [
	element := ctxOpaque
	if ctx == ctxSchemaList || ctx == ctxSchema {
		element = ctxSchema
	}
	out := []any{}
	if p.peek() == ']' {
		p.pos++
		return out, nil
	}
	for {
		v, err := p.value(element)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
		switch p.peek() {
		case ',':
			p.pos++
		case ']':
			p.pos++
			return out, nil
		default:
			return nil, errUnexpectedJSON
		}
	}
}

// str reads a string, which is a key or a value.
func (p *schemaParser) str() (string, error) {
	if p.peek() != '"' {
		return "", errUnexpectedJSON
	}
	start := p.pos
	if err := p.skipString(); err != nil {
		return "", err
	}
	text := p.raw[start+1 : p.pos-1]
	if bytes.IndexByte(text, '\\') < 0 {
		return string(text), nil
	}
	var s string
	if err := json.Unmarshal(p.raw[start:p.pos], &s); err != nil {
		return "", errUnexpectedJSON
	}
	return s, nil
}

func (p *schemaParser) skipString() error {
	p.pos++ // the opening quote
	for p.pos < len(p.raw) {
		switch p.raw[p.pos] {
		case '\\':
			p.pos += 2
		case '"':
			p.pos++
			return nil
		default:
			p.pos++
		}
	}
	return errUnexpectedJSON
}

// skipValue moves past one value without building anything.
func (p *schemaParser) skipValue() error {
	switch p.peek() {
	case 0:
		return errUnexpectedJSON
	case '"':
		return p.skipString()
	case '{', '[':
		depth := 0
		for p.pos < len(p.raw) {
			switch p.raw[p.pos] {
			case '"':
				if err := p.skipString(); err != nil {
					return err
				}
				continue
			case '{', '[':
				depth++
			case '}', ']':
				if depth--; depth == 0 {
					p.pos++
					return nil
				}
			}
			p.pos++
		}
		return errUnexpectedJSON
	default:
		for p.pos < len(p.raw) {
			switch p.raw[p.pos] {
			case ',', '}', ']', ' ', '\t', '\n', '\r':
				return nil
			}
			p.pos++
		}
		return nil
	}
}

// annotation reads one default or example as compact text, or skips it when
// it is over its bound.
func (p *schemaParser) annotation() (any, error) {
	return p.annotationText()
}

func (p *schemaParser) annotationText() (rawValue, error) {
	p.skipSpace()
	start := p.pos
	if err := p.skipValue(); err != nil {
		return nil, err
	}
	return compactAnnotation(p.raw[start:p.pos]), nil
}

// compactAnnotation is the compact text of span, or nil when span is over the
// source bound, its text is over the value bound, or it holds a number that a
// JavaScript number does not hold (see numberHeld).
func compactAnnotation(span []byte) rawValue {
	if len(span) > maxAnnotationSourceBytes {
		return nil
	}
	var compact bytes.Buffer
	compact.Grow(len(span))
	if err := json.Compact(&compact, span); err != nil || compact.Len() > MaxAnnotationValueBytes || !numbersHeld(compact.Bytes()) {
		return nil
	}
	return bytes.Clone(compact.Bytes())
}

// numbersHeld says that every number of a compact JSON value is held by a
// JavaScript number.
func numbersHeld(compact []byte) bool {
	for i := 0; i < len(compact); {
		switch c := compact[i]; {
		case c == '"':
			for i++; i < len(compact) && compact[i] != '"'; i++ {
				if compact[i] == '\\' {
					i++
				}
			}
			i++
		case c == '-' || c >= '0' && c <= '9':
			end := i + 1
			for end < len(compact) && strings.IndexByte("0123456789.eE+-", compact[end]) >= 0 {
				end++
			}
			if !numberHeld(compact[i:end]) {
				return false
			}
			i = end
		default:
			i++
		}
	}
	return true
}

const (
	// maxSafeInteger is Number.MAX_SAFE_INTEGER: beyond it, a JavaScript
	// number cannot tell one integer from the next.
	maxSafeInteger = 1<<53 - 1
	// doubleBits is the size of a JavaScript number.
	doubleBits = 64
	// saturatedExponent is where reading an exponent stops counting: no
	// double is that large or that small.
	saturatedExponent = 1 << 30
	decimalBase       = 10
)

// numberHeld says that JavaScript reads a JSON number as the value its text
// spells: the nearest double is finite, its shortest text spells the same
// decimal value, and the value is within Number.MAX_SAFE_INTEGER. Every
// double of a larger magnitude is an integer that is not safe. A hint that
// fails is dropped rather than shown rounded or as Infinity.
func numberHeld(text []byte) bool {
	f, err := strconv.ParseFloat(string(text), doubleBits)
	if err != nil || math.Abs(f) > maxSafeInteger {
		return false
	}
	var buf [32]byte
	return sameDecimal(text, strconv.AppendFloat(buf[:0], f, 'e', -1, doubleBits))
}

// sameDecimal says that two JSON number texts spell the same decimal value.
func sameDecimal(a, b []byte) bool {
	var bufA, bufB [64]byte
	x, y := decimalOf(a, bufA[:0]), decimalOf(b, bufB[:0])
	if len(x.digits) == 0 || len(y.digits) == 0 {
		return len(x.digits) == len(y.digits) // zero, whatever its sign
	}
	return x.negative == y.negative && x.exponent == y.exponent && bytes.Equal(x.digits, y.digits)
}

// decimal is a number reduced to its sign, its significant digits and the
// power of ten of the last one; zero has no digits.
type decimal struct {
	negative bool
	digits   []byte
	exponent int
}

// decimalOf reduces a JSON number text to a decimal, appending its digits to
// digits.
func decimalOf(text, digits []byte) decimal {
	d := decimal{negative: len(text) > 0 && text[0] == '-', digits: digits, exponent: 0}
	i := 0
	if d.negative {
		i = 1
	}
	fraction := 0
	for inFraction := false; i < len(text) && text[i] != 'e' && text[i] != 'E'; i++ {
		c := text[i]
		if c == '.' {
			inFraction = true
			continue
		}
		if inFraction {
			fraction++
		}
		if c != '0' || len(d.digits) > 0 { // a leading zero is not significant
			d.digits = append(d.digits, c)
		}
	}
	d.exponent = exponentOf(text[i:]) - fraction
	for len(d.digits) > 0 && d.digits[len(d.digits)-1] == '0' {
		d.digits = d.digits[:len(d.digits)-1]
		d.exponent++
	}
	return d
}

// exponentOf reads the exponent part of a number text ("e-12", or nothing).
func exponentOf(text []byte) int {
	if len(text) == 0 {
		return 0
	}
	text = text[1:] // e or E
	sign := 1
	if len(text) > 0 && (text[0] == '-' || text[0] == '+') {
		if text[0] == '-' {
			sign = -1
		}
		text = text[1:]
	}
	exponent := 0
	for _, c := range text {
		if exponent < saturatedExponent {
			exponent = exponent*decimalBase + int(c-'0')
		}
	}
	return sign * exponent
}

// keys reads list keys, and skips what is not a list of at most MaxListKeys
// names of 1 to MaxListKeyBytes bytes.
func (p *schemaParser) keys() (any, error) {
	if p.peek() != '[' {
		return keyList(nil), p.skipValue()
	}
	p.pos++
	if p.peek() == ']' {
		p.pos++
		return keyList(nil), nil
	}
	var out keyList
	valid := true
	for i := 0; ; i++ {
		if valid && i < MaxListKeys && p.peek() == '"' {
			name, ok, err := p.key()
			if err != nil {
				return nil, err
			}
			valid = ok
			out = append(out, name)
		} else {
			valid = false
			if err := p.skipValue(); err != nil {
				return nil, err
			}
		}
		switch p.peek() {
		case ',':
			p.pos++
		case ']':
			p.pos++
			if !valid {
				return keyList(nil), nil
			}
			return out, nil
		default:
			return nil, errUnexpectedJSON
		}
	}
}

// key reads one list key. A string that cannot be a key is skipped, and ok
// says so.
func (p *schemaParser) key() (string, bool, error) {
	start := p.pos
	if err := p.skipString(); err != nil {
		return "", false, err
	}
	// An escape takes at most six source bytes to make one byte of the name.
	if inner := p.pos - start - jsonQuotes; inner == 0 || inner > maxEscapedByte*MaxListKeyBytes {
		return "", false, nil
	}
	p.pos = start
	name, err := p.str()
	return name, err == nil && name != "" && len(name) <= MaxListKeyBytes, err
}

// maxEscapedByte is the most source bytes one byte of a string can take.
const maxEscapedByte = 6

// jsonQuotes is the size of the quotes around a string.
const jsonQuotes = 2

// kind reads a list type or a map type: a string of at most maxKindWordBytes
// bytes once decoded, or nothing. The source of such a string may be escaped,
// so it is bounded by what escapes can take.
func (p *schemaParser) kind() (any, error) {
	start := p.peek()
	at := p.pos
	if err := p.skipValue(); err != nil {
		return nil, err
	}
	if start != '"' || p.pos-at > maxEscapedByte*maxKindWordBytes+jsonQuotes {
		return kindWord(""), nil
	}
	return readKindWord(p.raw[at:p.pos]), nil
}

// readKindWord is the string that span holds, or "" when it holds none or one
// over maxKindWordBytes.
func readKindWord(span []byte) kindWord {
	var word string
	if err := json.Unmarshal(span, &word); err != nil || len(word) > maxKindWordBytes {
		return ""
	}
	return kindWord(word)
}

// examples reads the first MaxAnnotationExamples examples and skips the rest.
// A value that is not an array has none.
func (p *schemaParser) examples() (any, error) {
	if p.peek() != '[' {
		return rawExamples(nil), p.skipValue()
	}
	p.pos++
	var out rawExamples
	if p.peek() == ']' {
		p.pos++
		return out, nil
	}
	for i := 0; ; i++ {
		if i < MaxAnnotationExamples {
			v, err := p.annotationText()
			if err != nil {
				return nil, err
			}
			out = append(out, v)
		} else if err := p.skipValue(); err != nil {
			return nil, err
		}
		switch p.peek() {
		case ',':
			p.pos++
		case ']':
			p.pos++
			return out, nil
		default:
			return nil, errUnexpectedJSON
		}
	}
}
