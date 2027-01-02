package graphquery

// LinkMode says which of the links that keys make a read that follows links crosses. Keys link resources that no relationship of a plugin names to each other: a resource that refers to a value
// is linked to the resources that hold it, and two resources that hold one identity are one thing seen from two places (see [Via]).
type LinkMode string

// The modes of a read that follows links. They are declared together, in one block of one file.
const (
	// LinksStrong follows the links that are sure: the identity that one thing holds. It is the mode of a request that names none.
	LinksStrong LinkMode = "strong"
	// LinksOff follows none: the read crosses the edges that resources declare and nothing more.
	LinksOff LinkMode = "off"
	// LinksAll follows the weak links as well, which are evidence and not proof (a shared address): each is marked weak, and a view says "probably". A person turns it on.
	LinksAll LinkMode = "all"
)

// Valid reports whether the text is a mode a request may name: the empty text is the default, [LinksStrong].
func (m LinkMode) Valid() bool {
	return m == "" || m == LinksStrong || m == LinksOff || m == LinksAll
}

// Stub is what a window is told of a resource that a link reaches and that the caller may not read: the plugin that serves it and its type, and nothing else. It holds no name, no
// address, no value of a key and no count of what lies behind it. A node that has one stands for no resource of the caller's.
type Stub struct {
	Plugin string `json:"plugin"`
	Type   string `json:"type"`
}

// ViaKey is the second key that a link made by a rule of a pair rests on, beside the one its [Via] names first.
type ViaKey struct {
	Kind string `json:"kind"`
	// Value is the value, and empty when the kind is one whose values a window is never told.
	Value string `json:"value"`
}

// LinkCut counts the resources that a rule would have linked and that the read left out, because the history joins one reference to at most [graphhistory.MaxLinksPerReference] holders: the
// ones left out are counted once each, and only among the resources the caller may read.
type LinkCut struct {
	Rule  string `json:"rule"`
	Count int    `json:"count"`
}

// IndexState says how much the host's live key index knows of one type of one connection: the word a window chooses its sentence from.
type IndexState string

// The states of a type in the live key index. They are declared together, in one block of one file.
const (
	// IndexCold means a list of the type has not landed yet: its links are not known yet, which is not that it has none.
	IndexCold IndexState = "cold"
	// IndexListing means a list of the type is under way: what an earlier list left is held.
	IndexListing IndexState = "listing"
	// IndexIndexed means a list ended, at the time ListedAt says, and the type is as that list said, and as the updates that followed it.
	IndexIndexed IndexState = "indexed"
	// IndexFailed means the last list failed, or did not read all of the type: what is held is the last that was seen, and may not be all.
	IndexFailed IndexState = "failed"
)

// Indexing is a type of a connection whose keys the live index does not know as of now: it is cold, being listed, failed, listed in part, or it is polled and so current only as of ListedAt. It
// is told for the types and connections that the caller may read, and for no other.
type Indexing struct {
	Plugin     string     `json:"plugin"`
	Connection string     `json:"connection"`
	Type       string     `json:"type"`
	State      IndexState `json:"state"`
	// Polled says that the type has no source of updates: it is current as of ListedAt and no later, until it is listed again.
	Polled bool `json:"polled,omitempty"`
	// Stale says that the type is polled and was last listed longer ago than the host lets a read trust it.
	Stale bool `json:"stale,omitempty"`
	// ListedAt is when the last list that ended was made, and empty while none has.
	ListedAt Instant `json:"listedAt,omitempty"`
	// Dropped counts resources left out for want of room, when the caller's share can be verified.
	Dropped int `json:"dropped,omitempty"`
}

// Listed names the types of a connection of which the live index holds every resource that bears a key: each was listed whole, in every scope, and lately enough for a read to trust it, and the caller may
// read all of it. The list is sorted.
type Listed struct {
	Plugin     string   `json:"plugin"`
	Connection string   `json:"connection"`
	Types      []string `json:"types"`
}

// KeysLeft says that values of a kind were left out of the keys of the resources of a connection, and why: it carries no part of a value. The reasons are the words the host's extraction
// gives: the value did not normalize ("unresolved"), the path read something that is not text ("notText"), the value was too long ("tooLong"), the resource held more keys than the history
// takes ("overCap"), the kind is sensitive and the host has no key to hash it with ("withheld"), or the body of the resource was not held whole ("unread").
type KeysLeft struct {
	Plugin     string `json:"plugin"`
	Connection string `json:"connection"`
	Kind       string `json:"kind"`
	Reason     string `json:"reason"`
	Count      int    `json:"count"`
}

// Dangling counts the references of a rule that match no holder: a resource that refers to a value that nothing the caller may read holds. A reference is counted, never named.
type Dangling struct {
	Kind  string `json:"kind"`
	Rule  string `json:"rule"`
	Count int    `json:"count"`
}

// LeftOut is a type of a connection that the caller may read and the history does not record: its resources exist only as the connection shows them now, so a read of another instant
// left their links out. It names no resource.
type LeftOut struct {
	Plugin     string `json:"plugin"`
	Connection string `json:"connection"`
	Type       string `json:"type"`
}

// KeyReasonKind says what an explanation that follows links found of the keys of two resources, or why no key links them: the word a window chooses its sentence from.
type KeyReasonKind string

// The reasons of an explanation that follows links. They are declared together, in one block of one file.
const (
	// KeyReasonMatched means a rule joined the two by a key: Kind, Rule and Strength say which, and Value says the value that both hold, when the host may tell it.
	KeyReasonMatched KeyReasonKind = "matched"
	// KeyReasonNoKey means the resource at End holds no key that a rule joins.
	KeyReasonNoKey KeyReasonKind = "noKey"
	// KeyReasonNoMatch means that no reference of one holds a value that the other holds. Kind is the kind of a reference of End that the other does not hold, when there is one.
	KeyReasonNoMatch KeyReasonKind = "noMatch"
	// KeyReasonNoRule means the two hold a value of Kind and that no rule in force joins it in the mode of the read.
	KeyReasonNoRule KeyReasonKind = "noRule"
	// KeyReasonCold means the live key index does not know the keys of the type of the resource at End as of now: a link of them may exist, which is not that it has none.
	KeyReasonCold KeyReasonKind = "cold"
)

// KeyEnd says which of the two resources of an explanation a reason is about.
type KeyEnd string

// The two resources of an explanation. They are declared together, in one block of one file.
const (
	// KeyEndFrom is the first of the two resources of the request.
	KeyEndFrom KeyEnd = "from"
	// KeyEndTo is the second.
	KeyEndTo KeyEnd = "to"
)

// KeyReason is one thing that the keys say of two resources that an explanation follows links between. It names no resource and holds no value that a window may not be told: a value of a
// kind that the host stores as a hash is never told, and no reason says anything of a resource that the caller may not read.
type KeyReason struct {
	Reason KeyReasonKind `json:"reason"`
	// End is the resource that the reason is about, left out when it is about both.
	End KeyEnd `json:"end,omitempty"`
	// Kind is the kind of the key the reason is about, left out when it is about none.
	Kind string `json:"kind,omitempty"`
	// Rule and Strength are the rule that joined the two and how sure it is, for a reason that they were matched.
	Rule     string `json:"rule,omitempty"`
	Strength string `json:"strength,omitempty"`
	// Value is the value that the two hold, for a match of a kind whose values a window may be told.
	Value string `json:"value,omitempty"`
}
