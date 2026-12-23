// Package viewdatatest reads what a window is told, for tests.
package viewdatatest

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"

	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// Exact is the body of a record as it was before the host told it: what the runtime's exactBody makes of it. It panics on a body that the host never tells.
func Exact(record viewdata.PlainRecord) resourcev2.Value {
	var kinds any
	if len(record.BodyKinds) != 0 {
		kinds = decode(record.BodyKinds)
	}
	return exact(decode(record.Body), kinds)
}

// Record is the record as it was before the host told it.
func Record(told viewdata.PlainRecord) resourcev2.Record {
	return resourcev2.Record{
		Reference: told.Reference, Body: Exact(told), Representation: told.Representation,
		Coverage: told.Coverage, SourceRevision: told.SourceRevision, Derived: nil,
	}
}

func decode(data []byte) any {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		panic(fmt.Sprintf("a told body is no JSON: %v: %s", err, data))
	}
	return value
}

func exact(plain, kinds any) resourcev2.Value {
	if kind, ok := kinds.(string); ok {
		return named(fmt.Sprint(plain), kind)
	}
	members, _ := kinds.(map[string]any)
	switch plain := plain.(type) {
	case nil:
		return resourcev2.Value{Kind: "null"}
	case bool:
		return resourcev2.Value{Kind: "bool", Bool: plain}
	case string:
		return resourcev2.Value{Kind: "string", String: plain}
	case json.Number:
		if _, err := plain.Int64(); err == nil {
			return named(plain.String(), "int64")
		}
		return named(plain.String(), "double")
	case []any:
		list := make([]resourcev2.Value, len(plain))
		for i, item := range plain {
			list[i] = exact(item, members[strconv.Itoa(i)])
		}
		return resourcev2.Value{Kind: "list", List: list}
	case map[string]any:
		object := make(map[string]resourcev2.Value, len(plain))
		for name, item := range plain {
			object[name] = exact(item, members[name])
		}
		return resourcev2.Value{Kind: "map", Map: object}
	default:
		panic(fmt.Sprintf("no JSON value: %T", plain))
	}
}

func named(text, kind string) resourcev2.Value {
	switch kind {
	case "int64":
		return resourcev2.Value{Kind: kind, Int: text}
	case "uint64":
		return resourcev2.Value{Kind: kind, Uint: text}
	case "timestamp":
		return resourcev2.Value{Kind: kind, Timestamp: text}
	case "double":
		number, err := strconv.ParseFloat(text, 64)
		if err != nil {
			panic(err)
		}
		return resourcev2.Value{Kind: kind, Double: number}
	default:
		panic("no kind that a body is told with: " + kind)
	}
}
