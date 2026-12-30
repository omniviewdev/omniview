package telemetry

import (
	"strings"

	_ "embed"
)

// catalogMD is the catalogue telemetry-codegen writes from registry.yaml. It is embedded from gen/, which `task telemetry:gen`
// replaces whole, so the binary carries the file as generated: CI checks that gen/ matches the registry (`task check:telemetry`),
// and this file names no copy of it.
//
//go:embed gen/CATALOG.md
var catalogMD string

// The generator knows telemetry only, and its table of levels says "nothing". This says what the host sends besides.
const requestsNote = "Requests for updates and plugins are not telemetry: at every level, `off` included, they name the " +
	"app version, system and processor type."

// Catalog is the telemetry catalogue, in Markdown: everything Omniview may record about itself and what of it each level
// uploads, as generated in gen/CATALOG.md, with requestsNote ahead of the first section. It is the text
// `omniview --telemetry-catalog` prints and Settings › Privacy & diagnostics shows.
func Catalog() string { return strings.Replace(catalogMD, "\n## ", "\n"+requestsNote+"\n\n## ", 1) }
