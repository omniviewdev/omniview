package links

import "strings"

// strItem is a text that the table holds, and how many things name it.
type strItem struct {
	text string
	refs uint32
}

// strTable gives a number to each text that many things of a connection hold, so that a type, a scope, a kind or a relationship is held once and the things that name it hold four bytes.
// A text is kept while something names it and let go when nothing does, so that a plugin that makes many scopes in its life does not grow what a connection holds. Number zero is the
// empty text, which is never held. It is for the one connection that owns it, under that connection's lock.
type strTable struct {
	ids   map[string]uint32
	items []strItem
	free  []uint32
}

func newStrTable() strTable {
	return strTable{ids: make(map[string]uint32), items: []strItem{{text: "", refs: 0}}, free: nil}
}

// lookup returns the number of a text that is held, without naming it.
func (t *strTable) lookup(text string) (uint32, bool) {
	if text == "" {
		return 0, true
	}
	id, held := t.ids[text]
	return id, held
}

// intern names a text, holding it if nothing held it, and returns its number and how many bytes it holds now that it did not.
func (t *strTable) intern(text string) (uint32, int64) {
	if text == "" {
		return 0, 0
	}
	if id, held := t.ids[text]; held {
		t.items[id].refs++
		return id, 0
	}
	own := strings.Clone(text)
	item := strItem{text: own, refs: 1}
	var id uint32
	if n := len(t.free); n > 0 {
		id, t.free = t.free[n-1], t.free[:n-1]
		t.items[id] = item
	} else {
		id = ref(len(t.items))
		t.items = append(t.items, item)
	}
	t.ids[own] = id
	return id, int64(len(own)) + costText
}

// release lets go of one naming of a text, and returns how many bytes it no longer holds.
func (t *strTable) release(id uint32) int64 {
	if id == 0 {
		return 0
	}
	item := &t.items[id]
	item.refs--
	if item.refs > 0 {
		return 0
	}
	freed := int64(len(item.text)) + costText
	delete(t.ids, item.text)
	*item = strItem{text: "", refs: 0}
	t.free = append(t.free, id)
	return freed
}

// get returns the text of a number.
func (t *strTable) get(id uint32) string { return t.items[id].text }
