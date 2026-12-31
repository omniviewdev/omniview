package devdiag

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// textReaders are the ways that a text of more lines than one is read.
func textReaders() map[string]func(string) string {
	return map[string]func(string) string{
		"by lines": RedactLines[string],
		"one after another": func(text string) string {
			var follows Following
			lines := strings.Split(text, "\n")
			for i, line := range lines {
				lines[i] = Redact(follows.Hide(line))
			}
			return strings.Join(lines, "\n")
		},
		"as a whole": Redact,
		"in a string of a document": func(text string) string {
			encoded, _ := json.Marshal(map[string]string{"m": text})
			return Redact(string(encoded))
		},
	}
}

// endNames are names that end as each word of endWords and shortWords.
func endNames() []string {
	names := expandWords(endWords)
	for _, short := range expandWords(shortWords) {
		names = append(names, "db_"+short)
	}
	return names
}

// A name alone on its line announces its value, and a private key that begins there is still one: each line of it is hidden.
func TestAPrivateKeyUnderANameIsHiddenToItsEnd(t *testing.T) {
	key := []string{"-----BEGIN PRIVATE KEY-----", "QAZXSWEDCVFR", "TGBNHYUJMKIO", "-----END PRIVATE KEY-----"}
	for _, name := range append(endNames(), "password", "token") {
		for form, head := range map[string]string{
			"plain": "%s:", "literal": "%s: |", "folded": "%s: >", "stripped": "%s: |-", "nested": "tls:\n  %s:", "nested literal": "tls:\n  %s: |", "item": "- %s:", "quoted": "\"%s\":",
		} {
			indent := "\n" + strings.Repeat(" ", 6)
			text := fmt.Sprintf(head, name) + indent + strings.Join(key, indent) + "\nmode: kept"
			for how, read := range textReaders() {
				if how == "as a whole" {
					continue // Its pattern has the whole key before it.
				}
				got := read(text)
				for _, line := range []string{"QAZXSW", "TGBNHY", "END PRIVATE"} {
					require.NotContains(t, got, line, "%s, %s, %s", name, form, how)
				}
				require.Contains(t, got, "mode: kept", "%s, %s, %s", name, form, how)
			}
		}
	}
}

// severalLines writes a text of names, blocks, lists and private keys, with name where the names stand that are compared. What could
// be a secret in it is a marker of its own.
func severalLines(rng *rand.Rand, name string) (string, []string) {
	var lines, markers []string
	mark := func(before string) string {
		marker := fmt.Sprintf("QAZXSWEDCRFV%c%cTGBYHN", 'A'+len(markers)/26, 'A'+len(markers)%26)
		markers = append(markers, marker)
		return before + marker
	}
	for range 2 + rng.IntN(7) {
		at := strings.Repeat("  ", rng.IntN(4))
		names := []string{name, name, "password", "token", "region", "tls"}
		named := names[rng.IntN(len(names))]
		switch rng.IntN(10) {
		case 0, 1:
			lines = append(lines, at+named+":")
		case 2:
			lines = append(lines, at+named+[]string{": |", ": >", ": |-", ": >2"}[rng.IntN(4)])
		case 3:
			lines = append(lines, at+"- "+named+":")
		case 4:
			lines = append(lines, mark(at+named+": "))
		case 5:
			lines = append(lines, mark(at+"- "))
		case 6:
			lines = append(lines, at+"Authorization: Bearer", mark(at+"1234567890"))
		case 7:
			lines = append(lines, at+"-----BEGIN PRIVATE KEY-----", mark(at), mark(at), at+"-----END PRIVATE KEY-----")
		case 8:
			lines = append(lines, at+"-----BEGIN PRIVATE KEY-----", mark(at))
		default:
			lines = append(lines, mark(at))
		}
	}
	return strings.Join(lines, "\n"), markers
}

// A name that the rule knows hides no less of the lines around it than one that it does not know.
func TestAKnownNameHidesNoLessOfTheLinesUnderIt(t *testing.T) {
	names := endNames()
	for how, read := range textReaders() {
		t.Run(how, func(t *testing.T) {
			more := 0
			for seed := range uint64(6000) {
				name := names[seed%uint64(len(names))]
				text, markers := severalLines(rand.New(rand.NewPCG(seed, 7)), name)
				plain, _ := severalLines(rand.New(rand.NewPCG(seed, 7)), "zone")
				got, before := read(text), read(plain)
				for _, marker := range markers {
					require.False(t, strings.Contains(got, marker) && !strings.Contains(before, marker), "%q is readable in\n%s\nas\n%s", marker, text, got)
					if !strings.Contains(got, marker) && strings.Contains(before, marker) {
						more++
					}
				}
			}
			require.Greater(t, more, 500)
		})
	}
}

func TestAnEmptyValueStaysEmptyAndACountIsNoSecret(t *testing.T) {
	for _, text := range []string{`SENTRY_DSN: ""`, `DB_PASS=''`, `run --db-pass "" now`, `{\"db_pass\":\"\"}`} {
		require.Equal(t, text, Redact(text))
	}
	for _, name := range []string{"pass", "Pass", "PASS"} {
		require.False(t, SensitiveKey(name), name)
	}
	for _, name := range []string{"DB_PASS", "dbPass", "db-pass", "DBPass"} {
		require.True(t, SensitiveKey(name), name)
	}
}
