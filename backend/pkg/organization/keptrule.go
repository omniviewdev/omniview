package organization

import (
	"slices"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"golang.org/x/text/cases"
	"golang.org/x/text/language"
	"golang.org/x/text/unicode/norm"
)

// The rules of the folders that a plugin keeps are the plugin's: what is here says who is in such a folder exactly as the page of the plugin does, also where the host would say
// it otherwise. It is of these folders alone, and goes with them.

// Shown is a connection as the windows show it, with what the rules of a plugin's folders are made of beside what the person said. It is asked for each time that Home is made:
// none of it is kept, stored, logged or told to a window.
type Shown struct {
	Connection, Name, Description string
	// Platform is in the words of the plugin, Region as it is stated, and Source the file that the connection was read from. Empty: nothing states it.
	Platform, Region, Source string
	Connected                bool
}

// RuleState says why the rule of a folder that a plugin keeps does not say all. It is empty where it does.
type RuleState string

const (
	// RuleUnknown: what the rule asks for is not known now, of all or of one whose card cannot be read, so nobody knows whether it adds them.
	RuleUnknown RuleState = "unknown"
	// RuleUnreadable: a test of the rule is none that this build knows. Such a rule adds nobody, here and on the page of the plugin.
	RuleUnreadable RuleState = "unreadable"
)

// What a test asks for.
const (
	factPlatform = iota
	factRegion
	factName
	factStatus
	factTag
	factEnvironment
	facts
)

// The names and the operators of the tests, as the import says them.
const (
	keyPlatform = "kubernetes.platform"
	keyRegion   = "cloud.region"
	keyTag      = "tag"
	keyStatus   = "is"
	opIs        = "is"
	opContains  = "contains"

	statusConnected = "connected"
)

// keptFacts are the folded values of each fact of a connection: nil where the fact is not known, and empty where it is known that there is none.
type keptFacts [facts][]string

// keptTest is a test of a rule with its value folded. unread is one that this build does not know.
type keptTest struct {
	fact                  int
	contains, not, unread bool
	value                 string
}

// holds says whether a test is true of a connection, and whether that is known. A test that asks for something wants one of the values to say it, and one with "not" wants none to.
func (t *keptTest) holds(of *keptFacts) (bool, bool) {
	if t.unread || of[t.fact] == nil {
		return false, false
	}
	says := slices.ContainsFunc(of[t.fact], func(value string) bool {
		return value == t.value || t.contains && strings.Contains(value, t.value)
	})
	return says != t.not, true
}

// matches says whether all tests are true of a connection, and whether that is known. One that is false decides it, and no test at all is true of nobody.
func matches(tests []keptTest, of *keptFacts) (bool, bool) {
	all, known := len(tests) != 0, true
	for i := range tests {
		holds, is := tests[i].holds(of)
		if is && !holds {
			return false, true
		}
		known = known && is
	}
	return all && known, known
}

// cardDecides says whether what a card says is all that is left to know of a connection: every other test holds. One that asks for what nothing states adds nobody, whatever the card says.
func cardDecides(tests []keptTest, of *keptFacts) bool {
	for i := range tests {
		if tests[i].fact == factTag || tests[i].fact == factEnvironment {
			continue
		}
		if holds, _ := tests[i].holds(of); !holds {
			return false
		}
	}
	return true
}

// pageFold is how the page of the plugin compares two texts: in one form and in lower case, as a browser has it. That is not how the host folds a text (textfold), which takes more for
// the same.
type pageFold struct{ lower cases.Caser }

func newPageFold() pageFold { return pageFold{cases.Lower(language.Und)} }

func (f pageFold) fold(text string) string {
	for i := range len(text) {
		if text[i] >= utf8.RuneSelf {
			return f.lower.String(norm.NFC.String(text))
		}
	}
	return strings.ToLower(text)
}

func (f pageFold) test(of Test) keptTest {
	out := keptTest{fact: 0, contains: of.Op == opContains, not: of.Not, unread: false, value: ""}
	switch of.Key {
	case keyPlatform:
		out.fact = factPlatform
	case keyRegion:
		out.fact = factRegion
	case fieldName:
		out.fact = factName
	case keyStatus:
		out.fact = factStatus
	case keyTag:
		out.fact = factTag
	case fieldEnvironment:
		out.fact = factEnvironment
	default:
		out.unread = true
	}
	if out.unread = out.unread || of.Op != opIs && of.Op != opContains || len(of.Values) != 1; !out.unread {
		out.value = f.fold(of.Values[0])
	}
	return out
}

func (f pageFold) facts(one *Shown, name string, laid *laid) keptFacts {
	stated := func(text string) []string {
		if text = strings.TrimFunc(text, pageSpace); text == "" {
			return nil
		}
		return []string{f.fold(text)}
	}
	status := statusConnected
	if !one.Connected {
		status = "not connected"
	}
	out := keptFacts{factPlatform: stated(one.Platform), factRegion: stated(one.Region), factName: {f.fold(name)}, factStatus: {status}, factTag: nil, factEnvironment: nil}
	if !laid.wordsRead() || slices.Contains(laid.Unreadable, one.Connection) {
		return out
	}
	out[factTag] = make([]string, 0, len(laid.Tags[one.Connection]))
	for _, tag := range laid.Tags[one.Connection] {
		out[factTag] = append(out[factTag], f.fold(tag))
	}
	// One that the plugin does not offer is not known, and none is not either.
	if word, offered := standardWord(laid.Marks[one.Connection].Environment.Value); offered {
		out[factEnvironment] = []string{string(word.ID)}
	}
	return out
}

// wordsRead says that what the person said of the connections could be read: none of it is known otherwise.
func (l *laid) wordsRead() bool {
	return !slices.ContainsFunc(l.report, func(kind Kind) bool { return kind.Name == KindCards && kind.Refused != "" })
}

// pageSpace is what a browser takes for white space.
func pageSpace(char rune) bool {
	switch char {
	case '\t', '\n', '\v', '\f', '\r', ' ', '\u00A0', '\u1680', '\u2028', '\u2029', '\u202F', '\u205F', '\u3000', '\uFEFF':
		return true
	}
	return '\u2000' <= char && char <= '\u200A'
}

const (
	// pageTextMax is where a window cuts the name of a connection, in characters, and its description, in units of UTF-16.
	pageTextMax = 200
	pageUnnamed = "Unnamed connection"
	pageApart   = " · "
)

// pageName is the name that a window hands to the page of the plugin.
func pageName(name string) string {
	name = strings.TrimFunc(name, pageSpace)
	if name == "" {
		return pageUnnamed
	}
	if len(name) > pageTextMax {
		if chars := []rune(name); len(chars) > pageTextMax {
			return strings.TrimRightFunc(string(chars[:pageTextMax-1]), pageSpace) + "…"
		}
	}
	return name
}

// pageDescription is the description that a window hands to the page of the plugin.
func pageDescription(text string) string {
	text = strings.Join(strings.FieldsFunc(text, pageSpace), " ")
	units, cut, rest := 0, -1, ""
	for at, char := range text {
		wide := utf16.RuneLen(char)
		if cut < 0 && units+wide >= pageTextMax {
			if cut = at; units+1 < pageTextMax {
				rest = "\uFFFD" // A browser cuts it in half.
			}
		}
		units += wide
	}
	if units <= pageTextMax {
		return text
	}
	return text[:cut] + rest + "…"
}

// pageNames are what the page of the plugin calls each connection: those that share a name are told apart by their descriptions, or else by the shortest end of the paths of their files.
func pageNames(shown []Shown) []string {
	names := make([]string, len(shown))
	alike := make(map[string][]int, len(shown))
	for i := range shown {
		names[i] = pageName(shown[i].Name)
		alike[names[i]] = append(alike[names[i]], i)
	}
	for name, those := range alike {
		if len(those) == 1 {
			continue
		}
		descriptions, differ := make([]string, len(those)), false
		paths, longest := make([][]string, len(those)), 0
		for at, i := range those {
			descriptions[at] = pageDescription(shown[i].Description)
			differ = differ || descriptions[at] != descriptions[0]
			paths[at] = strings.FieldsFunc(shown[i].Source, func(char rune) bool { return char == '/' || char == '\\' })
			longest = max(longest, len(paths[at]))
		}
		ends := endsOf(paths, longest)
		for at, i := range those {
			switch {
			case differ && descriptions[at] != "":
				names[i] = name + pageApart + descriptions[at]
			case len(paths[at]) != 0:
				names[i] = name + pageApart + endOf(paths[at], ends)
			}
		}
	}
	return names
}

func endOf(path []string, length int) string {
	return strings.Join(path[max(len(path)-length, 0):], "/")
}

// endsOf is the length of the shortest ends that tell all the paths apart that differ.
func endsOf(paths [][]string, longest int) int {
	apart := func(length int) int {
		ends := make(map[string]bool, len(paths))
		for _, path := range paths {
			if len(path) != 0 {
				ends[endOf(path, length)] = true
			}
		}
		return len(ends)
	}
	all := apart(longest)
	length := 1
	for length < longest && apart(length) < all {
		length++
	}
	return length
}

// kept is a plugin whose folders are made.
type kept struct {
	plugin string
	laid   *laid
	listed bool
	// told says that the windows show the connections that the plugin listed last. keys are those by name, and facts are of each of them.
	told  bool
	keys  []AddressKey
	facts []keptFacts
	fold  pageFold
}

// keptOf has what the folders of a plugin are made of. ask answers how the windows show its connections: it is asked only where there is a rule.
func (m *making) keptOf(plugin string, ask func(plugin string) []Shown) *kept {
	of := m.known.laid[plugin]
	k := &kept{plugin: plugin, laid: &of, listed: m.known.stands(plugin) == PlaceListed, told: false, keys: nil, facts: nil, fold: newPageFold()}
	if !k.listed || !of.ruled || ask == nil {
		return k
	}
	shown := ask(plugin)
	// Another list is on its way to one of the two: who is in a folder is not known until both have it.
	k.keys = keysOf(plugin, idsOf(m.known.apps[plugin].connections))
	if len(shown) != len(k.keys) {
		return k
	}
	by := make(map[string]int, len(shown))
	for i := range shown {
		by[shown[i].Connection] = i
	}
	m.byName(k.keys)
	k.facts = make([]keptFacts, len(k.keys))
	names := pageNames(shown)
	for i, key := range k.keys {
		at, there := by[key.Connection]
		if !there {
			return k
		}
		k.facts[i] = k.fold.facts(&shown[at], names[at], k.laid)
	}
	k.told = true
	return k
}

// rule is the rule of a folder, and what is not known of it.
func (k *kept) rule(folder *KeptFolder) ([]keptTest, RuleState) {
	tests := make([]keptTest, len(folder.Rule.Value))
	unread, known := false, k.told || len(tests) == 0
	for i, test := range folder.Rule.Value {
		tests[i] = k.fold.test(test)
		unread = unread || tests[i].unread
		known = known && (tests[i].fact != factTag && tests[i].fact != factEnvironment || k.laid.wordsRead())
	}
	if unread {
		return tests, RuleUnreadable
	}
	if !known {
		return tests, RuleUnknown
	}
	return tests, ""
}

// members are the connections of a folder: those that were put into it and are listed, in their order, then those that its rule adds, by name, and then those that are not listed,
// which the page of the plugin does not show. The count is the one of that page, nil where it is not known.
func (k *kept) members(m *making, folder *KeptFolder) ([]AddressKey, *int, RuleState) {
	tests, state := k.rule(folder)
	in := make(map[AddressKey]bool, len(folder.Members))
	var keys, others []AddressKey
	for _, key := range keysOf(k.plugin, folder.Members) {
		if in[key] = true; m.found[key].place == PlaceListed {
			keys = append(keys, key)
		} else {
			others = append(others, key)
		}
	}
	if state == "" && len(tests) != 0 {
		for i, key := range k.keys {
			if in[key] {
				continue
			}
			if is, _ := matches(tests, &k.facts[i]); is {
				keys = append(keys, key)
			} else if slices.Contains(k.laid.Unreadable, key.Connection) && cardDecides(tests, &k.facts[i]) {
				// Nobody knows whether the rule adds it. The others are known.
				state = RuleUnknown
			}
		}
	}
	if !k.listed || state == RuleUnknown {
		return append(keys, others...), nil, state
	}
	return append(keys, others...), new(len(keys)), state
}
