package devdiag

import "regexp"

// Commands that take a password as an argument whose flag does not say so. They are found in a command line and in the list of arguments
// that a container has, ["redis-cli","-a","…"].
const (
	// upToFlag is what stands between the name of a command and its flag: nothing that ends the command.
	upToFlag = `\b(?:[^\n|;&]|&[^&\s])*?[\s"']`
	// nextArgument is what parts a flag from its value in a list of arguments.
	nextArgument = `\\*["'],\s*`
	// inDouble, inSingle and inEscaped are what stands in quotes up to the one that ends it, or to the end of the line.
	inDouble  = `(?:[^"\\\n]|\\.)+"?`
	inSingle  = `[^'\n]+'?`
	inEscaped = `(?:[^"\\\n]|\\[^"\\\n])+(?:\\+")?`
	// argument is one character of an argument that no quote opens.
	argument = `(?:\\+[^\s"'\\]|[^\s"'\\])`
	// loginArgument is a name and a password as one argument. A name alone is no credential: curl asks for the rest.
	loginArgument = `(?:"[^\s:"]+:` + inDouble + `|'[^\s:']+:` + inSingle + `|\\+"[^\s:"\\]+:` + inEscaped + `|[^\s:"'\\]+:` + argument + `+)`
)

var (
	// curl -u name:password, also after other short flags (-sSu) and right before the name.
	curlUser = regexp.MustCompile(`(\bcurl` + upToFlag + `(?:-[A-Za-z]*u(?:[ \t]*|` + nextArgument + `)|--user(?:[ \t]+|=|` + nextArgument + `)))` + loginArgument)
	// The same for the proxy, which one command can have beside the other.
	curlProxy = regexp.MustCompile(`(\bcurl` + upToFlag + `(?:-[A-Za-z]*U(?:[ \t]*|` + nextArgument + `)|--proxy-user(?:[ \t]+|=|` + nextArgument + `)))` + loginArgument)
	// redis-cli -a password. The placeholder stands first, so that reading a text twice takes no more of it.
	redisPassword = regexp.MustCompile(`(\b(?:redis|valkey)-cli` + upToFlag + `(?:-a|--pass)(?:[ \t]+|` + nextArgument + `))` +
		`(?:` + regexp.QuoteMeta(redacted) + `|"` + inDouble + `|'` + inSingle + `|\\+"` + inEscaped + `|[^\s"'\\,;<>]` + argument + `*)`)
)
