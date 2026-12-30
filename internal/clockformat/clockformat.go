// Package clockformat tells a window how the person's system writes a date and a clock. A web view knows the system's language and its zone, and neither the region
// that the person chose nor the switch between 12 and 24 hours.
package clockformat

import (
	"regexp"
	"strings"
)

var region = regexp.MustCompile(`^(?:[A-Z]{2}|[0-9]{3})$`)

// tag is the BCP 47 tag of the app's own language, English, as it is written in the region and with the hours of the pattern (one of Unicode's: `h a`, `HH`).
func tag(code, pattern string) string {
	if !region.MatchString(code) || pattern == "" {
		return ""
	}
	hours := "h12"
	if strings.ContainsAny(pattern, "Hk") {
		hours = "h23"
	}
	return "en-" + code + "-u-hc-" + hours
}

// BootScript puts the tag on the document as its language, where the kit's `timeText` reads it, before any other script runs. It is empty where the system says nothing: the
// page then goes by the region of the web view's language.
func BootScript() string {
	language := system()
	if language == "" {
		return ""
	}
	return `<script>document.documentElement.lang="` + language + `"</script>`
}
