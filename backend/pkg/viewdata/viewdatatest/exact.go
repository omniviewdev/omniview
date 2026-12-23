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

// Exact is the body of a record as it was before the host told it: what the runtime's exactBody makes of it. It panics on a body that the host never tells, and on kinds that name what the body does not hold.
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
	told := 0
	of := func(name string) any {
		kind, ok := members[name]
		if ok {
			told++
		}
		return kind
	}
	var value resourcev2.Value
	switch plain := plain.(type) {
	case nil:
		value.Kind = "null"
	case bool:
		value.Kind, value.Bool = "bool", plain
	case string:
		value.Kind, value.String = "string", plain
	case json.Number:
		if _, err := plain.Int64(); err == nil {
			return named(plain.String(), "int64")
		}
		return named(plain.String(), "double")
	case []any:
		value.Kind, value.List = "list", make([]resourcev2.Value, len(plain))
		for i, item := range plain {
			value.List[i] = exact(item, of(strconv.Itoa(i)))
		}
	case map[string]any:
		value.Kind, value.Map = "map", make(map[string]resourcev2.Value, len(plain))
		for name, item := range plain {
			value.Map[name] = exact(item, of(name))
		}
	default:
		panic(fmt.Sprintf("no JSON value: %T", plain))
	}
	if told != len(members) {
		panic(fmt.Sprintf("the kinds name a member that the body does not have: %v", kinds))
	}
	return value
}

func named(text, kind string) resourcev2.Value {
	var value resourcev2.Value
	value.Kind = kind
	switch kind {
	case "int64":
		value.Int = text
	case "uint64":
		value.Uint = text
	case "timestamp":
		value.Timestamp = text
	case "double":
		if _, err := fmt.Sscan(text, &value.Double); err != nil {
			panic(err)
		}
	default:
		panic("no kind that a body is told with: " + kind)
	}
	return value
}
