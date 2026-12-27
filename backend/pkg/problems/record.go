package problems

import (
	"maps"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/omniviewdev/plugin-sdk/pkg/ident"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/severity"
)

// Source is one instance of one producer. What it publishes replaces what it published before and nothing else.
type Source struct {
	// Name is the producer: checks, connections, alerts, devtools or a window's.
	Name string
	// Plugin and Connection are set for a producer that has one instance for each connection, Window for a window's.
	Plugin, Connection, Window string
}

// Tie is what a source holds a snooze of a record to. An empty member is the severity, the sentence and the evidence.
type Tie struct {
	// Timed holds a snooze that has an end, Open one that has none, and Shown the yes to the question that was asked.
	Timed, Open, Shown string
}

// SubjectKind says what a record is about.
type SubjectKind string

const (
	SubjectNone       SubjectKind = ""
	SubjectPlugin     SubjectKind = "plugin"
	SubjectConnection SubjectKind = "connection"
	SubjectPage       SubjectKind = "page"
	SubjectResource   SubjectKind = "resource"
)

// Subject is what a record is about, and where its row goes.
type Subject struct {
	Kind SubjectKind
	// Plugin and Connection are of a plugin, a connection or a resource; for a resource they are its route.
	Plugin, Connection string
	// Page is a page of the host.
	Page string
	// Reference, AddressKey and Part are of a resource. Neither pointer's target is changed once published.
	Reference  *resourcev2.ResourceReference
	AddressKey string
	Part       *resourcev2.Part
}

// State is where a record stands.
type State string

const (
	StateOpen       State = "open"
	StateResolving  State = "resolving"
	StateSuppressed State = "suppressed"
	StateSnoozed    State = "snoozed"
)

// Record is one row of the list. It holds no evidence, fix, link or group, and it is never changed once published.
// Fixable says only that there is a fix to read elsewhere.
type Record struct {
	// Source and Key tell the record apart. A source sets Key; the registry sets Source.
	Source   Source
	Key      string
	Subject  Subject
	Severity severity.Severity
	Category string
	Class    string
	Label    string
	Title    string
	// SourceName and TargetName are what a person reads; TargetName is "" for a record about nothing in particular.
	SourceName, TargetName string
	// ConnectionName is the connection as a row names it, where the record is of one.
	ConnectionName string
	// TypeNames are the names of the subject's type as its descriptor has them: the display name, then short names. A
	// search finds their plurals too.
	TypeNames [3]string
	Labels    map[string]string
	// EvidenceDigest tells the evidence of the record apart from another, without holding any of it.
	EvidenceDigest string
	// Tie is what a snooze is held to, or nil for the severity, the sentence and the evidence. The list keeps none of
	// it.
	Tie                 *Tie
	FirstSeen, LastSeen time.Time
	Count               int
	State               State
	Stale, Unknown      bool
	Flapping            bool
	// Fixable says the check of a finding declares a fix that runs. What it offers is asked when the finding is opened.
	Fixable bool
	// Reason is a closed word of the host.
	Reason string
	// Unlisted is the connection that a record is of where its subject names none, because the host lists no such
	// connection now: whoever may not be told of that connection is not told of the record.
	Unlisted string
	// Quotes are the plugins besides its own whose words the record says, each set off by a space: whoever may not be
	// shown the words of one of them is shown none of the record's.
	Quotes string

	// The registry sets the fields below. Order sorts the list as bytes, and places a cursor in it. Words are the texts a
	// row shows, folded; Target the target's name folded, and ClassLower the class in lower case: a search allocates
	// nothing for a record.
	Order, Words, Target, ClassLower string
	// Group is shared by the records that a folded search shows as one row, and is empty for a record that is about
	// nothing with an owner.
	Group string
	// born is the revision that the record came into the list with, and freed the one that it stopped being put away
	// with, zero for one that was not. The links between records are the registry's: see [Registry.Link].
	born, freed uint64
	// thing is of a record that stands for a cause that is no record.
	thing bool
}

// ListedAfter says that the record came into the list after a revision.
func (r *Record) ListedAfter(revision uint64) bool { return r.born > revision }

// The bounds of a record. A longer text is cut. An id is never cut: a record whose key or whose ids are longer than they
// can be is left out and counted as lost. All of it together, the subject's data and the labels among it, is within
// maxRecordBytes, and one that cannot be is left out too.
const (
	maxKeyBytes        = 768
	maxTitleBytes      = 768
	maxNameBytes       = 128
	maxLabelBytes      = 128
	maxWordBytes       = 64
	maxIDBytes         = 256 // of a page, a window and a part
	maxReferenceBytes  = 1024
	maxLabels          = 8
	maxLabelNameBytes  = 128
	maxLabelValueBytes = 512
	maxRecordBytes     = 4096
)

// clip is the part of text that holds at most limit bytes and no half of a rune. The part is a copy, so that a short part
// of a long text keeps none of it.
func clip(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	for limit > 0 && !utf8.RuneStart(text[limit]) {
		limit--
	}
	return strings.Clone(text[:limit])
}

// fits says that every id of a source is within what it can be.
func (s Source) fits() bool {
	return len(s.Name) <= maxWordBytes && len(s.Plugin) <= ident.MaxPluginIDBytes &&
		len(s.Connection) <= ident.MaxConnectionIDBytes && len(s.Window) <= maxIDBytes
}

// identified says that every id of a record is within what it can be. A connection id near the SDK's maximum passes and
// still does not fit the record's budget: such a record is left out and counted too.
func identified(r *Record) bool {
	s := &r.Subject
	part := s.Part == nil || len(s.Part.Kind)+len(s.Part.Name) <= maxIDBytes
	return r.Key != "" && len(r.Key) <= maxKeyBytes && len(s.AddressKey) <= maxKeyBytes && len(s.Page) <= maxIDBytes && part &&
		len(s.Plugin) <= ident.MaxPluginIDBytes && len(s.Connection) <= ident.MaxConnectionIDBytes && len(r.Unlisted) <= ident.MaxConnectionIDBytes
}

// QuotesUnnamed is the [Record.Quotes] of a record that quotes more plugins than it can name.
const QuotesUnnamed = "*"

// bounded is r with its texts cut to their bounds, or false for one that cannot be told apart. Its labels and its
// reference are still the source's: kept copies them.
func bounded(r Record) (Record, bool) {
	if !identified(&r) {
		return r, false
	}
	r.Title, r.Label = clip(r.Title, maxTitleBytes), clip(r.Label, maxLabelBytes)
	r.SourceName, r.TargetName = clip(r.SourceName, maxNameBytes), clip(r.TargetName, maxNameBytes)
	r.ConnectionName = clip(r.ConnectionName, maxNameBytes)
	for i := range r.TypeNames {
		r.TypeNames[i] = clip(r.TypeNames[i], maxNameBytes)
	}
	r.Category, r.Reason = clip(r.Category, maxWordBytes), clip(r.Reason, maxWordBytes)
	// A class is compared (what a person narrows by): one past its bound is left out, never cut into one that another check may have. The loader tells the author.
	if len(r.Class) > maxNameBytes {
		r.Class = ""
	}
	r.EvidenceDigest = clip(r.EvidenceDigest, maxLabelBytes)
	// A plugin that is cut off the list would be quoted to anyone: too many to name is a list of its own.
	if len(r.Quotes) > maxLabelValueBytes {
		r.Quotes = QuotesUnnamed
	}
	// The address key says what a reference says: one that is too large is dropped.
	if referenceBytes(r.Subject.Reference) > maxReferenceBytes {
		r.Subject.Reference = nil
	}
	if r.State == "" {
		r.State = StateOpen
	}
	// The reference is the one thing that can be done without: the address key says what it says.
	if r.size() > maxRecordBytes {
		r.Subject.Reference = nil
	}
	room := maxRecordBytes - r.size()
	if room < 0 {
		return r, false
	}
	r.Labels = boundedLabels(r.Labels, room)
	return r, true
}

// size is the bytes of the texts of r, its labels aside.
func (r *Record) size() int {
	n := len(r.Key) + len(r.Title) + len(r.Label) + len(r.SourceName) + len(r.TargetName) + len(r.ConnectionName) +
		len(r.Category) + len(r.Class) + len(r.Reason) + len(r.Unlisted) + len(r.Quotes) + len(r.EvidenceDigest) + len(r.Subject.Plugin) + len(r.Subject.Connection) +
		len(r.Subject.Page) + len(r.Subject.AddressKey) + referenceBytes(r.Subject.Reference) +
		len(r.TypeNames[0]) + len(r.TypeNames[1]) + len(r.TypeNames[2])
	if part := r.Subject.Part; part != nil {
		n += len(part.Kind) + len(part.Name)
	}
	return n
}

func referenceBytes(reference *resourcev2.ResourceReference) int {
	if reference == nil {
		return 0
	}
	a := &reference.Address
	n := len(a.Provider) + len(a.Authority) + len(a.Type) + len(a.ID) + len(incarnation(reference))
	for _, entry := range a.Scope {
		if n > maxReferenceBytes {
			break
		}
		n += len(entry.Dimension) + len(entry.Value)
	}
	return n
}

// boundedLabels are the labels of m that are kept: the first by name, at most maxLabels and room bytes, each value cut
// to its bound. A map that is within them is answered as it is, so that a record that is kept as it was costs nothing.
// Nothing of a larger map is sorted or held but what is kept.
func boundedLabels(m map[string]string, room int) map[string]string {
	fits, total := len(m) <= maxLabels, 0
	if fits {
		for name, value := range m {
			total += len(name) + len(value)
			fits = fits && len(name) <= maxLabelNameBytes && len(value) <= maxLabelValueBytes
		}
	}
	if fits && total <= room {
		return m
	}
	var names [maxLabels + 1]string
	n := 0
	for name := range m {
		if len(name) > maxLabelNameBytes {
			continue
		}
		at, _ := slices.BinarySearch(names[:n], name)
		if at == maxLabels {
			continue
		}
		copy(names[at+1:n+1], names[at:n])
		names[at] = name
		n = min(n+1, maxLabels)
	}
	out := make(map[string]string, n)
	for _, name := range names[:n] {
		value := clip(m[name], maxLabelValueBytes)
		if room -= len(name) + len(value); room < 0 {
			break
		}
		out[name] = value
	}
	return out
}

// kept is a copy of r that holds nothing of its source's.
func kept(r Record) Record {
	// The marks of the record hold what the tie says.
	r.Tie = nil
	r.Labels = maps.Clone(r.Labels)
	if part := r.Subject.Part; part != nil {
		copied := *part
		r.Subject.Part = &copied
	}
	if reference := r.Subject.Reference; reference != nil {
		copied := *reference
		copied.Address.Scope = slices.Clone(reference.Address.Scope)
		if reference.Incarnation != nil {
			said := *reference.Incarnation
			copied.Incarnation = &said
		}
		r.Subject.Reference = &copied
	}
	return r
}

// same says that two records of one source and key say the same.
func same(a, b *Record) bool {
	return a.Severity == b.Severity && a.State == b.State && a.Title == b.Title && a.Label == b.Label &&
		a.Category == b.Category && a.Class == b.Class && a.SourceName == b.SourceName && a.TargetName == b.TargetName &&
		a.EvidenceDigest == b.EvidenceDigest && a.ConnectionName == b.ConnectionName && a.TypeNames == b.TypeNames && a.Reason == b.Reason && a.Unlisted == b.Unlisted && a.Quotes == b.Quotes && a.Stale == b.Stale && a.Unknown == b.Unknown &&
		a.Fixable == b.Fixable &&
		a.Count == b.Count && a.FirstSeen.Equal(b.FirstSeen) && a.LastSeen.Equal(b.LastSeen) && maps.Equal(a.Labels, b.Labels) &&
		sameSubject(&a.Subject, &b.Subject)
}

func sameSubject(a, b *Subject) bool {
	if a.Kind != b.Kind || a.Plugin != b.Plugin || a.Connection != b.Connection || a.Page != b.Page || a.AddressKey != b.AddressKey {
		return false
	}
	if (a.Part == nil) != (b.Part == nil) || a.Part != nil && *a.Part != *b.Part {
		return false
	}
	// The address key tells two addresses apart; a reference adds only the incarnation.
	x, y := incarnation(a.Reference), incarnation(b.Reference)
	return (a.Reference == nil) == (b.Reference == nil) && x == y
}

func incarnation(reference *resourcev2.ResourceReference) string {
	if reference == nil || reference.Incarnation == nil {
		return ""
	}
	return *reference.Incarnation
}

// Note says that a record is no problem: it says what may break later, or what is weakly secured. One that could not be
// evaluated is not known to say either.
func (r *Record) Note() bool { return r.Severity == severity.Info && !r.Unknown }
