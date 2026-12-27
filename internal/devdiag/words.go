package devdiag

import (
	"regexp"
	"strings"
)

// sentenceWords are the words that stand after a flag or the name of a field in what a tool says of it: "--token is required",
// "tls.privateKey: Required value", "--password string". A credential that is one of them is not found.
const sentenceWords = ` a an and are argument arguments as at authentication authorization be but by can cannot can't could deprecated did does duplicate either empty expected
	expired failed flag flags for forbidden found from given has have if ignored in instead insecure int invalid is it may missing must
	needs no nor not of protection on only option options or parameter parameters passed provided required requires set should specified string
	stringarray strings that the then this to too unknown unsupported used via was were when which will with without `

// isSentence says whether what a pattern took for a credential is a word of a sentence. kept is the text before it. One in quotes, or
// right after "=", is a value.
func isSentence(kept, value string) bool {
	if last := kept[len(kept)-1]; last != ' ' && last != '\t' || strings.HasSuffix(strings.TrimRight(kept, " \t"), "=") {
		return false
	}
	word := strings.ToLower(strings.TrimRight(value, ".:!?)"))
	return isListed(word)
}

func isListed(word string) bool {
	for listed := range strings.FieldsSeq(sentenceWords) {
		if listed == word {
			return true
		}
	}
	return false
}

// replace writes what the rule has for each credential that its pattern finds in text.
func (r rule) replace(text string) string {
	if !r.sentences {
		return r.pattern.ReplaceAllString(text, r.with)
	}
	var out []byte // set at the first credential
	from := 0
	for _, loc := range r.pattern.FindAllStringSubmatchIndex(text, -1) {
		if isSentence(text[loc[2]:loc[3]], text[loc[3]:loc[1]]) {
			continue
		}
		out = append(out, text[from:loc[0]]...)
		out = r.pattern.ExpandString(out, r.with, text, loc)
		from = loc[1]
	}
	if from == 0 {
		return text
	}
	return string(append(out, text[from:]...))
}

// loginPassword is the short flag that the tools which sign in to a registry have for a password. Elsewhere -p is something else.
var loginPassword = regexp.MustCompile(`(\b(?:docker|podman|nerdctl|buildah|skopeo|oras|crane|registry)\s+login\b[^\n|;&]*?\s-p[ \t=]?["']?)[^\s"',;-][^\s"',;]*`)

// basicLogin is a name and password as they are written after "basic auth".
var basicLogin = regexp.MustCompile(`(\b[Bb]asic [Aa]uth(?:entication)?[ \t]+(?:(?:for|as|user)[ \t]+)?["']?[^\s:"']+:)` + unquoted + `+`)

// withPassword is a password in a sentence, "connecting with password …", where no mark parts the word from its value.
var withPassword = regexp.MustCompile(`(\b[Ww]ith[ \t]+[Pp]ass(?:word|wd)[ \t]+["']?)` + unquoted + `+`)

// mayLogin says whether loginPassword, basicLogin or withPassword can match.
func mayLogin(text string) bool {
	return strings.Contains(text, "login") && strings.Contains(text, "-p") || strings.Contains(text, "asic auth") || strings.Contains(text, "asic Auth") ||
		strings.Contains(text, "ith pass") || strings.Contains(text, "ith Pass")
}
