package plugin

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/appstate"
	"github.com/omniviewdev/omniview/internal/credentialstore"
	"github.com/omniviewdev/omniview/internal/keycustody"
)

// The list of erasures owed is a file with a form of its own (credential_owed.go): a header, the owners one to a line, in
// order and each once, and the SHA-256 of all of it. Nothing but that form is a list, so that damage does not pass for
// another list. The helpers here make the bytes of a list without the code that reads and writes it, so that these tests
// do not share a mistake of it.

const (
	// owedTestHeader and owedTestDigest are the first line of a list and the start of its last, as the form says them.
	owedTestHeader = "omniview-credentials-owed 1\n"
	owedTestDigest = "sha256 "
)

// owedWithDigest is the bytes of a file whose lines are body, whatever they are, and the digest line that the form puts
// after them. The files that a test wants to be refused for what they say, and not for a digest that does not fit, are
// made with it.
func owedWithDigest(body string) []byte {
	digest := sha256.Sum256([]byte(body))
	return []byte(body + owedTestDigest + hex.EncodeToString(digest[:]) + "\n")
}

// canonicalOwed is the bytes of the list of the owners: in byte order, each once. No owner makes the bytes that the host
// never writes, a list with nothing on it.
func canonicalOwed(owners ...string) []byte {
	sorted := slices.Compact(slices.Sorted(slices.Values(owners)))
	return owedWithDigest(owedTestHeader + strings.Join(append(sorted, ""), "\n"))
}

// turnedBit is the bytes with one bit of the byte at index turned.
func turnedBit(data []byte, index, bit int) []byte {
	turned := bytes.Clone(data)
	turned[index] ^= 1 << bit
	return turned
}

// longestOwedOwners are the owners of the longest list there is: as many as a list holds, each as long as an owner is.
func longestOwedOwners() []string {
	owners := make([]string, maxOwed)
	for i := range owners {
		owners[i] = fmt.Sprintf("%0*d", credentialstore.MaxOwnerBytes, i)
	}
	return owners
}

// damagedList is a file that is not a list, as the bytes it holds.
type damagedList struct {
	name string
	data []byte
}

// damagedLists are contents that a list must not have. Each holds something that a list could hold, damaged in one way,
// and most have the digest that fits what they hold, so that what is refused is what they say and not the digest.
func damagedLists() []damagedList {
	flux := canonicalOwed("flux")
	owners513 := make([]string, maxOwed+1)
	for i := range owners513 {
		owners513[i] = fmt.Sprintf("p%04d", i)
	}
	longest := canonicalOwed(longestOwedOwners()...)
	digestAt := len(flux) - (len(owedTestDigest) + owedDigestHex + 1)
	return []damagedList{
		{"an empty file", nil},
		{"white space only", []byte(" \n\t\n")},
		{"garbage", []byte("garbage")},
		{"a list in JSON", []byte(`{"version":1,"owners":["flux"]}` + "\n")},
		{"cut after the header", flux[:len(owedTestHeader)]},
		{"cut inside an owner", flux[:len(owedTestHeader)+2]},
		{"cut inside the digest", flux[:len(flux)-10]},
		{"without its last line feed", flux[:len(flux)-1]},
		{"a line feed after the digest", append(bytes.Clone(flux), '\n')},
		{"text after the digest", append(bytes.Clone(flux), "text"...)},
		{"a second list after the first", slices.Concat(flux, canonicalOwed("other"))},
		{"another version", owedWithDigest("omniview-credentials-owed 2\nflux\n")},
		{"no header", owedWithDigest("flux\n")},
		{"another header", owedWithDigest("omniview-credentials-owed-draft 1\nflux\n")},
		{"a bit turned inside an owner", turnedBit(flux, len(owedTestHeader), 0)},
		{"a bit turned in the digest", turnedBit(flux, len(flux)-2, 0)},
		{"a digest that is not the list's", slices.Concat(flux[:digestAt], canonicalOwed("other")[len(owedTestHeader)+len("other\n"):])},
		{"a digest in capitals", slices.Concat(flux[:digestAt+len(owedTestDigest)], bytes.ToUpper(flux[digestAt+len(owedTestDigest):]))},
		{"no owner", canonicalOwed()},
		{"an owner with no name", owedWithDigest(owedTestHeader + "\nflux\n")},
		{"an owner of 129 bytes", owedWithDigest(owedTestHeader + strings.Repeat("a", credentialstore.MaxOwnerBytes+1) + "\n")},
		{"an owner with a space in it", owedWithDigest(owedTestHeader + "a b\n")},
		{"an owner that is a path", owedWithDigest(owedTestHeader + "../flux\n")},
		{"the host's own owner, which is no plugin", owedWithDigest(owedTestHeader + credentialstore.HostOwner + "\n")},
		{"an owner with a NUL in it", owedWithDigest(owedTestHeader + "flux\x00\n")},
		{"owners out of order", owedWithDigest(owedTestHeader + "other\nflux\n")},
		{"an owner named twice", owedWithDigest(owedTestHeader + "flux\nflux\n")},
		{"more owners than a list holds", owedWithDigest(owedTestHeader + strings.Join(owners513, "\n") + "\n")},
		{"the line ends of another system", bytes.ReplaceAll(flux, []byte("\n"), []byte("\r\n"))},
		{"a byte order mark first", slices.Concat([]byte("\xEF\xBB\xBF"), flux)},
		{"the longest list and a byte after it", append(bytes.Clone(longest), '\n')},
		{"a file many times larger than any list", bytes.Repeat(longest, 4)},
	}
}

func TestAListHasOneForm(t *testing.T) {
	const want = "omniview-credentials-owed 1\n" +
		"flux\n" +
		"other\n" +
		"sha256 a4f4d4049e4b9a91abd045e06560f8f6d6f1faec95d8252f872a43f677921e52\n"

	assert.Equal(t, want, string(encodeOwed([]string{"flux", "other"})), "what the host writes, byte for byte")
	assert.Equal(t, want, string(canonicalOwed("other", "flux", "other")), "and what the helper of these tests makes, which shares no code with it")
	owners, err := parseOwed([]byte(want))
	require.NoError(t, err)
	assert.Equal(t, []string{"flux", "other"}, owners)
}

// Whatever the host puts on the list, and takes off it, the file is the form of the owners that are then on it.
func TestWhatTheHostWritesIsTheFormOfTheOwnersOnTheList(t *testing.T) {
	svc := appstate.NewTestService(t)
	list := &owedList{root: svc.RootDir(), fault: nil, unsynced: false}
	path := filepath.Join(svc.Root(), owedFile)
	var owed []string

	for _, owner := range []string{"zeta", "alpha", "Flux", "a.b-c_d", "alpha"} {
		require.NoError(t, list.add(owner))
		owed = append(owed, owner)
		data, err := os.ReadFile(path)
		require.NoError(t, err)
		require.Equal(t, canonicalOwed(owed...), data, "after %s was added", owner)
	}
	for _, owner := range []string{"alpha", "zeta", "Flux"} {
		require.NoError(t, list.remove(owner))
		owed = slices.DeleteFunc(owed, func(other string) bool { return other == owner })
		data, err := os.ReadFile(path)
		require.NoError(t, err)
		require.Equal(t, canonicalOwed(owed...), data, "after %s was removed", owner)
	}
	require.NoError(t, list.remove("a.b-c_d"))
	assert.NoFileExists(t, path, "the host does not write a list with nothing on it: it removes the file")
}

// A bit turned inside an ID would owe another ID; a bit turned in the digest owes nothing wrong either, and both are told
// from a list. Every bit of the file is turned, one at a time, and no file that results is read as a list, whichever list.
func TestEverySingleBitTurnedInAListIsFound(t *testing.T) {
	for name, owners := range map[string][]string{
		"one owner":           {"flux"},
		"two owners":          {"flux", "other"},
		"names of every kind": {"A9", "a.b", "c_d", "e-f"},
	} {
		t.Run(name, func(t *testing.T) {
			valid := canonicalOwed(owners...)
			read, err := parseOwed(valid)
			require.NoError(t, err, "precondition: the list is one")
			require.Equal(t, slices.Compact(slices.Sorted(slices.Values(owners))), read)

			var passed []string
			for index := range valid {
				for bit := range 8 {
					_, err = parseOwed(turnedBit(valid, index, bit))
					if err == nil {
						passed = append(passed, fmt.Sprintf("byte %d (%q) bit %d", index, valid[index], bit))
					}
				}
			}
			assert.Empty(t, passed, "of %d single-bit changes of the list, these were read as a list", len(valid)*8)
		})
	}
}

func TestAListCutShortOrGoneOnAfterItsEndIsNotAList(t *testing.T) {
	valid := canonicalOwed("flux", "other")

	var passed []string
	for length := range valid { // every length shorter than the list, none included
		if _, err := parseOwed(valid[:length]); err == nil {
			passed = append(passed, fmt.Sprintf("cut to %d bytes", length))
		}
	}
	for extra := range 256 {
		if _, err := parseOwed(append(bytes.Clone(valid), byte(extra))); err == nil {
			passed = append(passed, fmt.Sprintf("byte %d after the list", extra))
		}
	}

	assert.Empty(t, passed, "these were read as a list")
}

func TestWhatIsNotTheFormOfAListIsNotOne(t *testing.T) {
	for _, damaged := range damagedLists() {
		t.Run(damaged.name, func(t *testing.T) {
			owners, err := parseOwed(damaged.data)

			require.ErrorIs(t, err, ErrOwedListUnreadable)
			assert.Nil(t, owners)
		})
	}
}

// The longest list there is is read, and one byte more is not a list: a file as long as the longest list that goes on after
// it is not that list with something after it ignored, and a file many times as long is refused without being read whole.
func TestTheLongestListThereCanBeIsReadAndNoMore(t *testing.T) {
	owners := longestOwedOwners()
	longest := canonicalOwed(owners...)
	require.Len(t, longest, maxOwedBytes, "precondition: this is the longest list")
	svc := appstate.NewTestService(t)
	list := &owedList{root: svc.RootDir(), fault: nil, unsynced: false}
	path := filepath.Join(svc.Root(), owedFile)

	require.NoError(t, os.WriteFile(path, longest, 0o600))
	read, err := list.read()
	require.NoError(t, err)
	assert.Equal(t, owners, read)

	for name, data := range map[string][]byte{
		"a byte after the longest list":          append(bytes.Clone(longest), '\n'),
		"several times the longest list":         bytes.Repeat(longest, 4),
		"the longest list without its last byte": longest[:len(longest)-1],
	} {
		require.NoError(t, os.WriteFile(path, data, 0o600))
		_, err = list.read()
		assert.ErrorIs(t, err, ErrOwedListUnreadable, name)
	}
}

// The store names an owner of letters, digits, '.', '_' and '-', 1 to credentialstore.MaxOwnerBytes of them, and the list
// writes out that rule for itself. The two are asked the same thing of every byte and of the lengths at the edges, and say
// the same.
func TestTheListNamesOwnersAsTheStoreDoes(t *testing.T) {
	ctx := context.Background()
	svc := appstate.NewTestService(t)
	store, err := credentialstore.Open(ctx, svc.RootDir(), keycustody.Unavailable{}, time.Now)
	require.NoError(t, err)
	// The store refuses an owner that it cannot name before it looks at anything else, and answers nil for one that it can.
	storeNames := func(owner string) bool { return !errors.Is(store.EraseOwner(ctx, owner), credentialstore.ErrInvalid) }

	for b := range 256 {
		owner := string([]byte{byte(b)})
		assert.Equal(t, storeNames(owner), validOwedOwner(owner), "the byte %#x", b)
	}
	for _, length := range []int{0, 1, credentialstore.MaxOwnerBytes, credentialstore.MaxOwnerBytes + 1} {
		owner := strings.Repeat("a", length)
		assert.Equal(t, storeNames(owner), validOwedOwner(owner), "%d bytes", length)
	}
}
