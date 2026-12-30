package organization

import (
	"cmp"
	"maps"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/omniviewdev/omniview/backend/pkg/textfold"
)

// Facts are what a plugin says of where a connection is, empty where it says nothing. They are kept in memory and in the cache, so that Home is grouped before a plugin runs, and
// never in the document. They are no evidence of a system.
type Facts struct {
	Provider string `json:"provider,omitempty"`
	Account  string `json:"account,omitempty"`
	Region   string `json:"region,omitempty"`
	Kind     string `json:"kind,omitempty"`
}

const (
	maxFactBytes = 256
	// kindCloud is a connection that is an account itself, by whose name the account is called.
	kindCloud = "cloud-account"
)

// sound has the facts that a person can read. Any other is none.
func (f Facts) sound() Facts {
	for _, one := range []*string{&f.Provider, &f.Account, &f.Region, &f.Kind} {
		*one = strings.TrimSpace(*one)
		if len(*one) > maxFactBytes || !utf8.ValidString(*one) || strings.ContainsFunc(*one, func(char rune) bool { return unicode.In(char, unicode.C, unicode.Zl, unicode.Zp) }) {
			*one = ""
		}
	}
	if f.Account == "" && f.Region == "" {
		f.Provider = ""
	}
	return f
}

// Heading is one that the connections are sorted under by what is said of them.
type Heading struct {
	Shelf
	ID string `json:"id"`
	By By     `json:"by"`
	// Name is empty for one that has Rest, and Text is what is said beside it.
	Name string `json:"name,omitempty"`
	Text string `json:"text,omitempty"`
	Rest Rest   `json:"rest,omitempty"`
}

// Rest is what a heading holds of which nothing of its own can be said.
type Rest string

const (
	// RestOthers: the only connection of its account each.
	RestOthers Rest = "others"
	// RestUnset: the person said nothing.
	RestUnset Rest = "unset"
	// RestUnknown: its plugin says it of others, and not of this one, or it cannot be read.
	RestUnknown Rest = "unknown"
	// RestNone: its plugin says it of none.
	RestNone Rest = "none"
)

func (b By) sorts() bool { return b == ByEnvironment || b == ByAccount || b == ByRegion }

func (b By) heading(key string) string { return string(b) + ":" + key }
func (b By) rest(of Rest) string       { return string(b) + "/" + string(of) }

func sortedHeading(id string) bool {
	if by, key, found := strings.Cut(id, ":"); found && By(by).sorts() {
		return key != ""
	}
	by, of, found := strings.Cut(id, "/")
	return found && By(by).sorts() && slices.Contains([]Rest{RestOthers, RestUnset, RestUnknown, RestNone}, Rest(of))
}

// tags are the words that a person gave a connection, each once.
func (m *making) tags(key AddressKey, marks *Marks) []string {
	if laid, itself := m.known.laid[key.Plugin]; itself {
		return laid.Tags[key.Connection]
	}
	var out []string
	for _, folded := range slices.Sorted(maps.Keys(marks.Tags)) {
		out = append(out, marks.Tags[folded].Text)
	}
	return out
}

// sorting is one way to sort the connections, while it is made.
type sorting struct {
	by       By
	headings map[string]*Heading
	rank     map[string]int
}

func (s *sorting) put(id string, rank, row int, made Heading) {
	of := s.headings[id]
	if of == nil {
		made.ID, made.By, made.Rows = id, s.by, []int{}
		of = &made
		s.headings[id], s.rank[id] = of, rank
	}
	if row >= 0 {
		of.Rows = append(of.Rows, row)
	}
}

// The last headings, in their order, after all that have a name.
const (
	rankNamed = iota + 100
	rankOthers
	rankUnknown
	rankNone
)

func (s *sorting) into(home *Home) {
	home.Headings = append(home.Headings, slices.SortedFunc(func(yield func(Heading) bool) {
		for _, one := range s.headings {
			if !yield(*one) {
				return
			}
		}
	}, func(a, b Heading) int {
		return cmp.Or(cmp.Compare(s.rank[a.ID], s.rank[b.ID]), cmp.Compare(textfold.Fold(a.Name), textfold.Fold(b.Name)), cmp.Compare(a.ID, b.ID))
	})...)
}

// sorted has the connections of all plugins by what is said of them, app by app and by name in each heading.
func (m *making) sorted() {
	m.Headings = []Heading{}
	for _, by := range []By{ByEnvironment, ByAccount, ByRegion} {
		s := &sorting{by: by, headings: map[string]*Heading{}, rank: map[string]int{}}
		waiting, unlisted, last := 0, 0, rankUnknown
		if by == ByEnvironment {
			last = rankNone // After those that nobody marked.
		}
		for i := range m.Apps {
			waiting, unlisted = waiting+m.Apps[i].Waiting, unlisted+m.Apps[i].Unlisted
			isStated := slices.ContainsFunc(m.Apps[i].Rows, func(at int) bool { return m.Rows[at].fact(by) != "" })
			for _, at := range m.Apps[i].Rows {
				if m.sort(s, at) {
					continue
				}
				of, rank := m.Rows[at].without(by, isStated)
				s.put(by.rest(of), rank, at, Heading{Rest: of}) //nolint:exhaustruct // The rest is put.
			}
		}
		if waiting+unlisted != 0 {
			// Nobody can name them, so nobody can say what is known of them.
			id := by.rest(RestUnknown)
			s.put(id, last, -1, Heading{Rest: RestUnknown}) //nolint:exhaustruct // The rest is put.
			of := s.headings[id]
			of.Waiting, of.Unlisted = waiting, unlisted
		}
		if by == ByAccount {
			m.accounts(s)
		}
		s.into(m.Home)
	}
}

// environment is what is known of the environment of a connection: its whole word, or why there is none. All that sorts by it asks here, so that what nobody can say is never told as what nobody set.
func (r *Row) environment() (string, Rest) {
	switch {
	case r.Word == UnknownWord || r.Word == "" && r.Unread:
		return "", RestUnknown
	case r.Word == "":
		return "", RestUnset
	default:
		return cmp.Or(r.Whole, r.Word), ""
	}
}

// without is the heading of a row of which nothing is said, and its place. isStated: its plugin says the fact of others.
func (r *Row) without(by By, isStated bool) (Rest, int) {
	if by == ByEnvironment {
		if _, rest := r.environment(); rest == RestUnknown {
			return rest, rankNone
		}
		return RestUnset, rankUnknown
	}
	switch {
	case !isStated:
		return RestNone, rankNone
	default:
		return RestUnknown, rankUnknown
	}
}

func (r *Row) fact(by By) string {
	if by == ByRegion {
		return r.Region
	}
	return r.Account
}

// sort puts a row under the heading of what is said of it, and is false where nothing is.
func (m *making) sort(s *sorting, at int) bool {
	row := &m.Rows[at]
	key, name, text, rank := "", "", "", rankNamed
	switch s.by {
	case ByEnvironment:
		name, _ = row.environment()
		key = textfold.Fold(name)
		if place := slices.IndexFunc(StandardWords(), func(word Word) bool { return word.ID == m.environments[at] }); place >= 0 {
			rank = place
		}
	case ByRegion:
		key, name = row.Region, row.Region
	case ByAccount, ByFolder, ByApp, ByNone:
		if row.Account != "" {
			key, name, text = row.Provider+"/"+row.Account, row.Account, providerWords(row.Provider)
		}
	}
	if key == "" {
		return false
	}
	s.put(s.by.heading(key), rank, at, Heading{Name: name, Text: text}) //nolint:exhaustruct // The rest is put.
	return true
}

// accounts calls each account by the one connection that is the account itself, and puts those that hold one connection alone together, where another holds more.
func (m *making) accounts(s *sorting) {
	var single []string
	more := false
	for id, one := range s.headings {
		if one.Rest != "" {
			continue
		}
		var clouds []string
		for _, at := range one.Rows {
			row := &m.Rows[at]
			if m.found[AddressKey{Plugin: row.Plugin, Connection: row.Key}].facts.Kind == kindCloud {
				clouds = append(clouds, row.Name)
			}
		}
		if len(clouds) == 1 && clouds[0] != "" {
			one.Name, one.Text = clouds[0], strings.TrimSpace(one.Text+" "+one.Name)
		}
		if more = more || len(one.Rows) > 1; len(one.Rows) == 1 {
			single = append(single, id)
		}
	}
	if !more || len(single) < 2 {
		return
	}
	var rows []int
	for _, id := range single {
		rows = append(rows, s.headings[id].Rows...)
		delete(s.headings, id)
	}
	slices.Sort(rows)
	for _, at := range rows {
		s.put(s.by.rest(RestOthers), rankOthers, at, Heading{Rest: RestOthers}) //nolint:exhaustruct // The rest is put.
	}
}

// offers has what the connections can be grouped by: a fact is offered where more than half of the connections of the plugins that say it have it, and there are two of it. The one that a person chose stays.
func (m *making) offers() {
	m.Offers = []By{ByEnvironment}
	for _, by := range []By{ByAccount, ByRegion} {
		stated, all, values := 0, 0, map[string]bool{}
		for i := range m.Apps {
			has := 0
			for _, at := range m.Apps[i].Rows {
				if fact := m.Rows[at].fact(by); fact != "" {
					has++
					values[fact] = true
				}
			}
			if has != 0 {
				stated, all = stated+has, all+len(m.Apps[i].Rows)
			}
		}
		if m.By == by || len(values) > 1 && stated*2 > all {
			m.Offers = append(m.Offers, by)
		}
	}
}

// providerWords is what a person reads for a provider. One that this build does not know is said as it is.
func providerWords(provider string) string {
	switch provider {
	case "aws":
		return "AWS"
	case "gcp":
		return "Google Cloud"
	case "azure":
		return "Azure"
	default:
		return provider
	}
}
