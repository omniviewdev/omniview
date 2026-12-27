package agentout

import (
	"regexp"
	"strings"

	"github.com/omniviewdev/omniview/internal/devdiag"
)

// The address of a database as some drivers write it, user:password@tcp(host)/database, has no scheme, so the patterns
// of a log do not find its password.
var (
	// A password with spaces: the user begins as a name does, after a space, a quote or an equals sign, and the password
	// is on the line of the address. It may hold what an address is made of, so it is looked for first.
	addressSpaced = regexp.MustCompile(`((?:^|[\s"'=])[A-Za-z_][\w.-]*:)[^\s\[][^\[\n]*?[ \t][^\[\n]*[^\s\[](@(?:tcp|udp|unix)\()`)
	// A password with no space in it: the user is the word before the first colon of the address, so that what stands
	// earlier on a line, a time among it, is kept.
	addressWord = regexp.MustCompile(`([^\s:/@"'=(\[]+:)[^\s]+(@(?:tcp|udp|unix)\()`)
)

// redactLines is the rule of every text: the patterns of a log, and the password of a driver's address.
func redactLines(text string) string {
	text = devdiag.RedactLines(text)
	// Almost no text holds such an address, and the patterns read the whole of one that does.
	if !strings.Contains(text, "@tcp(") && !strings.Contains(text, "@udp(") && !strings.Contains(text, "@unix(") {
		return text
	}
	const hidden = "${1}" + Redacted + "${2}"
	return addressWord.ReplaceAllString(addressSpaced.ReplaceAllString(text, hidden), hidden)
}
