package utils

import (
	"context"
	"encoding/json"
	"fmt"
	"path"
	"path/filepath"
	"strings"

	"github.com/wailsapp/wails/v3/pkg/application"
	"gopkg.in/yaml.v3"

	logging "github.com/omniviewdev/plugin-sdk/log"
)

type Client struct {
	log logging.Logger
}

func NewClient(logger logging.Logger) *Client {
	return &Client{log: logger}
}

func (c *Client) logger() logging.Logger {
	if c == nil || c.log == nil {
		return logging.Default().Named("utils")
	}
	return c.log
}

func (c *Client) ServiceStartup(_ context.Context, _ application.ServiceOptions) error {
	return nil
}

func (c *Client) ServiceShutdown() error {
	return nil
}

type GetLanguageInput struct {
	Filename string `json:"filename"`
	Contents string `json:"contents"`
}

// Editor language identifiers used outside the generated tables.
const (
	langYAML      = "yaml"
	langJSON      = "json"
	langXML       = "xml"
	langObjC      = "objective-c"
	langPlainText = "text"
)

// binarySniffLen is the number of leading bytes checked for NUL bytes.
const binarySniffLen = 8000

// xmlDeclLines is the number of leading lines searched for an XML declaration.
const xmlDeclLines = 2

// DetectLanguage detects the editor mode of a file based on its filename and contents.
//
// Detection order: exact file name, shebang, extension, XML declaration, then
// (for files nothing else matched) YAML and JSON parsing of the contents.
// Contents are only used when a filename is also given.
func (c *Client) DetectLanguage(params GetLanguageInput) string {
	if params.Filename == "" {
		return langPlainText
	}

	lang := detectByName(params.Filename, params.Contents)
	c.logger().Debugw(context.Background(), "language detected", "language", lang)

	// try some others
	if lang == "" && c.attemptYamlDetection([]byte(params.Contents)) {
		lang = langYAML
	}

	if lang == "" && c.attemptJSONDetection([]byte(params.Contents)) {
		lang = langJSON
	}

	if lang == "" {
		lang = langPlainText
	}
	return lang
}

// detectByName returns the editor mode for a file, or "" when it is unknown.
func detectByName(filename, contents string) string {
	if isBinary(contents) {
		return ""
	}

	base := filepath.Base(filename)
	if mode, ok := modeByFilename(base); ok {
		return mode
	}

	hasContents := contents != ""
	if hasContents {
		if mode, ok := modeByInterpreter(shebangInterpreter(contents)); ok {
			return mode
		}
	}

	lower := strings.ToLower(base)
	for i := 0; i < len(lower); i++ {
		if lower[i] != '.' {
			continue
		}
		ext := lower[i:]
		mode, ok := modeByExtension(ext)
		if !ok {
			continue
		}
		if hasContents && (ext == ".h" || ext == ".m") && hasObjCMarkers(contents) {
			return langObjC
		}
		return mode
	}

	if hasContents && strings.Contains(firstLines(contents, xmlDeclLines), "xml version=") {
		return langXML
	}
	return ""
}

func isBinary(contents string) bool {
	return strings.IndexByte(contents[:min(len(contents), binarySniffLen)], 0) >= 0
}

func firstLines(s string, n int) string {
	end := -1
	for ; n > 0; n-- {
		i := strings.IndexByte(s[end+1:], '\n')
		if i < 0 {
			return s
		}
		end += i + 1
	}
	return s[:end]
}

// shebangInterpreter returns the interpreter named in a leading "#!" line, or "".
func shebangInterpreter(contents string) string {
	line, _, _ := strings.Cut(contents, "\n")
	rest, ok := strings.CutPrefix(line, "#!")
	if !ok {
		return ""
	}
	fields := strings.Fields(rest)
	if len(fields) == 0 {
		return ""
	}
	name := path.Base(fields[0])
	if name == "env" {
		fields = fields[1:]
		for len(fields) > 1 && (strings.HasPrefix(fields[0], "-") || strings.Contains(fields[0], "=")) {
			fields = fields[1:]
		}
		if len(fields) == 0 {
			return ""
		}
		name = path.Base(fields[0])
	}
	// python3.11 -> python3
	if i := strings.IndexByte(name, '.'); i > 0 {
		name = name[:i]
	}
	return name
}

// hasObjCMarkers reports whether contents look like Objective-C rather than C, C++ or MATLAB.
func hasObjCMarkers(contents string) bool {
	for line := range strings.Lines(contents) {
		line = strings.TrimSpace(line)
		for _, marker := range [...]string{"@interface", "@implementation", "@protocol", "@class", "@end", "#import"} {
			if strings.HasPrefix(line, marker) {
				return true
			}
		}
	}
	return false
}

func (c *Client) attemptYamlDetection(contents []byte) bool {
	m := make(map[interface{}]interface{})

	if err := yaml.Unmarshal(contents, &m); err != nil {
		// Parser errors can quote file content, so only the type is logged.
		c.logger().Debugw(context.Background(), "yaml detection rejected content", "errorType", fmt.Sprintf("%T", err))
		return false
	}
	return true
}

func (c *Client) attemptJSONDetection(contents []byte) bool {
	m := make(map[string]interface{})

	if err := json.Unmarshal(contents, &m); err != nil {
		// Parser errors can quote file content, so only the type is logged.
		c.logger().Debugw(context.Background(), "json detection rejected content", "errorType", fmt.Sprintf("%T", err))
		return false
	}
	return true
}
