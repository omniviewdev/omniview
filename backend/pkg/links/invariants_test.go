package links

import (
	"bytes"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// checkInvariants fails when the tables of the index disagree with one another: every number that names a record names a live one that names it back, what a connection is charged is what its
// records cost, the texts are held as often as things name them, and nothing is held that nothing needs. It reads the tables without the locks, so it is for a test that has stopped the index.
func checkInvariants(t *testing.T, x *Index) {
	t.Helper()
	var total, resources int64
	for _, sh := range *x.list.Load() {
		checkShard(t, sh)
		total += sh.used
		resources += int64(sh.count)
	}
	assert.Equal(t, total, x.total.Load(), "the account of the index is what its connections are charged")
	assert.Equal(t, resources, x.resources.Load())
}

func checkShard(t *testing.T, sh *shard) {
	t.Helper()
	live := make(map[uint32]bool)
	textUses := make(map[uint32]uint32)
	var used int64
	for id := 1; id < len(sh.res); id++ {
		r := &sh.res[id]
		if r.unit == nil {
			assert.Empty(t, r.keys, "a free record holds no key")
			continue
		}
		live[ref(id)] = true
		used += costResource + int64(len(r.name)+len(r.incarnation)) + int64(len(r.keys))*costKey
		textUses[r.scope]++
		assert.Equal(t, ref(id), sh.names[nameKey{typ: r.typ, scope: r.scope, name: r.name}], "a resource is found by its name")
		require.Less(t, int(r.pos), len(r.unit.members), "a resource has a place in its unit")
		assert.Equal(t, ref(id), r.unit.members[r.pos], "and its unit names it back")
		for i, held := range r.keys {
			v := &sh.values[held.value]
			require.Less(t, int(held.pos), len(v.posts), "a key has a place in the list of its value")
			assert.Equal(t, posting{res: ref(id), rel: held.rel}, v.posts[held.pos], "and the value names it back")
			textUses[held.rel]++
			if i > 0 {
				assertKeyOrder(t, sh, r.keys[i-1], held)
			}
		}
	}
	assert.Equal(t, len(live), sh.count)
	assert.Len(t, sh.names, sh.count, "every resource has one name and every name one resource")
	checkValues(t, sh, live, textUses, &used)
	for _, c := range sh.cells {
		textUses[c.typID]++
		used += checkUnits(t, sh, c, live)
	}
	for id := 1; id < len(sh.strs.items); id++ {
		item := sh.strs.items[id]
		assert.Equal(t, textUses[ref(id)], item.refs, "a text is held as often as things name it: %q", item.text)
		if item.refs > 0 {
			used += int64(len(item.text)) + costText
			assert.Equal(t, ref(id), sh.strs.ids[item.text])
		}
	}
	assert.Equal(t, used, sh.used, "a connection is charged what its records cost")
	assertDistinct(t, sh.free, "free resources")
	assertDistinct(t, sh.vfree, "free values")
	for _, id := range sh.free {
		assert.Nil(t, sh.res[id].unit, "a free record is free")
	}
}

func checkUnits(t *testing.T, sh *shard, c *cell, live map[uint32]bool) int64 {
	t.Helper()
	var used int64
	listing := c.omitted
	for name, u := range c.units {
		used += costUnit + int64(len(name))
		assert.Equal(t, name, u.name)
		if u.listing {
			listing++
		} else {
			assert.NotEmpty(t, u.members, "an empty unit is held only while listing")
		}
		for _, id := range u.members {
			assert.True(t, live[id], "a unit names the live resources it holds")
			assert.Same(t, u, sh.res[id].unit)
		}
	}
	assert.Equal(t, listing, c.listing)
	return used
}

// checkValues checks the values of a shard against the resources. It adds what they cost to used, and what they name to textUses.
func checkValues(t *testing.T, sh *shard, live map[uint32]bool, textUses map[uint32]uint32, used *int64) {
	t.Helper()
	held := 0
	for vid := 1; vid < len(sh.values); vid++ {
		v := &sh.values[vid]
		if len(v.posts) == 0 {
			assert.True(t, slices.Contains(sh.vfree, ref(vid)), "a value that nothing carries is free")
			continue
		}
		held++
		*used += costValue
		textUses[v.kind]++
		assert.Equal(t, ref(vid), sh.byDigest[v.digest], "a value is found by its digest")
		for pos, p := range v.posts {
			require.True(t, live[p.res], "a value names the live resources that carry it")
			found := false
			for _, entry := range sh.res[p.res].keys {
				found = found || (entry.value == ref(vid) && entry.rel == p.rel && int(entry.pos) == pos)
			}
			assert.True(t, found, "and the resource names the value back")
		}
	}
	assert.Len(t, sh.byDigest, held)
}

// assertKeyOrder fails when two keys of a resource that follow each other are not in the order the index keeps them in, by the digest of the value and then the text of the relationship.
func assertKeyOrder(t *testing.T, sh *shard, before, after keyEntry) {
	t.Helper()
	order := bytes.Compare(sh.values[before.value].digest[:], sh.values[after.value].digest[:])
	if order == 0 {
		order = strings.Compare(sh.strs.get(before.rel), sh.strs.get(after.rel))
	}
	assert.Negative(t, order, "the keys of a resource are in order and none twice")
}

func assertDistinct(t *testing.T, ids []uint32, what string) {
	t.Helper()
	seen := make(map[uint32]bool, len(ids))
	for _, id := range ids {
		assert.False(t, seen[id], "%s are listed once", what)
		seen[id] = true
	}
}
