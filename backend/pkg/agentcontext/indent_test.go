package agentcontext

import (
	"bytes"
	"encoding/json"
	"io"
)

func indent(out io.Writer, body string) error {
	var indented bytes.Buffer
	if err := json.Indent(&indented, []byte(body), "", "  "); err != nil {
		return err
	}
	indented.WriteByte('\n')
	_, err := out.Write(indented.Bytes())
	return err
}
