package graphhistory

import (
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"
)

// Bounds of the keys, and of the rules that join them.
const (
	// MaxKeys is the most keys one resource carries: the keys of an [Upsert], those it holds and those it refers to together.
	MaxKeys = 32
	// MaxKeyValueBytes is the longest value of a key, in bytes. It is longer than a name, for a value is an identifier such as an ARN.
	MaxKeyValueBytes = 2048
	// MaxKeyLinkRules is the most rules that are in force at once.
	MaxKeyLinkRules = 256
	// MaxKeyKinds is the most kinds of key that one read of the key changes names, and the most that a rule that joins holders compares them on.
	MaxKeyKinds = 64
	// MaxLinksPerReference is the most holders that one reference key joins in one read. A value that more resources hold links the first
	// MaxLinksPerReference of them in the order of their references, and the read says how many it left out: [LinkCut]. The reverse side is not capped: a
	// resource that holds a value is linked to every resource that refers to it, as far as the bounds of the read allow.
	MaxLinksPerReference = 8
	// MaxBeyondLinks is the most links to what lies outside the allow list that a read that asks for them returns: [BeyondLink].
	MaxBeyondLinks = MaxNeighbourhoodNodes
)

// Key is a value that a resource holds or refers to, and that another resource, of another plugin or in another environment, may hold or
// refer to as well: an ARN, the DNS name of a load balancer, a security group identifier. Keys are how two resources that no relationship of a
// plugin names are linked: the host sends the keys that a resource carries with the resource, and the history joins them, when it reads, into
// the links that the rules in force allow (see [KeyLinkRule]). A plugin never names another plugin, so the history is the one place where a
// value that a resource refers to meets the resource that holds it.
//
// A key is held, or it is referred to. A resource holds a key when the value identifies it ("this security group is sg-0abc"): an identity
// key. It refers to a key when the value names another thing ("this Ingress uses sg-0abc"): a reference key, which carries the relationship
// of the reference. A reference to a value that some resource holds links the two; a reference that nothing holds links nothing.
type Key struct {
	// Kind says what sort of value it is, as the host's table of kinds names it: "aws.arn", "aws.vpc.id". At most MaxNameBytes bytes of valid
	// text that does not begin with "@", which an implementation may keep for what it stores of a reference.
	Kind string `json:"kind"`
	// Value is the value, as the normalizer of its kind writes it, so that two spellings of one value are one. The history compares it byte
	// for byte and never reads it: a value that the host does not want in the history, because its kind is sensitive, is sent as a keyed hash
	// of it, and the history cannot tell. At most MaxKeyValueBytes bytes of valid text with no NUL byte.
	Value string `json:"value"`
	// Relationship, when it is not empty, says that the resource refers to the value under that relationship and does not hold it: a
	// reference key. The link that a reference makes has this relationship (see [KeyLinkRule.Relationship]). It holds no slash, so that an
	// implementation can keep a reference as one text with its kind. Empty says that the resource holds the value: an identity key.
	Relationship string `json:"relationship"`
}

// Refers reports whether the key is a reference to a value, and not a value that the resource holds.
func (k Key) Refers() bool { return k.Relationship != "" }

// Validate refuses a key the history cannot hold: no kind, a kind that begins with "@" or is not valid text, no value or one that is not valid
// text of at most MaxKeyValueBytes bytes, a relationship that is not valid text or holds a slash, or a kind and a relationship that together
// are longer than a name can be.
func (k Key) Validate() error {
	if k.Kind == "" || !ValidText(k.Kind) || strings.HasPrefix(k.Kind, "@") {
		return fmt.Errorf("%w: a key needs a kind that is text the history can hold and does not begin with @", ErrInvalid)
	}
	if k.Value == "" || len(k.Value) > MaxKeyValueBytes || !utf8.ValidString(k.Value) || strings.ContainsRune(k.Value, 0) {
		return fmt.Errorf("%w: a key needs a value that is text of at most %d bytes with no NUL byte", ErrInvalid, MaxKeyValueBytes)
	}
	if !ValidText(k.Relationship) || strings.Contains(k.Relationship, "/") {
		return fmt.Errorf("%w: the relationship of a reference is text the history can hold and holds no slash", ErrInvalid)
	}
	if k.Refers() && len(k.Relationship)+len(k.Kind)+len("@/") > MaxNameBytes {
		return fmt.Errorf("%w: the kind and the relationship of a reference together are at most %d bytes", ErrInvalid, MaxNameBytes-len("@/"))
	}
	return nil
}

// KeyStrength says how sure a link is that keys make. It is decided by the rule that makes the link, never by the history.
type KeyStrength string

// The strengths of a link.
const (
	// KeyStrong says that the keys join the two resources for certain: the value is an identifier that one thing holds.
	KeyStrong KeyStrength = "strong"
	// KeyWeak says that the keys are evidence and not proof, as a shared address is: a view says "probably", and a check that needs certainty
	// leaves the link out.
	KeyWeak KeyStrength = "weak"
)

// Valid reports whether the text is a strength.
func (s KeyStrength) Valid() bool { return s == KeyStrong || s == KeyWeak }

// KeyJoin says which keys a rule joins.
type KeyJoin string

// The joins of a rule.
const (
	// JoinReference joins a reference to the holders of the value it refers to.
	JoinReference KeyJoin = "reference"
	// JoinHolders joins two resources that hold the same value of an exclusive kind: one thing seen from two places.
	JoinHolders KeyJoin = "holders"
	// JoinPair joins two resources that hold the same value of each of two kinds, and only when both match.
	JoinPair KeyJoin = "pair"
)

// Valid reports whether the text is a join.
func (j KeyJoin) Valid() bool { return j == JoinReference || j == JoinHolders || j == JoinPair }

// KeyLinkRule says when keys link resources, and what the link is. The history joins the keys of its resources when it reads, and never
// writes a link: a link exists while the keys that make it do, so a resource that is listed again, a key that goes and a rule that is replaced
// need no repair of anything the history holds. A link is only made by a rule, so a resource that refers to a value of a kind that no rule names
// is linked to nothing, and a link is never made between a resource and itself. A link begins when the later of its keys began and ends when the
// earlier of them ended.
//
// A rule joins keys in one of three ways, which Join says:
//
//   - [JoinReference] joins a reference to an identity: a resource that refers to a value of Kind under Relationship is linked to every resource that
//     holds that value as a key of Kind, as a relationship that the referring resource holds is linked to its target. The link is of Relationship, it reads
//     in Sense, and the resource that refers holds it. A reference joins at most [MaxLinksPerReference] holders, and a read says how many more there were.
//   - [JoinHolders] joins two resources that hold the same value of Kind, which is an exclusive kind: one thing holds a value of it, so two resources
//     that hold the same value are that thing seen from two places ("same resource"). The link is of Relationship and reads both ways ([SenseSymmetric]), the
//     resource whose reference sorts first holds it, and it is returned once, never as two. When the two resources each hold a value of a kind that
//     Agree names, another exclusive kind, and share none, the link says that they disagree ([Link.Conflict]): neither is hidden. The history judges it
//     with the keys that the two held when the link began.
//   - [JoinPair] joins two resources that hold the same value of Kind and the same value of With, kinds that many resources hold a value of, so that neither
//     links them alone. The link is of Relationship and reads both ways, the resource whose reference sorts first holds it, it lasts while the four keys are held
//     together, and it says the second key in [LinkVia.With].
type KeyLinkRule struct {
	// Name names the rule among the rules in force, and is the Rule of the [LinkVia] of every link it makes. At most MaxNameBytes bytes of valid
	// text.
	Name string `json:"name"`
	// Join says which keys the rule joins. It is required.
	Join KeyJoin `json:"join"`
	// Kind is the kind of key that the rule joins: that of the references and of the holders of a rule of references, the exclusive kind of a rule of
	// holders, and the first kind of a pair.
	Kind string `json:"kind"`
	// With is the second kind of a pair, a kind other than Kind. It is required by a rule of a pair and empty for the others.
	With string `json:"with"`
	// Agree is, for a rule of holders, the other exclusive kinds that two holders of a value are compared on: see [KeyLinkRule]. At most MaxKeyKinds kinds, each
	// valid, none Kind and none twice. It is empty for the other rules.
	Agree []string `json:"agree"`
	// Relationship is the relationship of the link, and the relationship of the reference keys that a rule of references joins: a reference key of another
	// relationship is joined by the rule that names that one, or by none.
	Relationship string `json:"relationship"`
	// Sense is the sense of the link, as [Edge.Sense] says it of an edge: [SenseForward] when Relationship reads from the resource that refers to the
	// resource that holds the value, [SenseInverse] when it reads from the holder to the resource that refers ("owns", which the owned resource refers to),
	// and [SenseSymmetric] when it reads both ways. It is required, and is [SenseSymmetric] for a rule of holders and a rule of a pair.
	Sense Sense `json:"sense"`
	// Strength says how sure the links of the rule are.
	Strength KeyStrength `json:"strength"`
}

// Validate refuses a rule the history cannot use: no name, a name or a relationship that is not valid text, a join that is none of the three, a kind that is
// not one a key can have, a relationship that holds a slash, a sense that is none of the three, or a strength that is none; a rule of a pair with no second kind
// or with the first one again, a rule that joins holders or a pair and does not read both ways, a second kind or kinds to agree on that a rule of another
// join names, and kinds to agree on that are not valid, are more than MaxKeyKinds, repeat or name Kind.
func (r KeyLinkRule) Validate() error {
	if r.Name == "" || !ValidText(r.Name) {
		return fmt.Errorf("%w: a rule needs a name that is text the history can hold", ErrInvalid)
	}
	if !r.Join.Valid() {
		return fmt.Errorf("%w: a rule joins references, holders or a pair", ErrInvalid)
	}
	if r.Relationship == "" {
		return fmt.Errorf("%w: a rule needs the relationship of the links it makes", ErrInvalid)
	}
	if err := (Key{Kind: r.Kind, Value: "-", Relationship: r.Relationship}).Validate(); err != nil {
		return err
	}
	if !r.Sense.Valid() {
		return fmt.Errorf("%w: a rule says whether its links read forward, inverse or both ways", ErrInvalid)
	}
	if !r.Strength.Valid() {
		return fmt.Errorf("%w: a rule says whether its links are strong or weak", ErrInvalid)
	}
	return r.validateJoin()
}

// validateJoin refuses what a rule says that its join does not allow.
func (r KeyLinkRule) validateJoin() error {
	if r.Join != JoinReference && r.Sense != SenseSymmetric {
		return fmt.Errorf("%w: a rule that joins holders or a pair says that two resources are one thing, which reads both ways", ErrInvalid)
	}
	if r.Join == JoinPair {
		if err := (Key{Kind: r.With, Value: "-", Relationship: ""}).Validate(); err != nil || r.With == r.Kind {
			return fmt.Errorf("%w: a rule of a pair names a second kind, valid and not the first", ErrInvalid)
		}
	} else if r.With != "" {
		return fmt.Errorf("%w: only a rule of a pair names a second kind", ErrInvalid)
	}
	if r.Join != JoinHolders {
		if len(r.Agree) > 0 {
			return fmt.Errorf("%w: only a rule that joins holders names kinds to agree on", ErrInvalid)
		}
		return nil
	}
	if len(r.Agree) > MaxKeyKinds {
		return fmt.Errorf("%w: a rule compares holders on at most %d kinds", ErrInvalid, MaxKeyKinds)
	}
	for i, kind := range r.Agree {
		if err := (Key{Kind: kind, Value: "-", Relationship: ""}).Validate(); err != nil || kind == r.Kind || slices.Contains(r.Agree[:i], kind) {
			return fmt.Errorf("%w: a rule compares holders on kinds that are valid, other than its own and each once", ErrInvalid)
		}
	}
	return nil
}

// sameAs reports whether two rules are one rule.
func (r KeyLinkRule) sameAs(other KeyLinkRule) bool {
	return r.Name == other.Name && r.Join == other.Join && r.Kind == other.Kind && r.With == other.With && slices.Equal(r.Agree, other.Agree) &&
		r.Relationship == other.Relationship && r.Sense == other.Sense && r.Strength == other.Strength
}

// EqualKeyLinkRules reports whether two sets are the same set, in the same order: the test of a set that is the one in force, which changes nothing and is told to
// no one.
func EqualKeyLinkRules(a, b []KeyLinkRule) bool { return slices.EqualFunc(a, b, KeyLinkRule.sameAs) }

// ValidateKeyLinkRules refuses a set of rules that cannot be in force together: more than MaxKeyLinkRules, a rule that is not valid, two rules of
// one name, two that join the same thing (a kind and a relationship of references, a kind of holders, a pair of kinds in either order), which would make two
// links of one pair of resources, or a kind that a set makes both exclusive and shared: a kind that a rule of holders joins or compares on is one that one
// thing holds a value of, and the two kinds of a pair are kinds that many resources hold, so a rule of holders on a kind that a pair names is refused. An empty
// set is valid: it leaves every key unlinked.
func ValidateKeyLinkRules(rules []KeyLinkRule) error {
	if len(rules) > MaxKeyLinkRules {
		return fmt.Errorf("%w: at most %d rules are in force", ErrInvalid, MaxKeyLinkRules)
	}
	names := make(map[string]struct{}, len(rules))
	joins := make(map[[4]string]struct{}, len(rules))
	exclusive, shared := make(map[string]struct{}), make(map[string]struct{})
	for _, rule := range rules {
		if err := rule.Validate(); err != nil {
			return err
		}
		join := [4]string{string(rule.Join), rule.Kind, rule.Relationship, ""}
		switch rule.Join {
		case JoinHolders:
			join[2] = ""
			exclusive[rule.Kind] = struct{}{}
			for _, kind := range rule.Agree {
				exclusive[kind] = struct{}{}
			}
		case JoinPair:
			join[1], join[2] = min(rule.Kind, rule.With), max(rule.Kind, rule.With)
			shared[rule.Kind], shared[rule.With] = struct{}{}, struct{}{}
		case JoinReference:
		}
		if _, repeated := names[rule.Name]; repeated {
			return fmt.Errorf("%w: two rules are named alike", ErrInvalid)
		}
		if _, repeated := joins[join]; repeated {
			return fmt.Errorf("%w: two rules join one thing: a kind under one relationship, the holders of a kind, or a pair of kinds", ErrInvalid)
		}
		names[rule.Name], joins[join] = struct{}{}, struct{}{}
	}
	for kind := range exclusive {
		if _, both := shared[kind]; both {
			return fmt.Errorf("%w: a rule of holders joins or compares on a kind that a pair joins, which many resources hold a value of", ErrInvalid)
		}
	}
	return nil
}

// LinkKey is a key that a link rests on beside the one that its [LinkVia] names first: the second key of a rule of a pair.
type LinkKey struct {
	// Kind is the kind of the key.
	Kind string `json:"kind"`
	// Value is the value, as the keys carried it, and a keyed hash for a kind that the host treats as sensitive.
	Value string `json:"value"`
}

// LinkVia says why a link exists, when keys made it: the key kind and value that the two resources share, the rule that joined them and how sure
// it is. A link that a resource declared as an edge has none.
type LinkVia struct {
	// Kind is the kind of the key that joined the two resources.
	Kind string `json:"kind"`
	// Value is the value that they share, as the keys carried it: a keyed hash for a kind that the host treats as sensitive. The host decides
	// whether a window may be told it.
	Value string `json:"value"`
	// Rule is the name of the [KeyLinkRule] that made the link.
	Rule string `json:"rule"`
	// Strength is the strength of that rule.
	Strength KeyStrength `json:"strength"`
	// With is the second key that a link made by a rule of a pair rests on, the one the rule names in With. It is nil on every link that one key made.
	With *LinkKey `json:"with,omitempty"`
}

// LinkCut says that the cap on a reference held links back: the references of the resources that a read followed, joined by the rule named Rule, have Count more
// holders than [MaxLinksPerReference]. The read returns the first holders of each in the order of their references, so that the same read returns the same links, and
// a resource that the cap left out is not unknown: the caller that wants it reads the reverse side, from the holder, which no cap limits.
type LinkCut struct {
	// Rule is the name of the [KeyLinkRule] whose links were cut.
	Rule string `json:"rule"`
	// Count is how many holders were left out, over the references of the rule that the read followed.
	Count int `json:"count"`
}

// DanglingCount is how many references of a kind that a rule joins matched no holder: a resource refers to a value that no resource the caller may read holds. The
// value is never named, nor the resource that refers to it.
type DanglingCount struct {
	// Kind is the kind of the keys that no holder matched.
	Kind string `json:"kind"`
	// Count is how many references of the kind had no holder.
	Count int `json:"count"`
}

// BeyondLink is a link that keys made between a resource of a walk and a resource that the allow list leaves out, as a read that asks for them ([NeighbourhoodQuery.Beyond])
// tells it: the resource of the walk, how the two are related, what kind of key and which rule joined them, and the environment and the type of the far end, and nothing
// else. The host turns it into the mark of a resource that exists and that the caller may not read; the history names no resource of it and no value of its keys, nor the second
// key of a pair. A link to a resource that the list leaves out that a resource declared as an edge is never one.
type BeyondLink struct {
	// Near is the resource of the walk that the link joins.
	Near Ref `json:"near"`
	// Relationship and Sense are those of the link, as [Link] says them.
	Relationship string `json:"relationship"`
	Sense        Sense  `json:"sense"`
	// Outgoing is true when Near holds the link, as the resource that refers to the value of the far end, and false when the far end does and Near holds the value. A
	// link that reads both ways has no end to hold it, and is outgoing.
	Outgoing bool `json:"outgoing"`
	// Kind and Rule are those of the key and of the rule that joined the two, as [LinkVia] says them, and the value is never told. Strength is the strength of the rule, so
	// that a caller that leaves out weak links leaves this one out.
	Kind     string      `json:"kind"`
	Rule     string      `json:"rule"`
	Strength KeyStrength `json:"strength"`
	// Environment and Type are those of the far end.
	Environment Environment `json:"environment"`
	Type        string      `json:"type"`
}

// KeyChange is a key that began to be carried or stopped being carried by a resource. A key that a resource carries and then carries no more, or
// that is carried again later, is two changes of one key.
type KeyChange struct {
	// Kind is [ChangeAdded] or [ChangeRemoved]. A key is not modified: another value is another key.
	Kind ChangeKind `json:"kind"`
	// At is the instant the key began, or ended, as the history noticed it. AtGap says of it what [NodeChange.AtGap] says of the instant of a
	// change of a resource: a key is noticed with the resource that carries it, in the population of that resource.
	At    Instant `json:"at"`
	AtGap Instant `json:"atGap"`
	// Ref is the resource that carries the key.
	Ref Ref `json:"ref"`
	// Key is the key, with the relationship if it is a reference.
	Key Key `json:"key"`
	// Depth is the distance of the resource that carries the key, as [NodeChange.Depth] says it, and zero in a feed.
	Depth int `json:"depth"`
}
