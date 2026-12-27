// Command appinfo prints the release that this source, built as the version stamped on it, compares itself as with a
// plugin's min_ide_version. The package of @omniviewdev/runtime records it.
package main

import (
	"fmt"
	"os"

	"github.com/omniviewdev/omniview/internal/version"
)

func main() {
	if _, err := fmt.Fprintln(os.Stdout, version.CompatibilityVersion()); err != nil {
		os.Exit(1)
	}
}
