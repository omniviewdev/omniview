// Package imports reads what plugins kept themselves of what a person said of their connections, before the host kept it.
package imports

import (
	"maps"
	"math"
	"slices"
	"strings"
	"time"
	"unicode"

	"golang.org/x/text/unicode/norm"

	"github.com/omniviewdev/omniview/backend/pkg/organization"
	"github.com/omniviewdev/omniview/backend/pkg/textfold"
)

// Kubernetes is the id of the plugin, and the keys are those of its saved data that hold what a person said of its connections.
const (
	Kubernetes = "kubernetes"

	foldersKey    = "folders.v1"
	identitiesKey = "identities.v1"
	pinsKey       = "organization.v1"
	recentKey     = "recent.v1"
	viewsKey      = "views.v1"
)

// KubernetesKeys are the keys that Read reads.
func KubernetesKeys() []string {
	return []string{foldersKey, identitiesKey, pinsKey, recentKey, viewsKey}
}

// Document is a stored value as JSON decodes it. Unreadable says that there is one and that nobody could read it.
type Document struct {
	Value      any
	Unreadable bool
}

// Why something was left, and why a whole document was refused.
const (
	WhyUnreadable = "not readable"
	WhyUnknown    = "not known here"
	WhyApart      = "shown by the plugin alone"

	RefusedNewer      = "newer"
	RefusedMalformed  = "malformed"
	RefusedUnreadable = "unreadable"
)

// The kinds of the report beside those that Home shows something of.
const (
	kindRules   = "rules"
	kindLooks   = "colors and icons"
	kindTags    = "tags"
	kindRecents = "recents"
	kindViews   = "views"
	kindUnknown = "unknown members"
)

// version is the version of each document that this build reads.
const version = 1

// Read makes rows of the documents of the Kubernetes plugin, by key: one that is not stored is not among them. It reads as the plugin reads: by shape and never by limit, and what
// it cannot read is counted and passed over.
func Read(documents map[string]Document) (organization.Rows, organization.Report) {
	r := reading{
		order: nil, counts: map[string]*organization.Kind{},
		rows: organization.Rows{
			Words: organization.StandardWords(),
			Marks: map[string]organization.Marks{}, Tags: map[string][]string{}, Unreadable: nil, Favourites: nil, Folders: nil, Opened: map[string]time.Time{},
		},
	}
	for _, kind := range []string{
		organization.KindFolders, organization.KindMembers, kindRules, organization.KindCards, kindTags, kindLooks, organization.KindFavourites, kindRecents, kindViews, kindUnknown,
	} {
		r.counts[kind] = &organization.Kind{Name: kind, Read: 0, Taken: 0, Left: nil, Refused: ""}
		r.order = append(r.order, kind)
	}
	if folders, ok := r.document(documents, foldersKey, "folders", organization.KindFolders); ok {
		r.folders(list(folders))
	}
	if entries, ok := r.document(documents, identitiesKey, "entries", organization.KindCards); ok {
		held, _ := entries.(map[string]any)
		for _, key := range slices.Sorted(maps.Keys(held)) {
			r.card(key, held[key])
		}
	}
	if pins, ok := r.document(documents, pinsKey, "pins", organization.KindFavourites, "connectionsCollapsed"); ok {
		r.rows.Favourites = r.connections(organization.KindFavourites, list(pins))
	}
	if entries, ok := r.document(documents, recentKey, "entries", kindRecents); ok {
		r.recents(list(entries))
	}
	if views, ok := r.document(documents, viewsKey, "views", kindViews); ok {
		for range list(views) {
			r.left(kindViews, WhyApart)
		}
	}
	report := make(organization.Report, len(r.order))
	for i, kind := range r.order {
		report[i] = *r.counts[kind]
	}
	return r.rows, report
}

type reading struct {
	rows   organization.Rows
	order  []string
	counts map[string]*organization.Kind
}

func (r *reading) taken(kind string) {
	r.counts[kind].Read++
	r.counts[kind].Taken++
}

func (r *reading) left(kind, why string) {
	of := r.counts[kind]
	of.Read++
	at := slices.IndexFunc(of.Left, func(one organization.Left) bool { return one.Why == why })
	if at < 0 {
		at = len(of.Left)
		of.Left = append(of.Left, organization.Left{Why: why, Count: 0})
	}
	of.Left[at].Count++
}

// document is the member of a document that holds what it is of. It is refused when the document is of a later version or is not of the shape.
func (r *reading) document(all map[string]Document, key, member, kind string, known ...string) (any, bool) {
	stored, there := all[key]
	if !there {
		return nil, false
	}
	refused := func(why string) (any, bool) {
		r.counts[kind].Refused = why
		return nil, false
	}
	if stored.Unreadable {
		return refused(RefusedUnreadable)
	}
	document, is := stored.Value.(map[string]any)
	if !is {
		return refused(RefusedMalformed)
	}
	said, is := document["version"].(float64)
	if is && said > version && said == math.Trunc(said) {
		return refused(RefusedNewer)
	}
	held, there := document[member]
	shaped := !there
	switch held.(type) {
	case []any:
		shaped = key != identitiesKey
	case map[string]any:
		shaped = key == identitiesKey
	}
	if said != version || !shaped {
		return refused(RefusedMalformed)
	}
	r.unknown(document, append(known, "version", member)...)
	return held, true
}

// unknown counts the members of an object that this build does not know. The plugin keeps them.
func (r *reading) unknown(object map[string]any, known ...string) {
	for name := range object {
		if !slices.Contains(known, name) {
			r.left(kindUnknown, WhyUnknown)
		}
	}
}

func list(value any) []any {
	held, _ := value.([]any)
	return held
}

// connections are the ids in a list, each once.
func (r *reading) connections(kind string, items []any) []string {
	var out []string
	seen := make(map[string]bool, len(items))
	for _, item := range items {
		key, _ := item.(string)
		switch {
		case key == "":
			r.left(kind, WhyUnreadable)
		case seen[key]:
			r.left(kind, organization.WhyTwice)
		default:
			seen[key] = true
			r.taken(kind)
			out = append(out, key)
		}
	}
	return out
}

func (r *reading) folders(items []any) {
	seen := make(map[string]bool, len(items))
	for _, item := range items {
		folder, _ := item.(map[string]any)
		id, _ := folder["id"].(string)
		name, _ := folder["name"].(string)
		members, listed := folder["members"].([]any)
		name = cleaned(name)
		if id == "" || name == "" || !listed {
			r.left(organization.KindFolders, WhyUnreadable)
			continue
		}
		if seen[id] {
			r.left(organization.KindFolders, organization.WhyTwice)
			continue
		}
		seen[id] = true
		r.taken(organization.KindFolders)
		r.unknown(folder, "id", "name", "members", "color", "icon", "collapsed", "rules")
		var out organization.KeptFolder
		out.Alias, out.Name = id, said(name)
		out.Colour, out.Icon = r.look(folder, "color", colours()), r.look(folder, "icon", icons())
		out.Members = r.connections(organization.KindMembers, members)
		if rules, ruled := folder["rules"]; ruled {
			out.Rule = r.rule(rules)
		}
		r.rows.Folders = append(r.rows.Folders, out)
	}
}

func colours() []string {
	return []string{"blue", "green", "amber", "red", "purple", "cyan", "gray"}
}

func icons() []string {
	return []string{"folder", "boxes", "server", "flask-conical", "shield", "globe", "wrench", "archive"}
}

func said[T any](value T) organization.Field[T] {
	var field organization.Field[T]
	field.Set, field.Value = true, value
	return field
}

func wordOf(id organization.WordID, label string, production bool) organization.Word {
	var word organization.Word
	word.ID, word.Label, word.Production = id, label, production
	return word
}

// look is a colour or an icon, if it is one that the plugin has.
func (r *reading) look(of map[string]any, member string, known []string) organization.Field[string] {
	var none organization.Field[string]
	value, there := of[member]
	if !there || value == "" {
		return none
	}
	text, _ := value.(string)
	if !slices.Contains(known, text) {
		r.left(kindLooks, WhyUnknown)
		return none
	}
	r.taken(kindLooks)
	return said(text)
}

// rule is the rule of a folder. One without a test selects nobody and is none. What cannot be read of one is counted, and stays a test that nobody can answer.
func (r *reading) rule(value any) organization.Field[[]organization.Test] {
	var none organization.Field[[]organization.Test]
	rules, _ := value.(map[string]any)
	items, listed := rules["items"].([]any)
	if rules["mode"] != "all" || !listed {
		r.left(kindRules, WhyUnreadable)
		return said(make([]organization.Test, 1))
	}
	if len(items) == 0 {
		return none
	}
	tests := make([]organization.Test, len(items))
	for i, item := range items {
		test, readable := testOf(item)
		if !readable {
			r.left(kindRules, WhyUnreadable)
			continue
		}
		r.taken(kindRules)
		tests[i] = test
	}
	return said(tests)
}

// testOf is an item of a rule as the host says it.
func testOf(item any) (organization.Test, bool) {
	var test organization.Test
	of, _ := item.(map[string]any)
	field, _ := of["field"].(string)
	op, _ := of["op"].(string)
	value, _ := of["value"].(string)
	if len(of) != 3 || value == "" {
		return test, false
	}
	switch op {
	case "equals", "not-equals":
		test.Op = "is"
	case "contains", "not-contains":
		test.Op = "contains"
	default:
		return test, false
	}
	test.Not, test.Values = strings.HasPrefix(op, "not-"), []string{value}
	switch field {
	case "platform":
		test.Key = "kubernetes.platform"
	case "region":
		test.Key = "cloud.region"
	case "name", "tag":
		test.Key = field
	case "environment":
		test.Key = field
		return test, test.Op == "is" && slices.Contains([]string{"production", "staging", "development", "testing"}, value)
	case "status":
		test.Key, test.Values = "is", []string{"connected"}
		test.Not = test.Not != (value == "not connected")
		return test, test.Op == "is" && (value == "connected" || value == "not connected")
	default:
		return test, false
	}
	return test, true
}

// card is what is said of one connection. It is read whole or not at all, as the plugin reads it.
func (r *reading) card(key string, value any) {
	entry, _ := value.(map[string]any)
	text := func(member string) (string, bool) {
		held, there := entry[member]
		is, readable := held.(string)
		return is, readable || !there
	}
	note, noteRead := text("note")
	environment, environmentRead := text("environment")
	_, colourRead := text("color")
	tags, tagged := entry["tags"]
	_, tagsRead := tags.([]any)
	if key == "" || entry == nil || !noteRead || !environmentRead || !colourRead || tagged && !tagsRead {
		r.left(organization.KindCards, WhyUnreadable)
		r.rows.Unreadable = append(r.rows.Unreadable, key)
		return
	}
	r.unknown(entry, "tags", "note", "color", "environment")
	var marks organization.Marks
	marks.Tags = r.tags(key, list(tags))
	if note != "" {
		marks.Note = said(note)
	}
	if environment != "" {
		marks.Environment = said(r.word(environment))
	}
	// One that says only how the connection looks says nothing here: its look is its identity's.
	if marks.Tags == nil && note == "" && environment == "" {
		return
	}
	r.taken(organization.KindCards)
	r.rows.Marks[key] = marks
}

// word is the word of an environment. One that this build does not know is a word that nobody classified.
func (r *reading) word(id string) organization.WordID {
	word := organization.WordID(id)
	if !slices.ContainsFunc(r.rows.Words, func(one organization.Word) bool { return one.ID == word }) {
		r.rows.Words = append(r.rows.Words, wordOf(word, cleaned(id), false))
	}
	return word
}

func (r *reading) tags(connection string, items []any) map[string]organization.Tag {
	if len(items) == 0 {
		return nil
	}
	out := make(map[string]organization.Tag, len(items))
	for _, item := range items {
		tag, _ := item.(string)
		key := textfold.Fold(tag)
		_, twice := out[key]
		if cleaned(tag) != "" {
			r.rows.Tags[connection] = append(r.rows.Tags[connection], tag)
		}
		switch {
		case cleaned(tag) == "":
			r.left(kindTags, WhyUnreadable)
		case twice:
			r.left(kindTags, organization.WhyTwice)
		default:
			r.taken(kindTags)
			var one organization.Tag
			one.Text = tag
			out[key] = one
		}
	}
	return out
}

// latest is the last time that a date of four digits can say, in milliseconds.
const latest = 253_402_300_799_999

func (r *reading) recents(items []any) {
	for _, item := range items {
		entry, _ := item.(map[string]any)
		key, _ := entry["key"].(string)
		at, timed := entry["at"].(float64)
		if key == "" || !timed || at < 0 || at > latest {
			r.left(kindRecents, WhyUnreadable)
			continue
		}
		opened := time.UnixMilli(int64(at)).UTC()
		if was, twice := r.rows.Opened[key]; twice {
			r.left(kindRecents, organization.WhyTwice)
			if !opened.After(was) {
				continue
			}
		} else {
			r.taken(kindRecents)
		}
		r.rows.Opened[key] = opened
	}
}

// cleaned is a text as the plugin shows it: in one form, on one line, without the characters that nobody sees.
func cleaned(text string) string {
	text = strings.Map(func(char rune) rune {
		switch {
		case unicode.IsSpace(char) || char == '\uFEFF':
			return ' '
		case char != '\u200C' && char != '\u200D' && unicode.In(char, unicode.Cc, unicode.Cf, unicode.Co, unicode.Cs):
			return -1
		}
		return char
	}, norm.NFC.String(text))
	return strings.Join(strings.Fields(text), " ")
}

// PlatformWords is the platform of a cluster as the plugin says it on its pages, by the label that it puts on the connection.
func PlatformWords(label string) string {
	switch label {
	case "eks", "gke", "aks":
		return strings.ToUpper(label)
	case "docker-desktop":
		return "Docker Desktop"
	case "rancher-desktop":
		return "Rancher Desktop"
	case "orbstack":
		return "OrbStack"
	}
	return label
}
