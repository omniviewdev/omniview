package graphhistory

import (
	"bytes"
	"encoding/json"
	"unicode/utf8"
)

// The host reads the envelope of a statement with a parser that matches the name of a member without regard to case, and the
// window reads it with one that matches exactly: an object that names a member twice, or in two spellings, can mean one thing to the
// host, which checks it against the allow list, and another to the window, which draws it. An envelope whose objects, those the host
// reads, name a member more than once or in two spellings is refused, so that what the host checked is what the window draws.
//
// The envelope is read once, in the order it is written, and none of it is copied: the scan keeps no more of a member than its name,
// and only for as long as the object it belongs to is open. A member is read as one of the host's when its name, spelt exactly, is one
// the host reads (see [exactRole.route]); every other member is skipped, and every byte of it is held to the grammar of JSON all the same, so
// that an envelope the scan lets pass is one that encoding/json reads, and the host decodes it next. The first rule that is broken, as the
// envelope is written, is the one that is told.

// maxEnvelopeDepth is how deep a document may nest for encoding/json to read it, which the host does next: a deeper one is refused here as it is there.
const maxEnvelopeDepth = 10_000

// exactNamesInline is how many member names the scan holds without allocating: the most that the objects of an envelope have between them at once.
const exactNamesInline = 32

// hexDigitsOfEscape is how many hexadecimal digits follow \u in a JSON string.
const hexDigitsOfEscape = 4

// exactRole is what an object of the envelope is to the host, which says which of its members the host reads.
type exactRole uint8

const (
	// roleEnvelope is the envelope itself: the host reads its columns, its graph and its meta.
	roleEnvelope exactRole = iota
	// roleGraph is the graph: the host reads its nodes and its edges.
	roleGraph
	// roleMeta is the meta: the host reads the populations it says were not observed.
	roleMeta
	// roleResource is a node or an edge: the host reads the names of its instants and its references.
	roleResource
	// rolePlain is an object of which the host reads the names of the members alone: a column, a reference, a via, a population that was not observed.
	rolePlain
)

// exactChild is what the host reads of a member of an object, by the name the member has.
type exactChild uint8

const (
	// childNone is a member that the host does not read.
	childNone exactChild = iota
	// childPlain is an object, or null, that is read for the names of its members.
	childPlain
	// childPlainList is a list, or null, of objects that are read for the names of their members.
	childPlainList
	// childGraph is the graph, or null.
	childGraph
	// childMeta is the meta, or null.
	childMeta
	// childResourceList is a list, or null, of nodes or edges.
	childResourceList
)

// route says what the host reads of a member of an object of the role, by the name of the member, spelt exactly: the lookups of the host are exact, and a name in
// another case is the business of the rule about two spellings alone.
func (r exactRole) route(name []byte) exactChild {
	switch r {
	case roleEnvelope:
		switch string(name) {
		case "columns":
			return childPlainList
		case "graph":
			return childGraph
		case "meta":
			return childMeta
		}
	case roleGraph:
		if string(name) == "nodes" || string(name) == "edges" {
			return childResourceList
		}
	case roleMeta:
		if string(name) == "unobserved" {
			return childPlainList
		}
	case roleResource:
		switch string(name) {
		case "ref", "src_ref", "dst_ref", "via":
			return childPlain
		}
	case rolePlain:
	}
	return childNone
}

// The refusals of the scan, each in the words of the rule it breaks. A fault of the syntax of the envelope is told as the envelope not being the object it is
// described as, which is what the decoding that follows says of it.

func notAnObject() error {
	return answerBroken("the envelope is not the JSON object this package describes")
}

func notAList() error {
	return answerBroken("the envelope holds a member that is not the list this package describes")
}

func namedTwice() error {
	return answerBroken("an object of the envelope names a member twice, or in two spellings")
}

func misspeltInstant() error {
	return answerBroken("a node or a relationship spells the name of one of its instants in another way than the seam writes it")
}

// exactEnvelope refuses an envelope that names a member of an object the host reads twice or in two spellings, and one that is not a JSON object.
func exactEnvelope(raw json.RawMessage) error {
	var storage [exactNamesInline]exactName
	scan := exactScan{src: raw, pos: 0, depth: 0, names: storage[:0]}
	scan.space()
	if err := scan.object(roleEnvelope); err != nil {
		return err
	}
	scan.space()
	if scan.pos != len(scan.src) {
		return notAnObject()
	}
	return nil
}

// exactName is the name of a member, as the host reads it: with its escapes undone. It is a slice of the envelope when it is spelt in ASCII without an escape, which
// nearly every name is, and its own text when it is not.
type exactName struct {
	text  []byte
	plain bool
}

// sameAs reports whether two names are one, without regard to case, as the host's parser reads them.
func (n exactName) sameAs(other exactName) bool {
	if n.plain && other.plain {
		return len(n.text) == len(other.text) && foldsASCII(n.text, other.text)
	}
	return bytes.EqualFold(n.text, other.text)
}

// foldsASCII reports whether two texts of one length, spelt in ASCII, are the same without regard to case.
func foldsASCII[T ~string | ~[]byte](a []byte, b T) bool {
	for i := range a {
		if different := a[i] ^ b[i]; different != 0 && (different != caseBit || !isASCIILetter(a[i])) {
			return false
		}
	}
	return true
}

// caseBit is the bit by which the capital and the small form of an ASCII letter differ.
const caseBit = 'a' - 'A'

func isASCIILetter(c byte) bool { return 'a' <= c|caseBit && c|caseBit <= 'z' }

// exactScan reads an envelope from its first byte to its last.
type exactScan struct {
	src   []byte
	pos   int
	depth int
	// names are the names of the members of the objects that are open, the innermost last. A member is compared with the ones before it in its own object.
	names []exactName
}

func (s *exactScan) space() {
	for s.pos < len(s.src) {
		switch s.src[s.pos] {
		case ' ', '\t', '\n', '\r':
			s.pos++
		default:
			return
		}
	}
}

// at returns the byte at the position, and zero past the end of the envelope, where no byte of JSON is.
func (s *exactScan) at() byte {
	if s.pos < len(s.src) {
		return s.src[s.pos]
	}
	return 0
}

// enter counts a level of nesting, and refuses one that is too deep.
func (s *exactScan) enter() error {
	if s.depth++; s.depth > maxEnvelopeDepth {
		return notAnObject()
	}
	return nil
}

// object reads the object at the position as the host reads an object of the role: no member is named twice, or in two spellings, and the members the host reads are
// of the kinds it reads them as.
func (s *exactScan) object(role exactRole) error {
	if s.at() != '{' {
		return notAnObject()
	}
	if err := s.enter(); err != nil {
		return err
	}
	s.pos++
	base := len(s.names)
	s.space()
	if s.at() == '}' {
		s.pos++
		s.depth--
		return nil
	}
	for {
		if err := s.member(role, base); err != nil {
			return err
		}
		s.space()
		next := s.at()
		s.pos++
		if next == '}' {
			break
		}
		if next != ',' {
			return notAnObject()
		}
		s.space()
	}
	s.names = s.names[:base]
	s.depth--
	return nil
}

// member reads a name, the colon and the value of one member of an object of the role. base is where the names of this object begin in the names that are open.
func (s *exactScan) member(role exactRole, base int) error {
	name, err := s.name()
	if err != nil {
		return err
	}
	for _, earlier := range s.names[base:] {
		if name.sameAs(earlier) {
			return namedTwice()
		}
	}
	if role == roleResource && misspeltTimeName(name.text) {
		return misspeltInstant()
	}
	s.names = append(s.names, name)
	s.space()
	if s.at() != ':' {
		return notAnObject()
	}
	s.pos++
	s.space()
	switch role.route(name.text) {
	case childNone:
		return s.value()
	case childPlain:
		return s.inspect(rolePlain)
	case childPlainList:
		return s.list(rolePlain)
	case childGraph:
		return s.inspect(roleGraph)
	case childMeta:
		return s.inspect(roleMeta)
	case childResourceList:
		return s.list(roleResource)
	}
	return s.value()
}

// inspect reads a member that is an object of the role, or null, which is an absent member.
func (s *exactScan) inspect(role exactRole) error {
	if s.at() == 'n' {
		return s.literal("null")
	}
	return s.object(role)
}

// list reads a member that is a list of objects of the role, or null, which is an absent list. A value that is no list is refused once it is known to be a value; an
// element that is no object, null included, is refused.
func (s *exactScan) list(item exactRole) error {
	switch s.at() {
	case 'n':
		return s.literal("null")
	case '[':
	default:
		if err := s.value(); err != nil {
			return err
		}
		return notAList()
	}
	if err := s.enter(); err != nil {
		return err
	}
	s.pos++
	s.space()
	if s.at() == ']' {
		s.pos++
		s.depth--
		return nil
	}
	for {
		if err := s.object(item); err != nil {
			return err
		}
		s.space()
		next := s.at()
		s.pos++
		if next == ']' {
			break
		}
		if next != ',' {
			return notAnObject()
		}
		s.space()
	}
	s.depth--
	return nil
}

// name reads the name of a member: a JSON string. It is the text of the string with its escapes undone, as the host reads it.
func (s *exactScan) name() (exactName, error) {
	opening := s.pos
	text, plain, err := s.str()
	if err != nil {
		return exactName{text: nil, plain: false}, err
	}
	if plain {
		return exactName{text: text, plain: true}, nil
	}
	var decoded string
	if err = json.Unmarshal(s.src[opening:s.pos], &decoded); err != nil {
		return exactName{text: nil, plain: false}, notAnObject()
	}
	return exactName{text: []byte(decoded), plain: false}, nil
}

// str reads the JSON string at the position, and returns what lies between its quotes and whether that is ASCII with no escape in it.
func (s *exactScan) str() ([]byte, bool, error) {
	if s.at() != '"' {
		return nil, false, notAnObject()
	}
	start := s.pos + 1
	plain := true
	for i := start; i < len(s.src); i++ {
		c := s.src[i]
		switch {
		case ' ' <= c && c < utf8.RuneSelf && c != '"' && c != '\\':
		case c == '"':
			s.pos = i + 1
			return s.src[start:i], plain, nil
		case c == '\\':
			plain = false
			n, ok := escapeLength(s.src[i+1:])
			if !ok {
				return nil, false, notAnObject()
			}
			i += n
		case c >= utf8.RuneSelf:
			plain = false
		default:
			return nil, false, notAnObject()
		}
	}
	return nil, false, notAnObject()
}

// escapeLength says how long the escape is that follows a backslash, in bytes, and whether it is one JSON writes.
func escapeLength(after []byte) (int, bool) {
	if len(after) == 0 {
		return 0, false
	}
	switch after[0] {
	case '"', '\\', '/', 'b', 'f', 'n', 'r', 't':
		return 1, true
	case 'u':
		if len(after) <= hexDigitsOfEscape {
			return 0, false
		}
		for _, digit := range after[1 : 1+hexDigitsOfEscape] {
			if !isHexDigit(digit) {
				return 0, false
			}
		}
		return 1 + hexDigitsOfEscape, true
	}
	return 0, false
}

func isHexDigit(c byte) bool {
	return '0' <= c && c <= '9' || 'a' <= c|caseBit && c|caseBit <= 'f'
}

// value skips the JSON value at the position, and holds it to the grammar of JSON.
func (s *exactScan) value() error {
	c := s.at()
	switch {
	case c == '"':
		_, _, err := s.str()
		return err
	case c == '{':
		return s.skipObject()
	case c == '[':
		return s.skipArray()
	case c == '-' || '0' <= c && c <= '9':
		return s.number()
	case c == 't':
		return s.literal("true")
	case c == 'f':
		return s.literal("false")
	case c == 'n':
		return s.literal("null")
	}
	return notAnObject()
}

func (s *exactScan) skipObject() error {
	if err := s.enter(); err != nil {
		return err
	}
	s.pos++
	s.space()
	if s.at() == '}' {
		s.pos++
		s.depth--
		return nil
	}
	for {
		if _, _, err := s.str(); err != nil {
			return err
		}
		s.space()
		if s.at() != ':' {
			return notAnObject()
		}
		s.pos++
		s.space()
		if err := s.value(); err != nil {
			return err
		}
		s.space()
		next := s.at()
		s.pos++
		if next == '}' {
			break
		}
		if next != ',' {
			return notAnObject()
		}
		s.space()
	}
	s.depth--
	return nil
}

func (s *exactScan) skipArray() error {
	if err := s.enter(); err != nil {
		return err
	}
	s.pos++
	s.space()
	if s.at() == ']' {
		s.pos++
		s.depth--
		return nil
	}
	for {
		if err := s.value(); err != nil {
			return err
		}
		s.space()
		next := s.at()
		s.pos++
		if next == ']' {
			break
		}
		if next != ',' {
			return notAnObject()
		}
		s.space()
	}
	s.depth--
	return nil
}

// literal reads true, false or null.
func (s *exactScan) literal(word string) error {
	if len(s.src)-s.pos < len(word) || string(s.src[s.pos:s.pos+len(word)]) != word {
		return notAnObject()
	}
	s.pos += len(word)
	return nil
}

// number reads a number as JSON writes one: an integer part with no leading zero, and then a fraction and an exponent, each with a digit at least.
func (s *exactScan) number() error {
	if s.at() == '-' {
		s.pos++
	}
	switch c := s.at(); {
	case c == '0':
		s.pos++
	case '1' <= c && c <= '9':
		s.digits()
	default:
		return notAnObject()
	}
	if s.at() == '.' {
		s.pos++
		if !s.digits() {
			return notAnObject()
		}
	}
	if c := s.at(); c == 'e' || c == 'E' {
		s.pos++
		if c = s.at(); c == '+' || c == '-' {
			s.pos++
		}
		if !s.digits() {
			return notAnObject()
		}
	}
	return nil
}

// digits skips a run of decimal digits, and reports whether there was one.
func (s *exactScan) digits() bool {
	start := s.pos
	for s.pos < len(s.src) && '0' <= s.src[s.pos] && s.src[s.pos] <= '9' {
		s.pos++
	}
	return s.pos > start
}
