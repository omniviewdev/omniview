package graphhistory

import (
	"fmt"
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
	// MaxKeyKinds is the most kinds of key that one read of the key changes names.
	MaxKeyKinds = 64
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

// KeyLinkRule says when keys link resources, and what the link is. The history joins the keys of its resources when it reads, and never
// writes a link: a link exists while the keys that make it do, so a resource that is listed again, a key that goes and a rule that is replaced
// need no repair of anything the history holds. A link is only made by a rule, so a resource that refers to a value of a kind that no rule names
// is linked to nothing.
//
// This rule joins a reference to an identity: a resource that refers to a value of Kind under Relationship is linked to every resource that holds
// that value as a key of Kind, as a relationship that the referring resource holds is linked to its target. The link is of Relationship, its sense
// is Sense, it begins when the later of the two keys began and ends when the earlier of them ended, and a resource is never linked to itself.
type KeyLinkRule struct {
	// Name names the rule among the rules in force, and is the Rule of the [LinkVia] of every link it makes. At most MaxNameBytes bytes of valid
	// text.
	Name string `json:"name"`
	// Kind is the kind of key that the rule joins.
	Kind string `json:"kind"`
	// Relationship is the relationship of the link, and the relationship of the reference keys that the rule joins: a reference key of another
	// relationship is joined by the rule that names that one, or by none.
	Relationship string `json:"relationship"`
	// Sense is the sense of the link, as [Edge.Sense] says it of an edge: [SenseForward] when Relationship reads from the resource that refers to the
	// resource that holds the value, [SenseInverse] when it reads from the holder to the resource that refers ("owns", which the owned resource refers to),
	// and [SenseSymmetric] when it reads both ways. It is required.
	Sense Sense `json:"sense"`
	// Strength says how sure the links of the rule are.
	Strength KeyStrength `json:"strength"`
}

// Validate refuses a rule the history cannot use: no name, a name or a relationship that is not valid text, a kind that is not one a key can
// have, a relationship that holds a slash, a sense that is none of the three, or a strength that is none.
func (r KeyLinkRule) Validate() error {
	if r.Name == "" || !ValidText(r.Name) {
		return fmt.Errorf("%w: a rule needs a name that is text the history can hold", ErrInvalid)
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
	return nil
}

// ValidateKeyLinkRules refuses a set of rules that cannot be in force together: more than MaxKeyLinkRules, a rule that is not valid, two rules of
// one name, or two of one kind and relationship, which would make two links of one pair of resources and one reference. An empty set is valid: it
// leaves every key unlinked.
func ValidateKeyLinkRules(rules []KeyLinkRule) error {
	if len(rules) > MaxKeyLinkRules {
		return fmt.Errorf("%w: at most %d rules are in force", ErrInvalid, MaxKeyLinkRules)
	}
	names := make(map[string]struct{}, len(rules))
	joins := make(map[[2]string]struct{}, len(rules))
	for _, rule := range rules {
		if err := rule.Validate(); err != nil {
			return err
		}
		join := [2]string{rule.Kind, rule.Relationship}
		if _, repeated := names[rule.Name]; repeated {
			return fmt.Errorf("%w: two rules are named alike", ErrInvalid)
		}
		if _, repeated := joins[join]; repeated {
			return fmt.Errorf("%w: two rules join one kind under one relationship", ErrInvalid)
		}
		names[rule.Name], joins[join] = struct{}{}, struct{}{}
	}
	return nil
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
