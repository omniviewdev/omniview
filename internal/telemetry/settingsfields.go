package telemetry

import (
	"errors"
	"net/http"
	"regexp"
	"strings"

	"golang.org/x/net/http/httpguts"
)

// Errors from ParseEndpointHeader. They name no part of the value.
var (
	errHeaderForm     = errors.New("endpoint header is not in the form Name: value")
	errHeaderName     = errors.New("endpoint header name is not a valid HTTP header name")
	errHeaderValue    = errors.New("endpoint header value is empty or not a valid HTTP header value")
	errHeaderReserved = errors.New("endpoint header name is one the exporter sets itself")
)

// ParseEndpointHeader splits the telemetry.endpoint_header setting, "Name: value", into the
// header the exporters send with every request to the user's endpoint. An empty setting
// means no header.
func ParseEndpointHeader(s string) (string, string, error) {
	if strings.TrimSpace(s) == "" {
		return "", "", nil
	}
	name, value, ok := strings.Cut(s, ":")
	if !ok {
		return "", "", errHeaderForm
	}
	name, value = strings.TrimSpace(name), strings.TrimSpace(value)
	if !httpguts.ValidHeaderFieldName(name) {
		return "", "", errHeaderName
	}
	if value == "" || !httpguts.ValidHeaderFieldValue(value) {
		return "", "", errHeaderValue
	}
	switch http.CanonicalHeaderKey(name) {
	case "Content-Type", "Content-Encoding", "Content-Length", "User-Agent":
		return "", "", errHeaderReserved
	}
	return name, value, nil
}

// FormatEndpointHeader is the setting value for a header name and value.
func FormatEndpointHeader(name, value string) string {
	if value == "" {
		return ""
	}
	if name == "" {
		name = "Authorization"
	}
	return name + ": " + value
}

var deploymentTagPattern = regexp.MustCompile(`^[a-z0-9-]{1,32}$`)

// IsValidDeploymentTag reports whether tag may be used as telemetry.deployment_tag: empty,
// or 1 to 32 lower-case letters, digits and hyphens (plan 01 §2.3).
func IsValidDeploymentTag(tag string) bool {
	return tag == "" || deploymentTagPattern.MatchString(tag)
}
