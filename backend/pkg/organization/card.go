package organization

import (
	"cmp"
	"encoding/json/v2"
	"maps"
	"slices"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/textfold"
)

// Card is everything that the person said of a connection, with who said each of it and when. A connection of which nothing is said has an empty one.
type Card struct {
	// Revision is that of what the card was made of: a change that is made of it says it as what it saw.
	Revision uint64 `json:"revision"`
	// Kept says that the plugin keeps the cards of its connections itself, so this one is empty and is not changed here.
	Kept bool `json:"kept,omitempty"`
	// Says is what the plugin that keeps it says of the environment. It is said of every connection of the plugin, on Home or not.
	Says *KeptWord `json:"says,omitempty"`
	// Locked says why nothing can be changed now, if it cannot.
	Locked string `json:"locked,omitempty"`

	Owner       CardField `json:"owner"`
	Note        CardField `json:"note"`
	Environment CardField `json:"environment"`
	Criticality CardField `json:"criticality"`
	Favourite   CardField `json:"favourite"`
	// Tags and Links are in the order of their letters.
	Tags  []CardTag  `json:"tags"`
	Links []CardLink `json:"links"`
	// Words are those that an environment can be: the usual ones, and then those of the person.
	Words []CardWord `json:"words"`
}

// KeptWord is the word of a connection for its environment, by the plugin that keeps the card. No word: the plugin has none for it.
type KeptWord struct {
	Word string `json:"word,omitempty"`
	// Whole is all of the word, where Word is cut: what it is compared and found by.
	Whole string `json:"whole,omitempty"`
	// Production says whether the word counts as production. Nothing says it of a word of the plugin's own.
	Production *bool `json:"production,omitempty"`
	Doubt      Doubt `json:"doubt,omitempty"`
	// Unread says that the card, or all of the plugin's, cannot be read now. The word is the one that was read last, and without one nobody knows whether there is any.
	Unread bool `json:"unread,omitempty"`
}

// CardField is one value of a card. One that was cleared says who cleared it and when.
type CardField struct {
	Set bool `json:"set"`
	// Value is what was said. That of a favourite is empty: its place in the list is told by the list.
	Value string `json:"value"`
	// Revision is that of the last write, zero for none: a change of the field says it as what it saw.
	Revision uint64    `json:"revision"`
	By       Actor     `json:"by,omitempty"`
	At       time.Time `json:"at,omitzero"`
	// Doubt says that it may have been said of another system than the one that the connection reaches now.
	Doubt Doubt `json:"doubt,omitempty"`
}

// CardTag is a tag of a card.
type CardTag struct {
	Text     string    `json:"text"`
	Revision uint64    `json:"revision"`
	By       Actor     `json:"by"`
	At       time.Time `json:"at"`
	Doubt    Doubt     `json:"doubt,omitempty"`
}

// CardLink is a link of a card.
type CardLink struct {
	ID       string    `json:"id"`
	Title    string    `json:"title"`
	Address  string    `json:"address"`
	Revision uint64    `json:"revision"`
	By       Actor     `json:"by"`
	At       time.Time `json:"at"`
	Doubt    Doubt     `json:"doubt,omitempty"`
}

// CardWord is a word that an environment can be.
type CardWord struct {
	ID         WordID `json:"id"`
	Label      string `json:"label"`
	Production bool   `json:"production"`
}

// StandardWords are the words for an environment that are there without a person having made them. A person may call one otherwise: theirs has its id.
func StandardWords() []Word {
	word := func(id WordID, label string, production bool) Word {
		return Word{ID: id, Label: label, Production: production} //nolint:exhaustruct // Nobody said it, so it has no source and no stamp.
	}
	return []Word{word("production", "Production", true), word("staging", "Staging", false), word("development", "Development", false), word("testing", "Testing", false)}
}

func standardWord(id WordID) (Word, bool) {
	words := StandardWords()
	i := slices.IndexFunc(words, func(one Word) bool { return one.ID == id })
	if i < 0 {
		var none Word
		return none, false
	}
	return words[i], true
}

// wordOf is a word by its id: the one of the person, or the usual one. One that is not there has no label.
func (d *document) wordOf(id WordID) Word {
	if word, there := d.Words[rowKey[WordID]{ID: id, Source: Person}]; there {
		return word
	}
	word, _ := standardWord(id)
	return word
}

// UnknownWord is what is shown for an environment whose word is not there, or cannot be read.
const UnknownWord = access.NotKnownHere

// keepWords gives each usual word that a card uses a row, so that the file holds every word that it names: a build that does not know the word refuses the file, or could not say what it is. No undo takes the row away. A
// change that leaves a card with a word that is not there is refused, but for a card that has it, or had it before the change that is undone.
func (d *draft) keepWords() error {
	for key, marks := range d.doc.Marks {
		word := rowKey[WordID]{ID: marks.Environment.Value, Source: Person}
		if _, there := d.doc.Words[word]; there || !marks.Environment.Set {
			continue
		}
		if usual, is := standardWord(word.ID); is {
			usual.Source = Person
			d.doc.Words[word] = usual
			continue
		}
		if was := d.base.Marks[key].Environment; !d.had[key] && !d.doc.word(word.ID) && (!was.Set || was.Value != word.ID || d.base.word(word.ID)) {
			return errWord
		}
	}
	return nil
}

// ofSystem is whether a step says something of the system behind a connection, and not of its place here.
func (s *Step) ofSystem() bool {
	if s.Do == Set || s.Do == Clear {
		return s.Group == "" && (s.Field == fieldOwner || s.Field == fieldNote || s.Field == fieldEnvironment || s.Field == fieldCriticality)
	}
	return s.Do == AddTag || s.Do == DropTag || s.Do == PutLink || s.Do == DropLink
}

// ofEarlier are the steps that say something of a system, where another one may be there since the caller read.
func (d *document) ofEarlier(seen uint64, steps []Step) []Conflict {
	var out []Conflict
	for i := range steps {
		s := &steps[i]
		if !s.ofSystem() {
			continue
		}
		key := d.Things[s.Thing].address()
		if s.At != nil {
			key = *s.At
		}
		address := d.Addresses[key]
		doubt := address.doubtSince(seen)
		if doubt == "" && address.wayChanged(seen) {
			doubt = DoubtUnconfirmed
		}
		if doubt != "" {
			out = append(out, Conflict{Step: i, Doubt: doubt, Revision: d.Revision}) //nolint:exhaustruct // No value of a field is in its way.
		}
	}
	return out
}

// words are all of them: the usual ones first, and then those of the person by their letters.
func (d *document) words() []CardWord {
	standard := StandardWords()
	out := make([]CardWord, 0, len(standard)+len(d.Words))
	for _, word := range standard {
		word = d.wordOf(word.ID)
		out = append(out, CardWord{ID: word.ID, Label: word.Label, Production: word.Production})
	}
	for key, word := range d.Words {
		if _, usual := standardWord(key.ID); key.Source == Person && !usual {
			out = append(out, CardWord{ID: key.ID, Label: word.Label, Production: word.Production})
		}
	}
	slices.SortFunc(out[len(standard):], func(a, b CardWord) int {
		return cmp.Or(cmp.Compare(textfold.Fold(a.Label), textfold.Fold(b.Label)), cmp.Compare(a.ID, b.ID))
	})
	return out
}

// Card is the card of a connection as it is now. It makes none, and waits for nothing.
func (s *Service) Card(plugin, connection string) Card {
	doc := s.Snapshot().doc
	card := Card{Revision: doc.Revision, Words: doc.words(), Tags: []CardTag{}, Links: []CardLink{}} //nolint:exhaustruct // Nothing else is said yet.
	if s.readOnly() {
		card.Locked = ErrNewer.Error()
	}
	key := AddressKey{Plugin: plugin, Connection: connection}
	if s.keeps(plugin) {
		card.Kept, card.Says = true, s.around.Load().says(key, doc.Addresses[key])
		return card
	}
	id, there := doc.at[key]
	if !there {
		return card
	}
	card.fill(doc.Marks[rowKey[ThingID]{ID: id, Source: Person}], doc.Addresses[key])
	return card
}

// fill puts in what is said. A favorite is of the place, and everything else of the system that was there then.
func (c *Card) fill(marks Marks, address Address) {
	c.Owner, c.Note = cardField(marks.Owner), cardField(marks.Note)
	c.Environment, c.Criticality = cardField(marks.Environment), cardField(marks.Criticality)
	c.Favourite = cardField(marks.Favourite)
	c.Favourite.Value = ""
	for field, said := range map[*CardField]uint64{
		&c.Owner: marks.Owner.Stamp.Said, &c.Note: marks.Note.Stamp.Said, &c.Environment: marks.Environment.Stamp.Said, &c.Criticality: marks.Criticality.Stamp.Said,
	} {
		if field.Set {
			field.Doubt = address.doubtSince(said)
		}
	}
	for _, key := range slices.Sorted(maps.Keys(marks.Tags)) {
		tag := marks.Tags[key]
		c.Tags = append(c.Tags, CardTag{Text: tag.Text, Revision: tag.Stamp.Rev, By: tag.Stamp.By, At: tag.Stamp.At, Doubt: address.doubtSince(tag.Stamp.Said)})
	}
	c.Links = cardLinks(marks.Links, address)
}

func cardLinks(links map[string]Link, address Address) []CardLink {
	out := make([]CardLink, 0, len(links))
	for id, link := range links {
		out = append(out, CardLink{
			ID: id, Title: link.Title, Address: link.Address, Revision: link.Stamp.Rev, By: link.Stamp.By, At: link.Stamp.At, Doubt: address.doubtSince(link.Stamp.Said),
		})
	}
	slices.SortFunc(out, func(a, b CardLink) int {
		return cmp.Or(cmp.Compare(textfold.Fold(a.Title), textfold.Fold(b.Title)), cmp.Compare(a.Address, b.Address), cmp.Compare(a.ID, b.ID))
	})
	return out
}

func cardField[T ~string](field Field[T]) CardField {
	return CardField{Set: field.Set, Value: string(field.Value), Revision: field.Stamp.Rev, By: field.Stamp.By, At: field.Stamp.At, Doubt: ""}
}

// cardBytes is how much what is said on a card takes at most when it is told. A window is told a card in one answer of at most 64 KiB, with up to 36 words beside it: one that is over that
// could not be shown, and so not be made smaller.
const cardBytes = 44 << 10

// overCardBytes refuses a change that makes a card larger than a window can be told.
func (d *draft) overCardBytes() error {
	size := func(marks Marks) int {
		var card Card
		card.fill(marks, Address{}) //nolint:exhaustruct // No evidence: a doubt takes little.
		raw, err := json.Marshal(card)
		if err != nil {
			return 0
		}
		return len(raw)
	}
	for at := range d.touched {
		if at.Table == tableGroups {
			if err := d.overFolderBytes(rowOf[string](at)); err != nil {
				return err
			}
		}
		if at.Table != tableMarks {
			continue
		}
		key := rowOf[ThingID](at)
		if after := size(d.doc.Marks[key]); after > cardBytes && after > size(d.base.Marks[key]) {
			return RefusalError("There is too much on this card. Take something off it first.")
		}
	}
	return nil
}

// keeps says that a plugin keeps the cards of its connections itself.
func (s *Service) keeps(plugin string) bool { return slices.Contains(s.options.Keepers, plugin) }

// ofFolder is whether a step is of the place of a connection in a folder, which is the person's here whoever keeps the card of the connection.
func (s *Step) ofFolder() bool {
	return s.Do == AddMember || s.Do == KeepOut || s.Do == DropMember || s.Do == Move && s.Group != ""
}

// keptElsewhere refuses steps that say something of a connection whose plugin keeps the cards itself: two would say different things of it.
func (s *Service) keptElsewhere(doc *document, steps []Step) error {
	for i := range steps {
		if steps[i].ofFolder() {
			continue
		}
		plugin := doc.Things[steps[i].Thing].Plugin
		if steps[i].At != nil {
			plugin = steps[i].At.Plugin
		}
		if s.keeps(plugin) {
			name := s.appName(plugin, s.around.Load().apps[plugin])
			return RefusalError(name + " keeps what is said of its connections itself. Change it there.")
		}
	}
	return nil
}
