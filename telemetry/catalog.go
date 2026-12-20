package telemetry

import _ "embed"

// catalogMD is the catalogue telemetry-codegen writes from registry.yaml. It is embedded from gen/, which `task telemetry:gen`
// replaces whole, so the binary carries the file as generated: CI checks that gen/ matches the registry (`task check:telemetry`),
// and this file names no copy of it.
//
//go:embed gen/CATALOG.md
var catalogMD string

// Catalog is the generated telemetry catalogue (gen/CATALOG.md), in Markdown: everything Omniview may record about itself, and
// what of it each level uploads. It is the text `omniview --telemetry-catalog` prints and Settings › Privacy & diagnostics shows.
func Catalog() string { return catalogMD }
