package clockformat

import "testing"

func TestTagIsTheAppsLanguageInTheRegionWithTheHoursOfThePattern(t *testing.T) {
	for _, each := range []struct{ region, pattern, want string }{
		{"US", "h a", "en-US-u-hc-h12"},
		{"US", "HH", "en-US-u-hc-h23"},
		{"DE", "HH 'Uhr'", "en-DE-u-hc-h23"},
		{"419", "h a", "en-419-u-hc-h12"},
		{"", "h a", ""},
		{"US", "", ""},
		{`US"</script>`, "h a", ""},
	} {
		if got := tag(each.region, each.pattern); got != each.want {
			t.Errorf("tag(%q, %q) = %q, want %q", each.region, each.pattern, got, each.want)
		}
	}
}
