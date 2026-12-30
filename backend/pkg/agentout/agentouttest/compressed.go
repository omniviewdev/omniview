package agentouttest

import (
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"strings"
)

// HelmRelease is document as Helm's storage keeps a release (its encodeRelease): gzip at the best compression, in base64.
// The "configmap" storage driver writes this text into a ConfigMap, and the "secret" driver keeps it in base64 once more.
func HelmRelease(document string) string {
	var out bytes.Buffer
	// A constant level is a valid one, and writes to a buffer do not fail.
	writer, _ := gzip.NewWriterLevel(&out, gzip.BestCompression)
	_, _ = writer.Write([]byte(document))
	_ = writer.Close()
	return base64.StdEncoding.EncodeToString(out.Bytes())
}

// Wrap is text in lines of width bytes, each after indent, as a tool writes a long base64 text.
func Wrap(text string, width int, indent string) string {
	var out strings.Builder
	for len(text) > 0 {
		n := min(width, len(text))
		if out.Len() > 0 {
			out.WriteByte('\n')
		}
		out.WriteString(indent + text[:n])
		text = text[n:]
	}
	return out.String()
}
