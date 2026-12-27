// Package buildcredential holds the credential that CI signs into an official build (build/credential/sign.mjs).
//
// The ingest gateway gives installs of an official build higher limits. The credential is not a secret: it is in every
// published binary. A build without one still registers.
package buildcredential

import "net/http"

// Header carries the credential on POST /v1/register. It is a header and not a body field: the gateway refuses a body with
// a field that it does not know, and one from before the credential ignores the header.
const Header = "Omniview-Build-Credential"

// Value is the credential of this build, or empty.
var Value = "" //nolint:gochecknoglobals // set at link time

// AddTo adds this build's credential to the headers of a registration.
func AddTo(h http.Header) {
	if Value != "" {
		h.Set(Header, Value)
	}
}
