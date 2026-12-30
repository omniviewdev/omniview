package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// An exchange is one AWS request and the response that the plugin was given for it. The fixture keeps them as data, one file for each
// service, so that the replay answers the plugin with what the emulator answered it when they were recorded.
type exchange struct {
	Service string `json:"service"`
	Region  string `json:"region"`
	// Operation is the name of the call: the Action of a query request, the part of the target of a JSON request after its dot, and none
	// for a REST request, whose path says it.
	Operation string `json:"operation,omitempty"`
	// Origin says where the response came from: "floci" for what the emulator answered, "handwritten" for a response that a person
	// changed or wrote because the emulator does not serve it. A handwritten exchange says what was changed in Note.
	Origin   string           `json:"origin"`
	Note     string           `json:"note,omitempty"`
	Request  exchangeRequest  `json:"request"`
	Response exchangeResponse `json:"response"`
}

type exchangeRequest struct {
	Method      string `json:"method"`
	Path        string `json:"path"`
	Query       string `json:"query,omitempty"`
	ContentType string `json:"contentType,omitempty"`
	// Target is the X-Amz-Target header of a JSON request.
	Target string   `json:"target,omitempty"`
	Body   []string `json:"body,omitempty"`
}

type exchangeResponse struct {
	Status      int      `json:"status"`
	ContentType string   `json:"contentType,omitempty"`
	Body        []string `json:"body,omitempty"`
}

const (
	originFloci       = "floci"
	originHandwritten = "handwritten"
)

// keys are what an incoming request is matched by. The exact key holds every parameter. The loose key holds the call alone, and answers a
// request whose parameters changed (the plugin asks for one more thing) while a single exchange was recorded for the call.
func (e *exchange) keys() (string, string) {
	body := joinBody(e.Request.ContentType, e.Request.Body)
	return requestKeys(e.Service, e.Region, e.Request.Method, e.Request.Path, e.Request.Query, e.Request.ContentType, e.Request.Target, []byte(body))
}

func requestKeys(service, region, method, path, rawQuery, contentType, target string, body []byte) (string, string) {
	canonical, operation := canonicalBody(contentType, target, body)
	loose := strings.Join([]string{service, region, method, path, operation}, "|")
	exact := strings.Join([]string{loose, canonicalQuery(rawQuery), canonical}, "|")
	return exact, loose
}

// canonicalQuery writes a query with its keys in order.
func canonicalQuery(raw string) string {
	values, err := url.ParseQuery(raw)
	if err != nil {
		return raw
	}
	return values.Encode()
}

// canonicalBody writes a request body in a form that does not depend on the order of its parameters, and names the operation.
func canonicalBody(contentType, target string, body []byte) (string, string) {
	switch {
	case strings.Contains(contentType, "x-www-form-urlencoded"):
		values, err := url.ParseQuery(string(body))
		if err != nil {
			return string(body), ""
		}
		return values.Encode(), values.Get("Action")
	case strings.Contains(contentType, "json"):
		operation := target
		if _, after, found := strings.Cut(target, "."); found {
			operation = after
		}
		var decoded any
		if err := json.Unmarshal(body, &decoded); err != nil {
			return string(body), operation
		}
		encoded, err := json.Marshal(decoded)
		if err != nil {
			return string(body), operation
		}
		return string(encoded), operation
	}
	return string(body), ""
}

// splitBody cuts a body into the lines that the fixture keeps it in, so that a change of one value is a change of one line: XML between
// its tags, a form at its ampersands, and JSON as indented text. joinBody puts the lines back: byte for byte for XML and forms, and to
// the same JSON.
func splitBody(contentType string, body []byte) []string {
	text := strings.TrimSpace(string(body))
	switch {
	case text == "":
		return nil
	case strings.Contains(contentType, "x-www-form-urlencoded"):
		return strings.SplitAfter(text, "&")
	case strings.HasPrefix(text, "<"):
		parts := strings.Split(text, "><")
		for i := range parts {
			if i > 0 {
				parts[i] = "<" + parts[i]
			}
			if i < len(parts)-1 {
				parts[i] += ">"
			}
		}
		return parts
	case strings.Contains(contentType, "json"):
		var indented bytes.Buffer
		if json.Indent(&indented, []byte(text), "", "  ") == nil {
			return strings.Split(indented.String(), "\n")
		}
	}
	return []string{text}
}

func joinBody(contentType string, lines []string) string {
	if strings.Contains(contentType, "json") {
		return strings.Join(lines, "\n")
	}
	return strings.Join(lines, "")
}

// exchangeFile is the file that holds the exchanges of one service.
func exchangeFile(fixture, service string) string {
	return filepath.Join(fixture, "aws", "exchanges", service+".json")
}

// loadExchanges reads every file of recorded exchanges of the directories, the fixture's first. A directory holds none of its own when it has no aws/exchanges.
func loadExchanges(directories ...string) ([]exchange, error) {
	var all []exchange
	for _, directory := range directories {
		files, err := filepath.Glob(filepath.Join(directory, "aws", "exchanges", "*.json"))
		if err != nil {
			return nil, err
		}
		slices.Sort(files)
		for _, file := range files {
			list, loadErr := loadExchangeFile(file)
			if loadErr != nil {
				return nil, loadErr
			}
			all = append(all, list...)
		}
	}
	return all, nil
}

func loadExchangeFile(file string) ([]exchange, error) {
	raw, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	var list []exchange
	if err = json.Unmarshal(raw, &list); err != nil {
		return nil, fmt.Errorf("%s: %w", file, err)
	}
	return list, nil
}

// writeExchanges writes the exchanges, one file for each service, in an order that does not depend on the order they were made in.
func writeExchanges(fixture string, all []exchange) error {
	byService := make(map[string][]exchange)
	for _, e := range all {
		byService[e.Service] = append(byService[e.Service], e)
	}
	directory := filepath.Join(fixture, "aws", "exchanges")
	if err := os.RemoveAll(directory); err != nil {
		return err
	}
	if err := os.MkdirAll(directory, 0o755); err != nil {
		return err
	}
	for service, list := range byService {
		slices.SortFunc(list, func(a, b exchange) int {
			ak, _ := a.keys()
			bk, _ := b.keys()
			return strings.Compare(ak, bk)
		})
		if err := writeJSON(exchangeFile(fixture, service), list); err != nil {
			return err
		}
	}
	return nil
}

// writeJSON writes a value as indented JSON that ends in a newline.
func writeJSON(path string, value any) error {
	var out bytes.Buffer
	if err := writeJSONTo(&out, value); err != nil {
		return err
	}
	return os.WriteFile(path, out.Bytes(), 0o600)
}

func writeJSONTo(out io.Writer, value any) error {
	encoder := json.NewEncoder(out)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	return encoder.Encode(value)
}
