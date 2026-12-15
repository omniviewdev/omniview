package links

import (
	"encoding/hex"
	"strings"
	"testing"
	"unsafe"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestADigestNamesAKindAndAValueTogetherAndNeverTheOneForTheOther(t *testing.T) {
	again := DigestOf(kindSerial, "sn-1")
	assert.Equal(t, DigestOf(kindSerial, "sn-1"), again)
	assert.NotEqual(t, DigestOf(kindSerial, "sn-1"), DigestOf(kindSerial, "sn-2"))
	assert.NotEqual(t, DigestOf(kindSerial, "sn-1"), DigestOf(kindHost, "sn-1"), "the same value of another kind is another key")
	assert.NotEqual(t, DigestOf("ab", "c"), DigestOf("a", "bc"), "a kind never runs into a value")
	assert.NotEqual(t, DigestOf(kindSerial, ""), DigestOf(kindSerial, "\x00"))
}

func TestADigestIsTheSameWhateverTheSizeOfWhatItNamesIsAndItsValueIsPinned(t *testing.T) {
	long := strings.Repeat("v", 3*digestScratch)
	first := DigestOf(kindSerial, long)
	assert.Equal(t, first, DigestOf(kindSerial, long), "a key that does not fit the scratch buffer is hashed as one that does")
	assert.NotEqual(t, DigestOf(kindSerial, long), DigestOf(kindSerial, long[1:]))
	// What the index holds and what the hub asks for are made by this one function, so a change of it is a change of every digest: the value of a known key is pinned.
	pinned := DigestOf("acme.serial", "sn-1")
	assert.Equal(t, "5599695394f92f6d13713e1d60cb2cdf", hex.EncodeToString(pinned[:]))
}

func TestTheIndexHoldsNoValueOfAnyKindAndOnlyTheDigestOfIt(t *testing.T) {
	const (
		hashed = "h1:3f2a9c0de1b84a7f6c5d4e3b2a190817f6e5d4c3b2a1908f7e6d5c4b3a291807"
		plain  = "arn:aws:acm:eu-west-1:111122223333:certificate/0f1e2d3c-aaaa-bbbb-cccc-0123456789ab"
		name   = "dns.example.test"
	)
	x := newOpen(t)
	list(x, from("east", "gadgets", 1), epoch(),
		member("g-1", holds(kindToken, hashed), refers(kindSerial, plain, relUses), holds(kindHost, name)))

	held := memoryText(x)
	assert.NotContains(t, held, hashed, "the keyed hash that stands in for the value of a sensitive kind is not held either: its digest is")
	assert.NotContains(t, held, hashed[:12])
	assert.NotContains(t, held, plain, "no value of any kind is held")
	assert.NotContains(t, held, plain[:20])
	assert.NotContains(t, held, name)
	require.Contains(t, held, "g-1", "the search finds what the index does hold: the name of a resource")
	assert.Contains(t, held, kindToken, "and the kinds")
	assert.Contains(t, held, "gadgets", "and the types")
	assert.Equal(t, []Hit{hit("east", "gadgets", "g-1", "")}, hits(x, kindToken, hashed), "a lookup by the value finds it all the same: the caller names the value, and the index compares digests")
}

func TestTheCostsOfTheIndexAreNotBelowTheRecordsTheyAreOf(t *testing.T) {
	assert.GreaterOrEqual(t, int64(costResource), int64(unsafe.Sizeof(resource{})+unsafe.Sizeof(nameKey{})), "a resource is its record and its place in the map that finds it")
	assert.GreaterOrEqual(t, int64(costKey), int64(unsafe.Sizeof(keyEntry{})+unsafe.Sizeof(posting{})), "a key is its entry and its posting")
	assert.GreaterOrEqual(t, int64(costValue), int64(unsafe.Sizeof(value{})+unsafe.Sizeof(Digest{})+unsafe.Sizeof(uint32(0))), "a value is its record and its place in the map that finds it")
	assert.GreaterOrEqual(t, int64(costText), int64(unsafe.Sizeof(strItem{})+unsafe.Sizeof("")+unsafe.Sizeof(uint32(0))), "a text is its record and its place in the map that finds it")
}

func TestATextIsHeldOnceAndLetGoWhenNothingNamesIt(t *testing.T) {
	table := newStrTable()

	first, added := table.intern("ns=a")
	assert.Positive(t, added)
	again, addedAgain := table.intern("ns=a")
	assert.Equal(t, first, again)
	assert.Zero(t, addedAgain, "a text that is held is not held twice")
	empty, addedEmpty := table.intern("")
	assert.Zero(t, empty, "the empty text is number zero, which nothing holds")
	assert.Zero(t, addedEmpty)
	assert.Zero(t, table.release(empty))

	assert.Zero(t, table.release(first), "one naming is let go and another remains")
	assert.Equal(t, added, table.release(first), "the last is let go, and what it held is given back")
	_, held := table.lookup("ns=a")
	assert.False(t, held)
	reused, _ := table.intern("ns=b")
	assert.Equal(t, first, reused, "a number that was let go is used again")
	assert.Equal(t, "ns=b", table.get(reused))
}
