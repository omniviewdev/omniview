package devdisk

import (
	"slices"
	"testing"
)

func TestParseLsofKeepsOnlyPaths(t *testing.T) {
	got := parseLsof([]byte("p12\nfcwd\nn/Users/a b/work\nftxt\nn/usr/bin/go\nftxt\nnpipe\np13\n"))
	if want := []string{"/Users/a b/work", "/usr/bin/go"}; !slices.Equal(got, want) {
		t.Fatalf("parseLsof = %q, want %q", got, want)
	}
}
