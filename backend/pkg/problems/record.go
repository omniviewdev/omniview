package problems

import (
	"cmp"
	"maps"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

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

func compareSources(a, b Source) int {
	return cmp.Or(
		cmp.Compare(a.Name, b.Name), cmp.Compare(a.Plugin, b.Plugin), cmp.Compare(a.Connection, b.Connection),
		cmp.Compare(a.Window, b.Window),
	)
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
	Labels                 map[string]string
	// EvidenceDigest tells the evidence of the record apart from another, without holding any of it.
	EvidenceDigest      string
	FirstSeen, LastSeen time.Time
	Count               int
	State               State
	Stale, Unknown      bool
	Flapping            bool
	// Reason is a closed word of the host.
	Reason string
}

// The bounds of a record's texts, in bytes: together they keep a record under 2 KiB. A longer text is cut; a record whose
// key is longer is left out and counted as lost.
const (
	maxKeyBytes    = 768
	maxTitleBytes  = 768
	maxNameBytes   = 128
	maxLabelBytes  = 128
	maxWordBytes   = 64
	maxLabels      = 8
	maxLabelsBytes = 64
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

// firstKeys are the first limit keys of m, in order.
func firstKeys(m map[string]string, limit int) []string {
	keys := slices.Sorted(maps.Keys(m))
	return keys[:min(len(keys), limit)]
}

// bounded is r with its texts cut and its labels copied, or false for one that cannot be told apart.
func bounded(r Record) (Record, bool) {
	if r.Key == "" || len(r.Key) > maxKeyBytes {
		return r, false
	}
	r.Title, r.Label = clip(r.Title, maxTitleBytes), clip(r.Label, maxLabelBytes)
	r.SourceName, r.TargetName = clip(r.SourceName, maxNameBytes), clip(r.TargetName, maxNameBytes)
	r.Category, r.Class, r.Reason = clip(r.Category, maxWordBytes), clip(r.Class, maxNameBytes), clip(r.Reason, maxWordBytes)
	r.EvidenceDigest = clip(r.EvidenceDigest, maxLabelBytes)
	if r.State == "" {
		r.State = StateOpen
	}
	// Labels within their bounds are not copied here: a record that is kept as it was costs nothing.
	if !labelsFit(r.Labels) {
		kept := make(map[string]string, maxLabels)
		for _, name := range firstKeys(r.Labels, maxLabels) {
			kept[clip(name, maxLabelsBytes)] = clip(r.Labels[name], maxLabelsBytes)
		}
		r.Labels = kept
	}
	return r, true
}

func labelsFit(labels map[string]string) bool {
	if len(labels) > maxLabels {
		return false
	}
	for name, value := range labels {
		if len(name) > maxLabelsBytes || len(value) > maxLabelsBytes {
			return false
		}
	}
	return true
}

// same says that two records of one source and key say the same.
func same(a, b *Record) bool {
	return a.Severity == b.Severity && a.State == b.State && a.Title == b.Title && a.Label == b.Label &&
		a.Category == b.Category && a.Class == b.Class && a.SourceName == b.SourceName && a.TargetName == b.TargetName &&
		a.EvidenceDigest == b.EvidenceDigest && a.Reason == b.Reason && a.Stale == b.Stale && a.Unknown == b.Unknown &&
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
